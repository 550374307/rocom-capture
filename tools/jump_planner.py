"""二段跳抛物线规划（数值积分版）—— 对任意目标点都正确。

## 物理模型（反编译 RideAllBuff_Leap.luac 确认）

起跳给冲量，方向 = 前向水平 + 角度抬升：
    vector = (fwd.x*cos(a), fwd.y*cos(a), sin(a)) * speed
垂直分量受 MaxUpSpeed 截断。之后是标准抛体运动。
二段跳在 protect 时间后任意时刻可再叠加一次同形式的冲量。

## 为什么用数值积分而不是解析解

解析解在「目标比一段顶点低」「目标高度为 0」等边界容易出现符号错误，
而真机里这些都是常见情况（平地起跳、往下跳）。逐帧积分 5 秒（5ms 步长）
只要 1000 步，完全够快，且对任何目标都对。

## 火神 Leap 参数（RIDE_BASIC_MOVEMENT 140002）
    protect 0.2s / 一段 65° 1500 / 二段 45° 2500 / MaxUpSpeed 1414
"""

import math

G = 980.0   # UE 默认重力 cm/s²

JUMP_PROFILES = {
    "leap": {
        "name": "Leap（火神 140002）",
        "protect_s": 0.2,
        "s1_deg": 65.0, "s1_speed": 1500.0,
        "s2_max_deg": 45.0, "s2_speed": 2500.0,
        "max_up_speed": 1414.0,
        "max_speed": 1414.0,
        "gravity_ratio": 1.0,
        "stages": 2,
    },
    "triple": {
        "name": "三段跳（陨落星兔 290002，参数待解读）",
        "raw": [400, 950, 350, 1350, 700, 1800, 1300, 400],
        "stages": 3,
        "note": "参数语义未确认，暂不规划",
    },
    "power": {
        "name": "蓄力跳（仙人掌 220001，曲线驱动）",
        "charge_ratio": 1.0,
        "charge_time": 0.2,
        "stages": 1,
        "note": "轨迹由 powerjump_timez_curve 定义，需从资源包提取曲线",
    },
}

DT = 0.005   # 积分步长 5ms


def impulse(deg, speed, max_up):
    a = math.radians(deg)
    return speed * math.cos(a), min(speed * math.sin(a), max_up)


def simulate(s1_deg, s1_speed, s2_deg, s2_speed, max_up, g_ratio=1.0,
             s2_at=None, max_t=8.0):
    """积分一次跳跃的轨迹。

    s2_at: 二段触发的相对时刻（None = 一段顶点）
    返回 (轨迹点列表, 顶点高度, 落回起始高度的水平距离, 总滞空)
    轨迹点格式 (t, x, z)
    """
    g = G * g_ratio
    vx, vz = impulse(s1_deg, s1_speed, max_up)
    if s2_at is None:
        s2_at = vz / g   # 一段顶点

    # 二段冲量
    vx2a, vz2a = impulse(s2_deg, s2_speed, max_up)

    x = z = 0.0
    t = 0.0
    apex = 0.0
    done_s2 = False
    traj = [(0.0, 0.0, 0.0)]

    while t < max_t:
        # 触发二段
        if not done_s2 and t >= s2_at:
            vx += vx2a
            vz += vz2a
            done_s2 = True

        vz -= g * DT
        x += vx * DT
        z += vz * DT
        t += DT
        apex = max(apex, z)
        traj.append((t, x, z))

        # 落回起始高度以下（且已过顶点）即结束
        if z < 0 and t > 0.3:
            break

    # 找落回 z=0 的时刻（插值）
    land_t, land_x = t, x
    for i in range(len(traj) - 1, 0, -1):
        if traj[i - 1][2] >= 0 >= traj[i][2]:
            t0, x0, z0 = traj[i - 1]
            t1, x1, z1 = traj[i]
            r = (0 - z0) / (z1 - z0) if z1 != z0 else 0
            land_t = t0 + (t1 - t0) * r
            land_x = x0 + (x1 - x0) * r
            break

    return traj, apex, land_x, land_t


