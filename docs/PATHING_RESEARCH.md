# 自动寻路与拟人化移动：同类项目调研

> 2026-12-04。目标：给「抓包拿坐标 + 脚本驱动输入」这类自动化找可参考的寻路/跑图方案，
> 重点解决**走/跑/骑/飞/游切换生硬、不像真人**的问题。

---

## 一、最值得参考的项目：BetterGenshinImpact（BetterGI）

- 仓库：`babalae/better-genshin-impact`
- 定位：原神全自动日常（自动战斗、自动采集、自动跑图）
- **与本项目的根本差异**：它靠**小地图图像模板匹配**定位，我们靠**抓包读坐标**。
  我们更精确、不受画面影响；它更通用（不需要协议逆向），但误差大、受镜头/特效干扰。

### 1.1 核心模块结构（`GameTask/AutoPathing/`）

| 文件 | 大小 | 作用 |
|---|---|---|
| `PathExecutor.cs` | **61 KB / 1515 行** | 路径执行主循环（核心） |
| `SkillBoostHelper.cs` | 91 KB | 赶路技能调度 |
| `TrapEscaper.cs` | 8 KB | 卡死脱困 |
| `PathRecorder.cs` | 8 KB | 路径录制（人工走一遍存点） |
| `Navigation.cs` / `NavigationInstance.cs` | 2.7 / 3.6 KB | 定位（小地图匹配） |
| `CameraRotateTask.cs` | 2.9 KB | 平滑转向 |
| `Handler/` | 19 个文件 | 每个「动作」一个处理器（采矿/采集/停止飞行…）|

### 1.2 移动模式是**枚举化的路径点属性**（关键设计）

```csharp
MoveModeEnum: walk(步行) / run(奔跑) / dash(持续冲刺) /
              climb(攀爬) / fly(飞行) / jump(跳跃) / swim(游泳)
```

**每个路径点自带 `MoveMode`**，执行器按它切换操作方式。
这解决了「什么时候该游、该飞、该爬」的问题——不是运行时猜，而是**路径数据里就标好了**。

> 对我们：现在 `areas.json` 只有二维可行走区域，缺这一层。
> 应该给每个路径点加 `mode` 字段（walk/run/ride/swim/fly/climb）。

---

## 二、MoveTo 主循环：6 个值得抄的技巧

源码 `PathExecutor.cs` L816 起。

### 技巧 1：偏角大且持续 → **松 W 站定转向**

```csharp
if (Math.Abs(diff) > 5) {
    consecutiveRotationCountBeyondAngle++;
    if (beyondAngleStartTime == DateTime.MinValue) beyondAngleStartTime = DateTime.UtcNow;
}
// 连续偏角>5°持续超过2秒（且至少3帧）-> 松W，站定转完再按
if (consecutiveRotationCountBeyondAngle >= 3
    && (DateTime.UtcNow - beyondAngleStartTime).TotalSeconds > 2) {
    InputHub.SimulateAction(MoveForward, KeyUp);
    await WaitUntilRotatedTo(targetOrientation, 2);
    InputHub.SimulateAction(MoveForward, KeyDown);
}
```

**为什么重要**：边走边转在多数 3D 游戏里转向很慢（角色要先转身体），
一直按 W 会导致「绕大圈」。真人会**停下来转身**。

> 我们现在的 `mover2.py` 是纯位置闭环：每 400ms 重算 `theta` 重推摇杆。
> 摇杆本身没有「站定转向」概念，所以表现是滑行式修正——**这正是「死板」的来源之一**。

### 技巧 2：起步 2 秒 / 5 帧内**不纠偏**

```csharp
if ((DateTime.UtcNow - moveToStartTime).TotalSeconds > 2 && num >= 5) {
    // 才启用旋转纠正
}
```

**为什么**：刚起步时加速度未建立、角色还在转身动画里，此时纠偏会来回抖。

> 我们每段都立刻纠偏 → 起步抖动。

### 技巧 3：分级比例转向（`CameraRotateTask.RotateToApproach`）

