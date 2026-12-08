"""坐骑技能查询 —— **数据不可用，本模块故意拒绝返回结论**。

## 现状（2026-12-09）

三次逆向尝试全部未通过反向验证：

    尝试1 精确ID匹配   50 只   0/6 对上用户实测
    尝试2 type推断    186 只   1/6
    尝试3 最保守       50 只   0/6

根本原因: 假设 ALL_RIDE_PET.active_skill_list 是「坐骑技能」，
         但岚鸟(能飞)和名古龙(能悬停)都不在里面，该假设被反证。

详见 docs/RIDE_SKILLS.md。

## 为什么保留这个模块

而不是直接删掉，是为了让调用方拿到明确的「不可用」信号，
而不是 ImportError 或默默返回空列表。

## 要恢复功能需要做什么

1. 先确认坐骑技能的权威数据表（RIDE_SKILL_UI_CONF 已确认只是 UI 图标）
2. 或者改行为验证：骑上精灵按技能键，看 player_state 的位移变化
"""


class RideSkillDataUnavailable(RuntimeError):
    """坐骑技能数据未经验证，拒绝返回结论。"""


def _raise():
    raise RideSkillDataUnavailable(
        "坐骑技能数据未通过反向验证（用户实测 6 只精灵，0/6 正确）。\n"
        "详见 docs/RIDE_SKILLS.md。\n"
        "不要用它做自动化决策。需要可靠数据请改实测方案。"
    )


def sprint_pets():
    _raise()


def fly_pets():
    _raise()


def is_sprint(name_substr):
    _raise()


def find(name_substr):
    _raise()


def unverified_raw():
    """仅供排查：返回已标记不可靠的原始数据。不要用于决策。"""
    import json
    import os
    p = os.path.join(os.path.dirname(os.path.abspath(__file__)),
                     "..", "..", "navdata", "ride_skills_UNVERIFIED.json")
    try:
        return json.load(open(p, encoding="utf-8"))
    except Exception:
        return {}