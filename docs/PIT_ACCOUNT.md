
## 踩过的坑：`/api/mainpet` 不传 account 会返回别的账号

2026-12-09 实测，服务上同时有 4 个账号时：

```
GET /api/mainpet                 -> {"gid":377,  "slot":5}   <- UID:3620757 的
GET /api/mainpet?account=UID:436266821 -> {"gid":16946,"slot":0}   <- 当前在玩的
```

**不带 `account` 时服务端回退到「任意一个已知账号」**，不是当前在玩的那个。

后果：`switch_to_slot()` 一直读到错的槽位，表现成**「按键没生效」** ——
按了 24 次 `up` 都不动，看起来像焦点丢失或手柄失灵，实际是读错了账号。

**修复**：`switch_pet._acc()` 从未传参时自动读 `position().account`。
所有 `main_pet_*` / `switch_to_*` 现在都走它。

同类接口（`/api/teams`、`/api/script/gather_points`、`/api/script/throws`）
**都必须显式带 account**，否则 400 或返回错账号。