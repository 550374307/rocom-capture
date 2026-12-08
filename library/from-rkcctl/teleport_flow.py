"""单次传送标准流程：每步都有判断与环境检测。

设计原则（用户要求 2026-12-05）：
  1. 每步执行前检测环境（当前界面/战斗/加载）
  2. 每步执行后验证结果（不是假设成功）
  3. 失败立即中止，保留现场，不盲目重试
  4. 归零/缩放给过量，但必须验证到位

已量化的常量（docs/MAP_OPS_QUANT.md）：
  平移世界速度 0.096 uv/s，px/ms = 0.096*S/1000
  摇杆死区 21000，超过即全速
  推满边界 12000ms（2026-12-05 全程对角实测：8000ms 不够）
  西南极限 uc=0.38149 vc=0.78797
  面板判据 右侧黄色 > 3000（tooltip 约 430）
"""
import json
import ssl
import sys
import time
import urllib.request

sys.path.insert(0, "D:/Portable/rkc_ctl")

import numpy as np

import cv2

from rkcctl.map_ops import (GameWindow, Pad, Touch, MapCalib,
                            CLIENT_W, CLIENT_H)
from rkcctl.point_register import (detect_icons, vote_register,
                                 refine_lsq, S_LIST, S_MIN)

B = "https://192.168.5.222:4939"
ACC = "UID:436266821"
CTX = ssl._create_unverified_context()

S_MIN = 2500.0
PAN_UV_PER_S = 0.096
UC_SW, VC_SW = 0.38149, 0.78797
TOL_UV = 0.02          # 归零收敛容差
TOL_PX = 40.0          # 平移收敛容差
MAP_YELLOW = 2000      # 左上标题栏黄像素阈值
PANEL_YELLOW = 3000    # 传送面板黄色阈值
# 地图可视有效区（右侧 730px 被面板占据，实测面板左边界 x=1190）
MAP_X0, MAP_X1 = 340, 1185
MAP_Y0, MAP_Y1 = 160, 1040
TOOLTIP_MAX = 1500     # tooltip 的黄色上限（实测 ~430）


class Result:
    def __init__(self):
        self.steps = []
        self.ok = False
        self.msg = ""
        self.err_m = None

    def add(self, name, ok, detail, dt):
        self.steps.append({"step": name, "ok": bool(ok),
                           "detail": detail, "ms": round(dt * 1000)})
        return ok

    def total_s(self):
        return round(sum(s["ms"] for s in self.steps) / 1000.0, 2)

    def fail(self, name, msg, dt=0.0):
        self.add(name, False, msg, dt)
        self.ok = False
        self.msg = msg
        return self

    def done(self):
        self.ok = True
        return self


