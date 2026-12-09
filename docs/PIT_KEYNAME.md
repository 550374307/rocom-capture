# 踩坑：键盘键名 vs 手柄键名

2026-12-09。`nav/ride.py` 里 `KEY_R = "r"` / `KEY_X = "x"` 写的是**键盘键名**，
但虚拟手柄服务的 `/pad/press` **只接受手柄键名**。

## 直接后果

```bash
$ curl -X POST http://127.0.0.1:8765/pad/press -d '{"keys":"r","ms":50}'
{"error":"未知按键: ['r']",
 "available":["a","b","back","down","guide","lb","left","lthumb",
              "rb","right","rthumb","start","up","x","y"]}
```

**发 "r" 直接被拒**。但 `ensure_ride()` 只检查返回值里有没有 `err`，
光看 `riding` 最终为 False，日志只显示「召唤后仍未骑乘」——
**看起来像是游戏没响应，实际是按键名根本发不出去**。

这个坑让 6 只精灵的乘骑实测全部失败，排查绕了很久。

## 正确映射

手柄端只有 `y`，两个动作靠**按住时长**区分（`GAME_KEYMAPPING.md:132`）：

```
North(Y) 单击 -> 键盘 R -> 乘骑   (120ms)
North(Y) 长按 -> 键盘 X -> 取消   (450ms)
```

所以：

```python
KEY_R = "y"    # 乘骑：短按 120ms
KEY_X = "y"    # 取消：长按 450ms（原代码只按 120ms，会被当成乘骑）
```

## 手柄服务接受的完整键名

```
a  b  x  y  up  down  left  right
lb  rb  start  back  guide  lthumb  rthumb
```

**没有 `r` `x`(键盘) `q` `e` `f` 之类** —— 那些是键盘键，
需要通过 WeGame 映射间接生效，不能直接发给手柄服务。

## 排查这类问题的方法

```bash
# 探针：拿 available 列表
curl -X POST http://127.0.0.1:8765/pad/press \
  -H "Content-Type: application/json" \
  -d '{"keys":"__invalid__","ms":10}'
```

报错响应里带 `available` 数组，是判断键名是否合法的权威依据。