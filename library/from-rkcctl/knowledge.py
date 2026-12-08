"""游戏知识库 —— 逆向解包的输入映射与机制，全部固化成代码。

用户要求：「你可以逆向阅读一下游戏源码，把感觉能用到的点都沉淀一下，
这样避免下次又忘记了」

**数据来源（权威，可追溯）**：
  Input/IA_Lib.json                409 个 InputAction 定义
  Input/IMC_Lib.json               115 个 InputMappingContext
  Input/Mappings/IMC_*.json        每个场景的键绑定 + Trigger 类型
  ScriptC/.../BinDataCompressed/   910 个配置表
  D:\Portable\wegame-pad-analysis\mapping_full.txt   WeGame 手柄映射

**核心发现（2026-12-04 逆向）**：
  1. 游戏用 UE Enhanced Input：IA（动作）+ IMC（场景映射）分离
  2. **同一个 IA 在不同场景绑不同键**（关键！）
       陆地骑乘 = R，水里/空中/攀爬骑乘 = E
  3. Trigger 类型决定触发时机：Pressed / Released / DoubleClick
       IA_AbilitySlotOnPet 在陆地是 **Released**（松开才触发）
  4. 地图界面用**虚拟光标**：left_stick = Gamepad_Left2D 移动光标，A = Confirm
"""
import json
import math
import os


class InputAction:
    """游戏 InputAction（从 IA_Lib.json 提取，共 409 个）。

    只列与自动化相关的。完整清单在 IA_Lib.json。
    """

    # ---- 坐骑（核心！）----
    ON_PET = "IA_AbilitySlotOnPet"          # 召唤坐骑
    ON_PET_START = "IA_AbilitySlotOnPetStart"
    OFF_PET = "IA_AbilitySlotOffPet"        # 收起坐骑
    OFF_PET_START = "IA_AbilitySlotOffPetStart"
    CANCEL_RIDE = "IA_CanelRideAbility"     # 取消骑乘能力
    OFF_TEMP_PET = "IA_OffTempPet_OnPet"    # 收起临时宠物

    # ---- 移动 ----
    MOVE_FORWARD = "IA_MoveForward"
    MOVE_BACKWARD = "IA_MoveBackward"
    MOVE_LEFT = "IA_MoveLeft"
    MOVE_RIGHT = "IA_MoveRight"
    MOVE = "IA_Move"                        # 手柄摇杆
    JUMP = "IA_AbilitySlotJump"
    DASH_START = "IA_PlayerDashStart_Normal"
    DASH_END = "IA_PlayerDashEnd_Normal"
    CHANGE_WALK_RUN = "IA_ChangeWalkRun"    # LeftControl 双击

    # ---- 交互 ----
    INTERACT_START = "IA_InteractionStart"
    INTERACT_NEXT = "IA_InteractionNext"
    INTERACT_PREV = "IA_InteractionPrevious"
    INTERACT_END = "IA_InteractionEnd"
    HAND_HOLD = "IA_AbilitySlotHandHold"
    UNHAND = "IA_AbilitySlotUnHand"

    # ---- 地图 ----
    OPEN_MAP = "IA_OpenMapUI"
    CLOSE_MAP = "IA_CloseMapUI"
    CLOSE_MAP_QUICK = "IA_CloseMapQuick"
    MAP_SCALE_UP = "IA_MapScaleUp"
    MAP_SCALE_DOWN = "IA_MapScaleDown"
    CURSOR_CONFIRM = "IA_VirtualCursorConfirm"
    CURSOR_FWD = "IA_VirtualCursorMoveForward"
    CURSOR_RIGHT = "IA_VirtualCursorMoveRight"

    # ---- 战斗 ----
    BATTLE_SKILL = "IA_BattleSkillStart"
    BATTLE_CATCH = "IA_BattleCatchStart"
    BATTLE_BAG = "IA_BattleBagStart"
    BATTLE_CHANGE = "IA_BattleChangeStart"
    BATTLE_RUNAWAY = "IA_BattleRunAwayStart"
    BATTLE_MORE = "IA_BattleMoreStart"
    BATTLE_RECORD = "IA_BattleRecord"

    # ---- UI ----
    OPEN_BAG = "IA_OpenBagUI"
    OPEN_PET = "IA_OpenPetUI"
    OPEN_TASK = "IA_OpenTaskUI"
    OPEN_MENU = "IA_OpenMenu"


