"""野怪刷新配置 —— 从 pak 逆向的权威数据（5562 个 area / 302 种精灵）。

数据来源（spawn-area-research 逆向，2026-12-08）:
  NPC_REFRESH_CONTENT_CONF.refresh_param -> npc_id
    -> NPC_CONF.traverse_data_param[] -> PETBASE_CONF
  坐标来自 AREA_CONF.pos[].position_xyz + center_xyz（单点 39552 / 多边形 5730）

口径: refresh_rule ∈ 12-29 ∪ 52-71 ∪ 72-179 ∪ 180-299
  共 5562 行 / 5268 area / 302 精灵

刷新间隔编码在枚举里（EnumDefine.lua:12712）:
  12-17 = 8 小时, 18-23 = 2 天, 24-29 = 3 天
  52/53 = 昼/夜全天气, 54/62/68 = 晴/雨/雾全天

**重要**: 异色/炫彩概率客户端拿不到（服务端独有）。
且 NPC_GLOBAL_CONFIG.wild_limit_glass_num=1 + gap=14天 -> 14 天野外只出 1 只炫彩。
"""

import csv
import os

_CSV = os.path.join(os.path.dirname(os.path.abspath(__file__)), "..", "..", "navdata", "wild_area_pet.csv")
_CSV = os.path.abspath(_CSV)
_CACHE = None


def _rule_to_interval(rule):
    """刷新规则 -> 期望间隔秒数。None 表示未知/事件型。"""
    if 12 <= rule <= 17:
        return 8 * 3600
    if 18 <= rule <= 23:
        return 2 * 24 * 3600
    if 24 <= rule <= 29:
        return 3 * 24 * 3600
    if rule in (52, 53, 54, 62, 68):
        return None      # 按昼夜/天气，不按固定间隔
    return None


def load(force=False):
    """加载全部刷新区域。返回 [{areaId, x, y, z, petName, petId, rule, ...}]。"""
    global _CACHE
    if _CACHE is not None and not force:
        return _CACHE
    out = []
    if not os.path.exists(_CSV):
        _CACHE = out
        return out
    with open(_CSV, encoding="utf-8-sig") as f:
        for row in csv.DictReader(f):
            try:
                out.append({
                    "areaId": int(row["area_id"]),
                    "sceneResId": int(row["scene_res_id"] or 0),
                    "sceneName": row.get("scene_name") or "",
                    "x": int(row["x"]),
                    "y": int(row["y"]),
                    "z": int(row["z"] or 0),
                    "areaType": int(row["area_type"] or 0),
                    "vertexCount": int(row["vertex_count"] or 0),
                    "habitatId": int(row["habitat_id"] or 0),
                    "rule": int(row["refresh_rule"] or 0),
                    "refreshId": int(row["refresh_id"] or 0),
                    "petId": int(row["petbase_id"] or 0),
                    "petName": row.get("pet_name") or "",
                    "lvW0": int(float(row["lv_w0"] or 0)),
                    "lvW5": int(float(row["lv_w5"] or 0)),
                    "glassLimit": int(row["glass_limit_type"] or 0),
                })
            except (ValueError, KeyError):
                continue
    _CACHE = out
    return out


def stats():
    d = load()
    return {
        "rows": len(d),
        "areas": len({r["areaId"] for r in d}),
        "pets": len({r["petId"] for r in d}),
        "scenes": sorted({r["sceneResId"] for r in d}),
    }


def by_scene(scene_res_id=10003):
    return [r for r in load() if r["sceneResId"] == scene_res_id]


def important_pets(limit=30):
    """出现次数最多的精灵（种类覆盖广 = 巡检价值高）。"""
    from collections import Counter
    c = Counter(r["petName"] for r in load() if r["petName"])
    return c.most_common(limit)


def cluster(cell_m=150.0, scene_res_id=10003):
    """按坐标聚类成巡检站点。返回 [{cx,cy,n,nPet,pets,areas}]。"""
    pts = by_scene(scene_res_id)
    cell = cell_m * 100.0
    buckets = {}
    for r in pts:
        k = (int(r["x"] // cell), int(r["y"] // cell))
        b = buckets.setdefault(k, {"cx": 0, "cy": 0, "n": 0, "pets": set(), "areas": set()})
        b["cx"] += r["x"]
        b["cy"] += r["y"]
        b["n"] += 1
        if r["petName"]:
            b["pets"].add(r["petName"])
        b["areas"].add(r["areaId"])
    out = []
    for b in buckets.values():
        if not b["n"]:
            continue
        out.append({
            "cx": b["cx"] // b["n"],
            "cy": b["cy"] // b["n"],
            "n": b["n"],
            "nArea": len(b["areas"]),
            # nPet 与 nCfg 是同义词：patrol.py 用 nCfg，本模块用 nPet。
            # 两个都给，避免调用方取错键（2026-12-08 踩过 KeyError: nCfg）。
            "nPet": len(b["pets"]),
            "nCfg": len(b["pets"]),
            "pets": sorted(b["pets"])[:8],
        })
    out.sort(key=lambda s: (-s["nPet"], -s["n"]))
    return out