"""快速丢球 —— 手柄映射实现（逆向+实测校准，2026-12-06）

## 一、键位映射（docs/AUDIT_PLAYBACK.md 23.4 大世界完整映射表）

  丢球      RT       -> LButton  (IA_ 投掷)
  取消后摇   B        -> RButton  (= RightMouseButton = LeftShift 同一 IA)
                       骑乘时是 IA_PetRiddingSkillStart_OnPet（坐骑技能）
  选中球    DPadRight-> E        丢球前先按，否则 RT 会丢出骑乘中的精灵
  取消      RT 期间再按 B（提前按会取消整发投掷，见下）

## 二、B 键的两个作用与时机（关键，实测阈值）

B 按得**太早**会取消整发投掷（球没出手），按得**够晚**才能取消后摇。

实测（RT 10ms -> 等 D -> B 25ms，看是否被接受）：

    D=  0ms  ✗ 被取消      D=100ms  ✗ 被取消
    D= 40ms  ✗ 被取消      D=130ms  ✗ 被取消
    D= 80ms  ✗ 被取消      D=160ms  ✓ 接受
                           D=200ms  ✓ 接受

**阈值 ~160ms**：球出手前按 B = 取消投掷；出手后按 B = 取消后摇。
所以序列必须是 RT 先按住足够久（≥160ms），再按 B。

## 三、为什么 B 是必须的（不带 B 只有一半成功）

实测 6 发连投：

    带 B（RT175 -> 160 -> B25）
        周期 600/500/450/420/400ms  =>  6/6 全中
        周期 380ms                  =>  4/6（边界）

    不带 B（只按 RT175）
        周期 600ms  =>  3/6   ← 每隔一发就被 ThrowBuff 挡掉
        周期 450ms  =>  3/6
        周期 400ms  =>  3/6

原因见 BP_ThrowBallBase_C:Start()：

    if buffComp:HasBuff("ThrowBuff") then
        Base.Finish(self)
        return          -- ★ 直接 return，连 0x0200 都不发
    end

而 ScenePlayerThrowBuff:OnModeChange() 只在 isFast 时才提前 EndThrow：

    if self.isFast then
        self:EndThrow(true)
    end

isFast=false 时 buff 只能等动画自然结束。坐骑技能（B）打乱当前动作，
使 buff 提前失效 —— 这才是「无后摇丢球」的实现方式。

## 四、最终参数（实测最优）

    RT 按住 175ms  ->  等 160ms  ->  B 25ms
    两次 RT 起点间隔 390ms（400 稳，380 是边界，取中间）

实测 400ms 周期 6/6 全中，即约 2.5 发/秒。

## 五、用法

    from rkcctl.pad_throw import PadThrower
    pt = PadThrower(account="UID:436266821")
    pt.burst(8)                 # 自动选球 + 丢 8 球 + 丢包检测

单纯测试：
    python -m rkcctl.pad_throw 8
"""

import json
import ssl
import time
import urllib.request

PAD = "http://127.0.0.1:8765"
ROCOM = "https://192.168.5.222:4939"

# ── 时序：单一数据源在 knowledge.Throw，这里只引用 ──────────
# 改参数请改 knowledge.py 的 Throw 类（那里也带 valid() 校验）
try:
    from .knowledge import Throw as _KThrow
except ImportError:                      # 直接 python 脚本运行时的兜底
    from rkcctl.knowledge import Throw as _KThrow

THROW_HOLD_MS = _KThrow.HOLD_MS      # 175  RT 按住（>=160 否则被 B 取消）
CANCEL_DELAY_MS = _KThrow.GAP_MS     # 140  RT 松手后到 B
DASH_HOLD_MS = _KThrow.DASH_MS       # 25   B 按住
CYCLE_MS = _KThrow.CYCLE_MS          # 390  两次 RT 起点间隔
MIN_CYCLE_MS = _KThrow.MIN_CYCLE     # 380  硬下限

# 选球键：大世界 DPadRight -> E
SELECT_BALL_KEY = "right"
SELECT_BALL_MS = 60

# 移动（IsRunThrow=true 时不锁输入）
MOVE_HOLD_MS = 200
MOVE_STICK = {"lx": 0, "ly": 32767}


class PadError(RuntimeError):
    pass


def _guard_throw():
    """丢球前的场景校验：走 pad_guard 的显式授权通道。

    pad_guard 默认禁止大世界 RT（防止传送/地图流程误按造成连续丢球），
    但丢球本身要用它，所以这里传 allow_throw=True 放行。
    若 pad_guard 不可用（缺依赖），只记警告、不阻断——丢球是主动行为，
    不像地图缩放那样会误伤。
    """
    try:
        from .pad_guard import guard_trigger
        guard_trigger(None, "rt", scene="world", allow_throw=True)
    except ImportError:
        pass
    except Exception as e:
        # 其它异常（比如未来加了更严格的校验）按原样抛出
        raise PadError("丢球被 pad_guard 拦截: %s" % e)


def _post(path, body, timeout=15, base=PAD):
    req = urllib.request.Request(
        base + path, method="POST",
        data=json.dumps(body).encode(),
        headers={"Content-Type": "application/json"},
    )
    try:
        return json.loads(urllib.request.urlopen(req, timeout=timeout).read())
    except Exception as e:
        raise PadError("%s %s 失败: %s" % (path, body, e))


