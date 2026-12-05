# 全量 pcap 存档与离线回放

抓包链路分成三个**互相独立**的服务,各跑各的,互不影响:

| 服务 | 职责 | 产出 |
| --- | --- | --- |
| `rocom-capture` | 实时解析 + Web 界面(生产在用) | `rocom.db`、`:4939` |
| `rocom-pcap` | tcpdump 全量落盘(原始证据) | `/opt/rocom/pcap/*.pcap00` |
| `rocom-keyarchive` | 每 5 分钟补密钥 sidecar + 索引 | `/opt/rocom/keys/` |

三者关系是「原料 / 成品」:`tcpdump 存档 → rocom-capture -pcap 回放 → 重新生成 rocom.db`。
所以解析逻辑改进后(比如新加背包页),可以直接拿历史 pcap 重跑补齐数据。

## 为什么存档必须独立

`rocom-capture` 自己会把会话密钥存进 `rocom.db.sessions.key`,但该表有
`SessionTTL = 24h`:`LoadKey` 只认 24 小时内更新过的行。而 pcap 是 tcpdump
独立抓的,两边没有关联键。结果是——

> 想回放三天前的抓包时,密钥早已被删,那份 pcap 永远解不出来。

所以 `cmd/pcapkey`(在 **rocom-parse** 仓库)直接从 pcap 自身提取密钥:TCP 重组 →
GCP 解帧 → 遇 `0x1002` ACK 就取 `header_extra[2:18]` 的 16 字节 AES-128 key。
产出与 pcap 同名的 `.keys.json` sidecar,可独立迁移、永不过期。

## 密钥归档要点

- **keys**:该 pcap 内**每一次**密钥协商(长连接重连换 key 时,老段仍要用旧 key 解)
- **activeAtStart**:该 pcap **开始时刻**仍生效的密钥。回放常从会话中途开始,
  此时文件里根本没有握手包 —— 实测 564 份抓包里只有 14 份含握手,其余 547 份
  全靠 `activeAtStart` 才能解密(此前这些的 `keys` 都是空数组)
- **hasHandshake**:标明该文件自身是否含握手,便于快速判断

实测规模:564 份 pcap(248MB) → 14 份含握手 → 45 次密钥协商 → 43 条唯一连接。

## 用法

```bash
# 1. 扫目录,增量补 sidecar
/opt/rocom/pcapkey -pcap /opt/rocom/pcap/

# 2. 汇总索引
/opt/rocom/pcapkey -merge -pcap /opt/rocom/pcap -out /opt/rocom/keys/global.json
/opt/rocom/pcapkey -pcap /opt/rocom/pcap -timeline /opt/rocom/keys/timeline.json

# 3. 回放(用 sidecar 解密,不依赖 rocom.db)
rocom-capture -keys /opt/rocom/keys/global.json \
  -pcap /opt/rocom/pcap/rocom-20261202-091648.pcap00 \
        /opt/rocom/pcap/rocom-20261202-092148.pcap00 ...
```

`-keys` 接受三种形态:**单个 sidecar** / **global.json** / **目录**。
给了 `-keys` 就完全绕开 `rocom.db` 的 24h TTL。

## connID 规范化(踩过的坑)

密钥 sidecar 的 `connId` 与解析引擎必须**完全一致**,否则密钥载入成功却查不到,
日志仍报「尚无会话密钥」。统一规则是 **`server|client`**(服务器端口 8195 那一侧在左):

```
36.155.236.215:8195|192.168.5.222:37020
```

判据是端口而不是方向:哪一侧的端口等于抓包端口,哪一侧就是服务器。

## 保留策略

`pcap-cleanup.timer` 每分钟检查 `/opt/rocom/pcap` 占用,超 20G 时按修改时间
从旧到新删,保证不塞满磁盘(当前 248MB / 32G 盘,余量充足)。

## 部署

```bash
sudo install -m755 scripts/pcapkey-archive.sh /opt/rocom/pcapkey-archive.sh
sudo install -m644 scripts/systemd/rocom-keyarchive.service /etc/systemd/system/
sudo install -m644 scripts/systemd/rocom-keyarchive.timer /etc/systemd/system/
sudo systemctl daemon-reload && sudo systemctl enable --now rocom-keyarchive.timer
```

`pcapkey` 二进制从 rocom-parse 构建:`go build -o /opt/rocom/pcapkey ./cmd/pcapkey`。
