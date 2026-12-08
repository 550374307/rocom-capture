"""精灵采集：按精灵能力表丢精灵到采集点，多精灵并行。

## 机制（反编译 + 配置反推，2026-12-04 确认）

用户观察：
  「把精灵丢到矿物附近，几秒钟内精灵就会去自动采集相应的资源。
   每只精灵单次只能采集一个采集点，所以同时存在多个采集点时，
   要连续分别丢多只精灵到对应采集点附近。
   一个出战队伍 6 个位置，一个用于乘骑，实际同时能采集 5 个采集点。
   等精灵采集完成后回收，又可以再丢。」

## 配置依据

PET_SCENE_ABILITY_GANZHI（825 只精灵）字段：
    npc_id                能交互的 NPC 列表
    pet_ability_distance  采集距离

**关键发现**：825 只精灵的 npc_id 列表**完全相同**（都是 302 种），
距离也几乎都是 4000（=40 米）。所以这张表不是「区分精灵能力」，
而是**全局的可交互物清单** —— 正好是一份权威的「什么能被采集」。

302 种按 genre 分组后结构清晰：
    genre 9  植物/果实  53 种（可可果、无花果、魔力果、盐桔…）
    genre 27 花/草/菌   39 种（火焰花、藻羽花、向阳花、喷气菇…）
    genre 26 矿物       12 种（黑晶琉璃、蓝晶碧玺、黄石榴石…）
    genre 10 宝箱       16 种
    genre 11 系别锁宝箱 19 种
    genre 18 隐藏宝箱    2 种
    genre 19 魔力之源    2 种
    genre 20 炼金釜      2 种
    genre 7  光点        2 种

## 客户端判定链（BP_NPCCharacter_C.luac）

    local ThrowType = SceneCharacter:GetThrowInteractType()
    local HumanInteract = ThrowType == Enum.THROWING_INTERACT_TYPE.TIT_NORMAL
    local InterComp = SceneCharacter.InteractionComponent
    local PetData = Session and Session:HasPet() and Session.petData
    local BaseConf = PetData and GetPetbaseConf(PetData.base_conf_id)
    if HumanInteract and BaseConf and InterComp:CanInteractWithPet(BaseConf) then
        local RandOpt = InterComp:GetRandomOption()

即：先看目标能否被人交互，再看这只精灵能否与它交互。

## THROWING_INTERACT_TYPE（EnumDefine.luac）

    0 TIT_NORMAL      普通 NPC，不对精灵投掷产生反应（可人交互）
    1 TIT_WILD_PET    野生精灵，拦截与投掷战斗
    2 TIT_COMMONOBJ   普通交互物，可投掷交互   <- 采集物
    3 TIT_SPEOBJ      特殊交互物，可投掷交互   <- 采集物
    4 TIT_CHIEF       首领（暂无用）
    5 TIT_ENGTRIGGER  引擎机关
    6 TIT_TRIGGER     机关类型交互物

## 队伍与并发

    出战 6 格 = 1 只乘骑 + 5 只可丢
    每只精灵单次只能采 1 个点
    所以最多 5 个采集点并行，回收后立刻可再丢
"""

import math

# 采集距离（pet_ability_distance，单位 cm）
PET_GATHER_RANGE_CM = 4000.0      # 40 米，824/825 只精灵都是这个
PET_GATHER_RANGE_MAX_CM = 5000.0  # 唯一例外

# 队伍配置
TEAM_SIZE = 6
RIDE_SLOTS = 1
GATHER_SLOTS = TEAM_SIZE - RIDE_SLOTS   # 5

# 投掷交互类型
TIT_NORMAL = 0
TIT_WILD_PET = 1
TIT_COMMONOBJ = 2
TIT_SPEOBJ = 3
TIT_CHIEF = 4
TIT_ENGTRIGGER = 5
TIT_TRIGGER = 6

GATHERABLE_TYPES = (TIT_COMMONOBJ, TIT_SPEOBJ)

# ── 可采集物 genre 分类（NPC_CONF 反查，与能力表交叉验证）──
GENRE_GATHER = {
    9:  "plant",       # 植物/果实（53 种）
    27: "flower",      # 花/草/菌（39 种）
    26: "ore",         # 矿物（12 种）
    10: "chest",       # 宝箱（16 种）
    11: "chest_lock",  # 系别锁宝箱（19 种）
    18: "chest_hide",  # 隐藏宝箱（2 种）
    19: "mana",        # 魔力之源（2 种）
    20: "alchemy",     # 炼金釜（2 种）
    7:  "light",       # 光点（2 种）
}