class IMC:
    """场景 → 键绑定（从 IMC_*.json 提取）。

    **这是最重要的类**：同一个动作在不同场景绑不同键。
    """

    # IMC_PlayerAbilityNormal（陆地，大世界）
    # 来源：Input/Mappings/IMC_PlayerAbilityNormal.json
    LAND = {
        "jump":        ("SpaceBar", "Pressed"),
        "on_pet":      ("R", "Released"),      # ★ 松开才触发
        "on_pet_start":("R", "Pressed"),
        "perception":  ("R", "Pressed/Released"),
        "crouch":      ("C", "Pressed"),
        "seed":        ("C", "Pressed/Released"),
        "dash":        ("LeftShift|RightMouseButton", "Pressed/Released"),
        "walk_run":    ("LeftControl", "DoubleClick"),
        "unhand":      ("X", "Released"),
        "handhold":    ("NumPadOne", "Pressed"),
    }

    # IMC_PlayerAbilityOnPet（骑乘中）
    LAND_ON_PET = {
        "off_pet":     ("R", "Pressed"),
        "on_pet":      ("R", "Pressed"),
        "on_pet_start":("R", "Pressed"),
        "cancel_ride": ("X", "Pressed"),
        "pet_skill":   ("LeftShift|RightMouseButton", "Pressed/Released"),
        "shortcut":    ("SpaceBar", "Pressed"),      # 坐骑技能
        "second_main": ("SpaceBar", "Pressed"),      # 二段主技能
        "seed":        ("C", "Pressed/Released"),
        "off_temp_pet":("X", "Pressed"),
    }

    # IMC_PlayerAbilityWater（水中）—— 骑乘键变成 E！
    WATER = {
        "on_pet":      ("E", "Pressed"),             # ★ 水里用 E 不是 R
        "on_pet_start":("E", "Pressed"),
        "swim_dash":   ("LeftShift|RightMouseButton", "Pressed/Released"),
        "perception":  ("E", "Pressed/Released"),
    }

    # IMC_PlayerAbilityAir（空中）—— 也是 E
    AIR = {
        "on_pet":      ("E", "Pressed"),
        "on_pet_start":("E", "Pressed"),
        "shortcut":    ("SpaceBar", "Pressed"),
    }

    # IMC_PlayerAbilityClimb（攀爬）—— 也是 E
    CLIMB = {
        "on_pet":      ("E", "Pressed"),
        "climb_jump":  ("SpaceBar", "Pressed/Released"),
        "exit_climb":  ("Z", "Pressed"),
    }

    # IMC_MapUI（地图）
    MAP = {
        "close":       ("Escape", "Pressed"),
        "close_quick": ("M", "Pressed"),
        "scale_up":    ("MouseScrollUp", ""),
        "scale_down":  ("MouseScrollDown", ""),
        "cursor_confirm": ("Gamepad_FaceButton_Bottom", ""),   # A 键
        "cursor_fwd":  ("Gamepad_LeftY", ""),
        "cursor_right":("Gamepad_LeftX", ""),
        "move_up":     ("Up", "Pressed"),
        "move_down":   ("Down", "Pressed"),
        "move_left":   ("Left", "Pressed"),
        "move_right":  ("Right", "Pressed"),
    }

    # IMC_Battle（战斗）—— 来源：IMC_Battle.json 39 条
    BATTLE = {
        "skill":       ("R", "Pressed"),
        "catch":       ("W", "Pressed"),
        "bag":         ("Q", "Pressed"),
        "change_pet":  ("E", "Pressed"),
        "runaway":     ("Escape", "Pressed"),
        "more":        ("X", "Pressed"),
        "record":      ("Tab", "Pressed"),
        "item_1":      ("One", "Pressed"),
        "item_2":      ("Two", "Pressed"),
        "item_3":      ("Three", "Pressed"),
        "item_4":      ("Four", "Pressed"),
        "item_5":      ("Five", "Pressed"),
        "item_6":      ("Six", "Pressed"),
    }

    # IMC_MainUIDefault（主界面快捷键）
    MAIN_UI = {
        "open_map":    ("M", "Pressed"),
        "open_bag":    ("B", "Pressed"),
        "open_pet":    ("P", "Pressed"),
        "open_task":   ("J", "Pressed"),
        "open_handbook": ("F4", "Pressed"),
        "open_friend": ("O", "Pressed"),
        "open_guide":  ("H", "Pressed"),
        "open_magic":  ("F3", "Pressed"),
        "open_activity": ("F2", "Pressed"),
        "open_menu":   ("Escape", "Pressed"),
        "select_pet_1": ("One", "Pressed"),
        "select_pet_2": ("Two", "Pressed"),
        "select_pet_3": ("Three", "Pressed"),
        "select_pet_4": ("Four", "Pressed"),
        "select_pet_5": ("Five", "Pressed"),
        # 交互/采集（来源：IMC_MainUIDefault / IMC_GrassBadgeMain）
        "interact":    ("F", "Pressed"),          # IA_InteractionStart
        "interact_end":("F", "Pressed"),          # IA_InteractionEnd
        "interact_next": ("MouseScrollDown", ""), # 多目标切换
        "interact_prev": ("MouseScrollUp", ""),
    }

    # IMC_PlayerControll（移动）
    MOVE = {
        "forward":     ("W", ""),
        "backward":    ("S", ""),
        "left":        ("A", ""),
        "right":       ("D", ""),
        "show_cursor": ("LeftAlt", "Pressed"),
        "stick_move":  ("Gamepad_Left2D", ""),
        "stick_look":  ("Gamepad_Right2D", ""),
        "eject":       ("Gamepad_LeftThumbstick", "Pressed"),
    }

    # IMC_Dialogue（对话）
    DIALOGUE = {
        "next":        ("SpaceBar", "Pressed"),
        "option_1":    ("One", "Pressed"),
        "option_2":    ("Two", "Pressed"),
        "option_3":    ("Three", "Pressed"),
        "option_4":    ("Four", "Pressed"),
        "option_5":    ("Five", "Pressed"),
        "option_6":    ("Six", "Pressed"),
        "esc":         ("Escape", "Pressed"),
    }


