# RainCough DDoS 126 方法生产部署记录

授权：用户明确发送「部署」。
日期：2026-12-27（Asia/Shanghai）。
结果：生产面板与远程 RainAI Node 已升级并通过真实任务验收；未创建 Git commit/push。

## 1. 最终生产包

```text
dist-build/raincough-1.0.4-ddos-126-20261227-205123.tar.gz
size=5,799,014 bytes
archive_sha256=77adbba4edb7cd85f1b90bf5fb0901aaf66dd2a6ba2877138fabd8f723d9cec2
```

最终生产二进制与节点脚本：

```text
/opt/raincough/raincough
size=14,213,282 bytes
sha256=e8b39c1eb957379cd0df7781e9abd7175e749e2fbf59d263911aa6f6e419ea44

/opt/raincough/node_ddos_agent.py
size=146,229 bytes
sha256=6ebaa9a19aaa6cb93953d354178fa4b43e0a8e0fef1e7368145c8ef5b975a875
```

前端：

```text
index-Bee3NfzH.js
index-ByBjrZn_.css
```

已验证生产 JS 包含「DDoS 压力测试台」，新任务控制台已随包上线。

## 2. 打包修正说明

首次上传的 `raincough-1.0.4-ddos-126-dev-20261227-204214.tar.gz`（SHA-256 `6e4f...`）开发打包时，磁盘随包 Python 脚本早于压力修复；随后重建的 Go 二进制已经内嵌修正后的模块，但旧归档内磁盘文件未刷新。最终重新生成 `20261227-205123` 包：

- 二进制哈希与重建前一致：`e8b39c...`
- 归档内磁盘 Python 与二进制内嵌版本一致：`6ebaa9...`
- 最终生产以 `77adbb...` 归档重新部署，面板磁盘脚本哈希与远程节点一致
- 旧 `20261227-204214` 包与初始归档仅作为历史开发包，不是最终发布包

## 3. 生产面板（192.168.2.200，SSH alias 1）

### 3.1 部署前

- 服务 active，MainPID 100418，旧二进制119方法版
- 旧二进制 SHA-256 `2e65884c3c8bdb1b035213b34e3b0703c24c2de413ebdafc06f3ed5c3e4d0e7f`
- nodes.json：本地119/119，远程119/119

### 3.2 部署与回滚点

首次升级归档最终校验值 `77ad...`：

- 时间戳：`1798375784`
- 旧119版二进制备份：`/opt/raincough/raincough.bak.ddos126.1798375784`
- 旧前端备份：`/opt/raincough/public.bak.ddos126.1798375784`
- 升级前 nodes.json：`/opt/raincough/data/nodes.json.bak.ddos126.1798375784`
- VERSION 备份：`/opt/raincough/VERSION.bak.ddos126.1798375784`
- unit 备份：`/opt/raincough/raincough.service.bak.ddos126.1798375784`
- 清单：`/opt/raincough/DEPLOY-DDOS-126-1798375784.txt`

为使面板随包磁盘脚本与远程/内嵌版本严格一致，使用最终归档 `77ad...` 二次覆盖部署：

- 时间戳：`1798375901`
- 此备份是126版二进制/前端，不是旧119版
- `/opt/raincough/raincough.bak.ddos126.1798375901`
- `/opt/raincough/public.bak.ddos126.1798375901`
- `/opt/raincough/data/nodes.json.bak.ddos126.1798375901`
- `/opt/raincough/VERSION.bak.ddos126.1798375901`
- `/opt/raincough/raincough.service.bak.ddos126.1798375901`
- 清单：`/opt/raincough/DEPLOY-DDOS-126-1798375901.txt`

最终状态：

- `raincough.service` active，MainPID 110579，启动 2026-12-27 20:51:42 CST
- systemd 四个开关保持 RAW/SPOOF/L2/RESOURCE=1
- 二进制 SHA `e8b39c...`，磁盘 Python SHA `6ebaa9...`
- 内嵌前端 `index-Bee3NfzH.js` / `index-ByBjrZn_.css`
- `/api/ddos/methods` 聚合代码已部署；单元测试验证远程 Python 专属方法出现在并集目录

### 3.3 本地面板节点验收

```text
methods=125
method_specs=125
unavailable_methods=1（tls_renegotiation_flood：Go crypto/tls 不支持客户端主动重协商）
grpc=true
tls_renegotiation=false
raw_socket=true can_spoof_source=true l2_access=true resource=true http3=true
```

真实生产 loopback 任务（1s，约20PPS）：

