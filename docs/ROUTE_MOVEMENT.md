# 跑图移动的正确用法（威胁感知）

> 2026-12-09。用户指正：「移动跑图我们之前有过长时间的全图巡检测试，
> 移动能力是完全没问题的，就是移动过程要开启威胁感知能力。」

## 关键：不要直接用 `move_to`

`move_to()` 只做「朝目标推杆 + 脱困」，**不带威胁规避和地形预判**。
直接用它会反复卡住（实测 31s 只走 20m，触发 2 次脱困）。

**正确入口是 `run_route.route.run_route()`**，它串了四层保护：

```
run_route(nodes)
  ├─ SafetyGuard        每步检查战斗/体力/地形
  ├─ step_toward()      单节点推进
  │    ├─ T.threats()      威胁检测 -> 侧移规避
  │    ├─ S.terrain_ahead() 前方 30m 预判 -> 不通就绕
  │    └─ M.move_step()     分段推杆（避免长请求阻塞转向）
  └─ auto_ride          长途(>300m) 自动召唤坐骑
```

## 用法

```python
from rkc_auto.run_route.route import run_route

nodes = [{"x": 419481, "y": 653344, "name": "wp54"}, ...]
run_route(nodes, max_nodes=5, auto_ride=True)
```

## 威胁感知模块 `run_route/threat.py`

```python
T.threats(radius, max_age_ms)   # 附近威胁列表
T.clear(radius)                 # 威胁是否清空
T.evade_side(target_angle)      # 算侧移方向（避开威胁）
T.path_clear(tx, ty, look_cm)   # 路径是否通畅
T.nearest_threat_dir()          # 最近威胁方位
```

`step_toward` 里的规避逻辑：

```python
ts = T.threats()
if ts:
    side = T.evade_side(want, ts)
    M.move_to(tx + cos(side)*1200, ty + sin(side)*1200, stop_dist=200)
    if T.clear(THREAT_CLEAR_RADIUS):
        break   # 清空后回主线
```

## 地形预判

```python
ta = S.terrain_ahead()      # 服务端算好的前方 30m 风险
if ta and ta.get("blocked"):
    for ang in DETOUR_ANGLES:   # (60, -60, 120, -120, 150, -150)
        ... 尝试绕行
```

## 踩过的坑

### 1. `move_to` 的 `p` 未赋值

```python
if _stall_ck % 3 == 0:
    _ss = CL.stall_state(p)   # p 在下面第 2 段才赋值 -> UnboundLocalError
```
已修：`p = p0` 提前到循环外。

### 2. `stall_state` 返回字段名

返回的是 `{"stalled", "ageMs", "hbMs", "moveMode", "evidence"}`，
**没有 `kind` 字段**。原代码读 `_ss["kind"]` 会 KeyError。已修。

### 3. `move_to` 返回 3 个值

`(位移cm, 最终距离cm, 是否中断)`，不是 2 个。

## 巡逻能力参考

长时间全图巡检用的是另一套（`nav/patrol.py`、`nav/cover.py`、`nav/sweep.py`），
覆盖算法与移动分离。跑图挖矿用 `run_route` 就够。