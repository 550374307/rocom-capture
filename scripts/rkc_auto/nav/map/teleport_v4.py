"""传送流程 v4：跳过「缩到最小」，直接用模板匹配得 S/uc/vc/名字。

YG 方案（2026-12-05）：
  match_names 内部对 20 档 S 全部穷举投票，与当前档位无关，
  所以不需要先归零，直接匹配即可拿到 S + uc + vc + 名字。

  这消除了唯一的危险环节（连按 RT 缩到最小，误在大世界执行会丢精灵）。

策略：
  1. 开地图
  2. match_names 一次（45~80ms）
  3. 命中目标 -> 直接点真实像素
  4. 未命中（图标<3 配准失败，或目标不在视野）-> 适度按 1 次 RT 扩大视野后重试
     最多 3 次，绝不连按 12 次；每次按前用 has_zoom_bar 硬校验
"""
import sys, time
sys.path.insert(0, "D:/Portable/rkc_ctl")
import numpy as np, cv2
from scipy import ndimage
from .map_ops import Pad, Touch
from .iconname import match_names, find_target
from .slider import find_slider
from .pad_guard import assert_in_map, safe_trigger
from .teleport_flow import TeleportFlow, ACC, CLIENT_W, CLIENT_H

MAP_X0, MAP_X1 = 340, 1185
MAP_Y0, MAP_Y1 = 160, 1040