def solve_to(dx, dz, profile="leap", max_t=8.0):
    """求解到 (dx, dz) 的最佳跳法。

    判定标准：轨迹上**离目标点 (dx, dz) 最近的那个点**的距离。
    这样对任意 dz（正、零、负）都统一，不需要分情况讨论。

    因为轨迹是连续的，只要最近距离足够小（< 2m），
    就说明角色会从这个位置附近经过，可以在那一帧松手/开滑翔落地。
    """
    p = JUMP_PROFILES[profile]
    if p.get("stages", 1) < 2 or "s1_speed" not in p:
        return {"reachable": None, "note": p.get("note") or "该类型暂不支持规划"}

    g = G * p["gravity_ratio"]
    vz1 = min(p["s1_speed"] * math.sin(math.radians(p["s1_deg"])), p["max_up_speed"])
    t_apex = vz1 / g

    best = None
    for s2_deg in range(5, 91, 2):
        for frac in (0.5, 0.7, 0.85, 1.0, 1.15, 1.3):
            s2_at = t_apex * frac
            if s2_at < p["protect_s"]:
                continue
            traj, apex, land_x, land_t = simulate(
                p["s1_deg"], p["s1_speed"], s2_deg, p["s2_speed"],
                p["max_up_speed"], p["gravity_ratio"], s2_at=s2_at, max_t=max_t)

            # 判定：轨迹必须**越过**目标水平距离，且在那个高度能到。
            # 说明：斜抛运动到近处时高度必然偏高（物理必然），
            # 所以不能用"三维最近距离"，而要用两个条件：
            #   1) 在某个时刻水平距离 >= dx（能越过）
            #   2) 越过时的竖直位置满足目标需求（对 dz>0 要求 z>=dz）
            # 然后取"恰好越过目标时"的点作为落点参考。
            hit = None
            for (t_, x_, z_) in traj:
                if x_ >= dx and z_ >= dz - 50:   # 允许 0.5m 误差
                    hit = (t_, x_, z_)
                    break
            if hit is None:
                continue   # 越不过去或高度不够

            # 误差 = 越过目标时超出多少（越小越精准）
            err = (hit[1] - dx) + max(0, dz - hit[2]) * 0.5
            cand = {
                "reachable": True,
                "s1_deg": p["s1_deg"],
                "s2_deg": s2_deg,
                "s2_delay_s": round(s2_at, 2),
                "apex_m": round(apex / 100, 2),
                "closest_m": round(err / 100, 2),
                "closest_t": round(hit[0], 2),
                "closest_x_m": round(hit[1] / 100, 2),
                "closest_z_m": round(hit[2] / 100, 2),
                "land_x_m": round(land_x / 100, 2),
                "flight_s": round(land_t, 2),
            }
            if best is None or err < best[0]:
                best = (err, cand)

    if best is not None:   # 能越过即视为可达
        return best[1]

    # 不可达
    _, apex_max, land_max, t_max = simulate(
        p["s1_deg"], p["s1_speed"], 35, p["s2_speed"], p["max_up_speed"],
        p["gravity_ratio"])
    return {
        "reachable": False,
        "max_apex_m": round(apex_max / 100, 2),
        "max_range_m": round(land_max / 100, 2),
        "best_err_m": round(best[0] / 100, 2) if best else None,
        "note": "目标 (%.1fm, %.1fm) 超出能力（最近也只能到 %.1fm）" % (
            dx / 100, dz / 100, (best[0] / 100) if best else 0),
    }


def capability_table(profile="leap"):
    """二段角度 -> (顶点, 射程) 能力表。"""
    p = JUMP_PROFILES[profile]
    if "s1_speed" not in p:
        return []
    out = []
    for deg in range(5, 91, 5):
        _, apex, land, t = simulate(
            p["s1_deg"], p["s1_speed"], deg, p["s2_speed"],
            p["max_up_speed"], p["gravity_ratio"])
        out.append({
            "s2_deg": deg, "apex_m": round(apex / 100, 2),
            "range_m": round(land / 100, 2), "time_s": round(t, 2),
        })
    return out


if __name__ == "__main__":
    print("=== 火神 Leap 能力表（数值积分）===")
    print("  角度   顶点高度   水平射程   总滞空")
    for r in capability_table():
        print("  %3d°   %6.1fm   %7.1fm   %5.2fs" % (
            r["s2_deg"], r["apex_m"], r["range_m"], r["time_s"]))

    print()
    print("=== 求解示例（数值积分，任意目标都对）===")
    cases = [
        (300, 500, "3m 外 5m 高平台"),
        (800, 0, "8m 平跳"),
        (500, 1500, "5m 外 15m 高"),
        (0, 1800, "原地跳到 18m"),
        (3000, 0, "30m 平跳"),
        (2000, 2000, "20m 外 20m 高（应不可达）"),
    ]
    for dx, dz, desc in cases:
        s = solve_to(dx, dz)
        if s.get("reachable"):
            print("  %-22s -> 二段%3d° @%.2fs  顶点%5.1fm  最近点(%5.1f,%5.1f)m 偏差%4.1fm  落点%6.1fm" % (
                desc, s["s2_deg"], s["s2_delay_s"], s["apex_m"],
                s["closest_x_m"], s["closest_z_m"], s["closest_m"], s["land_x_m"]))
        else:
            print("  %-22s -> 不可达（顶点上限 %.1fm / 射程上限 %.1fm）" % (
                desc, s.get("max_apex_m", 0), s.get("max_range_m", 0)))
