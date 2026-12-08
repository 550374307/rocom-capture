r"""WeGame 手柄映射 —— 本项目按键语义的唯一权威来源。

## 为什么必须有这个模块（2026-12-08 关键发现）

游戏自己的 IMC_*.json 是**键鼠布局**（上坐骑 = 键盘 R），
但游戏**没有启用原生手柄 SDK**（NRC-Win64-Shipping.exe 里 bEnableGamePadSDK=False），
实际生效的是 WeGame 的 pad_map_tool64.dll：它把 XInput 手柄翻译成键盘输入。

所以「按手柄哪个键 = 上坐骑」这个问题，答案不在游戏配置里，在 WeGame 里。

## 权威文件（两处，内容相同）

    1. 总开关（按 wegame_id 记录是否启用）
       D:\Software\WeGame\apps\Rail\Config\gamepad_setting.cfg
       -> enable_gamepad_mapping=true, active_device=xinput:0/Xbox, game_id=2002304

    2. 场景映射表（跟游戏安装目录走，不在 WeGame 下）
       E:\Games\洛克王国：世界(2002304)\rail_files\rail_gamepad_config\<wegame_id>\Xbox\config.toml
       -> 10 个 action_set / 117 个按钮 / 130 个激活器

## 重要提醒

config.toml 是 WeGame 从服务端下发的缓存，**直接改会被覆盖**。
要改映射应走 WeGame 界面「手柄助手 -> 手柄配置 -> 编辑」。
我们只读。

## 大世界映射（action_set "Xbox 大世界", trigger_scene=["BigWorld"]）

    手柄键(Xbox)  source     RegularPress   LongPress
    A            South      Space          -
    B            East       RButton        -
    X            West       F              WheelDown
    Y            North      R              X        <- 短按 Y = 上坐骑
    十字键上      DPadUp     cycle_prev     -
    十字键下      DPadDown   cycle_next     -
    十字键左      DPadLeft   Q              -
    十字键右      DPadRight  E              -
    LB           LT         -              radial_menu
    RB           RB         V              -
    RT           RT         LButton        -
    Start        Start      M              Tab
    Back         Back       Escape         -
    L3           L3         G              -
    R3           R3         C              -

    组合键: West->F9  North->F10  South->F11  East->F12

## 场景切换由 WeGame 自动识别

    trigger = "scene_recognition"，WeGame 调 PmtOnSceneNotify 上报当前场景，
    再选对应的 action_set。所以我们不用管场景切换，只管发对应按键。

## 命名对照

    Xbox 布局: A=South B=East X=West Y=North
    WeGame source 名: South/East/West/North/DPad*/LT/RT/LB/RB/Start/Back/L3/R3

## 与我们 pad 服务的对应

    pad 服务 BTN 键名 -> WeGame source
      a -> South   b -> East   x -> West   y -> North
      up -> DPadUp  down -> DPadDown  left -> DPadLeft  right -> DPadRight
      lb -> LT     rb -> RB
      start -> Start  back -> Back  lthumb -> L3  rthumb -> R3
      (lb/rb 双触发轴 = LT/RT)
"""


# ── 可执行映射表（2026-12-08 从 config.toml 实测提取）─────────────────

PADKEY_TO_SOURCE = {
    'a': 'South', 'b': 'East', 'x': 'West', 'y': 'North',
    'up': 'DPadUp', 'down': 'DPadDown', 'left': 'DPadLeft', 'right': 'DPadRight',
    # ★ 2026-12-08 修正: 大世界 action_set 的 source 列表里**没有 LB**。
    #   实测 source 全集: East West North South DPadUp/Down/Left/Right
    #                     RB LT RT Start Back L3 R3
    #   LT 是左扳机（长按呼出径向菜单），不是 LB。
    #   pad 服务的 lb/rb 是 XInput 肩键，这里没有对应的 WeGame source，
    #   所以不映射（保留 rb -> RB）。
    'rb': 'RB',
    'start': 'Start', 'back': 'Back',
    'lthumb': 'L3', 'rthumb': 'R3',
}

BIGWORLD = {
    'South':    {'RegularPress': 'Space'},
    'East':     {'RegularPress': 'RButton'},
    'West':     {'RegularPress': 'F', 'LongPress': 'WheelDown'},
    'North':    {'RegularPress': 'R', 'LongPress': 'X'},
    'DPadUp':   {'RegularPress': 'cycle_prev'},
    'DPadDown': {'RegularPress': 'cycle_next'},
    'DPadLeft': {'RegularPress': 'Q'},
    'DPadRight':{'RegularPress': 'E'},
    'RB':       {'RegularPress': 'V'},
    'LT':       {'LongPress': 'radial_menu'},
    'RT':       {'RegularPress': 'LButton'},
    'Start':    {'RegularPress': 'M', 'LongPress': 'Tab'},
    'Back':     {'RegularPress': 'Escape'},
    'L3':       {'RegularPress': 'G'},
    'R3':       {'RegularPress': 'C'},
}

