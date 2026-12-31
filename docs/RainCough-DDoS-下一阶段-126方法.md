# RainCough DDoS 下一阶段开发记录（126 方法）

> 状态：开发、隔离测试、生产部署与真实任务验收均已完成，随正式更新 **v1.0.5** 发布。
> 最终生产：远程 Python 节点声明并可用126项方法；面板本地 Go 节点声明125项；`tls_renegotiation_flood` 仅在具备 pyOpenSSL 的 Python 节点声明。

## 1. 新增方法

本阶段按剩余方案目录补齐：

```text
grpc_stream_flood
tls_renegotiation_flood
tcp_synack_flood
tcp_persist_flood
ip_option_flood
land_attack
ipsec_sa_exhaust
```

方案原始123个ID中唯一未注册的 `cdp_lldp_flood` 已有等价拆分实现：

- `lldp_flood`
- `cdp_flood`

因此方案方法语义覆盖完整；当前开发注册表126项包含既有扩展方法及新增7项。

## 2. 方法实现

### 2.1 `grpc_stream_flood`

- 分类 application，target url，unit streams，requires grpc/http2/tls
- 不依赖外部 gRPC 库，直接通过 HTTP/2 帧实现：
  - 固定 HPACK 静态索引 `:method POST`、`:scheme https`
  - HPACK 字面量编码 `:path`、`:authority`、`content-type: application/grpc`、`te: trailers`
  - 多字节 HPACK 长度编码，支持大 metadata
  - 每流先发 HEADERS(END_HEADERS)，再发 DATA(END_STREAM)，DATA 为5字节合法空 gRPC 消息帧：压缩标志0 + 4字节长度0
  - 支持 `grpc.streams`（1..200，默认20）、`grpc.metadata_size`（0..4096，默认256）、`grpc.method`（默认 `/rain.Test/Flood`）
  - `x-rc-grpc-metadata` 填充指定长度 metadata，用于 metadata 解析压力
  - 连接关闭前等待50ms，让对端消费请求 DATA 帧
- Go 实现位于 `internal/ddos/http2.go`，并入 `runHTTP2`
- Python 实现位于 `node_ddos_agent.py`，并入 `_h2_run`
- Go 能力 `GRPC=true`；Python caps `grpc=true`

### 2.2 `tcp_synack_flood`

- 构造真实 IPv4+TCP SYN-ACK 段（flags `0x12`）
- TCP options 含 MSS kind2 len4 value，Data Offset 正确
- 随机源端口、随机 seq/ack、可配 window/mss/ttl/source
- 完整 IPv4/TCP checksum

### 2.3 `tcp_persist_flood`

- Zero-window probe 风格 TCP 段：
  - flags ACK+PSH `0x18`
  - window 默认0
  - 默认携带1字节数据，可配 `tcp.payload_size`
  - `tcp.persist_interval_ms` 可设每 worker 额外间隔，支持停止事件
- 完整 IPv4/TCP checksum

### 2.4 `ip_option_flood`

- IPv4 header IHL=15（60字节头，最大40字节 options）
- 默认 options 全为合法 NOP（0x01），长度可配4..40且必须4字节对齐
- 头部 checksum 覆盖完整 IHL
- 后接合法 UDP 报文，UDP checksum 使用 IPv4 pseudo-header
- 支持 TTL/payload_size/source

### 2.5 `land_attack`

- 原始 IPv4+TCP SYN，源 IP 与目的 IP 均为目标 IPv4
- 源端口与目的端口相同（`land.port`，默认取 target 端口）
- 可配 TTL/window
- requires raw_socket/raw_hdrincl/source_spoof
- loopback真实发送捕获验证通过

### 2.6 `ipsec_sa_exhaust`

