"""几何与地图边界工具。

数据源（全部解包，不依赖运行时）：
  maps.json   每个场景的底图投影: ox/oy/side —— 世界坐标范围 [ox, ox+side) x [oy, oy+side)
  areas.json  可移动区域多边形（AREA_CONF，area_type=1 为可走区域）

设计原则：
  - 纯函数、无 I/O，便于单测
  - 多边形判定用射线法，支持凹多边形
  - 所有坐标用世界坐标（整数），与抓包 position 一致
"""
import json
import math
import os

class GameMap:
    """一个场景的地图几何。"""

    def __init__(self, res_id, info, polygons=None):
        self.res_id = res_id
        self.name = info.get("n", "")
        self.ox = info.get("ox", 0)
        self.oy = info.get("oy", 0)
        self.side = info.get("side", 0)
        self.world = bool(info.get("world"))
        # 可走区域多边形列表，每个是 [(x,y), ...]
        self.polygons = polygons or []
        # 预先算包围盒，加速粗筛
        self._boxes = []
        for poly in self.polygons:
            xs = [p[0] for p in poly]
            ys = [p[1] for p in poly]
            self._boxes.append((min(xs), min(ys), max(xs), max(ys)))

    def in_bounds(self, x, y, margin=0):
        """是否在世界边界内（margin>0 时向内收缩）。"""
        if self.side <= 0:
            return True
        lo_x, hi_x = self.ox + margin, self.ox + self.side - margin
        lo_y, hi_y = self.oy + margin, self.oy + self.side - margin
        return lo_x <= x <= hi_x and lo_y <= y <= hi_y

    def clamp(self, x, y, margin=200):
        """把坐标夹到边界内。"""
        if self.side <= 0:
            return x, y
        lo_x, hi_x = self.ox + margin, self.ox + self.side - margin
        lo_y, hi_y = self.oy + margin, self.oy + self.side - margin
        return min(max(x, lo_x), hi_x), min(max(y, lo_y), hi_y)

    def walkable(self, x, y):
        """(x,y) 是否在任一可走多边形内。没数据时返回 True（乐观）。"""
        if not self.polygons:
            return True
        for poly, box in zip(self.polygons, self._boxes):
            if not (box[0] <= x <= box[2] and box[1] <= y <= box[3]):
                continue
            if point_in_poly(x, y, poly):
                return True
        return False

    def nearest_walkable(self, x, y, max_r=3000, step=200):
        """找最近的可走点（螺旋外扩）。"""
        if self.walkable(x, y):
            return x, y
        r = step
        while r <= max_r:
            n = max(8, int(2 * math.pi * r / step))
            for i in range(n):
                a = 2 * math.pi * i / n
                px = int(x + r * math.cos(a))
                py = int(y + r * math.sin(a))
                if self.in_bounds(px, py) and self.walkable(px, py):
                    return px, py
            r += step
        return x, y


def point_in_poly(x, y, poly):
    """射线法判断点是否在多边形内（含边界视为在内）。"""
    n = len(poly)
    if n < 3:
        return False
    inside = False
    j = n - 1
    for i in range(n):
        xi, yi = poly[i]
        xj, yj = poly[j]
        # 顶点/边重合
        if (xi, yi) == (x, y):
            return True
        # 水平射线与边相交
        if (yi > y) != (yj > y):
            t = (y - yi) / float(yj - yi) if yj != yi else 0
            xcross = xi + t * (xj - xi)
            if x < xcross:
                inside = not inside
        j = i
    return inside


def load_maps(path):
    """加载地图表。

    兼容两种格式：
      names.json  -> {"maps": {"10003": {...}}, ...}（完整数据文件）
      maps.json   -> {"10003": {...}, ...}（导出后的纯地图表）
    """
    d = json.load(open(path, encoding="utf-8"))
    raw = d.get("maps") if isinstance(d.get("maps"), dict) else d
    maps = {}
    for k, v in (raw or {}).items():
        try:
            sid = int(k)
        except (TypeError, ValueError):
            continue
        if isinstance(v, dict):
            maps[sid] = GameMap(sid, v)
    return maps


def load_areas(path, maps):
    """从 areas.json 加载可走多边形并按场景挂到 GameMap 上。

    areas.json 结构: {scene_res_id: [ [[x,y],...], ... ]}
    """
    if not os.path.exists(path):
        return maps
    d = json.load(open(path, encoding="utf-8"))
    for sid, polys in d.items():
        sid = int(sid)
        if sid in maps:
            maps[sid].polygons = polys
            maps[sid]._boxes = []
            for poly in polys:
                xs = [p[0] for p in poly]
                ys = [p[1] for p in poly]
                maps[sid]._boxes.append((min(xs), min(ys), max(xs), max(ys)))
    return maps


# ---- 向量工具 ----

def dist(a, b):
    return math.hypot(b[0] - a[0], b[1] - a[1])


def bearing(frm, to):
    """从 frm 到 to 的世界方位角(度)。y 轴向下，故取 -dy。"""
    dx = to[0] - frm[0]
    dy = to[1] - frm[1]
    return math.degrees(math.atan2(-dy, dx)) % 360


def angle_diff(a, b):
    """两个角度之差，归一化到 [-180, 180]。"""
    return (a - b + 180) % 360 - 180


def lerp(a, b, t):
    return a + (b - a) * t