class WeGamePad:
    """WeGame 手柄 → 键盘映射（D:\Portable\wegame-pad-analysis\mapping_full.txt）。

    虚拟手柄可用键（8765）：a b x y start back lb rb up down left right lthumb rthumb guide

    配合 IMC 使用：WeGame 把 手柄键 映射到 键盘键，游戏再按 IMC 把 键盘键 绑到 IA。
    """

    BIGWORLD = {
        "jump":      ("a", "South -> Space", "跳跃"),
        "interact":  ("x", "West -> F", "交互（对话/采集/拾取）"),
        "rbutton":   ("b", "East -> RButton", "右键"),
        "north":     ("y", "North -> R", "R 键 → IA_AbilitySlotOnPet（骑乘）"),
        "map":       ("start", "Start -> M", "打开地图"),
        "cancel":    ("back", "Back -> Escape", "取消/返回"),
        "rb":        ("rb", "RB -> V", "V 键"),
        "l3":        ("lthumb", "L3 -> G", "G 键"),
        "r3":        ("rthumb", "R3 -> C", "C 键（蹲/种子）"),
        "dpad_up":   ("up", "DPadUp -> cycle_prev", "切换精灵上一只"),
        "dpad_down": ("down", "DPadDown -> cycle_next", "切换精灵下一只"),
        "dpad_left": ("left", "DPadLeft -> Q", "Q 键"),
        "dpad_right":("right", "DPadRight -> E", "E 键"),
    }

    MAP = {
        "click":  ("a", "South -> LButton", "左键点击（虚拟光标确认）"),
        "close":  ("back", "East -> Escape", "关闭地图"),
    }

    BATTLE = {
        "click":   ("a", "South -> LButton", "左键点击"),
        "escape":  ("b", "East -> Escape", "Esc → IA_BattleRunAwayStart（逃跑）"),
        "space":   ("x", "West -> Space", "空格"),
        "confirm": ("back", "Back -> Enter", "Enter 确认"),
        "skill_1": ("up", "DPadUp -> 1", "技能1"),
        "skill_2": ("right", "DPadRight -> 2", "技能2"),
        "skill_3": ("down", "DPadDown -> 3", "技能3"),
        "skill_4": ("left", "DPadLeft -> 4", "技能4"),
    }


