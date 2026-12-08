"""创造魔法实体识别与传送网络构建。

## 已验证的机制（2026-12-04，Pal 账号抓包实证）

创造魔法不是特殊协议，**就是普通 NPC 实体**，通过 AOI 下发：

```lua
-- CreateMagicComponent.luac
function CreateMagicComponent.ShouldCreate(npc)
  local npcBase = npc.serverData.npc_base
  local configId = npcBase.npc_cfg_id        -- 从 AOI 下发
  return CreateMagicComponent.IsCreateMagicNpc(configId)
end
```

**实证**（回放 Pal 12-03 15:01-17:xx 共 36 份 pcap）：
- `55554 创造魔法 - 魔法枢纽` 出现在 `0x014a`（进场景快照）
- `55598 【造物】星霜灯` 出现在 `0x0413`（AOI 增量）
- 证明两条 AOI 路径都下发创造魔法实体

**注意**：本次只命中 2 个，是因为 Pal 放置的大部分实体不在当时的 AOI 范围内。
要拿全量，需要玩家走遍放置点，或用更长的抓包。

## 完整 ID 表（NPC_CONF 反查）

### 创造魔法（magic_type 直接对应）
| magic_type | NPC ID | 名称 | genre |
|---|---|---|---|
| 3（创造魔法通用）| 55554 | 创造魔法 - 魔法枢纽 | 3 |
| 3 | 55555 | 创造魔法 - 魔力之源 | 3 |
| 3 | 55556 | 创造魔法 - 炼金釜 | 20 |

### 造物（灯类）
| NPC ID | 名称 | genre |
|---|---|---|
| 55575 / 55598 | 【造物】星霜灯 | 28 |
| 55576 / 55599 | 【造物】星火灯 | 28 |
| 55577 / 55600 | 【造物】南瓜灯 | 28 |
| 55606 | 古老的星霜灯 | 28 |
| 55607 | 古老的星火灯 | 28 |
| 55608 | 古老的南瓜灯 | 28 |

### 其他魔法实体
| NPC ID | 名称 |
|---|---|
| 55561 | 留言魔法 - 羽毛笔 |
| 55572 | 星星魔法打击光点（无模型）|
| 55591 | 留影魔法 - 留影沙漏 |
| 55560 | 系别石柱 |

## 用法

```python
from rkcctl.create_magic import is_create_magic, CREATE_MAGIC_NPCS, kind_of

if is_create_magic(npc_cfg_id):
    print("这是创造魔法:", kind_of(npc_cfg_id))   # "魔力之源" / "炼金釜" ...
```
"""

# ── 创造魔法 NPC ID 表（NPC_CONF 反查，已实证部分可被抓到）────
CREATE_MAGIC_NPCS = {
    # 创造魔法本体
    55554: ("魔法枢纽", "hub"),
    55555: ("魔力之源", "mana"),
    55556: ("炼金釜", "alchemy"),
    # 造物-灯
    55575: ("星霜灯", "lamp_frost"),
    55576: ("星火灯", "lamp_fire"),
    55577: ("南瓜灯", "lamp_pumpkin"),
    55598: ("星霜灯", "lamp_frost"),
    55599: ("星火灯", "lamp_fire"),
    55600: ("南瓜灯", "lamp_pumpkin"),
    55606: ("古老的星霜灯", "lamp_frost"),
    55607: ("古老的星火灯", "lamp_fire"),
    55608: ("古老的南瓜灯", "lamp_pumpkin"),
    # 其他魔法实体
    55561: ("留言魔法-羽毛笔", "quill"),
    55572: ("星星魔法打击光点", "star_point"),
    55591: ("留影魔法-留影沙漏", "hourglass"),
    55560: ("系别石柱", "element_pillar"),
}

# 可作传送/补给节点的类型（对跑图有实际价值）
USEFUL_KINDS = {"hub", "mana"}


def is_create_magic(npc_cfg_id):
    """判断某个 NPC cfg_id 是否创造魔法实体。

    对应客户端 CreateMagicComponent.IsCreateMagicNpc()。
    """
    return int(npc_cfg_id) in CREATE_MAGIC_NPCS


def kind_of(npc_cfg_id):
    """返回 (中文名, 类型键)；不是创造魔法返回 (None, None)。"""
    v = CREATE_MAGIC_NPCS.get(int(npc_cfg_id))
    return v if v else (None, None)


def filter_useful(entities):
    """从 AOI 实体列表里挑出「能当传送/补给节点」的创造魔法。

    entities: [{"cfgId": int, "x": int, "y": int, "z": int, "name": str}]
    返回同结构，只保留 hub / mana。
    """
    out = []
    for e in entities or []:
        cid = e.get("cfgId") or e.get("cfg_id")
        if not cid:
            continue
        nm, kd = kind_of(cid)
        if kd in USEFUL_KINDS:
            out.append({**e, "kindName": nm, "kindKey": kd})
    return out


# ── 离线验证 ─────────────────────────────────────────────

def _demo():
    print("=== 创造魔法 ID 表校验 ===")
    tests = [55554, 55555, 55556, 55598, 99999, 50092]
    for cid in tests:
        nm, kd = kind_of(cid)
        print("  %-6d -> %s (%s)" % (cid, nm or "非创造魔法", kd or "-"))

    print()
    print("=== 实战：从 AOI 实体里挑传送节点 ===")
    ents = [
        {"cfgId": 55554, "x": 100, "y": 200, "name": "魔法枢纽"},
        {"cfgId": 55555, "x": 300, "y": 400, "name": "魔力之源"},
        {"cfgId": 55598, "x": 500, "y": 600, "name": "星霜灯"},
        {"cfgId": 50092, "x": 700, "y": 800, "name": "魔力果树"},
    ]
    for e in filter_useful(ents):
        print("  %s @ (%s,%s) type=%s" % (e["kindName"], e["x"], e["y"], e["kindKey"]))


if __name__ == "__main__":
    _demo()