"""游戏键位查询 —— 读 navdata/keybinding_resolved.json（逆向确认的权威表）。

## 数据来源

与 BUTTON_SETTING_CONF.json + NrcCustomKeyMapping.json 的 join 结果，
详见 docs/GAME_KEYMAPPING.md。

## 用法

    from rkc_auto.common import game_keys as GK
    GK.key_of("进入骑乘状态")   # -> ["R"]
    GK.action_name("R")         # -> ["进入骑乘状态；骑乘技能；对自己施法；旋转道具", ...]
    GK.KEYS["MOUNT"]            # -> "R"

## 注意

· 这是**游戏内的键**（键盘键），不是手柄键。
· 手柄键 -> 游戏键 的翻译在 wegame_map.py。
"""

import json
import os

_HERE = os.path.dirname(os.path.abspath(__file__))
_ROOT = os.path.abspath(os.path.join(_HERE, '..', '..'))
_PATH = os.path.join(_ROOT, 'navdata', 'keybinding_resolved.json')

_ROWS = None


def _load():
    global _ROWS
    if _ROWS is not None:
        return _ROWS
    try:
        with open(_PATH, encoding='utf-8') as f:
            _ROWS = json.load(f)
    except Exception:
        _ROWS = []
    return _ROWS


def rows():
    """全部动作行 [{id, sort, name, numList, keys}]。"""
    return _load()


def key_of(desc_substr):
    """按功能名（支持子串）查绑定键，返回去重后的键列表。"""
    out = []
    for r in _load():
        if desc_substr and desc_substr in (r.get('name') or ''):
            for k in r.get('keys') or []:
                if k not in out:
                    out.append(k)
    return out


def action_name(key):
    """反向查：这个键绑定了哪些功能。"""
    out = []
    for r in _load():
        if key in (r.get('keys') or []):
            n = r.get('name') or ''
            if n not in out:
                out.append(n)
    return out


def find_action(desc_substr):
    """按功能名找动作行。"""
    return [r for r in _load() if desc_substr in (r.get('name') or '')]


# ── 键名归一化 ────────────────────────────────────
# 游戏内部名与常见名有差异，比较时用这个归一化。
_ALIAS = {
    'Space': 'SpaceBar',
    'SpaceBar': 'SpaceBar',
    'LCtrl': 'LeftControl',
    'LeftControl': 'LeftControl',
    'LShift': 'LeftShift',
    'LeftShift': 'LeftShift',
    'Esc': 'Escape',
    'Escape': 'Escape',
}


def norm(key):
    """键名归一化，便于跨数据源比较。"""
    return _ALIAS.get(key, key)


# ── 常用语义常量（2026-12-08 确认）─────────────────────
# 这些都是**游戏内键盘键**，要用手柄触发需经 wegame_map 翻译。
KEYS = {
    'FORWARD':   'W',
    'BACKWARD':  'S',
    'LEFT':      'A',
    'RIGHT':     'D',
    'JUMP':      'SpaceBar',   # 动作6 跳跃/快捷骑乘
    'SPRINT':    'LeftShift',  # 动作7 冲刺/骑乘技能
    'WALK_TOGGLE': 'LeftControl',  # 动作8 切换行走跑步
    'INTERACT':  'F',          # 动作10 交互/拾取
    'UNMOUNT':   'X',          # 动作11 取消骑乘
    'BALL':      'E',          # 动作12 选择咕噜球
    'MAGIC':     'Q',          # 动作13 选择魔法
    'MOUNT':     'R',          # 动作14 进入骑乘状态
    'CROUCH':    'C',          # 动作15 下蹲
    'MENU':      'Escape',     # 动作23 菜单/退出
    'MAP':       'M',          # 动作26 地图
    'BAG':       'B',          # 动作29 背包
}