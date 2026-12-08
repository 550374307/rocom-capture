"""飞行精灵查询 —— 确认大世界队伍里有没有能飞的。

2026-12-09 建立。用户指出「Web 宠物列表-大世界队伍」有现成数据，
实测对应 GET /api/teams（TeamLayouts）+ GET /api/pets/{gid}。

## 为什么需要这个

双击 A 起飞有前置条件: **队伍里必须有飞行精灵，否则无法生效**。

如果不预先检查，起飞失败时无法区分两种情况:
  ① 队伍里没有飞行精灵（配置问题，用户要改队伍）
  ② 按键时机不对（脚本问题，重试即可）

## 判据

navdata/pets_all.json 里 base_id 的 kinds 含 "fly" 或 "takeoff"。
实测 95 个 base_id 可飞（2026-12-09）。

  kinds=["fly"]            普通飞行
  kinds=["fly","takeoff"]  兼具起飞能力

## 实测样本（UID:436266821, 18 格全满）

  pos=2   gid=64     岚鸟     base=3285  可飞
  pos=5   gid=39167  冥古龙   base=3798  可飞

其余 16 只不可飞。双击 A 起飞成功时骑的就是冥古龙。
"""

import json
import os

from ..common import httpx

_CACHE = None


def _pets_all_path():
    """定位 navdata/pets_all.json。"""
    here = os.path.dirname(os.path.abspath(__file__))
    # scripts/rkc_auto/nav/ -> scripts/navdata/ 或 根 navdata/
    for cand in (
        os.path.join(here, "..", "..", "navdata", "pets_all.json"),
        os.path.join(here, "..", "..", "..", "navdata", "pets_all.json"),
    ):
        p = os.path.normpath(cand)
        if os.path.exists(p):
            return p
    return None


def _load_fly_base():
    """返回可飞行的 base_id 集合（缓存）。"""
    global _CACHE
    if _CACHE is not None:
        return _CACHE
    p = _pets_all_path()
    if not p:
        _CACHE = set()
        return _CACHE
    data = json.load(open(p, encoding="utf-8"))
    pets = data.get("pets") if isinstance(data, dict) else data
    out = set()
    for it in pets or []:
        kinds = it.get("kinds") or []
        if "fly" in kinds or "takeoff" in kinds:
            bid = it.get("base_id")
            if bid is not None:
                out.add(str(bid))
    _CACHE = out
    return out


def fly_base_ids():
    """可飞行的 base_id 集合。"""
    return _load_fly_base()


def can_fly(base_id):
    """这个 base_id 能不能飞。"""
    return str(base_id) in _load_fly_base()


def team_slots(account):
    """读大世界队伍 18 格的 gid 列表（0 = 空位）。"""
    r = httpx.get_json("/api/teams?account=" + account)
    if not isinstance(r, dict) or r.get("err"):
        return []
    return list(r.get("slots") or [])


def flying_pets(account, log=None):
    """队伍里的飞行精灵。返回 [{pos, gid, species, baseId, name}, ...]。"""
    slots = team_slots(account)
    if not slots:
        if log:
            log("  [飞行] 读不到队伍")
        return []

    out = []
    for pos, gid in enumerate(slots):
        if not gid:
            continue
        d = httpx.get_json("/api/pets/%d?account=%s" % (gid, account))
        if not isinstance(d, dict) or d.get("err"):
            continue
        base = d.get("baseConfId")
        if can_fly(base):
            out.append({
                "pos": pos,
                "gid": gid,
                "species": d.get("species"),
                "baseId": base,
                "name": d.get("name"),
                "level": d.get("level"),
            })
    return out


def has_flyer(account, log=None):
    """队伍里是否有飞行精灵（起飞的前置条件）。"""
    return len(flying_pets(account, log=log)) > 0