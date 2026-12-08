"""传送流程 v3：缩放可靠 + 双通道 S 交叉验证 + 点击容差。

YG 要求（2026-12-05）:
  1. 健壮：失败自动回退大世界重试
  2. 缩放/滑动不够导致的未归零要能检测并补齐
  3. 点击准确，容差 1/4 图标矩形（约 8x11px）
  4. 正确识别传送按钮并触发

实测数据（2026-12-05）:
  最小档: 滑块 y=608, S=2500 (点集配准 19 内点确认)
  最大档: 滑块 y=468, S=14090
  RT/LT 1200ms 各跨约 2 档
  图标尺寸 31x43 px (S=2500 时)
"""
import sys, time, json
sys.path.insert(0, "D:/Portable/rkc_ctl")
import numpy as np, cv2
from scipy import ndimage
from rkcctl.map_ops import Pad, Touch
from rkcctl.slider import find_slider
from rkcctl.pad_guard import assert_in_map, safe_trigger
from rkcctl.iconloc import locate_icon, detect_marker_menu
from rkcctl.iconname import match_names, find_target
from rkcctl.zoomctl import ensure_min_zoom
from rkcctl.point_register import detect_icons, vote_register, refine_lsq, S_LIST
from rkcctl.teleport_flow import TeleportFlow, ACC, CLIENT_W, CLIENT_H

MAP_X0, MAP_X1 = 340, 1185
MAP_Y0, MAP_Y1 = 160, 1040
ICON_HW, ICON_HH = 16, 22          # 图标半宽/半高（31x43）
TAP_TOL = 8                        # 1/4 图标矩形

S_MIN_REAL = 2500.0                # 实测最小档

TEMPLATE = "D:/Portable/rkc_ctl/runtime/wm/Interestplace_Campinglan_png.webp"