class TeleportV4:
	def __init__(self, flow=None, verbose=True):
		self.f = flow or TeleportFlow(verbose=False)
		self.verbose = verbose
		self.steps = []
		self._load_pois()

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

	def _frame(self):
		return cv2.cvtColor(np.asarray(self.f.grab().convert("RGB")), cv2.COLOR_RGB2BGR)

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

	def bottom_buttons(self, img=None):
		img = self._frame() if img is None else img
		ox = int(CLIENT_W * 0.62)
		r = img[:, ox:]
		Bc, G, R = r[:, :, 0].astype(int), r[:, :, 1].astype(int), r[:, :, 2].astype(int)
		m = ((R > 200) & (G > 150) & (Bc < 130)).astype(np.uint8)
		mm = cv2.dilate(m, np.ones((3, 25), np.uint8))
		lb, cnt = ndimage.label(mm)
		out = []
		for i in range(1, cnt + 1):
			ys, xs = np.where(lb == i)
			if len(ys) < 15000:
				continue
			yc = float(ys.mean())
			xspan = int(xs.max() - xs.min())
			if yc < 850 or xspan < 400:
				continue
			out.append((int(xs.mean()) + ox, int(yc)))
		out.sort()
		return out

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

	def _in_battle(self):
		"""当前是否在战斗界面。2026-12-09 加：

		战斗时按 start 不会开地图（实测），必须先逃跑。
		"""
		try:
			sc = Pad.scene(tries=1, timeout=4)
			name = (sc or {}).get("scene") or ""
			return "战斗" in name
		except Exception:
			return False

	def ensure_map(self, tries=4):
		if self.in_map():
			return True, "已在地图"
		# 开图前先回大世界（战斗/菜单/轮盘/对话等状态下 start 开不出地图）
		# 2026-12-09: 之前 3/8 次「开图失败」都是角色停在非大世界状态。
		from . import recover as _REC
		_ok, _why = _REC.recover_world(max_rounds=5, log=self._log)
		if not _ok:
			self._log("回大世界失败: %s" % _why)
		for i in range(tries):
			self.f.win.focus()
			if i >= 2:
				Pad.press("b", 500)
				Pad.neutral()
				time.sleep(0.8)
			t0 = time.time()
			Pad.press("start", 120)
			Pad.neutral()
			while (time.time() - t0) * 1000 < 2200:
				if self.in_map():
					return True, "第%d次 %dms" % (i + 1, int((time.time()-t0)*1000))
				time.sleep(0.06)
			if i < tries - 1:
				_REC.recover_world(max_rounds=3, log=self._log)
		return self.in_map(), "%d次未打开" % tries

	def broaden_view(self, times=1):
		"""适度缩小扩视野（1 次 RT = 约 2 档）。带地图硬校验。"""
		assert_in_map(self.f, "broaden", evidence="map_opened")
		for _ in range(times):
			sent, reason = safe_trigger(self.f, "rt", 255, 1200, scene="map")
			if not sent:
				raise RuntimeError("RT 被拦截: %s" % reason)
			time.sleep(0.6)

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
		p_pre = f._get("/api/script/player_state?account=" + ACC, 8)
		pre_u = p_pre.get("u") if p_pre else None
		pre_v = p_pre.get("v") if p_pre else None

		t0 = time.time()
		st, det = f.ui_state()
		if st == "menu":
			return self._step("precheck", False, det, t0), "会话已断"
		p = f._get("/api/script/player_state?account=" + ACC, 8)
		age = p.get("ageMs") if p else None
		hb = p.get("heartbeatMs") if p else None
		if st == "world" or (hb is not None and hb < 8000 and age is not None and age < 60000):
			self._step("precheck", True, "ui=%s hb=%sms age=%sms" % (st, hb, age), t0)
		else:
			ok, rdet = f.recover_world()
			self._step("precheck", ok, "回退 %s | %s" % (ok, rdet), t0)
			if not ok:
				return False, "不在大世界且回退失败"

		t0 = time.time()
		ok, det = self.ensure_map()
		if not self._step("open_map", ok, det, t0):
			return False, det

		# 直接名字匹配（跳过缩到最小）
		t0 = time.time()
		# 传玩家中心先验：刚打开地图时玩家在视野中心，
		# 可让 match_names 跳过 20 档投票枚举（点数少时投票会假峰）。
		_hint = (pre_u, pre_v) if (pre_u is not None and pre_v is not None) else None
		mres = match_names(self.mana, self._frame(), verbose=False, hint_uv=_hint)
		hit = None
		if mres:
			hit = find_target(mres, name=tgt.get("n"), u=tgt["u"], v=tgt["v"])
			self._step("name_match", True, "S=%.0f uc=%.4f vc=%.4f 检出%d 命名%d%s" % (
				mres["S"], mres["uc"], mres["vc"], mres["n_detected"],
				len(mres["icons"]), " 命中" if hit else ""), t0)
		else:
			self._step("name_match", False, "配准失败(图标不足)", t0)

		# 未命中：适度缩小扩视野（每次 1 次 RT，最多 3 次）
		for wid in range(3):
			if hit:
				break
			enough = bool(mres and mres.get("icons") and len(mres["icons"]) >= 6)
			if enough:
				# 图标够多 = 视野足够，问题是目标在视野外 -> 平移靠近
				if not self._pan_toward(mres, tgt):
					break
			else:
				# 图标太少 = 视野太小，适度缩小（1 次 RT）
				self._log("图标不足(%d)，缩小扩视野" % (
					len(mres["icons"]) if mres else 0))
				try:
					self.broaden_view(1)
				except Exception as e:
					self._log("缩小被拦截: %s" % str(e)[:60])
					break
			# 重试时不再用玩家中心先验（视野已移动），走投票''
			mres = match_names(self.mana, self._frame(), verbose=False)
			if mres:
				hit = find_target(mres, name=tgt.get("n"), u=tgt["u"], v=tgt["v"])
				self._log("第%d次调整: 检出%d %s" % (
					wid + 1, mres["n_detected"], "命中" if hit else "未命中"))
		# 目标被角色箭头遮挡时（刚开图，玩家坐在魔力之源上），
		# 图标中心与角色图标重叠，模板匹配检不出。
		# 处置: 把地图挪开一段，让目标脱离中心，再重新匹配。
		if not hit:
			_pu = pre_u if pre_u is not None else mres["uc"]
			_pv = pre_v if pre_v is not None else mres["vc"]
			_S = mres["S"]
			_tx = 960 + (tgt["u"] - _pu) * _S if _S else 0
			_ty = 540 + (tgt["v"] - _pv) * _S if _S else 0
			_near_center = (abs(_tx - 960) < 90 and abs(_ty - 540) < 90) if _S else False
			if _near_center:
				self._log("目标在角色箭头下(%.0f,%.0f)偏%0.fpx，挪开视野" % (
					_tx, _ty, ((_tx-960)**2+(_ty-540)**2)**0.5))
				assert_in_map(f, "nudge", evidence="target_hidden")
				# 只做横向挪动（拖拽可靠），幅度够让目标离开中心即可
				f.win.focus()
				Touch.drag(*f.win.to_screen(1000, 620),
					*f.win.to_screen(760, 620),
					hold_ms=150, steps=20, step_ms=10)
				time.sleep(0.8)
				mres2 = match_names(self.mana, self._frame(), verbose=False)
				if mres2:
					hit = find_target(mres2, name=tgt.get("n"), u=tgt["u"], v=tgt["v"])
					if hit:
						mres = mres2
						self._step("nudge", True, "挪开后命中 (%.0f,%.0f)" % (
							hit["px"], hit["py"]), 0)
			if not hit:
				return False, "目标不可见且调整无效"

		tx, ty = hit["px"], hit["py"]
		self._step("locate", True, "%s (%.0f,%.0f) 偏%.1fpx" % (
			hit["name"][:12], tx, ty, hit["dist"]), 0)

		# 点击 + 轮询面板
		t0 = time.time()
		kind = None
		img = None
		for att in range(3):
			Touch.tap(*f.win.to_screen(tx, ty), 70)
			kind = None
			deadline = time.time() + 1.6
			while time.time() < deadline:
				time.sleep(0.12)
				img = self._frame()
				kind, n2, pos = self.panel_state(img)
				if kind == "tooltip":
					Touch.tap(*f.win.to_screen(tx, ty), 90)
					time.sleep(0.5)
					img = self._frame()
					kind, n2, pos = self.panel_state(img)
				if kind is not None:
					break
			if kind is not None:
				break
			tx += (8 if att % 2 == 0 else -8)
		self._step("click", kind is not None, "%s (%.0f,%.0f)" % (kind or "无", tx, ty), t0)
		if kind is None:
			return False, "点击未产生面板"

		t0 = time.time()
		# 面板有滚动/展开动画，按钮位置会变（实测同一面板出现过 1531,1015 与 1393,906）。
		# 必须等按钮位置连续两帧一致才认为稳定。
		btns = []
		prev = None
		for _w in range(18):
			img = self._frame()
			cur = self.bottom_buttons(img)
			if cur:
				if prev is not None and len(cur) == len(prev) and all(
						abs(a[0] - b[0]) <= 3 and abs(a[1] - b[1]) <= 3
						for a, b in zip(cur, prev)):
					btns = cur
					break
				prev = cur
			else:
				prev = None
			time.sleep(0.10)
		if not btns:
			btns = prev or []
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
		if not btns:
			return False, "未找到传送按钮"

		t0 = time.time()
		bx, by = btns[-1]
		Touch.tap(*f.win.to_screen(bx, by), 60)
		# 2026-12-09 提速: _frame 37ms + panel_state 6ms = 43ms/轮，
		# 原 sleep(0.2) 让每轮白等 200ms。改成 80ms、轮数加到 16，
		# 总窗口仍约 2.0s（16*123ms），但面板一关就立刻返回。
		# 2026-12-09 修: 原来用 panel_state 判「面板关闭」，但它只看右侧黄色像素，
		# 大世界里右侧有黄色元素时 n 落在 200~3000，会一直报 tooltip，
		# 永远等不到 None -> 误判「传送按钮未生效」并重试，白烧 6~7 秒。
		# 真正可靠的判据是 in_map（左上角标题栏黄像素 > 2600），
		# 地图一关就立刻 False。
		closed = False
		for _w in range(20):
			time.sleep(0.08)
			img2 = self._frame()
			if not self.in_map():
				closed = True
				break
		# 2026-12-09: 点一次没关面板很常见（按钮位置在动画中漂移）。
		# 就地再点 2 次，比整轮 retry（10~20s）便宜得多。
		_retry = 0
		while not closed and _retry < 2:
			_retry += 1
			self._log("传送按钮未生效，就地重试 %d" % _retry)
			time.sleep(0.25)
			img2 = self._frame()
			btns2 = self.bottom_buttons(img2)
			if btns2:
				# 用最新的按钮位置，优先取最靠右下的（传送按钮特征）
				bx, by = max(btns2, key=lambda p: p[0] + p[1])
			Touch.tap(*f.win.to_screen(bx, by), 70)
			for _w in range(20):
				time.sleep(0.08)
				if not self.in_map():
					closed = True
					break
		self._step("click_tp", closed, "按钮(%d,%d) %s (重试%d)" % (
			bx, by, "面板已关" if closed else "面板仍在", _retry), t0)
		if not closed:
			return False, "点击传送后面板未关闭"

		# 落地判据：坐标已改变 且 接近目标（不用 ageMs）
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
			moved = (pre_u is None or abs(cu - pre_u) > 1e-5 or abs(cv_ - pre_v) > 1e-5)
			if dm < 150 and moved:
				self._step("land", True, "距目标%.0fm" % dm, t0)
				f.exit_map()
				return True, "落地 %.0fm" % dm
			if dm < 60:
				self._step("land", True, "距目标%.0fm" % dm, t0)
				f.exit_map()
				return True, "落地 %.0fm" % dm
		self._step("land", False, "超时(最近%.0fm)" % best, t0)
		return False, "落地超时 最近%.0fm" % best

	def _pan_toward(self, mres, tgt):
		"""按 uv 差平移靠近目标。返回是否真的动了。"""
		f = self.f
		S, uc, vc = mres["S"], mres["uc"], mres["vc"]
		tx = 960 + (tgt["u"] - uc) * S
		ty = 540 + (tgt["v"] - vc) * S
		if MAP_X0 + 60 < tx < MAP_X1 - 60 and MAP_Y0 + 60 < ty < MAP_Y1 - 60:
			return False
		assert_in_map(f, "pan", evidence="name_match:%d" % mres.get("n_detected", 0))
		if not (MAP_Y0 + 60 < ty < MAP_Y1 - 60):
			dv = tgt["v"] - vc
			ms = int(min(9000, max(350, abs(dv) * S / (0.0956 * S / 1000.0))))
			ry = -32767 if dv > 0 else 32767
			f.win.focus()
			Pad.rstick(0, ry, ms)
			Pad.neutral()
			time.sleep(0.8)
			return True
		du = tgt["u"] - uc
		px = int(min(760, max(260, abs(du) / 0.000287)))
		if du > 0:
			x1 = min(MAP_X1 - 80, MAP_X0 + 80 + px)
			x2 = x1 - px
		else:
			x1 = MAP_X0 + 80
			x2 = x1 + px
		f.win.focus()
		Touch.drag(*f.win.to_screen(x1, 620), *f.win.to_screen(x2, 620),
			hold_ms=350, steps=30, step_ms=16)
		time.sleep(0.9)
		return True


if __name__ == "__main__":
	import random
	v = TeleportV4()
	random.seed()
	tgt = random.choice(v.mana)
	print("目标 %s uv=(%.5f,%.5f)" % (tgt["n"], tgt["u"], tgt["v"]), flush=True)
	t0 = time.time()
	ok, msg = v.teleport(tgt)
	print()
	print("ok=%s %.1fs %s" % (ok, time.time() - t0, msg), flush=True)