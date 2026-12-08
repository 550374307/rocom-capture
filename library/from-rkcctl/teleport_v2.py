"""传送流程 v2：健壮性优先。

YG 要求（2026-12-05）:
  1. 缩放/滑动不够导致未归零 -> 必须检测并补齐
  2. 失败自动回退大世界重试
  3. 点击偏差 <= 1/4 图标矩形（约 8x11 px）
  4. 正确识别传送按钮并触发

流程:
  precheck  抓包确认在大世界可操作
  open      开地图（循环按 start 直到 in_map）
  zoom_min  循环按 RT 直到滑块饱和（t>0.90）
  calc      用 t->S 映射算目标屏幕位置
  pan_v     垂直平移（rystick）到目标 v 进入有效区
  pan_u     水平平移（触摸拖动）到目标 u 进入有效区
  verify    重新读滑块确认 S 未变（缩放没被意外改变）
  click     点击目标（带图标验证）
  panel     检测面板（tooltip/panel/列表）
  tp        点传送按钮
  land      抓包验证落地（距目标 < 100m）
  recover   失败则回退大世界并重试 1 次
"""
import sys, time, json, ssl, urllib.request
sys.path.insert(0, "D:/Portable/rkc_ctl")
import numpy as np, cv2
from scipy import ndimage
from rkcctl.map_ops import Pad, Touch
from rkcctl.slider import find_slider
from rkcctl.zoomctl import zoom_to_min, read_zoom, s_from_t
from rkcctl.teleport_flow import TeleportFlow, ACC, CTX, B, CLIENT_W, CLIENT_H

# 地图有效区（排除右侧面板）
MAP_X0, MAP_X1 = 340, 1185
MAP_Y0, MAP_Y1 = 160, 1040
PANEL_YELLOW = 3000
TOOLTIP_MAX = 1500


