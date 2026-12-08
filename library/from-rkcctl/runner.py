"""跑图执行器：把「传送点 + 采集点」变成实际动作。

核心流程（每一段）：
  1. 选最近传送点 → 传送（省体力）
  2. 按路线顺序走向每个采集点
  3. **到达前 ROI 预检**：查 /api/script/gathers 看该点附近有没有实体
     - 有 → 走过去采
     - 没有 → 直接跳过（省时间）
  4. 体力不足 → 原地休息到安全线

体力模型（实测 RIDE_BASIC_MOVEMENT + VITALITY_CONF）：
  max 1000，回复 20/次，延迟 150s
  火神：720 速度，20/s → 满体力 360m
  低于 25% 会 50% 减速（decay_threshold_percent=25）
"""
import json
import math
import ssl
import time
import urllib.request

CTX = ssl.create_default_context()
CTX.check_hostname = False
CTX.verify_mode = ssl.CERT_NONE

# 体力安全线：留 35% 余量（比衰减阈值 25% 更早）
STAMINA_FLOOR_PCT = 0.35


class Runner:
    def __init__(self, base, account, pad=None, get_pos=None, log=print):
        self.base = base
        self.acc = account
        self.pad = pad
        self.get_pos = get_pos or self._http_pos
        self.log = log
        self.stats = {"reached": 0, "skipped": 0, "collected": 0, "rests": 0}

    # ---------- HTTP ----------

    def _get(self, path, timeout=15):
        url = self.base + path
        sep = "&" if "?" in path else "?"
        if "account=" not in path:
            url += sep + "account=" + urllib.request.quote(self.acc)
        return json.load(urllib.request.urlopen(url, context=CTX, timeout=timeout))

    def _http_pos(self):
        return self._get("/api/position")

    def stamina(self):
        try:
            return self._get("/api/script/stamina")
        except Exception:
            return {}

    def gathers_near(self, x, y, radius_m=30):
        """ROI 预检：查该点附近有没有采集实体（来自抓包 AOI）。"""
        try:
            d = self._get("/api/script/gathers?radius=%d" % radius_m)
            pts = d.get("list") or d if isinstance(d, list) else (d.get("gathers") or [])
            if not isinstance(pts, list):
                return []
            out = []
            for g in pts:
                gx, gy = g.get("x"), g.get("y")
                if gx is None or gy is None:
                    continue
                if math.hypot(gx - x, gy - y) <= radius_m * 100:
                    out.append(g)
            return out
        except Exception:
            return []

    # ---------- 体力 ----------

    def need_rest(self, min_m=200):
        """体力够不够再走 min_m 米。"""
        st = self.stamina()
        cur = st.get("cur") or st.get("server_stamina") or 0
        mx = st.get("max") or st.get("server_stamina_max") or 1000
        if mx <= 0:
            return False
        ratio = cur / mx
        # 火神 20/s、720 速度 → 每米耗 0.0278 点
        need = min_m * 100 / 720.0 * 20
        return cur - need < mx * STAMINA_FLOOR_PCT

    def rest(self, target_pct=0.9, timeout_s=180):
        """原地等体力回到 target_pct。"""
        st = self.stamina()
        mx = st.get("max") or 1000
        target = mx * target_pct
        t0 = time.time()
        self.stats["rests"] += 1
        while time.time() - t0 < timeout_s:
            st = self.stamina()
            cur = st.get("cur") or 0
            if cur >= target:
                self.log("  体力恢复到 %d/%d" % (cur, mx))
                return True
            time.sleep(2)
        self.log("  休息超时")
        return False

    # ---------- 移动 ----------

    def walk_to(self, x, y, tol_m=3.0, max_retry=3):
        """走向目标点，闭环校正。"""
        if not self.pad:
            self.log("  [无手柄] 目标 (%d, %d)" % (x, y))
            return False
        for attempt in range(max_retry):
            p = self.get_pos()
            if not p:
                time.sleep(0.5)
                continue
            dx, dy = x - p["x"], y - p["y"]
            dist = math.hypot(dx, dy)
            if dist <= tol_m * 100:
                return True
            heading = math.degrees(math.atan2(dy, dx))
            # 推满杆走 dist/速度 秒（火神 720 cm/s）
            dur = min(dist / 720.0, 3.0)
            r = math.radians(heading)
            self.pad.stick(int(32000 * math.cos(r)), int(-32000 * math.sin(r)), int(dur * 1000))
            time.sleep(0.15)
        p = self.get_pos()
        if p:
            d = math.hypot(x - p["x"], y - p["y"]) / 100.0
            return d <= tol_m * 3
        return False

    # ---------- 主流程 ----------

    def run_route(self, route, check_roi=True, roi_m=30):
        """按顺序跑一条路线。"""
        pts = route.get("points") or []
        self.log("开始跑图：%d 个点，总长 %sm" % (len(pts), route.get("totalM", "?")))

        for i, p in enumerate(pts, 1):
            name = p.get("n", "")
            x, y = p["x"], p["y"]
            self.log("[%d/%d] %s (%d, %d)" % (i, len(pts), name, x, y))

            # 体力检查
            if self.need_rest(300):
                self.log("  体力不足，休息")
                self.rest()

            # ROI 预检
            if check_roi:
                near = self.gathers_near(x, y, roi_m)
                if not near:
                    self.log("  ROI 内无实体，跳过")
                    self.stats["skipped"] += 1
                    continue
                self.log("  ROI 内 %d 个实体，前往" % len(near))

            # 走过去
            ok = self.walk_to(x, y)
            if ok:
                self.stats["reached"] += 1
                self.log("  到达")
                # 尝试采集（交互键）
                if self.pad:
                    self.pad.press("f", 80)
                    time.sleep(0.4)
                    self.stats["collected"] += 1
            else:
                self.log("  未到达，跳过")
                self.stats["skipped"] += 1

        self.log("完成：到达 %d / 跳过 %d / 采集 %d / 休息 %d 次" % (
            self.stats["reached"], self.stats["skipped"],
            self.stats["collected"], self.stats["rests"]))
        return self.stats