class TeleportV3:
    def __init__(self, flow=None, verbose=True):
        self.f = flow or TeleportFlow(verbose=False)
        self.verbose = verbose
        self.steps = []
        self._load_pois()
        tpl = cv2.imread(TEMPLATE, cv2.IMREAD_UNCHANGED)
        self.tg = cv2.cvtColor(tpl[:, :, :3], cv2.COLOR_BGR2GRAY)
        self.ta = tpl[:, :, 3]

    def _log(self, m):
        if self.verbose:
            print("      " + m, flush=True)

    def _step(self, name, ok, det, t0):
        ms = round((time.time() - t0) * 1000) if t0 else 0
        self.steps.append({"step": name, "ok": bool(ok), "detail": det, "ms": ms})
        if self.verbose:
            print("  %-12s %-5s %-7d %s" % (name, "OK" if ok else "FAIL", ms, det), flush=True)
        return ok

    def _load_pois(self):
        d = self.f._get("/api/pois?res=10003&account=" + ACC, 20)
        self.pois = d.get("pois", []) if isinstance(d, dict) else []
        self.mana = [q for q in self.pois if q.get("k") == "mana"]
        self.a_uv = np.array([[q["u"], q["v"]] for q in self.mana], float)

    def _frame(self):
        return cv2.cvtColor(np.asarray(self.f.grab().convert("RGB")),
                            cv2.COLOR_RGB2BGR)

    # ─── 判据 ───
    def in_map(self):
        return self.f.in_map()

    def panel_state(self, img=None):
        img = self._frame() if img is None else img
        ox = int(CLIENT_W * 0.62)
        r = img[:, ox:]
        Bc, G, R = r[:, :, 0].astype(int), r[:, :, 1].astype(int), r[:, :, 2].astype(int)
        m = (R > 200) & (G > 150) & (Bc < 130)
        n = int(m.sum())
        if n >= 3000:
            ys, xs = np.where(m)
            return "panel", n, (int(np.median(xs)) + ox, int(np.median(ys)))
        if n > 200:
            return "tooltip", n, None
        return None, n, None

    def bottom_buttons(self, img=None, wide_only=True):
        """找面板底部按钮。

        实测（2026-12-05）: 传送按钮是宽圆角长条，595x50,
        纯色 (255,198,95), 横向跨度 ~550px。
        其他黄色块（图标/装饰）xspan 都 < 100。
        => xspan >= 250 是强判据，可与其他所有黄色元素区分。
        """
        img = self._frame() if img is None else img
        ox = int(CLIENT_W * 0.62)
        r = img[:, ox:]
        Bc, G, R = r[:, :, 0].astype(int), r[:, :, 1].astype(int), r[:, :, 2].astype(int)
        m = ((R > 200) & (G > 150) & (Bc < 130)).astype(np.uint8)
        mm = cv2.dilate(m, np.ones((3, 25), np.uint8))
        lb, cnt = ndimage.label(mm)
        wide, narrow = [], []
        for i in range(1, cnt + 1):
            ys, xs = np.where(lb == i)
            if len(ys) < 600:
                continue
            yc = float(ys.mean())
            xspan = int(xs.max() - xs.min())
            # 实测传送按钮: x[1257,1807] xspan=550 area=34371
            # 其他黄色块最大 xspan=95 area=10153
            # => xspan>=400 且 area>=15000 唯一锁定传送按钮
            if yc < 850:
                continue
            cand = (int(xs.mean()) + ox, int(yc), xspan, len(ys))
            (wide if (xspan >= 400 and len(ys) >= 15000) else narrow).append(cand)
        wide.sort()
        narrow.sort()
        if wide_only:
            return [(x, y) for (x, y, _s, _a) in wide]
        allc = sorted(wide + narrow, key=lambda z: -z[2])
        return [(x, y) for (x, y, _s, _a) in allc]

    def list_items(self, img=None):
        img = self._frame() if img is None else img
        ox = int(CLIENT_W * 0.62)
        r = img[:, ox:]
        Bc, G, R = r[:, :, 0].astype(int), r[:, :, 1].astype(int), r[:, :, 2].astype(int)
        bar = (np.abs(R - G) < 8) & (np.abs(G - Bc) < 8) & (R > 28) & (R < 60)
        mm = cv2.dilate(bar.astype(np.uint8), np.ones((3, 12), np.uint8))
        lb, cnt = ndimage.label(mm)
        items = []
        for i in range(1, cnt + 1):
            ys, xs = np.where(lb == i)
            if len(ys) < 2000:
                continue
            w = int(xs.max() - xs.min())
            h = int(ys.max() - ys.min())
            if w < 250 or h < 30 or h > 90:
                continue
            items.append((int(ys.mean()), int(xs.mean()) + ox))
        items.sort()
        return items

    def register(self, img=None):
        """点集配准 -> (S, uc, vc, n_inlier) 或 None。"""
        img = self._frame() if img is None else img
        gray = cv2.cvtColor(img, cv2.COLOR_BGR2GRAY)
        icons = detect_icons(gray, self.tg, self.ta, scale=0.8, thr=0.075)
        if len(icons) < 3:
            return None
        b = np.array([[p[0], p[1]] for p in icons], float)
        res = vote_register(self.a_uv, b, s_list=S_LIST, min_peak=2)
        if not res:
            return None
        peak, S0, uc0, vc0 = res
        uc, vc, inl = refine_lsq(self.a_uv, b, S0, uc0, vc0)
        return (S0, uc, vc, inl)

    # ─── 动作 ───
    def ensure_map(self, tries=5, poll_ms=60, timeout_ms=2200):
        """打开地图：按 start 后轮询检测，命中立即返回。

        实测开图响应 595~735ms（4 次一致）。原来固定 sleep(1.7) 每次白等 1s，
        且失败重试 3~5 次时累积成 7~14s（占总耗时 64%）。
        """
        if self.in_map():
            return True, "已在地图"
        for i in range(tries):
            self.f.win.focus()
            if i >= 2:
                # 连续失败后先按 b 清掉可能的残留界面
                Pad.press("b", 500)
                Pad.neutral()
                time.sleep(0.8)
            t0 = time.time()
            Pad.press("start", 240)
            Pad.neutral()
            # 轮询到就返回
            while (time.time() - t0) * 1000 < timeout_ms:
                if self.in_map():
                    ms = int((time.time() - t0) * 1000)
                    return True, "第%d次成功 %dms" % (i + 1, ms)
                time.sleep(poll_ms / 1000.0)
        return self.in_map(), "%d次未打开" % tries

    # ─── 主流程 ───
    def teleport(self, tgt, retry=1):
        for attempt in range(retry + 1):
            if attempt > 0:
                self._step("---", True, "retry %d" % attempt, 0)
                ok, det = self.f.recover_world()
                self._log("recover %s %s" % (ok, det))
                if not ok:
                    return False, "回退失败: %s" % det
                time.sleep(0.6)
            ok, msg = self._once(tgt)
            if ok:
                return True, msg
            self._log("失败: %s" % msg)
        return False, "重试后仍失败"

    def _once(self, tgt):
        f = self.f
        # 记录传送前坐标：落地判据用「坐标已改变且接近目标」
        p_pre = f._get("/api/script/player_state?account=" + ACC, 8)
        pre_u = p_pre.get("u") if p_pre else None
        pre_v = p_pre.get("v") if p_pre else None

        # precheck 只确认「在大世界」，不要求角色能移动：
        # 开地图/传送都不需要角色位移。骑乘、地形、障碍都会让推杆位移为 0，
        # 用位移做判据会大量误判（实测 8 次里误判 5 次）。
        t0 = time.time()
        st, det = f.ui_state()
        if st == "menu":
            return self._step("precheck", False, det, t0), "会话已断"
        p = f._get("/api/script/player_state?account=" + ACC, 8)
        age = p.get("ageMs") if p else None
        hb = p.get("heartbeatMs") if p else None
        if st == "world" or (hb is not None and hb < 8000 and age is not None and age < 60000):
            self._step("precheck", True,
                       "ui=%s hb=%sms age=%sms" % (st, hb, age), t0)
        else:
            # 尝试回退到大世界一次
            ok, rdet = f.recover_world()
            self._step("precheck", ok, "回退 %s | %s" % (ok, rdet), t0)
            if not ok:
                return False, "不在大世界且回退失败"

        t0 = time.time()
        ok, det = self.ensure_map()
        if not self._step("open_map", ok, det, t0):
            return False, det

        # 缩到最小 + 配准验证（固定按次数，不依赖滑块检测）
        t0 = time.time()
        okz, S, uc, vc, inl = ensure_min_zoom(self, verbose=self.verbose, rounds=3)
        if S is None:
            # 配准失败：退化为「滑块估值 + 玩家坐标」
            z = find_slider(self._frame())
            S = z["S_est"] if z else S_MIN_REAL
            pu = f.view_center_by_player()
            uc, vc = (pu[0], pu[1]) if pu[0] is not None else (0.5, 0.5)
            inl = 0
            self._step("zoom_min", False, "配准失败, 用滑块S=%.0f uc=%.3f vc=%.3f" % (
                S, uc, vc), t0)
        else:
            self._step("zoom_min", okz, "S=%.0f uc=%.4f vc=%.4f 内点%d" % (
                S, uc, vc, inl), t0)
        if not (MAP_X0 + 40 < 960 + (tgt["u"] - uc) * S < MAP_X1 - 40) and not okz:
            pass

        # 名字匹配定位（YG 方案）：一次性检出屏幕所有图标并配上名字
        t0 = time.time()
        mres = match_names(self.mana, self._frame(), verbose=False)
        if mres:
            S, uc, vc, inl = mres["S"], mres["uc"], mres["vc"], mres["inlier"]
            hit = find_target(mres, name=tgt.get("n"), u=tgt["u"], v=tgt["v"])
            self._step("name_match", True, "S=%.0f uc=%.4f vc=%.4f 检出%d 命名%d" % (
                S, uc, vc, mres["n_detected"], len(mres["icons"])), t0)
        else:
            hit = None
            self._step("name_match", False, "配对失败", t0)

        # 若目标不在视野：按 uv 差做垂直/水平平移后重试
        for _k in range(5):
            if hit:
                break
            if not mres:
                mres = match_names(self.mana, self._frame(), verbose=False)
                if not mres:
                    break
            S, uc, vc = mres["S"], mres["uc"], mres["vc"]
            tx = 960 + (tgt["u"] - uc) * S
            ty = 540 + (tgt["v"] - vc) * S
            self._log("目标不可见 tx=%.0f ty=%.0f，尝试平移" % (tx, ty))
            # 先垂直（rystick 双向都有效）
            if not (MAP_Y0 + 60 < ty < MAP_Y1 - 60):
                dv = tgt["v"] - vc
                ms = int(min(9000, max(350, abs(dv) * S / (0.0956 * S / 1000.0))))
                # 实测映射（2026-12-05, 各 1000ms 交叉验证）:
                #   ry < 0 -> vc 变大 (+0.0958/1000ms)
                #   ry > 0 -> vc 变小 (-0.0964/1000ms)
                # 目标 v 更大(dv>0) -> 需要 vc 变大 -> ry 取负值
                ry = -32767 if dv > 0 else 32767
                assert_in_map(f, "pan_v")
                f.win.focus()
                Pad.rstick(0, ry, ms)
                Pad.neutral()
                time.sleep(0.8)
            elif not (MAP_X0 + 60 < tx < MAP_X1 - 60):
                du = tgt["u"] - uc
                px = int(min(760, max(260, abs(du) / 0.000287)))
                if du > 0:            # 要 uc 变大 -> 手指向左拖
                    x1 = min(MAP_X1 - 80, MAP_X0 + 80 + px)
                    x2 = x1 - px
                else:
                    x1 = MAP_X0 + 80
                    x2 = x1 + px
                f.win.focus()
                Touch.drag(*f.win.to_screen(x1, 620), *f.win.to_screen(x2, 620),
                           hold_ms=350, steps=30, step_ms=16)
                time.sleep(0.9)
            else:
                break
            mres = match_names(self.mana, self._frame(), verbose=False)
            if mres:
                hit = find_target(mres, name=tgt.get("n"), u=tgt["u"], v=tgt["v"])
                self._log("平移后: 检出%d 命名%d %s" % (
                    mres["n_detected"], len(mres["icons"]),
                    "命中" if hit else "仍未命中"))

        if not hit:
            return False, "目标不在视野且平移无效"

        tx, ty = hit["px"], hit["py"]
        self._step("locate", True, "%s (%.0f,%.0f) 偏%.1fpx" % (
            hit["name"][:12], tx, ty, hit["dist"]), 0)

        # 点击 + 失败重试（标记菜单 / 无面板 都重试）
        # 用轮询代替固定 sleep(1.0)：面板出现即返回，省 0.5~0.8s
        t0 = time.time()
        kind = None
        for att in range(4):
            Touch.tap(*f.win.to_screen(tx, ty), 70)
            kind = n = None
            pos = None
            deadline = time.time() + 1.6
            while time.time() < deadline:
                time.sleep(0.12)
                img = self._frame()
                kind, n, pos = self.panel_state(img)
                if kind == "tooltip":
                    Touch.tap(*f.win.to_screen(tx, ty), 90)
                    time.sleep(0.5)
                    img = self._frame()
                    kind, n, pos = self.panel_state(img)
                if kind is not None:
                    break
            if kind is not None:
                break
            # 判是否点了空地开标记菜单
            is_menu, ny = detect_marker_menu(img)
            if is_menu:
                # 关掉标记菜单（点空白）再重新定位
                Touch.tap(*f.win.to_screen(700, 880), 60)
                time.sleep(0.6)
                r2 = self.register()
                if r2:
                    S, uc2, vc2, _ = r2
                    tx = 960 + (tgt["u"] - uc2) * S
                    ty = 540 + (tgt["v"] - vc2) * S
                loc = locate_icon(self._frame(), tx, ty, radius=90, thr=0.16)
                if loc:
                    tx, ty = loc[0], loc[1]
                self._log("第%d次点击命中空地(标记菜单 yel=%d)，重定位到(%.0f,%.0f)" % (
                    att + 1, ny, tx, ty))
            else:
                # 无面板也微调
                tx += (TAP_TOL if att % 2 == 0 else -TAP_TOL)
                ty += (TAP_TOL if att < 2 else -TAP_TOL)
        self._step("click", kind is not None, "%s yel=%d (%.0f,%.0f)" % (
            kind or "无", n, tx, ty), t0)
        if kind is None:
            return False, "点击未产生面板"

        # 传送按钮定位：面板有渲染动画，必须轮询等待按钮真正出现。
        # 原来只在单帧上检测一次，面板半渲染时找不到 -> 误判「未找到传送按钮」。
        t0 = time.time()
        btns = []
        img = self._frame()
        for _w in range(14):                       # 最多 2.8s
            btns = self.bottom_buttons(img)
            if btns:
                break
            time.sleep(0.2)
            img = self._frame()
        # 仍无 -> 尝试列表式面板：点第一项后再轮询
        if not btns:
            items = self.list_items(img)
            if items:
                cy, cx = items[0]
                Touch.tap(*f.win.to_screen(cx, cy), 70)
                time.sleep(0.9)
                img = self._frame()
                for _w in range(10):
                    btns = self.bottom_buttons(img)
                    if btns:
                        break
                    time.sleep(0.2)
                    img = self._frame()
                self._step("list_item", bool(btns), "点(%d,%d) 按钮%d" % (
                    cx, cy, len(btns)), t0)

        if not btns:
            return False, "未找到传送按钮(已轮询 2.8s)"

        t0 = time.time()
        bx, by = btns[-1]
        Touch.tap(*f.win.to_screen(bx, by), 60)
        # 验证：传送若生效，面板会关闭
        closed = False
        for _w in range(10):
            time.sleep(0.2)
            k2, _n2, _p2 = self.panel_state(self._frame())
            if k2 is None:
                closed = True
                break
        self._step("click_tp", closed, "按钮(%d,%d) 共%d个 %s" % (
            bx, by, len(btns), "面板已关" if closed else "面板仍在"), t0)
        if not closed:
            return False, "点击传送后面板未关闭(按钮位置可能错误)"

        # 落地判据：坐标已改变 且 接近目标。
        # 不能用 ageMs：角色落地后静止，客户端不发位置包，ageMs 会持续增长，
        # 用 ageMs<6000 会把「已落地但静止」误判成超时（实测踩过）。
        t0 = time.time()
        best = 999999.0
        for _ in range(100):
            time.sleep(0.2)
            p = f._get("/api/script/player_state?account=" + ACC, 6)
            if not p or p.get("inBattle"):
                continue
            cu, cv_ = p.get("u"), p.get("v")
            if cu is None or cv_ is None:
                continue
            du = cu - tgt["u"]
            dv = cv_ - tgt["v"]
            dm = (du * du + dv * dv) ** 0.5 * 4080
            best = min(best, dm)
            moved = (pre_u is None or abs(cu - pre_u) > 1e-5 or
                     abs(cv_ - pre_v) > 1e-5)
            if dm < 150 and moved:
                self._step("land", True, "距目标%.0fm 坐标已变" % dm, t0)
                f.exit_map()
                return True, "落地 %.0fm" % dm
            if dm < 60:      # 已在目标极近处（即使没测到变化）
                self._step("land", True, "距目标%.0fm" % dm, t0)
                f.exit_map()
                return True, "落地 %.0fm" % dm
        self._step("land", False, "超时(最近%.0fm)" % best, t0)
        return False, "落地超时 最近%.0fm" % best


if __name__ == "__main__":
    import random
    v = TeleportV3()
    random.seed()
    tgt = random.choice(v.mana)
    print("目标 %s uv=(%.5f,%.5f)" % (tgt["n"], tgt["u"], tgt["v"]), flush=True)
    t0 = time.time()
    ok, msg = v.teleport(tgt)
    print()
    print("ok=%s  %.1fs  %s" % (ok, time.time() - t0, msg), flush=True)