class RideKeys:
    """骑乘按键（**按环境不同**，这是最容易踩的坑）。

    来源：IMC_PlayerAbilityNormal / Water / Air / Climb
    """

    # 环境 → 骑乘键
    # 2026-12-08 修正键名错位: IMC 里是**键盘**映射(R/E),
    # 但 pad.press() 只认**手柄按钮名**(a/b/x/y/lb/rb/up/down/left/right/start/back/...)
    # 原代码 press("r")/press("e") 会抛 ValueError 被静默吞掉 -> "按了没反应"。
    BY_ENV = {
        "land":  "y",   # 原 "R"
        "water": "x",   # 原 "E"
        "air":   "x",   # 原 "E"
        "climb": "x",   # 原 "E"
    }

    # 原始键盘键名(IMC 权威), 供 keybd_event 路径使用
    BY_ENV_KEYBOARD = {
        "land": "R", "water": "E", "air": "E", "climb": "E",
    }

    # Trigger 类型（决定怎么按）
    TRIGGER = {
        "land":  "Released",   # ★ 陆地必须松开才触发，短按可能无效
        "water": "Pressed",
        "air":   "Pressed",
        "climb": "Pressed",
    }

    @staticmethod
    def key_for(move_mode):
        """按 moveMode 返回骑乘键与触发方式。"""
        if move_mode in (4, 11, 12, 13):
            return RideKeys.BY_ENV["water"], RideKeys.TRIGGER["water"]
        if move_mode in (6, 7, 8, 9):
            return RideKeys.BY_ENV["air"], RideKeys.TRIGGER["air"]
        if move_mode in (16, 17, 18, 19):
            return RideKeys.BY_ENV["climb"], RideKeys.TRIGGER["climb"]
        return RideKeys.BY_ENV["land"], RideKeys.TRIGGER["land"]


class Movement:
    """移动参数（实测）。来源：docs/GAME_MECHANICS.md 2026-12-04。"""

    DEADZONE = 24000
    MAG_FULL = 32767
    SPEED_CMS = 380.0
    SEG_MS = 400
    POS_WAIT_MS = 850

    @staticmethod
    def stick_from_heading(want_deg, heading_deg, mag=None):
        """世界方位 → 摇杆 (lx, ly)。实测：world = heading + theta。"""
        theta = want_deg - heading_deg
        while theta > 180:
            theta -= 360
        while theta < -180:
            theta += 360
        m = mag or Movement.MAG_FULL
        r = math.radians(theta)
        return int(m * math.sin(r)), int(-m * math.cos(r))


