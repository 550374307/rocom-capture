"""采集闭环：丢精灵采集 → 判定是否成功 → 回收再丢。

## 用户给的判定思路（2026-12-04）

原话：「正常我们走到可采集的物品附近，我们是能通过抓包判断我们周围哪些物品
是可以采集的，如花、矿等。如果物品被采集了，我们周围物品的数据包肯定是有变化的，
我们的背包肯定是会增加物品的。这样就能判断了。」

## 三重判据（都要查，互为补充）

1. **AOI 实体消失**（最快的信号）
   采集完成后该 actor 从附近实体列表里消失，或 actor_id 不再出现。
   局限：采集物有刷新周期，消失也可能是视野移出。

2. **背包数量增加**（最可靠的信号）
   采集必定产出物品。对比「采集前」与「采集后」的背包快照，
   看对应 itemId 的 num 是否增加。
   局限：背包接口有延迟（0x1344 下发），需要轮询等待。

3. **精灵状态变化**（辅助）
   丢出的精灵采集完成后会回到玩家身边或进入「可回收」状态。
   局限：缺少精灵状态的细粒度接口，只能靠 AOI 里精灵位置变化推断。

## 判定策略

主判据用**背包增量**（确定性最高），辅以 AOI 消失做快速失败检测：

    采集前：记录 bag_before = {itemId: num}
    丢精灵 -> 等待
    每次轮询：
      if 背包出现新物品 or 某 itemId num 增加:  -> 成功
      if 超时 且 AOI 里目标消失:                -> 可能成功但未入包，重查背包
      if 超时 且 目标仍在AOI:                   -> 失败（精灵没去采/被挡）
"""

import json
import math
import ssl
import time
import urllib.request

BASE = "https://192.168.5.222:4939"
CTX = ssl._create_unverified_context()

# 采集判定的时间预算（秒）
GATHER_TIMEOUT_S = 20.0      # 精灵从丢出到采集完成的总时长上限
GATHER_POLL_S = 0.8          # 轮询间隔
BAG_SETTLE_S = 3.0           # 采集后等背包同步的额外时间


def api(path, timeout=8):
    return json.loads(urllib.request.urlopen(BASE + path, context=CTX, timeout=timeout).read())


def bag_snapshot(acc):
    """背包快照：{itemId: num}。用于增量对比。"""
    try:
        d = api("/api/bag?account=" + acc, timeout=12)
    except Exception:
        return {}
    snap = {}
    for t in d or []:
        for it in (t.get("items") or []):
            iid = it.get("itemId")
            num = it.get("num") or 0
            if iid is not None:
                snap[iid] = snap.get(iid, 0) + num
    return snap


def bag_diff(before, after):
    """返回 (新增的 itemId 列表, 增加的 itemId 列表, 减少的 itemId 列表)。"""
    added = [k for k in after if k not in before]
    inc = [k for k in after if k in before and after[k] > before[k]]
    dec = [k for k in after if k in before and after[k] < before[k]]
    return added, inc, dec


def nearby_gathers(acc, max_cm=4500):
    """附近可采集物（排除家具/传动点），返回 [dict]。"""
    try:
        pos = api("/api/script/position?account=" + acc)
        g = api("/api/script/gathers?account=" + acc, timeout=12)
    except Exception:
        return []
    if not pos or not pos.get("x"):
        return []
    px, py = pos["x"], pos["y"]
    skip_kind = ("teleport",)
    skip_name = ("座椅", "长椅", "长凳", "躺", "空白npc", "踏板", "自动", "小游戏")
    out = []
    for x in g or []:
        nm = x.get("name") or ""
        if x.get("kind") in skip_kind:
            continue
        if any(k in nm for k in skip_name):
            continue
        d = math.hypot(x["x"] - px, x["y"] - py)
        if d <= max_cm:
            out.append({**x, "distCm": d});
    out.sort(key=lambda z: z["distCm"])
    return out


