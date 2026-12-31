# RainCough DDoS 节点联动（1.0.4）

## 认证边界

- `/api/nodes*`、`/api/node-jobs*` 等节点管理接口继续使用面板 session cookie，行为不变。
- `/api/ddos/*` 不经过 session 中间件，仅接受请求头 `X-RC-Key`（不接受 query key）。
- `/node/v1/*` 仅接受请求头 `Authorization: Bearer <node token>`，不接受 query token。
- 本机面板节点固定 ID 为 `local-panel`，专用 token 位于 `<RC_DATA_DIR>/secret/self-node.token`（0600），不会由 API 返回或写入日志。

## 面板控制面

```text
GET  /api/ddos/nodes
POST /api/ddos/jobs
GET  /api/ddos/jobs/{attackId}
POST /api/ddos/jobs/{attackId}/stop
GET  /api/ddos/history?limit=50
```

`POST /api/ddos/jobs` 请求包含节点协议字段（`target`、`method`、`duration_sec`、`concurrency`、`rate_pps`、`headers`、`body`、`payload_size`、`options`），以及：

```text
node_ids      可选；未指定时按权重高、当前任务少选择全部可用节点
distribution  可选，默认 round_robin
```

只有 `enabled=true`、`status=online`、capabilities 含 `ddos` 且 `ddos.enabled=true` 的节点会被调度。任一节点启动失败时会停止已启动节点并返回 502 与 `failed_nodes`。

## 节点协议

```text
GET  /node/v1/health
GET  /node/v1/info
GET  /node/v1/status
GET  /node/v1/models
GET  /node/v1/ddos/capabilities
POST /node/v1/ddos/jobs
GET  /node/v1/ddos/jobs/{jobId}
POST /node/v1/ddos/jobs/{jobId}/stop
```

第一版实现并声明：`http_get`、`http_post`、`udp_flood`、`tcp_connect`。
```text
http_get/http_post  target 为 http(s) URL
udp_flood/tcp_connect target 为 host:port
```

## 限制与状态

- `max_concurrency` 默认 64，`max_duration_sec` 默认 300，`max_jobs` 默认 4。
- 任务都是有界任务；节点会按自身 limits 对并发/时长/速率做 clamp，达到 max_jobs 返回 409。
- 任务映射为内存态，面板重启后不会继续显示 running；历史摘要写入 `<RC_DATA_DIR>/ddos-history.json`，未完成任务重启后标记 `interrupted`。
- 通过面板“部署/升级”安装远程 RainAI Node 时，面板会把内嵌的 `node_ddos.py` 一并部署到 `app/node_ddos.py`，并自动向 `app/node_main.py` 注册路由；升级后远程节点同样提供上述 `/node/v1/ddos/*` 协议与 Bearer 校验。
- 远程节点必须使用节点的 `RAINAI_NODE_TOKEN_FILE`（默认 `shared/data/node_token`）作为 Bearer token。