class MoveMode:
    """moveMode 映射（两套枚举）。"""

    WALK = 1
    SWIM = 4        # ★ 实测：SRAT_SWIM=4
    FLY = 6
    STATIC = 1
    MOVE = 2
    SPURT = 3
    FLY_UP = 6
    FLY_DOWN = 7
    FLY_GLIDING = 8
    FLY_STATIC = 9
    SWIM_A, SWIM_B, SWIM_C = 11, 12, 13
    CLIMB_A, CLIMB_B, CLIMB_C, CLIMB_D = 16, 17, 18, 19

    @staticmethod
    def is_swimming(mm):
        return mm in (4, 11, 12, 13)

    @staticmethod
    def is_flying(mm):
        return mm in (6, 7, 8, 9)

    @staticmethod
    def is_climbing(mm):
        return mm in (16, 17, 18, 19)


class Vitality:
    """体力（VITALITY_CONF + RIDE_BASIC_MOVEMENT）。"""

    MAX_DEFAULT = 1000
    RECOVER_PER_TICK = 20
    RECOVER_DELAY_S = 150
    DECAY_THRESHOLD_PCT = 25
    DECAY_PCT = 50
    COST_RUN = 20
    COST_SWIM = 17
    COST_FLY = 24

    @staticmethod
    def seconds_left(cur, cost_per_sec):
        return 1e9 if cost_per_sec <= 0 else cur / cost_per_sec

    @staticmethod
    def distance_left_m(cur, speed_cms, cost_per_sec):
        return Vitality.seconds_left(cur, cost_per_sec) * speed_cms / 100.0


class Throw:
    """快速丢球（无后摇）—— 实测参数与判定。

    ## 键位（大世界，来源 docs/AUDIT_PLAYBACK.md 23.4）
        丢球      RT -> LButton
        打断动画   B  -> RButton（= RightMouseButton = LeftShift 同一 IA）
                       骑乘时走 IA_PetRiddingSkillStart_OnPet
        选中球    DPadRight -> E

    ## 为什么必须按 B
    BP_ThrowBallBase_C:Start() 开头：
        if buffComp:HasBuff("ThrowBuff") then Base.Finish(self); return end
    ThrowBuff 没清 => 请求直接 return，连 0x0200 都不发。
    而不带 B 时 buff 要等动画自然播完（实测 BEGIN->END 中位 1000~1160ms），
    期间连发会被挡掉一半。B 在**球离手后**按下可打断动画、提前清 buff。

    ## 关键约束（2026-12-06 实测）
        球离手 ≈ RT 按下后 160~175ms
        B 按在离手之前 => 整发投掷被取消（BEGIN 都不产生）
        B 按在离手之后 => 打断后摇，进入下一发
    """

    # ── 时序（毫秒）──────────────────────────────────
    HOLD_MS   = 175    # RT 按住；须 >=160 否则被后续 B 取消
    GAP_MS    = 140    # RT 松手后到 B；实测 140~150 最稳
    DASH_MS   = 25     # B 按住
    CYCLE_MS  = 390    # 两次 RT 起点间隔；实测最优
    MIN_CYCLE = 380    # 硬下限，低于此丢包明显

    # ── 实测成功率对照 ──────────────────────────────
    RATE = {
        390: "8/8 x3 轮（最优）",
        370: "6/8 ~ 8/8（波动）",
        340: "6/8",
        320: "2/8 ~ 6/8（不可用）",
    }

    # 球离手时刻（判断 B 是否按早了）
    BALL_LEAVE_MS = 160

    @staticmethod
    def valid(hold=None, gap=None, cycle=None):
        """这套参数是否落在实测安全区。"""
        hold = Throw.HOLD_MS if hold is None else hold
        gap = Throw.GAP_MS if gap is None else gap
        cycle = Throw.CYCLE_MS if cycle is None else cycle
        problems = []
        if hold < Throw.BALL_LEAVE_MS:
            problems.append("hold %dms < 球离手 %dms：后面的 B 会取消整发投掷"
                            % (hold, Throw.BALL_LEAVE_MS))
        if cycle < Throw.MIN_CYCLE:
            problems.append("cycle %dms < 下限 %dms：ThrowBuff 未清，请求被 Start() 挡掉"
                            % (cycle, Throw.MIN_CYCLE))
        return (len(problems) == 0, problems)

    @staticmethod
    def sequence(hold=None, gap=None, dash=None):
        """返回要执行的动作序列（给执行器用）。"""
        hold = Throw.HOLD_MS if hold is None else hold
        gap = Throw.GAP_MS if gap is None else gap
        dash = Throw.DASH_MS if dash is None else dash
        return [
            ("trigger", "rt", hold),      # 丢球键按住
            ("sleep", gap),               # 等球离手
            ("press", "b", dash),         # 打断后摇
        ]

    @staticmethod
    def count_by(api_opcodes, opcode=512):
        """从 /api/debug/opcodes 的结果里取 0x0200 的 c2s 累计数。

        **不要用 grep 数 dump 文件。** dump 异步追加写，有延迟和丢失：
        同一轮 API 显示 +9/10，dump 显示 +0（2026-12-06 踩过）。
        """
        for row in api_opcodes or []:
            if row.get("opcode") == opcode:
                return row.get("c2s", 0)
        return None