- 真实 **IKEv2 IKE_SA_INIT** UDP 请求，不是旧有28字节伪头：
  - IKE header：Initiator SPI random64、Responder SPI0、Next Payload SA(33)、Version 0x20、Exchange IKE_SA_INIT(34)、Initiator flag0x08、Message ID0、正确 Length
  - SA Payload -> Proposal -> Transform 链
  - ESP proposal（Protocol ID3），随机4字节 child SPI
  - Encryption: AES-CBC(12) key128/256 或 ChaCha20-Poly1305(28)
  - Integrity: AUTH_HMAC_SHA2_256_128(12)（AEAD ChaCha 不附加 integrity）
  - PRF: PRF_HMAC_SHA2_256(5)
  - Transform attributes Key Length(0x800e)
  - KE Payload：2048-bit MODP group14，256字节随机公钥值并强制最高位清零/非零
  - Nonce Payload：32字节随机
- 选项：`ipsec.spi_range` 默认 `1-65535`，支持十进制/0x十六进制范围；`ipsec.transform` enum 上述三种
- 每次执行生成新的随机 Initiator SPI，迫使响应端分配独立半开 IKE SA 状态
- Python/Go 字节结构一致，AES128 总长372字节，ChaCha360字节

### 2.7 `tls_renegotiation_flood`

- 仅 Python 节点在具备 **pyOpenSSL/OpenSSL** 时声明，requires `tls_renegotiation`
- 使用 pyOpenSSL `SSL.Connection.renegotiate()` 在已建立 TLS1.2 连接上发起客户端重协商
- 强制最高 TLS1.2；处理 OpenSSL3 `WantReadError/WantWriteError`，通过 select 完成每次 handshake
- 选项：`tls.reneg_per_conn` 1..100 默认3；`tls.hold_seconds` 0..300 默认0
- 统计：初次握手 + 每次完成重协商均计入 `handshakes_started/handshakes_ok`；一次执行2次重协商产生 `hs=3, hs_ok=3`
- Go 节点因标准库 `crypto/tls` **不支持客户端主动发起 renegotiation**，DDoSCaps 固定 `tls_renegotiation=false` 并给出原因；Go本地节点不声明该方法。Python caps 根据 pyOpenSSL 探测返回 true/false及原因
- 生产远端 venv 具备 pyOpenSSL 26.5.1；126方法正式版已部署并完成真实TLS1.2重协商验收

## 3. 参数 Schema

- 通过 `tools/sync-node-schema.py` 重新嵌入
- 当前嵌入 **126** 项 method params schema
- Go `TestGoPythonParamSchemaParity` 检查126项逐项一致

## 4. 本地测试

通过：

```text
go test -count=1 ./internal/ddos ./cmd/raincough ./internal/auth
go build ./...
go vet ./internal/ddos ./cmd/raincough
python -m unittest discover -s cmd/raincough -p "test_node_ddos_agent.py" -q
GOOS=linux GOARCH=amd64 go build ./internal/ddos ./cmd/raincough
```

Python 单元测试：**30个全部通过**。

新增 Go 测试：

- TCP SYN-ACK/segment MSS/checksum、persist flags/window/payload
- IPv4 options IHL/checksum/UDP placement、非法对齐拒绝
- 四类 raw方法参数校验与能力要求
- gRPC over 真实 `httptest` HTTP/2 TLS 服务器：验证 HTTP/2、`POST`、`content-type=application/grpc`、`te=trailers`、method path、128字节 metadata、5字节空 gRPC 帧
- gRPC HPACK块前缀与metadata编码
- IKEv2结构（header、SA/Prop/Transforms、KE、Nonce）、AES128/AES256/ChaCha变体、SPI范围与非法参数
- Python单元测试覆盖对应构建器、IKEv2字节结构、gRPC HPACK块、TLS重协商能力与参数校验

## 5. 隔离 Linux user+network namespace 真实发包

### Go