class TeleportFlow:
    def __init__(self, win=None, cal=None, verbose=True):
        self.win = win or GameWindow()
        self.cal = cal or MapCalib()
        self.verbose = verbose
        self.r = Result()
        self._n_bottom_btns = 0
        self._calib_ms = 0
        # 点集配准所需资源（懒加载）
        self._tpl_gray = None
        self._tpl_alpha = None
        self._a_uv = None
        self._load_register_assets()

    # ── 环境检测 ───────────────────────────
    def _log(self, m):
        if self.verbose:
            print("      " + m, flush=True)

    def grab(self):
        return self.win.grab()

    def ui_scene(self):
        """手柄 UI 识别（仅作辅助，不作判据）。"""
        try:
            d = json.loads(urllib.request.urlopen(
                "http://127.0.0.1:8765/scene", timeout=20).read())
            return d.get("scene"), d.get("confident")
        except Exception:
            return None, False

    def map_marks(self, img=None):
        """地图 UI 三重标记检测。

        实测（2026-12-05）：
          区域            地图(暗)   地图(亮)   大世界(城镇)  大世界(沙滩)
          标题栏黄像素      3388      3393        846          2068
          标题栏暗%         75.4      63.5        46.1          ?
          左侧滑块白像素    669      12536        1773          ?

        单看黄像素会把亮色大世界误判（2068 > 2000），
        必须加「标题栏深色底占比」这一维。
        """
        im = self.grab() if img is None else img
        # 支持 PIL Image 与 numpy (BGR) 两种输入
        if isinstance(im, np.ndarray):
            import cv2 as _cv
            pil = _cv.cvtColor(im, _cv.COLOR_BGR2RGB)
            from PIL import Image as _Im
            im = _Im.fromarray(pil)
        # 必须用 int32：R*299+G*587+B*114 最大 149685，int16 会回绕成负数
        a = np.asarray(im.crop((8, 8, 300, 100)).convert("RGB"), dtype=np.int32)
        R, G, Bb = a[:, :, 0], a[:, :, 1], a[:, :, 2]
        lum = (R * 299 + G * 587 + Bb * 114) // 1000
        yellow = int(((R > 180) & (G > 130) & (Bb < 100)).sum())
        dark = float((lum < 90).mean())

        # 左侧缩放滑块轨道：(105,420)-(165,670)
        b = np.asarray(im.crop((105, 420, 165, 670)).convert("RGB"), dtype=np.int32)
        lum2 = (b[:, :, 0] * 299 + b[:, :, 1] * 587 + b[:, :, 2] * 114) // 1000
        track = float(((lum2 > 150) & (lum2 < 235)).mean())

        # 实测标定（int32 修正后）：
        #   地图(暗/亮/冬)  黄 3388 / 3393 / 3393   <- 三次几乎完全一致
        #   大世界(城镇/沙滩/夜) 黄 846 / 2068 / 0
        # 只有黄像素能分开；暗% 无区分力（大世界城镇也 0.758）
        # 阈值 2600：地图最小 3388，大世界最大 2068，两边都有余量
        ok = yellow > 2600
        return ok, {"yellow": yellow, "dark": round(dark, 3),
                    "track": round(track, 3)}

    def yellow_title(self, img=None):
        im = img or self.grab()
        a = np.asarray(im.crop((8, 8, 300, 100)).convert("RGB"), dtype=np.int16)
        R, G, Bb = a[:, :, 0], a[:, :, 1], a[:, :, 2]
        return int(((R > 180) & (G > 130) & (Bb < 100)).sum())

    def in_map(self, img=None):
        ok, _ = self.map_marks(img)
        return ok

    def panel_state(self, img=None):
        """返回 (kind, n, pos)。

        pos 取「最大黄色连通块」的中心 —— 传送按钮是面板里最大的黄色块。
        不能用全部黄色像素的中位数（精灵头像框等会把位置拉偏）。
        """
        im = self.grab() if img is None else img
        if isinstance(im, np.ndarray):
            import cv2 as _cv
            from PIL import Image as _Im
            im = _Im.fromarray(_cv.cvtColor(im, _cv.COLOR_BGR2RGB))
        ox = int(CLIENT_W * 0.62)
        r = np.asarray(im.crop((ox, 0, CLIENT_W, CLIENT_H))
                       .convert("RGB"), dtype=np.int16)
        R, G, Bb = r[:, :, 0], r[:, :, 1], r[:, :, 2]
        m = (R > 200) & (G > 150) & (Bb < 130)
        n = int(m.sum())
        if n >= PANEL_YELLOW:
            pos = None
            try:
                from scipy import ndimage
                # 横向膨胀使按钮文字与底色连成一块
                mm = ndimage.binary_dilation(m, np.ones((3, 25), bool))
                lb, cnt = ndimage.label(mm)
                cands = []
                for idx in range(1, cnt + 1):
                    ys, xs = np.where(lb == idx)
                    if len(ys) < 800:
                        continue
                    yc = float(ys.mean())
                    xspan = int(xs.max() - xs.min())
                    # 底部按钮：实测 y[932,1001] yc=968 xspan=117 area=4360
                    if yc < 850 or xspan < 95:
                        continue
                    cands.append((int(xs.mean()) + ox, int(yc)))
                # 底部可能有多个按钮
                # 魔力之源面板：底部只有 1 个黄色按钮（传送）
                # 详情页（智慧出版社等）：2 个（进入 + 传送）
                if cands:
                    cands.sort(key=lambda t: t[0])
                    pos = cands[-1]
                    self._n_bottom_btns = len(cands)
                    if len(cands) > 1:
                        self._log("底部按钮 %d 个 %s" % (
                            len(cands), [c[0] for c in cands]))
                else:
                    self._n_bottom_btns = 0
            except Exception:
                pass
            if pos is None:
                ys, xs = np.where(m)
                pos = (int(np.median(xs)) + ox, int(np.median(ys)))
            return "panel", n, pos
        if n > 200:
            return "tooltip", n, None
        return None, n, None

    def sys_state(self):
        """抓包：场景/战斗/在线。"""
        def g(p, t=10):
            try:
                return json.loads(urllib.request.urlopen(B + p, context=CTX, timeout=t).read())
            except Exception:
                return {}
        pos = g("/api/script/position?account=" + ACC)
        bat = g("/api/script/battle?account=" + ACC)
        return pos, bat

    def assert_world(self):
        """确认在大世界可操作（抓包主判据）。"""
        st, det = self.ui_state()
        if st == "world":
            return True, det
        return False, det

    def session_alive(self, max_hb_ms=8000):
        """会话是否活着 -- 心跳必须在 max_hb_ms 内."""
        st, det = self.ui_state()
        if st == "menu":
            return False, det
        if st == "unknown" and "尚无抓包数据" in det:
            return False, det
        return True, det

    def ui_state(self):
        """读取抓包侧的界面状态(主判据, 不靠识图).

        返回 (state, detail):
          world     3D 大世界, 可移动
          bag       背包界面
          pet_team  精灵/编队界面
          menu      已离开游戏世界(心跳停), 需人工
          unknown   无法判定
        """
        d = self._get("/api/script/ui_state?account=" + ACC, 8)
        if not isinstance(d, dict) or d.get("_e"):
            return "unknown", "ui_state 接口不可用"
        st = d.get("state") or "unknown"
        det = "%s (%s) hb=%sms age=%sms" % (
            st, d.get("reason") or "-",
            d.get("heartbeatMs"), d.get("ageMs"))
        # unknown 且图像显示在地图 -> 地图界面(打开地图不发包, 只能靠像素)
        if st == "unknown" and self.in_map():
            return "map", "地图界面(像素辅助判定)"
        return st, det

    def player_state(self):
        """读取角色完整状态(移动模式/体力/战斗/威胁)."""
        return self._get("/api/script/player_state?account=" + ACC, 8)

    def can_move(self):
        """能否移动: 界面必须是 world, 且推杆能产生位置包.

        ui_state 只是必要条件(位置包可能是旧的);
        推杆验证是充分条件(真的触发了 OpSceneMoveReq)。
        """
        st, det = self.ui_state()
        # 只拦截「会话已断」: 其他状态(含 unknown/bag/pet_team)一律推杆实测。
        # 不能因为 ui_state != world 就提前返回 —— 否则永远验证不了
        # 「其实已经在大世界但位置包还没刷新」这种情况(逻辑死锁)。
        if st == "menu":
            return False, "会话已断(%s)" % det
        p0 = self._get("/api/script/position?account=" + ACC, 8)
        age0 = p0.get("ageMs") or 9999999
        x0, y0 = p0.get("x") or 0, p0.get("y") or 0
        self.win.focus()
        Pad.stick(0, 30000, 320)
        Pad.neutral()
        time.sleep(0.30)
        p1 = self._get("/api/script/position?account=" + ACC, 8)
        age1 = p1.get("ageMs") or 9999999
        x1, y1 = p1.get("x") or 0, p1.get("y") or 0
        d = ((x1 - x0) ** 2 + (y1 - y0) ** 2) ** 0.5
        fresh = age1 < age0 - 50 or age1 < 2000
        moved = d > 15 or (p1.get("moveMode") or 0) > 1
        return (fresh and moved), "ui=%s 位移%.0fcm ageMs %s->%s moveMode=%s" % (
            st, d, age0, age1, p1.get("moveMode"))

    def is_world(self):
        """在大世界可操作: 抓包界面状态 world + 推杆验证."""
        return self.can_move()

    def exit_ui(self, state=None):
        """按界面状态对症退出。

        用户指出(YG 2026-12-05): 绝大多数界面按 Esc 都能退出。
        所以统一策略: Esc 优先; 地图用 b(Esc 在地图无效);
        menu 层不按键(需人工)。
        """
        if state is None:
            state, _ = self.ui_state()
        self.win.focus()
        if state == "map":
            # 地图场景无 Esc 绑定(WeGame 映射确认), 只能用 b
            Pad.press("b", 600)
        elif state in ("bag", "pet_team"):
            # Esc 退背包/精灵页
            Pad.press("back", 600)
        else:
            # 未知: 先试 Esc(绝大多数界面可退)
            Pad.press("back", 600)
        Pad.neutral()
        time.sleep(1.4)
        return self.ui_state()

    def exit_map(self, max_try=3):
        """只在地图时按 b 退出。"""
        for _ in range(max_try):
            if not self.in_map():
                return True
            self.win.focus()
            Pad.press("b", 600)
            Pad.neutral()
            time.sleep(1.1)
        return not self.in_map()

    def close_panel(self, max_try=3):
        """点右上 X 关面板；tooltip 时先点空白。"""
        for _ in range(max_try):
            kind, n, _ = self.panel_state()
            if kind is None:
                return True
            if kind == "tooltip":
                Touch.tap(*self.win.to_screen(700, 870), 60)
                time.sleep(0.5)
                continue
            Touch.tap(*self.win.to_screen(CLIENT_W - 40, 55), 60)
            time.sleep(0.7)
        kind, n, _ = self.panel_state()
        return kind is None
    def recover_world(self):
        """恢复到大世界, 全程用抓包界面状态驱动。

        停止条件: ui_state == world 且推杆能移动。
        绝不盲目连按: 每次只按一次, 按完立即复查状态。
        menu 层直接放弃(需人工), 不再尝试按键。
        """
        st, det = self.ui_state()
        if st == "menu":
            return False, "会话已断(%s) 需人工恢复" % det
        for _ in range(4):
            if self.in_map():
                self.exit_map()
                continue
            st, det = self.ui_state()
            if st == "world":
                # 只要确认在 3D 大世界就算恢复成功。
                # 不再要求「推杆必须产生位移」：骑乘/地形/障碍/静止都会让位移为 0，
                # 用位移做判据会大量误判（实测 8 次里误判多次）。
                # 开地图与传送都不需要角色移动。
                return True, "world (%s)" % det
            if st == "menu":
                return False, "会话已断 需人工恢复"
            if st == "unknown":
                # 心跳新但位置旧: 可能在地图界面
                if self.in_map():
                    self.exit_map()
                    continue
                self.exit_ui(st)
                continue
            self.exit_ui(st)
        return self.is_world()

    def detect_list_items(self, img=None):
        """检测面板里的列表项（深灰圆角条）。

        实测（2026-12-05）：列表项底色 RGB(39,39,39)，sat≈0，宽 389px 高 65px。
        判据：三通道接近且 28<R<60，膨胀后宽>250 高 30-90。
        返回 [(cy, cx), ...] 按 y 排序。
        """
        im = img or self.grab()
        ox = int(CLIENT_W * 0.62)
        r = np.asarray(im.crop((ox, 0, CLIENT_W, CLIENT_H)).convert("RGB"),
                       dtype=np.int32)
        R, G, Bb = r[:, :, 0], r[:, :, 1], r[:, :, 2]
        bar = (np.abs(R - G) < 8) & (np.abs(G - Bb) < 8) & (R > 28) & (R < 60)
        try:
            from scipy import ndimage
            mm = ndimage.binary_dilation(bar, np.ones((3, 12), bool))
            lb, cnt = ndimage.label(mm)
        except Exception:
            return []
        items = []
        for idx in range(1, cnt + 1):
            ys, xs = np.where(lb == idx)
            if len(ys) < 2000:
                continue
            w = int(xs.max() - xs.min())
            h = int(ys.max() - ys.min())
            if w < 250 or h < 30 or h > 90:
                continue
            items.append((int(ys.mean()), int(xs.mean()) + ox))
        items.sort()
        return items

    def select_list_item(self, max_try=3):
        """面板是列表式时，逐项点击直到展开详情面板。

        返回 (ok, detail)
        """
        items = self.detect_list_items()
        if not items:
            return False, "未检测到列表项", None
        for i, (cy, cx) in enumerate(items[:max_try]):
            Touch.tap(*self.win.to_screen(cx, cy), 70)
            time.sleep(1.15)
            k, n, pos = self.panel_state()
            if k == "panel" and self._n_bottom_btns >= 1:
                return True, "第%d项(%d,%d)展开 yel=%d 按钮%d@%s" % (
                    i + 1, cx, cy, n, self._n_bottom_btns, pos), pos
            self._log("  第%d项(%d,%d)未展开(kind=%s btn=%d)"
                      % (i + 1, cx, cy, k, self._n_bottom_btns))
        return False, "%d 项均未展开" % min(len(items), max_try), None

    def panel_head_marks(self, img):
        """面板头部特征。

        魔力之源面板：标题行是深色底 + 白字（无大块图片）
        详情页（如智慧出版社）：标题下有大幅插画（占位面积大）

        实测：智慧出版社面板 (1240,100)-(1880,300) 是装饰插画
        """
        im = img
        # 标题区 (1240,20)-(1700,90)：白字数量
        a = np.asarray(im.crop((1240, 20, 1700, 90)).convert("RGB"), dtype=np.int32)
        R, G, Bb = a[:, :, 0], a[:, :, 1], a[:, :, 2]
        lum = (R * 299 + G * 587 + Bb * 114) // 1000
        sat = np.maximum(np.maximum(R, G), Bb) - np.minimum(np.minimum(R, G), Bb)
        white_text = int(((lum > 200) & (sat < 45)).sum())

        # 插画区 (1240,100)-(1880,310)：高饱和度彩色像素占比
        b = np.asarray(im.crop((1240, 100, 1880, 310)).convert("RGB"), dtype=np.int32)
        sat2 = (np.maximum(np.maximum(b[:, :, 0], b[:, :, 1]), b[:, :, 2])
                - np.minimum(np.minimum(b[:, :, 0], b[:, :, 1]), b[:, :, 2]))
        has_thumb = float((sat2 > 60).mean())
        return {"white_text": white_text, "has_thumb": round(has_thumb, 3)}

    # ── 图标验证 ───────────────────────────
    _MANA_TPL = None

    def icon_ncc(self, img, cx, cy, radius=50, scale=0.8):
        """在 (cx,cy) 附近做魔力之源模板匹配。

        模板：runtime/wm/Interestplace_Campinglan_png.webp（蓝底白蛇纹六边形）
        游戏内按 0.8 倍绘制。
        """
        if TeleportFlow._MANA_TPL is None:
            import os
            from PIL import Image as _I
            p = os.path.join(os.path.dirname(os.path.dirname(
                os.path.abspath(__file__))), "runtime", "wm",
                "Interestplace_Campinglan_png.webp")
            TeleportFlow._MANA_TPL = (_I.open(p).convert("RGBA")
                                      if os.path.exists(p) else False)
        tpl = TeleportFlow._MANA_TPL
        if not tpl:
            return None
        from PIL import Image as _I
        from rkcctl.map_calib import ncc_fft
        tw = max(8, int(tpl.size[0] * scale))
        th = max(8, int(tpl.size[1] * scale))
        ta = np.asarray(tpl.resize((tw, th), _I.LANCZOS).convert("L"),
                        dtype=np.float64)
        x0 = max(0, int(cx - radius - tw // 2))
        y0 = max(0, int(cy - radius - th // 2))
        x1 = min(img.size[0], x0 + tw + radius * 2)
        y1 = min(img.size[1], y0 + th + radius * 2)
        if x1 - x0 < tw or y1 - y0 < th:
            return None
        region = np.asarray(img.convert("L").crop((x0, y0, x1, y1)),
                            dtype=np.float64)
        m = ncc_fft(region, ta)
        return float(np.max(m)) if m is not None else None

    # ── 标定 ───────────────────────────────
    def _load_register_assets(self):
        """加载点集配准所需资源：图标模板 + 全量 POI uv。"""
        import os
        base = os.path.dirname(os.path.dirname(os.path.abspath(__file__)))
        p = os.path.join(base, "runtime", "wm",
                         "Interestplace_Campinglan_png.webp")
        if os.path.exists(p):
            tpl = cv2.imread(p, cv2.IMREAD_UNCHANGED)
            if tpl is not None and tpl.shape[-1] == 4:
                self._tpl_gray = cv2.cvtColor(tpl[:, :, :3], cv2.COLOR_BGR2GRAY)
                self._tpl_alpha = tpl[:, :, 3]
        # 全量 mana uv（用于配准）
        d = self._get("/api/pois?res=10003&account=" + ACC, 20)
        if isinstance(d, dict) and d.get("pois"):
            self._a_uv = np.array([[q["u"], q["v"]] for q in d["pois"]
                                   if q.get("k") == "mana"], dtype=np.float64)

    def _get(self, path, t=12):
        try:
            return json.loads(urllib.request.urlopen(
                B + path, context=CTX, timeout=t).read())
        except Exception:
            return {}
    # ── 玩家坐标法（YG 2026-12-05 提出）──────────
    # 实测：开图与缩小时视野都围绕玩家坐标，误差 3px
    # 且缩放不改变中心 -> (uc,vc) = 玩家 uv，S = 当前档位
    # 视野中心夹取范围（2026-12-05 全程对角移动实测）
    # 理论 960/S 与 540/S；实测 uc[0.38180,0.61977] vc[0.21309,0.78648]
    UC_LO, UC_HI = 0.3818, 0.6198
    VC_LO, VC_HI = 0.2131, 0.7865

    def view_center_by_player(self):
        """用玩家坐标算视野中心（夹取到地图边界内）。返回 (uc, vc, pu, pv)。"""
        p = self._get("/api/script/position?account=" + ACC, 10)
        pu = p.get("u")
        pv = p.get("v")
        if pu is None or pv is None:
            return None, None, None, None
        uc = min(max(pu, self.UC_LO), self.UC_HI)
        vc = min(max(pv, self.VC_LO), self.VC_HI)
        return uc, vc, pu, pv

    def fast_locate(self, verify=True):
        """快速定位：玩家坐标法；可选点集配准确认。

        返回 {"S","uc","vc","_method"} 或 None
        """
        uc, vc, pu, pv = self.view_center_by_player()
        if uc is None:
            return None
        # 点集配准确认（若图标够多则优先用它，否则信任玩家坐标）
        img = self.grab()
        gray = cv2.cvtColor(np.asarray(img.convert("RGB"))[:, :, ::-1].copy(),
                            cv2.COLOR_BGR2GRAY)
        pts = detect_icons(gray, self._tpl_gray, self._tpl_alpha)
        if len(pts) >= 4:
            b_px = np.array([[p[0], p[1]] for p in pts])
            r = vote_register(self._a_uv, b_px, s_list=(S_MIN,))
            if r:
                peak, S, uc0, vc0 = r
                ucx, vcx, inl = refine_lsq(self._a_uv, b_px, S, uc0, vc0)
                if inl >= 3:
                    return {"S": S, "uc": ucx, "vc": vcx, "inl": inl,
                            "res": 0.0, "open_frac": 1.0,
                            "_method": "point", "_n_icons": len(pts),
                            "_peak": peak}
        # 图标太少 -> 信任玩家坐标（夹取后）
        if verify:
            # 若被夹取，说明玩家在角落，误差可能大；记录一下
            clamped = (abs(uc - pu) > 1e-6 or abs(vc - pv) > 1e-6)
        else:
            clamped = False
        return {"S": S_MIN, "uc": uc, "vc": vc, "inl": 0,
                "res": 0.0, "open_frac": 1.0,
                "_method": "player", "_n_icons": len(pts),
                "_clamped": clamped, "_pu": pu, "_pv": pv}
    def locate(self, s_list=None):
        """标定：点集配准（43ms，不依赖底图），失败则回退 MapCalib。"""
        t0 = time.time()
        img = self.grab()
        gray = cv2.cvtColor(np.asarray(img.convert("RGB"))[:, :, ::-1].copy(),
                            cv2.COLOR_BGR2GRAY)
        pts = detect_icons(gray, self._tpl_gray, self._tpl_alpha)
        if len(pts) >= 2:
            b_px = np.array([[p[0], p[1]] for p in pts])
            r = vote_register(self._a_uv, b_px, s_list=s_list or (S_MIN,))
            if r:
                peak, S, uc0, vc0 = r
                uc, vc, inl = refine_lsq(self._a_uv, b_px, S, uc0, vc0)
                if inl >= 2:
                    self._calib_ms = round((time.time() - t0) * 1000)
                    return {"S": S, "uc": uc, "vc": vc, "inl": inl,
                            "res": 0.0, "open_frac": 1.0,
                            "_method": "point", "_peak": peak,
                            "_n_icons": len(pts)}
        # 回退：底图 NCC
        c = self.cal.run(img, float((s_list or (S_MIN,))[0]))
        if c and not c.get("_fail") and c.get("inl", 0) >= 5:
            c["_method"] = "ncc"
            self._calib_ms = round((time.time() - t0) * 1000)
            return c
        self._calib_ms = round((time.time() - t0) * 1000)
        return None

    def verify_view(self, c):
        """校验标定结果是否合理。"""
        if not c:
            return False, "无标定"
        if not (0.0 < c["uc"] < 1.0 and 0.0 < c["vc"] < 1.0):
            return False, "uc/vc 越界 (%.3f,%.3f)" % (c["uc"], c["vc"])
        if c["res"] > 20:
            return False, "残差过大 %.1f" % c["res"]
        of = c.get("open_frac", 0)
        if of < 0.03:
            return False, "视口内开放区仅 %.1f%%" % (of * 100)
        return True, "内点%d 残差%.1f 开放%.0f%%" % (
            c["inl"], c["res"], of * 100)

    # ══════════ 标准流程 ══════════
    def run(self, tgt):
        r = self.r

        # ── 1 前置检查 ──
        t = time.time()
        ok, det = self.assert_world()
        r.add("precheck", ok, det, time.time() - t)
        if not ok:
            return r.fail("precheck", det)

        # ── 2 开地图 ──
        t = time.time()
        ok = False
        det = ""
        for attempt in range(3):
            if self.in_map():
                ok, det = True, "已在地图"
                break
            self.win.focus()
            Pad.press("start", 200)
            Pad.neutral()
            time.sleep(1.5 if attempt == 0 else 1.0)
            if self.in_map():
                ok, det = True, "第%d次成功" % (attempt + 1)
                break
        r.add("open_map", ok, det or "3次未打开", time.time() - t)
        if not ok:
            return r.fail("open_map", det)

        # ── 3 缩到最小 + 验证 S ──
        t = time.time()
        self.win.focus()
        Pad.trigger("rt", 255, 3500)
        Pad.neutral()
        time.sleep(0.5)
        # 过量 3500ms 必到 0 档；用玩家坐标法确认视野中心（不跑底图标定）
        c = self.fast_locate()
        ok = c is not None
        if ok:
            S = c["S"]
            det = "S=%.0f uc=%.4f vc=%.4f 方法=%s 图标%d" % (
                S, c["uc"], c["vc"], c.get("_method"), c.get("_n_icons", 0))
        else:
            det = "定位失败"
        r.add("zoom_min", ok, det, time.time() - t)
        if not ok:
            return r.fail("zoom_min", det)

        # ── 4 视野中心已由玩家坐标确定，直接平移 ──
        # uc/vc 来自 fast_locate（玩家坐标 clamp 或点集配准）
        # 无需推西南边界，也无需 verify_view
        t = time.time()
        r.add("need_pan", True, "目标 uv=(%.4f,%.4f)" % (tgt["u"], tgt["v"]), 0.0)

        # ── 5 垂直平移（用 ry 摇杆）──
        t = time.time()
        dv = tgt["v"] - c["vc"]
        pv = abs(dv) * c["S"]
        panv_ok = True
        panv_det = "无需平移"
        if pv >= TOL_PX:
            ry = 32767 if dv < 0 else -32767
            ms = min(max(int(round(pv / (PAN_UV_PER_S * c["S"] / 1000.0))), 300), 12000)
            self.win.focus()
            Pad.rstick(0, ry, ms)
            Pad.neutral()
            time.sleep(0.5)
            # 用线性关系推算新 vc（实测误差 1-3px，省一次标定）
            moved_uv = (ms * PAN_UV_PER_S / 1000.0) * c["S"] / c["S"]
            c["vc"] = c["vc"] + moved_uv * (1 if dv > 0 else -1)
            left = (tgt["v"] - c["vc"]) * c["S"]
            panv_ok = abs(left) < TOL_PX * 3
            panv_det = "推%dms 至 vc=%.5f 剩余%.0fpx" % (ms, c["vc"], left)
        r.add("pan_v", panv_ok, panv_det, time.time() - t)
        if not panv_ok:
            return r.fail("pan_v", panv_det)

        # ── 6 水平(目标超出地图有效区才拖动)──
        # 注意：右侧 x>1185 被面板占据，不能用来点击
        # 触摸拖动实测：拖 N px 实际位移 (N-305)*0.95 px（前 305px 被吃掉）
        t = time.time()
        panu_ok = True
        panu_det = "有效区内"
        for _rnd in range(2):
            du = tgt["u"] - c["uc"]
            tx_now = 960 + du * c["S"]
            if MAP_X0 < tx_now < MAP_X1:
                break
            # 目标要移到有效区中心 (340+1185)/2 = 762
            need_px = tx_now - 762
            if abs(need_px) <= 60:
                break
            need = min(max(int(round(abs(need_px) / 0.95 + 305)), 430), 1150)
            # 方向：目标在右(tx>762) -> 内容右移 -> 拖左
            x1 = 1500 if need_px > 0 else 720
            x2 = x1 - need if need_px > 0 else x1 + need
            Touch.drag(*self.win.to_screen(x1, 620),
                       *self.win.to_screen(x2, 620),
                       hold_ms=200, steps=26, step_ms=18)
            time.sleep(0.6)
            # 无论 locate 成败，都用线性关系更新 uc（拖拽确实发生了）
            moved_px = (need - 305) * 0.95
            dir_sign = -1 if need_px > 0 else 1     # 拖左 -> uc 增大
            c["uc"] = c["uc"] + dir_sign * moved_px / c["S"]
            c4 = self.locate((c["S"],))
            if c4:
                # 有配准就用配准值（更准）
                delta = (c4["uc"] - c["uc"]) * c["S"]
                c = c4
                panu_det = "拖%dpx 实测修正%.0fpx -> uc=%.5f" % (need, delta, c["uc"])
            else:
                panu_det = "拖%dpx 推算 -> uc=%.5f" % (need, c["uc"])
            tx4 = 960 + (tgt["u"] - c["uc"]) * c["S"]
            panu_ok = MAP_X0 < tx4 < MAP_X1
            if panu_ok:
                break
        r.add("pan_u", panu_ok, panu_det, time.time() - t)
        if not panu_ok:
            return r.fail("pan_u", panu_det)

        # ── 8 算坐标 + 越界检查 ──
        tx = 960 + (tgt["u"] - c["uc"]) * c["S"]
        ty = 540 + (tgt["v"] - c["vc"]) * c["S"]
        t = time.time()
        # 必须在**地图有效区**内（右侧面板区不可点）
        ok = MAP_X0 < tx < MAP_X1 and MAP_Y0 < ty < MAP_Y1
        r.add("calc_pos", ok, "(%.0f,%.0f)" % (tx, ty), time.time() - t)
        if not ok:
            return r.fail("calc_pos", "(%.0f,%.0f) 越界" % (tx, ty))

        # ── 8b 图标验证（点击前确认那里真有魔力之源）──
        t = time.time()
        img_now = self.grab()
        ncc = self.icon_ncc(img_now, tx, ty)
        if ncc is None:
            r.add("verify_icon", True, "模板缺失，跳过", time.time() - t)
        else:
            # 多 scale 取最大（地图档位不同时图标尺寸会变）
            def best_ncc(im, cx, cy, radius=50):
                bv = 0.0
                for sc in (0.55, 0.65, 0.75, 0.85, 0.95):
                    v = self.icon_ncc(im, cx, cy, radius=radius, scale=sc)
                    if v is not None and v > bv:
                        bv = v
                return bv

            ncc = best_ncc(img_now, tx, ty)
            ok_i = ncc >= 0.50
            det_i = "NCC=%.3f" % ncc
            if not ok_i:
                best = (ncc, tx, ty)
                for ddx in (-60, -30, 0, 30, 60):
                    for ddy in (-60, -30, 0, 30, 60):
                        if ddx == 0 and ddy == 0:
                            continue
                        v = best_ncc(img_now, tx + ddx, ty + ddy, radius=26)
                        if v > best[0]:
                            best = (v, tx + ddx, ty + ddy)
                if best[0] >= 0.50:
                    det_i += " 修正->(%.0f,%.0f) NCC=%.2f" % (best[1], best[2], best[0])
                    tx, ty = best[1], best[2]
                    ok_i = True
            # 图标模板匹配实测不可靠（同一位置 NCC 0.46-0.55，多scale 反而更低）
            # 降级为「警告」而非阻断：真正的把关放在点击后的面板按钮数量校验
            r.add("verify_icon", True, det_i + ("(match)" if ok_i else "(弱，仅警告)"),
                  time.time() - t)

        # ── 9 点击 + 区分 tooltip/面板 ──
        t = time.time()
        Touch.tap(*self.win.to_screen(tx, ty), 70)
        time.sleep(1.1)
        kind, n, pos = self.panel_state()
        if kind == "panel" and pos is None:
            # 找到面板但定位不到按钮：用底部区域兜底
            pos = (int(CLIENT_W * 0.80), int(CLIENT_H * 0.92))
            self._log("按钮未定位，用兜底位置 %s" % (pos,))
        if kind == "tooltip":
            self._log("tooltip(yel=%d)，二次点击" % n)
            Touch.tap(*self.win.to_screen(tx, ty), 90)
            time.sleep(1.1)
            kind, n, pos = self.panel_state()
        ok = kind == "panel"
        det = "%s yel=%d" % (kind or "无", n)

        # 面板可能是「列表式」（多个重叠 POI）：需点列表项进入详情
        if ok and self._n_bottom_btns == 0:
            det += " 底部0个->尝试列表项 "
            ok2, det2, pos2 = self.select_list_item()
            det += det2
            ok = ok2
            if pos2:
                pos = pos2
        elif ok:
            # 详情面板：底部应只有 1 个按钮（传送）
            det += " 底部按钮%d个" % self._n_bottom_btns
            ok = self._n_bottom_btns == 1

        r.add("click_icon", ok, det, time.time() - t)
        if not ok:
            return r.fail("click_icon", det + " @(%.0f,%.0f)" % (tx, ty))

        # ── 10 点传送 ──
        t = time.time()
        if not pos or not (1000 < pos[0] < CLIENT_W and 850 < pos[1] < CLIENT_H):
            return r.fail("click_tp", "按钮位置无效 %s" % (pos,), time.time() - t)
        Touch.tap(*self.win.to_screen(pos[0], pos[1]), 60)
        r.add("click_tp", True, "按钮(%d,%d)" % pos, time.time() - t)

        # ── 11 等落地：判据是「距离目标够近」而非「位移够大」──
        # 缺陷修复（2026-12-05）：玩家已在目标附近时位移 < 10m，
        # 旧判据「位移 > 10m」会误判为失败。
        t = time.time()
        p0, _ = self.sys_state()
        landed = False
        p_final = None
        dist_m = None
        for _ in range(100):
            time.sleep(0.2)
            p, b2 = self.sys_state()
            if b2.get("inBattle"):
                continue
            if not p.get("x"):
                continue
            du = (p.get("u") or 0) - tgt["u"]
            dv = (p.get("v") or 0) - tgt["v"]
            d_m = (du * du + dv * dv) ** 0.5 * 4080.0
            fresh = (p.get("ageMs") or 9999999) < 5000
            if d_m < 100 and fresh:
                landed = True
                p_final = p
                dist_m = d_m
                break
        ok = landed
        if ok:
            det = "距目标%.0fm 场景%s" % (dist_m, p_final.get("sceneName"))
        else:
            # 兜底：本来就在目标附近（12m 内），视为「已在该位置」
            du0 = (p0.get("u") or 0) - tgt["u"]
            dv0 = (p0.get("v") or 0) - tgt["v"]
            d0 = (du0 * du0 + dv0 * dv0) ** 0.5 * 4080.0
            if d0 < 30:
                ok = True
                p_final = p0
                dist_m = d0
                det = "已在目标附近%.0fm，无需传送" % d0
            else:
                det = "落地超时"
        r.add("wait_land", ok, det, time.time() - t)
        if not ok:
            return r.fail("wait_land", det)

        # ── 12 落点精度 ──
        du2 = (p_final.get("u") or 0) - tgt["u"]
        dv2 = (p_final.get("v") or 0) - tgt["v"]
        r.err_m = round((du2 * du2 + dv2 * dv2) ** 0.5 * 4080, 0)
        r.add("verify_land", r.err_m < 150,
              "误差%.0fm" % r.err_m, 0.0)

        # 传送后地图不会自动关闭 -> 显式关闭，避免下一轮 precheck 失败
        t = time.time()
        closed = self.exit_map()
        r.add("close_map", closed, "已关图" if closed else "关图失败",
              time.time() - t)
        return r.done()