class Knowledge:
    """知识库入口。"""

    def __init__(self):
        self.ia = InputAction()
        self.imc = IMC()
        self.pad = WeGamePad()
        self.ride = RideKeys()
        self.movement = Movement()
        self.movemode = MoveMode()
        self.vitality = Vitality()
        self.unverified = [
            ("骑乘实际效果", "已逆向出键位（陆地 R/Released，水空攀 E/Pressed），但未实测",
             "虚拟手柄 8765 服务当前未运行，恢复后验证"),
            ("传送选点", "开地图已通（scene=地图），虚拟光标机制已逆向", "需校准 u/v -> 屏幕像素"),
            ("采集交互实际效果", "键位已确认（F=IA_InteractionStart，滚轮切换目标），未实测",
             "虚拟手柄恢复后，在陆地采集点按 x(=F) 验证背包变化"),
            ("二连跳", "DoubleJumpCD 未标定", "需实测跳跃间隔"),
        ]

    def report(self):
        print("=" * 60)
        print("游戏知识库（来源：解包 IA_Lib/IMC_Lib/Mappings + WeGame 映射）")
        print("=" * 60)

        print()
        print("【骑乘按键 —— 按环境不同，最容易踩的坑】")
        for env, key in RideKeys.BY_ENV.items():
            print("  %-6s 按 %s（Trigger=%s）" % (env, key, RideKeys.TRIGGER[env]))

        print()
        print("【地图】")
        for k, (key, trig) in IMC.MAP.items():
            print("  %-16s %-24s %s" % (k, key, trig))

        print()
        print("【战斗】")
        for k, (key, trig) in IMC.BATTLE.items():
            print("  %-16s %-12s %s" % (k, key, trig))

        print()
        print("【主界面快捷键】")
        for k, (key, trig) in IMC.MAIN_UI.items():
            print("  %-16s %-10s %s" % (k, key, trig))

        print()
        print("【移动参数】死区 %d 推满 %d 速度 %.0fcm/s 单段 %dms" % (
            Movement.DEADZONE, Movement.MAG_FULL, Movement.SPEED_CMS, Movement.SEG_MS))

        print()
        print("【体力】max %d 回复 %d/次 延迟 %ds 低于 %d%% 减速 %d%%" % (
            Vitality.MAX_DEFAULT, Vitality.RECOVER_PER_TICK,
            Vitality.RECOVER_DELAY_S, Vitality.DECAY_THRESHOLD_PCT, Vitality.DECAY_PCT))

        print()
        print("【未验证】")
        for name, status, next_step in self.unverified:
            print("  [%s]" % name)
            print("     现状: %s" % status)
            print("     下一步: %s" % next_step)

    def ride_key(self, move_mode):
        """按当前状态给出骑乘键。"""
        return RideKeys.key_for(move_mode)