```csharp
double controlRatio = 1;
if (Math.Abs(diff) > 90)      controlRatio = 4;
else if (Math.Abs(diff) > 30) controlRatio = 3;
else if (Math.Abs(diff) > 5)  controlRatio = 2;

Mouse.MoveMouseBy((int)Math.Round(-controlRatio * diff * _dpi), 0);
```

**偏角越大转越快，接近目标时收敛**——这是人手的自然行为（快速甩视角 + 微调）。
不是「一次性精确对准」。

> 我们是 `mag = 32767` 恒定推满。要么不动要么全速，没有「微调」档。

### 技巧 4：卡死检测用**8 点位移累积**

```csharp
prevPositions.Add(position);
if (prevPositions.Count > 8) {
    var delta = prevPositions[^1] - prevPositions[^8];
    if (Math.Abs(delta.X) + Math.Abs(delta.Y) < 3) {  // 8 次采样位移<3
        _inTrap++;
        if (_inTrap > 2) throw new RetryException("3次卡死，重试路线");
        await _trapEscaper.RotateAndMove();
        await _trapEscaper.MoveTo(waypoint);
    }
}
```

**用采样窗口而不是瞬时速度**判断卡住，避免误判。

### 技巧 5：脱困带**随机角度**（拟人化）

```csharp
private void IncreaseRandomAngle() { _randomAngle += _random.Next(30, 45); }
private void ReduceRandomAngle()  { _randomAngle += _random.Next(-45, -30); }
```

脱困时随机左右偏 30-45°，累计成随机游走。
**这是全项目里唯一明确的「拟人化」代码**——真人卡住会乱按方向。

### 技巧 6：距离分段处理

```csharp
if (distance < 4)  break;                    // 到达
if (distance > 500) { /* 重试/重置到上个正确点 */ }
```

`MoveCloseTo`（L1147）是**另一套逻辑**：目标 2 单位内，
**60ms 小碎步 + 20ms 间隔**，最多 25 步。

```csharp
InputHub.SimulateAction(MoveForward, KeyDown);
Thread.Sleep(60);
InputHub.SimulateAction(MoveForward, KeyUp);
await _runtime.Delay(20, ct);
```

**远距离用持续按住，近距离用小碎步**——两套节奏。
> 我们全程同一套 400ms 段长。

---

## 三、拟人化移动的理论基础：Steering Behaviors

Craig Reynolds 1999 GDC 论文《Steering Behaviors For Autonomous Characters》
（https://www.red3d.com/cwr/steer/gdc99/ ，被引 2314 次）。

核心思想：**用简单力的叠加产生生命感**，而不是直接设位置/速度。

### 与本项目最相关的三条

| 行为 | 做法 | 对我们的意义 |
|---|---|---|
| **Seek**（追寻） | 朝目标产生一个速度向量 | 基础移动 |
| **Arrive**（到达） | seek 的变体：**接近目标时按距离减速**，进入「减速半径」后力逐渐减为零 | **直接解决「到点急停」** |
| **Wander**（游荡） | 每帧给朝向加一个小的随机扰动 | 解决「直线太完美」 |

`Arrive` 的关键：
```
if (distance < slowingRadius) {
    desiredSpeed = maxSpeed * (distance / slowingRadius)
} else {
    desiredSpeed = maxSpeed
}
steering = desiredVelocity - currentVelocity
```

**减速半径**是核心参数——远全速、近渐慢、到点停。

> 我们现在是「到点就断」，所以停得生硬。

### 其他可叠加的

- **Pursuit / Evade**：追/逃移动中的目标 → 追野生精灵时有用
- **Obstacle Avoidance**：前方探测 + 侧向偏移 → 我们完全没有
- **Path Following**：沿路径点走时用「投影到路径段 + 前视点」而不是直奔下一个点
  → 解决「拐角切内道」的僵硬感

---

## 四、其他项目（参考价值较低）