def _get(path, timeout=10, base=PAD):
    """GET。rocom 是自签证书 https，需绕过校验。"""
    ctx = ssl.create_default_context()
    ctx.check_hostname = False
    ctx.verify_mode = ssl.CERT_NONE
    try:
        return json.loads(urllib.request.urlopen(
            base + path, timeout=timeout, context=ctx).read())
    except Exception:
        return {}


class PadThrower:
    """手柄丢球执行器：选球 -> (RT, 等, B) x N -> 用 0x0200 增量检测丢包。"""

    def __init__(self, account=None, pad=PAD, rocom=ROCOM, log=print,
                 cycle_ms=CYCLE_MS, dry_run=False):
        self.pad = pad.rstrip("/")
        self.rocom = rocom.rstrip("/")
        self.account = account
        self.log = log
        self.cycle = max(cycle_ms, MIN_CYCLE_MS)
        self.dry_run = dry_run
        self._begin_count = None

    # ── 观测 ────────────────────────────────────────────
    def begin_count(self):
        """服务端已解析的 BEGIN_THROW_REQ 累计数（0x0200 = 512，c2s）。

        **必须用这个接口，不要用 grep 数 dump 文件。**
        dump 是异步追加写的，有延迟和丢失，用它判成功率会得出全 0 的假象
        （2026-12-06 踩过：同一轮 API 显示 +9/10，dump 显示 +0）。
        """
        d = _get("/api/debug/opcodes?account=" + (self.account or ""), base=self.rocom)
        if isinstance(d, list):
            for row in d:
                if row.get("opcode") == 512:
                    return row.get("c2s", 0)
        return None

    def riding(self):
        d = _get("/api/script/player_state?account=" + (self.account or ""), base=self.rocom)
        return bool(d.get("riding"))

    # ── 动作 ────────────────────────────────────────────
    def select_ball(self, key=SELECT_BALL_KEY, ms=SELECT_BALL_MS):
        """按 DPadRight(E) 选球。不选球时 RT 会丢出骑乘中的精灵。"""
        if self.dry_run:
            return True
        _post("/pad/press", {"keys": key, "ms": ms})
        return True

    def _move_once(self):
        """推一小段杆让 speed>0，使 IsRunThrow=true（静止会锁输入）。"""
        if self.dry_run:
            return
        _post("/pad/stick", dict(MOVE_STICK, ms=MOVE_HOLD_MS))

    def _one_throw(self, hold=THROW_HOLD_MS, gap=CANCEL_DELAY_MS,
                   dash=DASH_HOLD_MS):
        """一发：RT 按住 hold -> 等 gap -> B 取消后摇。

        大世界的 RT 是 LButton（投掷），是游戏正常功能；
        pad_guard 默认禁止大世界 RT，这里**显式授权**（allow_throw=True），
        因为丢球就是我们要做的事。其它流程（传送/地图）仍受保护。
        """
        if not self.dry_run:
            _guard_throw()
            _post("/pad/trigger", {"side": "rt", "value": 255, "ms": hold})
        if gap > 0:
            time.sleep(gap / 1000.0)
        if not self.dry_run:
            _post("/pad/press", {"keys": "b", "ms": dash})

    # ── 主流程 ──────────────────────────────────────────
    def burst(self, count=8, moving=True, select=True, verbose=True):
        """连丢 count 球。返回 {sent, accepted, dropped, cycles}。"""
        if select:
            self.select_ball()
            time.sleep(0.12)

        if verbose:
            self.log("    [丢] %d 球  RT%d -> %dms -> B%d  周期 %dms" % (
                count, THROW_HOLD_MS, CANCEL_DELAY_MS, DASH_HOLD_MS, self.cycle))

        before = self.begin_count()
        cycles = []
        t_start = time.perf_counter()

        for i in range(count):
            if moving:
                self._move_once()

            if i > 0:
                target = t_start + i * self.cycle / 1000.0
                wait = target - time.perf_counter()
                if wait > 0:
                    time.sleep(wait)

            t0 = time.perf_counter()
            self._one_throw()
            cycles.append((time.perf_counter() - t0) * 1000)
            if verbose:
                self.log("      第%2d发 %.0fms" % (i + 1, cycles[-1]))

        time.sleep(1.5)
        after = self.begin_count()
        if before is not None and after is not None:
            accepted = max(after - before, 0)
        else:
            accepted = None
        dropped = (count - accepted) if accepted is not None else None

        if verbose:
            self.log("    [丢] 发 %d / 接受 %s / 丢弃 %s，均 %.0fms" % (
                count, accepted if accepted is not None else "?",
                dropped if dropped is not None else "?",
                sum(cycles) / len(cycles) if cycles else 0))
            if dropped:
                self.log("    [丢] ⚠ %d 发被丢弃：检查 B 是否 <160ms（会取消投掷）"
                         " 或周期是否 <380ms" % dropped)

        return {"sent": count, "accepted": accepted,
                "dropped": dropped, "cycles": cycles}


if __name__ == "__main__":
    import sys
    n = int(sys.argv[1]) if len(sys.argv) > 1 else 4
    acc = sys.argv[2] if len(sys.argv) > 2 else "UID:436266821"
    pt = PadThrower(account=acc)
    print("场景:", _get("/scene").get("scene"))
    print("乘骑:", pt.riding())
    print()
    print(pt.burst(n))