- `TestAdvancedRawAndIPSecLoopbackIntegration`：
  - TCP SYN-ACK：捕获 flags0x12、window4096、MSS1400、TTL51
  - TCP persist：捕获 flags0x18、window0、1字节 `x`、TTL52
  - IPv4 options：捕获 IHL15/0x4f、40字节NOP options、TTL53、UDP与checksum
  - LAND：捕获 srcIP=dstIP=127.0.0.1、sport=dport18084、SYN、window4096、TTL54
  - IPsec：UDP socket 收到372字节 IKE_SA_INIT，header/transform/length校验通过
- `TestGRPCStreamFloodOverRealHTTP2Server` 在Windows本地也通过真实 TLS HTTP/2 服务器。

### Python

- `_send_advanced_raw`真实AF_PACKET抓包：SYNACK44字节、persist41字节、IP options84字节、LAND40字节，字段均匹配
- `_send_ipsec`：UDP收到372字节 IKE_SA_INIT，header `212022080000000000000174`
- `_h2_run` gRPC：对独立 Go HTTP/2 TLS helper server 真实发送3个 concurrent streams、6 frames；server验证 method/path/content-type/metadata/5字节gRPC帧全部通过
- `_send_tls_renegotiation`：对 `openssl s_server -tls1_2 -client_renegotiation`真实完成初始握手+2次客户端重协商，`hs=3, hs_ok=3, err=0`

## 6. RainCough 自有任务下发与监控页面

不再依赖 FRTool，新增独立路由 `/ddos` 与侧栏「DDoS 控制台」：

- 新组件 `web/src/components/ddos/DdosConsole.vue`
- `router.js` 注册 `/ddos`
- `Sidebar.vue` 的「运行」分组加入 `ddos` 导航
- `api.js` 新增 `reqDDoS`：所有 `/api/ddos/*` 请求只带 `X-RC-Key`，不走 session 鉴权，也不把 key 写入 localStorage
- 页面启动通过 session 可访问的 `/api/panel/restkey` 读取当前 REST key，仅保存在组件内存

页面能力：

- 方法目录：
  - 从 `/api/ddos/methods` 获取全节点能力并集
  - 搜索 ID/名称/分类/target_kind/unit
  - 分类过滤
  - 每项显示支持节点数量
- 任务参数：
  - target、duration_sec、concurrency、rate_pps、payload_size、body
  - 分发方式 round_robin
  - 仅列出当前方法可用节点，可勾选节点
- Schema 驱动动态参数：
  - `int/number` → 数字输入
  - `bool` → checkbox
  - `enum` → 下拉
  - `string[]` → 逗号分隔输入
  - `string/object` → 文本输入/文本域
  - 显示默认值、required、description、min/max
  - 将 `section.key` 组装为 options 的嵌套对象
- 反射增强：
  - amplification/reflection_multi 显示 reflectors、spoof_source、spoof_range
  - reflection_multi 提供向量编辑器：方法、权重、独立 options JSON
- 下发与监控：
  - `POST /api/ddos/jobs`
  - 每秒轮询 `GET /api/ddos/jobs/{attackId}`
  - 显示聚合 requests_sent/ok/err/bytes/current_pps
  - 显示每个节点的 job、state、sent/ok/err/bytes/pps/error
  - 支持 `POST /api/ddos/jobs/{attackId}/stop`
  - 查看历史摘要

后端配套修正：

- `GET /api/ddos/methods` 改为聚合所有在线节点 `method_specs` 的并集，而不是只看面板本地 `DetectCaps`
- 解决 capability 不对称：远程 Python 节点支持 `tls_renegotiation_flood` 时，即使 Go 面板本地不声明，该方法也会出现在目录中并标注仅 remote-python 可用
- 新增测试 `TestDDoSMethodsCatalogUnionsRemotePythonCapabilities` 验证远程专属方法/tls_renegotiation及共享http_get节点列表
- 前端 `npm run build` 成功，新产物：

```text
public/assets/index-ByBjrZn_.css
public/assets/index-Bee3NfzH.js
```

## 7. 浏览器交互与隔离压力验收

### 7.1 浏览器验收