| 方法 | 结果 |
|---|---|
| `http_get` | Sent19 OK19 Err0 |
| `tcp_synack_flood` | Sent19 OK19 Err0，19包/836字节 |
| `tcp_persist_flood` | Sent20 OK20 Err0，20包/820字节 |
| `ip_option_flood` | Sent20 OK20 Err0，20包/2640字节 |
| `land_attack` | Sent20 OK20 Err0，20包/800字节 |
| `ipsec_sa_exhaust` | Sent20 OK20 Err0，20包/7440字节，`connections_opened=1` |

## 4. 远程 RainAI Node（192.168.2.143，SSH alias 2）

### 4.1 升级

- 旧 current release：`/home/f/aiapp-node/releases/1798374320`（119方法版，保留用于回滚）
- 最终 current release：`/home/f/aiapp-node/releases/1798375797`
- `app/node_ddos.py` SHA-256 `6ebaa9a19aaa6cb93953d354178fa4b43e0a8e0fef1e7368145c8ef5b975a875`
- 新增备份：
  - `/home/f/aiapp-node/shared/rainai-node.service.bak.ddos126.1798375797`
  - `/home/f/aiapp-node/shared/rainai-node-dropin.bak.ddos126.1798375797`
- systemd drop-in 保持 `CAP_NET_RAW` ambient/bounding 与四个 DDoS 开关
- `rainai-node.service` active，MainPID 11940，启动 2026-12-27 12:49:58 UTC

### 4.2 能力验收

```text
methods=126
method_specs=126
unavailable_methods=0
grpc=true
tls_renegotiation=true
raw/spoof/L2/ipv6_raw/ipv6_raw_hdrincl/resource/quic/http3=true
```

新增 Schema 抽查：

- `tls_renegotiation_flood`：`tls.reneg_per_conn` 默认3
- `ipsec_sa_exhaust`：`ipsec.spi_range` 默认 `1-65535`

### 4.3 远程生产真实任务

均通过生产 `rainai-node` 的 `/node/v1/ddos/jobs`，仅向远程本机 loopback 发包，低速率：

| 方法 | 结果 |
|---|---|
| `http_get` | Sent20 OK20 Err0 |
| `tcp_synack_flood` | Sent20 OK20 Err0，20包/880字节 |
| `tcp_persist_flood` | Sent20 OK20 Err0，20包/820字节 |
| `ip_option_flood` | Sent20 OK20 Err0，20包/2640字节 |
| `land_attack` | Sent20 OK20 Err0，20包/800字节 |
| `ipsec_sa_exhaust` | Sent20 OK20 Err0，20包/7440字节 |
| `tls_renegotiation_flood` | 对真实 OpenSSL TLS1.2 server：2次执行均OK、Err0；`handshakes_started=6`, `handshakes_ok=6` |

`grpc_stream_flood` 生产节点声明 `grpc=true` 并通过候选阶段真实 HTTP/2 TLS 服务器互操作；本次生产低速率验收未单独启动 HTTP/2 gRPC 服务器。

## 5. nodes.json 元数据同步

- 远程升级后以真实 `/node/v1/ddos/capabilities` 和 `/node/v1/health` 响应更新生产 `nodes.json`
- 更新前备份：`/opt/raincough/data/nodes.json.bak.ddos126-remote-metadata.1798375808`
- 最终生产元数据：

```text
node_2a400ea9 online methods=126 specs=126 unavailable=0 grpc=true tls_renegotiation=true
local-panel   online methods=125 specs=125 unavailable=1 grpc=true tls_renegotiation=false
```

聚合控制台将展示远程 Python 节点支持的126方法；本地 Go 节点正确不声明 TLS 重协商方法。

## 6. 回滚

### 面板回到部署前119版

```text
cp -a /opt/raincough/raincough.bak.ddos126.1798375784 /opt/raincough/raincough
rm -rf /opt/raincough/public
mv /opt/raincough/public.bak.ddos126.1798375784 /opt/raincough/public
cp -a /opt/raincough/VERSION.bak.ddos126.1798375784 /opt/raincough/VERSION
cp -a /opt/raincough/data/nodes.json.bak.ddos126.1798375784 /opt/raincough/data/nodes.json
systemctl restart raincough
```

注意：`1798375901` 备份是126版本，仅用于回到二次覆盖前，不用于回滚119旧版。

### 远程节点回到119版

```text
ln -sfn /home/f/aiapp-node/releases/1798374320 /home/f/aiapp-node/current
# 如有必要恢复对应 unit/dropin 备份，然后 daemon-reload + restart rainai-node
```

仅回滚面板不会自动回滚远程节点和 nodes.json，需按上面对应恢复。

## 7. 清理

临时上传 archive、升级/验收脚本、TLS 测试证书与日志在完成后删除；生产备份、release、部署清单与发布包保留。