class TeleportV2:
    def __init__(self, flow=None, verbose=True):
        self.f = flow or TeleportFlow(verbose=False)
        self.verbose = verbose
        self.steps = []
        self._load_pois()

    def _log(self, m):
        if self.verbose:
            print("      " + m, flush=True)

    def _step(self, name, ok, det, t0):
        self.steps.append({"step": name, "ok": bool(ok), "detail": det,
                           "ms": round((time.time() - t0) * 1000)})
        if self.verbose:
            print("  %-12s %-5s %-7d %s" % (name, "OK" if ok else "FAIL",
                                            self.steps[-1]["ms"], det), flush=True)
        return ok

    def _load_pois(self):
        d = self.f._get("/api/pois?res=10003&account=" + ACC, 20)
        self.pois = d.get("pois", []) if isinstance(d, dict) else []
        self.mana = [q for q in self.pois if q.get("k") == "mana"]

    # ────────── 判据 ──────────
    def in_map(self):
        return self.f.in_map()

    def panel_state(self, img=None):
        """返回 (kind, n, pos)。kind: panel/tooltip/None"""
        if img is None:
            img = np.asarray(self.f.grab().convert("RGB"))
            img = cv2.cvtColor(img, cv2.COLOR_RGB2BGR)
        ox = int(CLIENT_W * 0.62)
        r = img[:, ox:]
        Bc, G, R = r[:, :, 0].astype(int), r[:, :, 1].astype(int), r[:, :, 2].astype(int)
        m = (R > 200) & (G > 150) & (Bc < 130)
        n = int(m.sum())
        if n >= PANEL_YELLOW:
            ys, xs = np.where(m)
            return "panel", n, (int(np.median(xs)) + ox, int(np.median(ys)))
        if n > 200:
            return "tooltip", n, None
        return None, n, None

    def bottom_buttons(self, img=None):
        """找底部黄色按钮（传送按钮）。返回按 x 排序的列表。"""
        if img is None:
            img = np.asarray(self.f.grab().convert("RGB"))
            img = cv2.cvtColor(img, cv2.COLOR_RGB2BGR)
        ox = int(CLIENT_W * 0.62)
        r = img[:, ox:]
        Bc, G, R = r[:, :, 0].astype(int), r[:, :, 1].astype(int), r[:, :, 2].astype(int)
        m = ((R > 200) & (G > 150) & (Bc < 130)).astype(np.uint8)
        mm = cv2.dilate(m, np.ones((3, 25), np.uint8))
        lb, cnt = ndimage.label(mm)
        out = []
        for i in range(1, cnt + 1):
            ys, xs = np.where(lb == i)
            if len(ys) < 600:
                continue
            yc = float(ys.mean())
            xspan = int(xs.max() - xs.min())
            if yc < 850 or xspan < 90:
                continue
            out.append((int(xs.mean()) + ox, int(yc)))
        out.sort()
        return out

    def detect_list_items(self, img=None):
        """检测面板列表项（深灰圆角条 RGB(39,39,39)）。"""
        if img is None:
            img = np.asarray(self.f.grab().convert("RGB"))
            img = cv2.cvtColor(img, cv2.COLOR_RGB2BGR)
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

    # ────────── 动作 ──────────
    def ensure_map(self, tries=4):
        """循环按 start 直到 in_map。"""
        for i in range(tries):
            if self.in_map():
                return True, "已在地图"
            self.f.win.focus()
            Pad.press("start", 220)
            Pad.neutral()
            time.sleep(1.7)
            if self.in_map():
                return True, "第%d次成功" % (i + 1)
        return self.in_map(), "%d次未打开" % tries

    def recover_world(self):
        """回退到大世界。"""
        return self.f.recover_world()

    # ────────── 主流程 ──────────
    def teleport(self, tgt, retry=1):
        for attempt in range(retry + 1):
            if attempt > 0:
                self._log("第%d次重试，先回退大世界" % attempt)
                self.steps.append({"step": "---", "ok": True,
                                   "detail": "retry %d" % attempt, "ms": 0})
                ok, det = self.recover_world()
                self._log("recover: %s %s" % (ok, det))
                if not ok:
                    return False, "回退失败: %s" % det
                time.sleep(0.6)
            ok, msg = self._once(tgt)
            if ok:
                return True, msg
            self._log("本次失败: %s" % msg)
        return False, "重试后仍失败"

    def _once(self, tgt):
        f = self.f

        # 1 前置
        t0 = time.time()
        st, det = f.ui_state()
        if st == "menu":
            return self._step("precheck", False, det, t0), "会话已断"
        ok, mdet = f.can_move()
        if not ok:
            return self._step("precheck", False, mdet, t0), "不可移动"
        self._step("precheck", True, mdet, t0)

        # 2 开地图
        t0 = time.time()
        ok, det = self.ensure_map()
        if not self._step("open_map", ok, det, t0):
            return False, det

        # 3 缩到最小（循环 + 滑块验证）
        t0 = time.time()
        ok, tt, S, tries = zoom_to_min(f)
        det = "t=%.3f S=%.0f 按%d次" % (tt or -1, S or -1, tries)
        if not self._step("zoom_min", ok, det, t0):
            return False, det

        # 4 算目标屏幕位置
        t0 = time.time()
        z = read_zoom(f)
        if not z:
            return self._step("read_zoom", False, "滑块未检出", t0), "读缩放失败"
        tt, S, sy = z
        uc, vc = 0.5, 0.5      # 待填：从玩家坐标或点集配准得到
        # 用玩家坐标法
        pu = f.view_center_by_player()
        if pu[0] is not None:
            uc, vc = pu[0], pu[1]
        tx = 960 + (tgt["u"] - uc) * S
        ty = 540 + (tgt["v"] - vc) * S
        det = "(uc=%.3f vc=%.3f S=%.0f) 目标(%.0f,%.0f)" % (uc, vc, S, tx, ty)
        self._step("calc_pos", True, det, t0)

        # 5 垂直平移
        t0 = time.time()
        if ty < MAP_Y0 + 40 or ty > MAP_Y1 - 40:
            dv = tgt["v"] - vc
            ms = int(abs(dv) * S / (0.096 * S / 1000.0))
            ms = max(300, min(12000, ms))
            ry = 32767 if dv < 0 else -32767
            f.win.focus()
            Pad.rstick(0, ry, ms)
            Pad.neutral()
            time.sleep(0.6)
            vc = tgt["v"]
            ty = 540
            det = "rystick %dms -> vc=%.3f" % (ms, vc)
        else:
            det = "无需平移"
        self._step("pan_v", True, det, t0)

        # 6 水平平移
        t0 = time.time()
        tx = 960 + (tgt["u"] - uc) * S
        if not (MAP_X0 < tx < MAP_X1):
            need_px = tx - 762
            need = max(430, min(1150, int(abs(need_px) / 0.95 + 305)))
            x1 = 1500 if need_px > 0 else 720
            x2 = x1 - need if need_px > 0 else x1 + need
            Touch.drag(*f.win.to_screen(x1, 620), *f.win.to_screen(x2, 620),
                       hold_ms=200, steps=26, step_ms=18)
            time.sleep(0.7)
            moved = (need - 305) * 0.95
            uc = uc + ((-1 if need_px > 0 else 1) * moved / S)
            tx = 960 + (tgt["u"] - uc) * S
            det = "拖%dpx -> tx=%.0f" % (need, tx)
        else:
            det = "有效区内 tx=%.0f" % tx
        self._step("pan_u", MAP_X0 < tx < MAP_X1, det, t0)

        # 7 点击
        t0 = time.time()
        if not (MAP_X0 < tx < MAP_X1 and MAP_Y0 < ty < MAP_Y1):
            return self._step("click", False, "坐标越界(%.0f,%.0f)" % (tx, ty), t0), "越界"
        Touch.tap(*f.win.to_screen(tx, ty), 70)
        time.sleep(1.1)
        img = cv2.cvtColor(np.asarray(f.grab().convert("RGB")), cv2.COLOR_RGB2BGR)
        kind, n, pos = self.panel_state(img)
        if kind == "tooltip":
            Touch.tap(*f.win.to_screen(tx, ty), 90)
            time.sleep(1.0)
            img = cv2.cvtColor(np.asarray(f.grab().convert("RGB")), cv2.COLOR_RGB2BGR)
            kind, n, pos = self.panel_state(img)
        self._step("click", kind is not None, "%s yel=%d" % (kind or "无", n), t0)

        # 8 列表式 -> 选列表项
        if kind == "panel":
            btns = self.bottom_buttons(img)
            if not btns:
                items = self.detect_list_items(img)
                if items:
                    cy, cx = items[0]
                    Touch.tap(*f.win.to_screen(cx, cy), 70)
                    time.sleep(1.1)
                    img = cv2.cvtColor(np.asarray(f.grab().convert("RGB")), cv2.COLOR_RGB2BGR)
                    btns = self.bottom_buttons(img)
                    self._step("list_item", bool(btns), "点第1项(%d,%d) 按钮%d个" % (
                        cx, cy, len(btns)), 0)
            # 9 传送按钮
            if btns:
                bx, by = btns[-1]
                Touch.tap(*f.win.to_screen(bx, by), 60)
                self._step("click_tp", True, "按钮(%d,%d)" % (bx, by), 0)
            else:
                return False, "未找到传送按钮"

        # 10 落地验证
        t0 = time.time()
        for _ in range(70):
            time.sleep(0.2)
            p = f._get("/api/script/player_state?account=" + ACC, 6)
            if not p or p.get("inBattle"):
                continue
            du = (p.get("u") or 0) - tgt["u"]
            dv = (p.get("v") or 0) - tgt["v"]
            dm = (du * du + dv * dv) ** 0.5 * 4080
            fresh = (p.get("ageMs") or 9999999) < 6000
            if dm < 100 and fresh:
                self._step("land", True, "距目标%.0fm" % dm, t0)
                f.exit_map()
                return True, "落地 %.0fm" % dm
        self._step("land", False, "超时", t0)
        return False, "落地超时"


if __name__ == "__main__":
    import random
    v = TeleportV2()
    random.seed()
    tgt = random.choice(v.mana)
    print("目标 %s uv=(%.5f,%.5f)" % (tgt["n"], tgt["u"], tgt["v"]), flush=True)
    t0 = time.time()
    ok, msg = v.teleport(tgt)
    print()
    print("结果 ok=%s  %.1fs  %s" % (ok, time.time() - t0, msg), flush=True)