使用隔离 Windows 开发实例（端口13930，临时数据目录，测试结束已清理），真实登录后进入 `#/ddos`：

- 页面标题、侧栏路由、方法目录正常加载
- 无 raw 开关的 Windows 实例自动只展示本地可用的71个方法（能力过滤生效）
- 页面显示 `X-RC-Key ready`，成功从 session 接口获取控制面 key
- 默认选择 `http_get`，节点列表为 `local-panel`
- 在表单填写目标、时长并点击「下发任务」
- 页面创建真实 attack ID，1秒轮询到状态 `completed`
- 总计卡片展示 Requests Sent / Success OK / Errors / Bytes / Current PPS
- 节点行展示 local-panel、job ID、completed、统计
- 历史摘要增加对应记录
- 对隔离实例自身 `/` 的2秒10PPS请求：Sent20、OK19、Err1、Bytes42161；Err1为任务到期的在途请求取消，非页面或调度错误
- 测试确认：向受保护 API 发请求时 HTTP 返回非2xx会按错误统计，这是预期协议语义

### 7.2 最终发布包

```text
dist-build/raincough-1.0.4-ddos-126-20261227-205123.tar.gz
size=5,799,014 bytes
archive SHA-256=77adbba4edb7cd85f1b90bf5fb0901aaf66dd2a6ba2877138fabd8f723d9cec2
binary SHA-256=e8b39c1eb957379cd0df7781e9abd7175e749e2fbf59d263911aa6f6e419ea44
agent SHA-256=6ebaa9a19aaa6cb93953d354178fa4b43e0a8e0fef1e7368145c8ef5b975a875
```

该包为最终生产包并已部署；早期 `20261227-204214` 开发包为历史产物，不是最终发布物。

### 7.3 隔离 Linux user+network namespace 有界压力矩阵

使用候选包真实 Linux 二进制、独立临时数据目录、loopback，仅本机发包；所有任务均完成：

| 方法 | 配置 | 结果 |
|---|---|---|
| `http_get` | 3s / 4并发 / 500PPS，payload32 | Sent1496 OK1496 Err0 Bytes50864 |
| `tcp_synack_flood` | 2s / 4并发 / 200PPS | Sent396 OK396 Err0 Bytes17424 |
| `tcp_persist_flood` | 2s / 4并发 / 200PPS | Sent400 OK400 Err0 Bytes16400 |
| `ip_option_flood` | 2s / 4并发 / 200PPS | Sent396 OK396 Err0 Bytes52272 |
| `land_attack` | 2s / 4并发 / 200PPS | Sent396 OK396 Err0 Bytes15840 |
| `ipsec_sa_exhaust` | 2s / 4并发 / 200PPS | Sent396 OK396 Err0 Bytes147312 |

压力验收发现并修复真实问题：

- IKEv2 最初每包 `DialContext` 新建 UDP socket，在4并发/200PPS下出现 `i/o timeout`，并且额外触发任务到期检查的取消错误
- Go 改为每个 job 复用一个 UDP connected socket，任务结束时关闭；`connections_opened=1`
- Python 改为每 worker thread 复用 socket，避免高频创建临时端口
- 修复后上述矩阵全部 Err0，`ipsec_sa_exhaust` 不再出现 ephemeral-port timeout 或到期取消误计
- 相关 Go 集成测试新增断言 `ConnectionsOpened == 1`

### 7.4 当前边界

- 126方法版本已于2026-12-27部署生产并通过真实任务验收
- 已做有界 loopback 压力验收（最高500PPS HTTP、200PPS raw/IPsec），不是长时间公网/外部目标测试
- gRPC 与 TLS重协商已完成真实协议服务器互操作，未纳入此次二进制压力矩阵
- Go节点因标准库限制不声明 `tls_renegotiation_flood`，Python节点在 pyOpenSSL 可用时声明
- 最终源码、文档与发布记录随正式更新 `v1.0.5` 提交、打标并推送