GATHER_GENRES = frozenset(GENRE_GATHER.keys())

# 家园家具/机关等，名字含这些关键词的直接排除
EXCLUDE_NAME_KEYWORDS = (
    "座椅", "长椅", "长凳", "躺", "空白npc", "踏板", "自动", "小游戏",
)


def is_gatherable(npc_cfg_id, npc_conf):
    """判断某 NPC 是否可被精灵采集。npc_conf 是 {str(id): row} 的字典。"""
    if not npc_conf:
        return False
    v = npc_conf.get(str(npc_cfg_id)) or {}
    if v.get("genre") not in GATHER_GENRES:
        return False
    nm = str(v.get("name") or "")
    if any(k in nm for k in EXCLUDE_NAME_KEYWORDS):
        return False
    return True


def gather_kind(npc_cfg_id, npc_conf):
    """返回采集物类型 plant/flower/ore/chest/...，不可采集返回 None。"""
    if not is_gatherable(npc_cfg_id, npc_conf):
        return None
    v = npc_conf.get(str(npc_cfg_id)) or {}
    return GENRE_GATHER.get(v.get("genre"))


class GatherPlan:
    """一次多精灵采集的规划。

    用法：
        gp = GatherPlan(pets, nodes, player=(x,y), ride_pet=ride_gid)
        print(gp.summary())
    """

    def __init__(self, pets, nodes, player, ride_pet=None, npc_conf=None):
        self.pets = [x for x in (pets or []) if x.get("gid") != ride_pet]
        self.nodes = nodes or []
        self.player = player
        self.npc_conf = npc_conf

    def dist_to(self, node):
        return math.hypot(node["x"] - self.player[0], node["y"] - self.player[1])

    def in_range(self, node):
        return self.dist_to(node) <= PET_GATHER_RANGE_CM

    def usable_nodes(self):
        out = [n for n in self.nodes if self.in_range(n)]
        if self.npc_conf:
            out = [n for n in out if is_gatherable(n.get("cfgId"), self.npc_conf)]
        return out

    def plan(self):
        """返回 [(pet, node, dist_cm)]，一个精灵只分一个点。"""
        nodes = sorted(self.usable_nodes(), key=self.dist_to)
        used = set()
        out = []
        for node in nodes:
            if len(out) >= GATHER_SLOTS:
                break
            for pet in self.pets:
                if pet["gid"] in used:
                    continue
                used.add(pet["gid"])
                out.append((pet, node, self.dist_to(node)))
                break
        return out

    def summary(self):
        tasks = self.plan()
        n_all = len(self.usable_nodes())
        lines = ["%.0fm 内可用采集点 %d 个，分配 %d 只精灵"
                 % (PET_GATHER_RANGE_CM / 100.0, n_all, len(tasks))]
        for pet, node, d in tasks:
            k = gather_kind(node.get("cfgId"), self.npc_conf) if self.npc_conf else ""
            lines.append("  %-10s -> %-18s %6.1fm  %s"
                         % (str(pet.get("name"))[:10],
                            str(node.get("name"))[:18], d / 100.0, k or ""))
        return chr(10).join(lines)


def _demo():
    pets = [
        {"gid": 1, "name": "火神"}, {"gid": 2, "name": "迪莫"},
        {"gid": 3, "name": "音速犬"}, {"gid": 4, "name": "紫夜"},
        {"gid": 5, "name": "岚鸟"}, {"gid": 6, "name": "高脚鹬"},
    ]
    nodes = [
        {"cfgId": 50330, "x": 1000, "y": 0, "name": "小型黑晶琉璃"},
        {"cfgId": 65477, "x": 2000, "y": 0, "name": "火焰花"},
        {"cfgId": 50020, "x": 3000, "y": 0, "name": "可可果"},
        {"cfgId": 50047, "x": 3500, "y": 0, "name": "初级宝箱"},
        {"cfgId": 730001, "x": 1500, "y": 0, "name": "家园空白npc"},
        {"cfgId": 55114, "x": 99999, "y": 0, "name": "太远"},
    ]
    npc_conf = {
        "50330": {"genre": 26, "name": "小型黑晶琉璃"},
        "65477": {"genre": 27, "name": "火焰花"},
        "50020": {"genre": 9, "name": "可可果"},
        "50047": {"genre": 10, "name": "初级宝箱"},
        "730001": {"genre": None, "name": "家园空白npc"},
    }
    gp = GatherPlan(pets, nodes, (0, 0), ride_pet=1, npc_conf=npc_conf)
    print("=== 采集规划（火神乘骑不参与）===")
    print(gp.summary())


if __name__ == "__main__":
    _demo()