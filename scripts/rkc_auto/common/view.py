"""视角控制 —— 设备层。

权威来源(源码逆向 + 实测 2026-12-06):
  IMC_MainUIDefault: IA_Turn=MouseX, IA_LookUp=MouseY, IA_LookAt=Gamepad_Right2D
  WeGame 大世界: right_stick=Mouse(sens=0.2) -> 映射出的鼠标X增量就是 IA_Turn
  => **右摇杆在大世界就是转视角**(与纯鼠标场景的「移光标」是同一通道)。

实测标定:
  右摇杆满推(32000): 101 度/秒 (rx>0 右转, rx<0 左转)
  右摇杆半推(16000): 21 度/秒 (近似线性)
  方向键 left/right = A/D = **侧移**, 不是转视角。

前提: **不能有 UI 面板开着**。长按选球键(DPadRight=E)会弹出球列表面板,
游戏切到纯鼠标场景, 视角就转不动了(右摇杆变成移鼠标)。
所以转向前要确保没有面板打开。

camYaw 只随 0x0133 移动包上报, 静止时读数是旧值 ——
判断输入是否生效要看 ageMs 是否刷新, 不能只看 camYaw。
"""

import time

from . import (TURN_RATE, CAM_YAW_OFFSET, real_heading, cam_for_direction,
                 position, TURN_KEY_LEFT, TURN_KEY_RIGHT)
from . import pad


def heading():
    """当前真实朝向(度)。"""
    return real_heading(position().get("camYaw") or 0)


def moving_fresh(max_age_ms=2000):
    """位置包是否在刷新(说明输入有效果)。"""
    age = position().get("ageMs")
    if age is None:
        return False
    return age <= max_age_ms


def turn(delta_deg, max_ms=1500):
    """转视角 delta_deg 度(正=右)。用右摇杆。

    必须在移动中调用(静止时客户端不发包, 视角不动)。
    """
    if abs(delta_deg) < 1:
        return False
    rx = 32000 if delta_deg > 0 else -32000
    ms = int(min(max_ms, max(60, abs(delta_deg) / TURN_RATE * 1000)))
    pad.rstick(rx=rx, ry=0, ms=ms)
    time.sleep(ms / 1000.0 + 0.08)
    return True


def turn_to(world_angle, max_tries=6):
    """把真实朝向转到 world_angle(站定无效, 需带移动)。返回剩余误差。"""
    for _ in range(max_tries):
        cam = position().get("camYaw") or 0
        err = ((world_angle - real_heading(cam) + 180) % 360) - 180
        if abs(err) <= 3:
            return err
        turn(err)
    cam = position().get("camYaw") or 0
    return ((world_angle - real_heading(cam) + 180) % 360) - 180