CHORDED = {'West': 'F9', 'North': 'F10', 'South': 'F11', 'East': 'F12'}


# ── 语义常量（代码里用这些，别裸写键名）────────────────────
KEY_JUMP = 'a'         # South -> Space   跳跃
# 上坐骑 = 手柄 Y 短按。
#   游戏设置界面: R = 「进入骑乘状态；骑乘技能；对自己施法；旋转道具」
#                  X = 「取消骑乘/同行状态/攀爬/变形状态」
#   WeGame 映射:   North -> RegularPress -> R
#                  North -> LongPress    -> X
#   => 短按 Y = 上坐骑，长按 Y = 下坐骑。
# ★ 2026-12-08 曾误改为 rb（把游戏键误读成 V），已按设置界面截图纠正。
KEY_MOUNT = 'y'        # North -> R  短按 = 进入骑乘状态
KEY_UNMOUNT = 'y'      # North -> X  长按 = 取消骑乘
# ★ 坐骑技能（重要，2026-12-08 确认）
#   游戏 IA: IA_PetRiddingSkillStart_OnPet <- LeftShift / RightMouseButton
#   两条绑定等价。WeGame 把 East(B键) -> RButton，
#   所以按手柄 B 就能触发坐骑技能。
#   另: IA_AbilitySlotShortCut <- SpaceBar（空中/二段坐骑技能）
KEY_RIDING_SKILL = 'b'   # East -> RButton -> IA_PetRiddingSkillStart_OnPet
# ── 坐骑技能实测规律（用户逐个精灵验证，2026-12-08）──────────
#
#   Space   = 跳跃 / 飞行起飞（所有精灵通用）
#   LShift  = 主坐骑技能（具体技能取决于精灵种类）
#   鼠标右键 = 万能坐骑技能键（飞行/陆地/水行精灵都能触发）
#
# 实测样本:
#   岚鸟(飞行)   Space双击起飞 / LShift=飞行技能 / 右键=飞行技能(向上推力)
#   火神(陆地)   Space普通跳   / LShift=二段跳   / 右键=二段跳
#   蹦蹦花(陆地) Space普通跳   / LShift=二段跳   / 右键=二段跳
#   游蛇魔使(水陆) Space普通跳 / LShift=持续冲刺 / 右键=持续冲刺
#   迪莫(陆地)   Space普通跳   / LShift=精灵视野 / 右键=精灵视野
#   名古龙(飞行) Space普通跳   / LShift=悬停扣体力 / 右键=飞行  ← 例外！
#                ⚠ 名古龙右键是「飞行」，LShift 才是「悬停」，两者不同。
#                  因为 LShift(悬停) 没做手柄映射，右键走的是飞行主技能。
#                  已知缺口：悬停当前无法用手柄触发（影响不大，飞行够用）。
#
# 结论: 想稳定触发坐骑技能就按手柄 B（-> RButton -> 右键）。
# 注意: 陆地精灵的 LShift 不是冲刺而是二段跳/视野/悬浮，
#       只有游蛇魔使那类才是持续冲刺。所以「骑什么精灵」决定能否提速。
KEY_JUMP_OR_FLY = 'a'    # South -> Space  跳跃 / 飞行起飞

# 拾取/交互（West -> F），不是坐骑技能
KEY_INTERACT = 'x'       # West  -> F      交互/拾取
KEY_RIGHT_MOUSE = 'b'  # East  -> RButton
KEY_BAG = 'left'       # DPadLeft -> Q
KEY_ACTION = 'right'   # DPadRight -> E
KEY_SWITCH_PET_PREV = 'up'
KEY_SWITCH_PET_NEXT = 'down'
KEY_ESC = 'back'       # Back -> Escape（战斗逃跑 / 关面板）


def source_of(pad_key):
    return PADKEY_TO_SOURCE.get(str(pad_key).lower())


def bigworld_target(pad_key, press_type='RegularPress'):
    src = source_of(pad_key)
    if not src:
        return None
    return BIGWORLD.get(src, {}).get(press_type)


def describe(pad_key):
    src = source_of(pad_key)
    row = BIGWORLD.get(src or '', {})
    if not row:
        return '%s (无映射)' % pad_key
    parts = ['%s=%s' % (k[:3], v) for k, v in row.items()]
    if src in CHORDED:
        parts.append('组合=%s' % CHORDED[src])
    return '%s(%s) -> %s' % (pad_key, src, ' / '.join(parts))