| 项目 | 说明 |
|---|---|
| `hsr-assistant/hsr-assistant-driver` | 崩铁驱动层，主要是内存读取 + 输入封装，**寻路很简单**（崩铁地图是节点式，无需自由寻路） |
| `akasakaid/gs-honkai-star-rail` | 同上，崩铁自动化集合 |
| `srvcti/honkai-star-rail-enhanced-automation` | 崩铁增强自动化 |
| `shuangying0001-beep/human-like-automation` | RPA 拟人鼠标轨迹（贝塞尔曲线），**只对鼠标**，没有游戏移动语义 |

**崩铁不可参考**：它是箱庭/节点式地图，走的是「点 A → 点 B 自动寻路」，
玩家只控制「去哪」，不控制「怎么走」。我们的游戏是自由移动，难度完全不同。

**原神可参考**：自由移动 + 攀爬/游泳/飞行，和我们最接近。

---

## 五、我们的差距清单（按性价比排序）

### P0：立刻能改善「死板」的三件事

1. **摇杆幅度分级**（对应技巧 3）
   现在是 `0 或 32767`。改成按偏角分级：
   ```python
   def mag_for(angle_diff):
       a = abs(angle_diff)
       if a > 90: return 32767
       if a > 30: return 24000
       if a > 10: return 14000
       return 8000      # 微调
   ```
   偏角小时轻推，接近目标时自然减速。

2. **Arrive：到点前减速**（对应 Steering Arrive）
   ```python
   SLOW_RADIUS = 300   # 3 米内开始减速
   if dist < SLOW_RADIUS:
       mag = int(MAG_FULL * dist / SLOW_RADIUS)
       mag = max(mag, 6000)
   ```
   现在是 `dist < 100` 就断，且全程满推 → 冲过再拉回。

3. **起步 300ms 不纠偏**（对应技巧 2）
   ```python
   if elapsed_since_segment_start < 0.3:
       return  # 用上一段的摇杆值，不重算
   ```

### P1：结构性改进

4. **路径点带 `mode` 字段**（walk/run/ride/swim/fly/climb）
   照抄 BetterGI 的 `MoveModeEnum`。这样「这里该游过去」是数据决定的，
   不是运行时靠 `moveMode` 反推。

5. **两套节奏**：远距离 `SEG_MS=400` 持续推；进入 2 米内切「小碎步」
   （`press 60ms → release 20ms` 循环，最多 25 次）。

6. **卡死用 8 点窗口**而不是瞬时速度：
   ```python
   self._hist.append((x, y))
   if len(self._hist) > 8:
       dx = self._hist[-1][0] - self._hist[-8][0]
       dy = self._hist[-1][1] - self._hist[-8][1]
       if abs(dx) + abs(dy) < 30:   # 厘米
           self._trap += 1
   ```

7. **脱困带随机角度**（照抄 `_random.Next(30, 45)`）：
   卡住时随机偏 30-45° 走一小段，累计随机游走。

### P2：需要额外数据

8. **Obstacle Avoidance**：需要前方遮挡信息。
   我们现在只有 `areas.json`（可行走区域），可以做「射线检测路径段是否穿墙」，
   但拿不到动态障碍（野怪/其他玩家）。

9. **Wander 扰动**：给目标点加 ±0.3m 的随机偏移，避免每次都走同一条数学直线。

10. **Path Following（前视点）**：
    不要直奔「下一个路径点」，而是沿路径投影 + 前视 1.5m 的点。
    解决拐角切内道。

---

## 六、结论

1. **原神类项目（BetterGI）是唯一真正可参考的**——自由移动 + 攀爬游泳飞行，与本项目同构。
2. **崩铁类不可参考**——节点式地图，玩家不控制「怎么走」。
3. **「死板」的三个直接原因**：
   - 摇杆只有 0/满推 两档，没有微调
   - 到点才停，没有减速过程（缺 Arrive）
   - 每段立刻纠偏，起步在抖
4. **拟人化不是玄学**：Steering Behaviors 的 Arrive + Wander + 分级转向，
   加上 BetterGI 的「站定转向」「随机脱困」，就是全部可落地的部分。
5. **我们的优势**：抓包坐标是**精确真值**，不需要图像匹配，
   所以可以把精力全放在「怎么走得自然」上——BetterGI 要花一大半代码在定位上。