class GatherResult:
    """一次采集的结果。"""

    def __init__(self):
        self.ok = False
        self.reason = ""
        self.elapsed_s = 0.0
        self.new_items = []      # 新增的 itemId
        self.inc_items = []      # 数量增加的 itemId
        self.actor_gone = False  # 目标是否从 AOI 消失

    def __repr__(self):
        return "GatherResult(ok=%s reason=%s %.1fs new=%s inc=%s)" % (
            self.ok, self.reason, self.elapsed_s,
            self.new_items[:3], self.inc_items[:3])


def wait_gather(acc, target_cfg_id=None, target_actor_id=None,
                bag_before=None, timeout_s=GATHER_TIMEOUT_S,
                poll_s=GATHER_POLL_S, verbose=True, ctl=None):
    """等一次采集完成。返回 GatherResult。

    target_cfg_id:  目标采集物的 cfgId（背包增量无法区分是哪个点时用它做 AOI 判定）
    bag_before:     采集前的背包快照；不传则内部现取（会慢一点）
    ctl:            控制对象，支持暂停/停止（每拍检查）
    """
    res = GatherResult()
    t0 = time.time()
    if bag_before is None:
        bag_before = bag_snapshot(acc)

    last_seen = True
    while True:
        if ctl is not None and not ctl.check():
            res.reason = "用户停止"
            return res

        elapsed = time.time() - t0
        if elapsed > timeout_s:
            res.elapsed_s = elapsed
            res.reason = "超时" + ("（目标已消失，疑似成功但未入包）" if not last_seen else "（目标仍在）")
            return res

        # 判据 1：AOI 里目标还在不在
        if target_cfg_id is not None or target_actor_id is not None:
            cur = nearby_gathers(acc)
            still = False
            for x in cur:
                if target_actor_id is not None and x.get("actorId") == target_actor_id:
                    still = True; break
                if target_cfg_id is not None and x.get("cfgId") == target_cfg_id:
                    still = True; break
            last_seen = still
            if not still:
                res.actor_gone = True

        # 判据 2：背包增量
        now_bag = bag_snapshot(acc)
        added, inc, dec = bag_diff(bag_before, now_bag)
        if added or inc:
            res.ok = True
            res.new_items = added
            res.inc_items = inc
            res.elapsed_s = elapsed
            res.reason = "背包增加"
            if verbose:
                print("    [采] 成功 %.1fs 新增%s 增加%s" % (
                    elapsed, added[:3], [(k, bag_before.get(k), now_bag[k]) for k in inc[:3]]))
            return res

        # 判据 3：AOI 消失后再等一个背包同步窗口
        if res.actor_gone and elapsed > 3.0:
            # 已消失，再多给一点时间让背包同步
            if elapsed > (3.0 + BAG_SETTLE_S):
                res.ok = True
                res.elapsed_s = elapsed
                res.reason = "目标消失（背包未见增量，可能产出不可堆叠或背包已满）"
                if verbose:
                    print("    [采] %s %.1fs" % (res.reason, elapsed))
                return res

        if verbose and int(elapsed * 10) % 20 == 0:
            print("    [采] 等待中 %.1fs 目标在视野=%s" % (elapsed, last_seen))
        time.sleep(poll_s)


def _demo():
    acc = "UID:436266821"
    print("=== 背包快照（前 5 类）===")
    snap = bag_snapshot(acc)
    print("  itemId 数:", len(snap), " 总数量:", sum(snap.values()))
    for k in list(snap)[:5]:
        print("    itemId=%-8s num=%s" % (k, snap[k]))

    print()
    print("=== 附近可采集物（45m 内）===")
    gs = nearby_gathers(acc)
    print("  数量:", len(gs))
    for x in gs[:6]:
        print("    %6.1fm %-22s cfg=%s kind=%s" % (
            x["distCm"] / 100.0, (x.get("name") or "?")[:22], x.get("cfgId"), x.get("kind")))


if __name__ == "__main__":
    _demo()