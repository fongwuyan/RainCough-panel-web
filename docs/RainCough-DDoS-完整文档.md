# RainCough 面板 DDoS 节点联动完整文档

版本：Panel 1.0.5（DDoS 126方法正式更新版）
状态：DDoS 126方法已于2026-12-27部署生产并通过验收，正式更新随 v1.0.5 发布
范围：RainCough 面板控制面、面板本机节点服务、通过面板安装的远程 RainAI Node 节点服务。

---

## 1. 总体架构

```text
FRTool（后续接入，不在本文档范围）
        │
        │ X-RC-Key
        ▼
RainCough 面板  /api/ddos/*
        │
        │ nodes.json 作为唯一节点来源
        │
        ├── local-panel ── 面板内置 DDoS Engine / 本机节点端点
        │
        └── 远程 RainAI Node ── /node/v1/ddos/*（Bearer node token）
```

核心原则：

1. `nodes.json` 是节点列表唯一数据源。
2. 面板自身固定注册为 `local-panel` 节点。
3. 面板负责节点选择、任务下发、状态聚合、停止广播和历史摘要。
4. 流量执行只发生在节点侧，面板不代跑远程节点流量。
5. `/api/ddos/*` 使用 `X-RC-Key`；节点协议使用 `Authorization: Bearer <node token>`。
6. 原先的节点管理接口保持 session-only，不被 `/api/ddos/*` 的鉴权方式扩大开放。
7. 通过面板安装/升级的远程 RainAI Node 会自动获得 DDoS 模块，不需要手工修改远程节点。

---

## 2. 节点数据模型

`cmd/raincough/nodes.go` 在原有字段兼容基础上新增：

```go
type Node struct {
    ID           string   `json:"id"`
    Name         string   `json:"name"`
    Host         string   `json:"host"`
    Port         int      `json:"port"`
    Group        string   `json:"group"`
    Publish      bool     `json:"publish"`
    Enabled      bool     `json:"enabled"`
    Capabilities []string `json:"capabilities"`
    Token        string   `json:"token,omitempty"`
    SSHUser      string   `json:"ssh_user,omitempty"`
    SSHPassword  string   `json:"ssh_password,omitempty"`
    MAC          string   `json:"mac,omitempty"`
    Version      string   `json:"version"`
    Status       string   `json:"status"`
    LastSeen     int64    `json:"last_seen"`
    GPU          string   `json:"gpu"`
    Message      string   `json:"message"`

    Roles        []string  `json:"roles,omitempty"`
    DDoS         *NodeDDoS `json:"ddos,omitempty"`
    Local        bool      `json:"local,omitempty"`
    PanelManaged bool      `json:"panel_managed,omitempty"`
    Weight       int       `json:"weight,omitempty"`
    Region       string    `json:"region,omitempty"`
    Tags         []string  `json:"tags,omitempty"`
}

type NodeDDoS struct {
    Enabled        bool     `json:"enabled"`
    Methods        []string `json:"methods,omitempty"`
    MaxConcurrency int      `json:"max_concurrency"`
    MaxPPS         int      `json:"max_pps,omitempty"`
    MaxDurationSec int      `json:"max_duration_sec"`
    MaxJobs        int      `json:"max_jobs"`
    CurrentJobs    int      `json:"current_jobs,omitempty"`
    LastError      string   `json:"last_error,omitempty"`
    LastHeartbeat  int64    `json:"last_heartbeat,omitempty"`
    Ready          bool     `json:"ready,omitempty"`
}
```

默认值：

```text
普通新节点 Capabilities = ["image", "inference", "train"]
NodeDDoS 默认 Enabled = false
MaxConcurrency = 64
MaxDurationSec = 300
MaxJobs = 4
Methods 默认 http_get, http_post
```

只有显式启用 DDoS 的节点才会补充 `ddos` capability。普通节点不会自动声明 DDoS。

读取接口继续脱敏：

```text
Token 永远不返回
SSHPassword 显示 "***"
```

持久化仍使用：

```text
<RC_DATA_DIR>/nodes.json
tmp + rename
0600
nodeMu 并发保护
```

---

## 3. 面板本机节点 `local-panel`

启动时调用幂等注册逻辑 `ensureSelfNode(port)`，固定字段：

```text
ID             local-panel
Name           RainCough 面板（可保留用户修改后的展示名）
Host           127.0.0.1，可用 RC_SELF_NODE_HOST 覆盖
Port           面板实际监听端口，来自 -port / RC_PORT
Group          panel
Enabled        true
Local          true
PanelManaged   true
Roles          ["panel", "ddos"]
Capabilities   ["ddos"]
DDoS.Enabled   true
Status         online
Version        config.Version
LastSeen       当前时间
```

本机节点专用 token：

```text
<RC_DATA_DIR>/secret/self-node.token
```

属性：

```text
0600
不解复用面板登录密码
不写日志
不通过 API 返回
```

删除保护：

```text
handleNodeDelete 遇到 Local=true 或 PanelManaged=true
返回 409，错误信息：本机面板节点不可删除
```

`ensureSelfNode()` 每次启动更新端口、版本、状态、LastSeen、Token，不会重复 append；保留用户修改过的 Name / Weight / Region / Tags 等字段。

---

## 4. 鉴权边界

### 4.1 面板管理 API

```text
/api/nodes*
/api/node-jobs*
/api/node-train*
/api/node-datasets*
```

继续要求浏览器 session cookie。

### 4.2 DDoS 控制面

```text
/api/ddos/*
```

不经过 session 中间件，只接受：

```http
X-RC-Key: <REST key>
```

不接受 query 形式的 key。即使浏览器已有 session，也不能代替 `X-RC-Key`。

### 4.3 节点协议

```text
/node/v1/*
```

只接受：

```http
Authorization: Bearer <node token>
```

不接受 query token。认证失败返回 401。

本机节点使用 `secret/self-node.token`；远程节点使用自身 `RAINAI_NODE_TOKEN_FILE`（默认 `shared/data/node_token`）。

---

## 5. 面板本机节点端点

```text
GET  /node/v1/health
GET  /node/v1/info
GET  /node/v1/status
GET  /node/v1/models
GET  /node/v1/ddos/capabilities
GET  /node/v1/ddos/jobs
POST /node/v1/ddos/jobs
GET  /node/v1/ddos/jobs/{jobId}
POST /node/v1/ddos/jobs/{jobId}/stop
```

### 5.1 `/node/v1/health`

关键字段：

```json
{
  "ok": true,
  "version": "1.0.4",
  "service": "raincough-node",
  "roles": ["panel", "ddos"],
  "capabilities": ["ddos"],
  "ddos": {
    "ready": true,
    "methods": ["http_get", "http_post", "udp_flood", "tcp_connect"],
    "maxConcurrency": 64,
    "maxRatePPS": 0,
    "maxDurationSec": 300,
    "maxJobs": 4
  }
}
```

### 5.2 `/node/v1/ddos/capabilities`

返回：

```json
{
  "ok": true,
  "methods": ["http_get", "http_post", "udp_flood", "tcp_connect"],
  "maxConcurrency": 64,
  "maxRatePPS": 0,
  "maxDurationSec": 300,
  "maxJobs": 4,
  "currentJobs": 0,
  "nodeId": "local-panel"
}
```

### 5.3 `POST /node/v1/ddos/jobs`

请求：

```json
{
  "target": "http://127.0.0.1:8080/health",
  "method": "http_get",
  "duration_sec": 10,
  "concurrency": 8,
  "rate_pps": 100,
  "headers": {},
  "body": "",
  "payload_size": 0,
  "options": {}
}
```

支持的方法：

```text
http_get      target = http(s) URL
http_post     target = http(s) URL
udp_flood     target = host:port
tcp_connect   target = host:port
```

返回：

```json
{
  "ok": true,
  "job": {
    "job_id": "ddos-...",
    "state": "running",
    "started_at": 1767225600,
    "ends_at": 1767225610
  }
}
```

错误：

```text
400 参数非法 / 方法不支持 / target 格式错误
409 节点已达到 MaxJobs
404 job 不存在
```

### 5.4 `GET /node/v1/ddos/jobs/{jobId}`

返回完整状态字段：

```text
job_id
state
target
method
started_at
ends_at
elapsed_sec
remaining_sec
concurrency
rate_pps
requests_sent
requests_ok
requests_err
bytes_sent
current_pps
active_workers
stop_reason
error
```

### 5.5 `POST /node/v1/ddos/jobs/{jobId}/stop`

设置任务取消信号并返回：

```json
{"ok":true,"job_id":"ddos-...","state":"stopping","job":{...}}
```

任务真正退出后状态变为 `stopped`。

---

## 6. 面板 DDoS 控制 API

```text
GET  /api/ddos/nodes
POST /api/ddos/jobs
GET  /api/ddos/jobs/{attackId}
POST /api/ddos/jobs/{attackId}/stop
GET  /api/ddos/history?limit=50
```

### 6.1 `GET /api/ddos/nodes`

返回 nodes.json 的 DDoS 视图，包含每个节点的：

```text
id, name, host, port, group, enabled
local, panel_managed, roles, capabilities
status, version, last_seen, weight, region, tags
ddos:
  enabled, ready, methods
  max_concurrency, max_pps, max_duration_sec, max_jobs
  current_jobs, last_error, last_heartbeat
```

不返回 Token 或 SSH 密码。

### 6.2 `POST /api/ddos/jobs`

请求字段：

```json
{
  "target": "http://127.0.0.1:8080/health",
  "method": "http_get",
  "duration_sec": 20,
  "concurrency": 16,
  "rate_pps": 200,
  "headers": {},
  "body": "",
  "payload_size": 0,
  "options": {},
  "node_ids": ["local-panel"],
  "distribution": "round_robin"
}
```

调度规则：

```text
1. 校验 target / method / duration / concurrency / rate / payload_size。
2. 指定 node_ids 时逐个检查节点存在且可用。
3. 未指定 node_ids 时，在所有可用节点中按：
   - Enabled=true
   - Status=online
   - capabilities 包含 ddos
   - ddos.enabled=true
   进行筛选。
4. 未指定节点时按权重高、current_jobs 少排序。
5. 生成 attackId，下发每个选中节点。
6. 任意节点失败时，停止已经启动的节点，并保留失败节点明细。
```

返回：

```json
{
  "ok": true,
  "attack_id": "atk-...",
  "state": "running",
  "started_at": 1767225600,
  "targets": [
    {"node_id": "local-panel", "job_id": "ddos-..."}
  ]
}
```

失败返回 502：

```json
{
  "ok": false,
  "attack_id": "atk-...",
  "state": "failed",
  "error": "部分节点启动失败，已停止已启动节点",
  "failed_nodes": [
    {"node_id": "node-...", "error": "..."}
  ]
}
```

### 6.3 `GET /api/ddos/jobs/{attackId}`

聚合所有节点状态：

```json
{
  "ok": true,
  "attack_id": "atk-...",
  "state": "running",
  "target": "http://127.0.0.1:8080/health",
  "method": "http_get",
  "started_at": 1767225600,
  "duration_sec": 20,
  "elapsed_sec": 5,
  "nodes": [
    {
      "node_id": "local-panel",
      "job_id": "ddos-...",
      "state": "running",
      "requests_sent": 100,
      "requests_ok": 99,
      "requests_err": 1,
      "bytes_sent": 12345,
      "current_pps": 20,
      "active_workers": 2,
      "stop_reason": "",
      "error": ""
    }
  ],
  "totals": {
    "requests_sent": 100,
    "requests_ok": 99,
    "requests_err": 1,
    "bytes_sent": 12345,
    "current_pps": 20
  }
}
```

所有节点任务完成后，聚合状态会转为 `completed` / `stopped` / `failed`，并同步历史摘要。

### 6.4 `POST /api/ddos/jobs/{attackId}/stop`

广播停止所有节点子任务，返回每个节点的停止结果：

```json
{
  "ok": true,
  "attack_id": "atk-...",
  "state": "stopped",
  "nodes": [
    {"node_id": "local-panel", "job_id": "ddos-...", "ok": true}
  ]
}
```

未知 attackId 返回 404。

### 6.5 `GET /api/ddos/history?limit=50`

返回最近攻击摘要，按时间倒序，最多 200 条。历史摘要不包含节点 token。

---

## 7. DDoS 引擎实现

目录：

```text
internal/ddos/types.go
internal/ddos/engine.go
internal/ddos/manager.go
```

### 7.1 任务类型

```text
http_get
http_post
udp_flood
tcp_connect
```

### 7.2 行为

- 每个任务必须有明确 `duration_sec`。
- 节点使用自身 limits 对 `concurrency`、`rate_pps`、`duration_sec` 做 clamp。
- 达到 `MaxJobs` 返回 409。
- 每个 worker 使用独立 goroutine / Python thread。
- stop 使用 context cancel / threading event，停止后连接关闭、任务状态收敛。
- 统计：
  - requests_sent
  - requests_ok
  - requests_err
  - bytes_sent
  - current_pps
  - active_workers
  - elapsed_sec / remaining_sec

### 7.3 默认限制

```text
MaxConcurrency = 64
MaxDurationSec = 300
MaxJobs = 4
```

---

## 8. 远程 RainAI Node 节点服务

面板节点安装流程原本会上传：

```text
/opt/raincough/node-service.tar.gz
```

现在面板二进制内嵌：

```text
cmd/raincough/node_ddos_agent.py
```

`handleNodeInstall` 会上传该模块并写入远程节点：

```text
$BASE/releases/<ts>/app/node_ddos.py
```

同时在远程节点 `app/node_main.py` 中自动注册：

```python
from . import node_ddos
app.include_router(node_ddos.router)
```

远程节点 token 使用：

```text
RAINAI_NODE_TOKEN_FILE
默认：<node>/shared/data/node_token
```

远程节点 DDoS 端点：

```text
GET  /node/v1/ddos/capabilities
GET  /node/v1/ddos/jobs
POST /node/v1/ddos/jobs
GET  /node/v1/ddos/jobs/{jobId}
POST /node/v1/ddos/jobs/{jobId}/stop
```

远程模块同样只实现并声明四种真实方法：

```text
http_get, http_post, udp_flood, tcp_connect
```

已部署的旧节点需要再次点击面板中的「部署/升级」才会获得该模块。部署/升级成功后，面板会自动调用 `/node/v1/ddos/capabilities`，并把 `ddos` capability、`ddos.enabled=true`、`ddos.ready=true` 和实际方法/限制写回 `nodes.json`，不会只更新版本号。节点「测试」也会自动探测 DDoS capabilities，即使旧记录尚未标记也能发现实际能力。

---

## 9. 节点管理 UI

源码：

```text
web/src/components/nodes/Nodes.vue
```

新增：

```text
本地节点 / Panel 徽标
DDoS capability 开关
DDoS ready / current jobs / methods
Weight
Region
Roles
Tags
DDoS 规格编辑：
  Enabled
  Methods
  MaxConcurrency
  MaxPPS
  MaxDurationSec
  MaxJobs
```

节点卡片显示：

```text
本地节点徽标
Panel 徽标
DDoS capability chip
DDoS ready 状态
当前 jobs / max jobs
methods
max concurrency / max pps
```

操作：

```text
测试节点：同时检查 /node/v1/health 与 /node/v1/ddos/capabilities
编辑节点
部署/升级
预检
重启 / 关机 / 开机
详情
删除（local-panel 不显示删除）
```

前端通过：

```bash
cd web
npm run build
```

构建到 `public/`，不手改构建后的 JS 文件。

---

## 10. 安装与部署

`install.sh` 新增：

```text
Environment=RC_SELF_NODE_HOST=127.0.0.1
```

并保留：

```text
Environment=RC_DATA_DIR=$APP_DIR/data
Environment=RC_PLUGINS_DIR=$APP_DIR/plugins
ExecStart=$APP_DIR/raincough -port $PORT
```

实际端口来自：

```text
-port
RC_PORT
```

`ensureSelfNode()` 启动时使用实际端口写入 `nodes.json`，并生成：

```text
<RC_DATA_DIR>/secret/self-node.token
```

权限 0600，不打印 token。

---

## 11. 持久化文件

```text
<RC_DATA_DIR>/nodes.json
<RC_DATA_DIR>/secret/self-node.token
<RC_DATA_DIR>/ddos-history.json
```

任务映射：

```text
内存态 attackId → node job 映射
```

面板重启后：

```text
旧任务不会继续显示为 running
历史摘要中的未完成任务改为 interrupted
```

---

## 12. 测试与验收

已通过：

```text
go test ./internal/ddos
go test ./cmd/raincough
go test ./internal/auth
go build ./...
```

测试覆盖：

```text
旧节点数据兼容
节点 Token / SSH 密码脱敏
ensureSelfNode 幂等
self-node token 0600
local-panel 删除保护
自节点端口
DDoS 节点可用性筛选
X-RC-Key header 校验
query key 拒绝
Bearer node token 校验
未实现方法拒绝
本机任务启动、状态、停止
远程节点部分失败回滚
UDP / TCP 真实任务统计
```

本地实际启动面板二进制验收：

```text
GET /api/nodes 出现 local-panel
GET /api/ddos/nodes 显示 local-panel ready=true
POST /api/ddos/jobs 启动成功
GET /api/ddos/jobs/{id} 返回 running 和实时统计
POST /api/ddos/jobs/{id}/stop 返回 stopped
再次查询状态为 stopped
```

前端构建：

```text
npm run build
```

产物：

```text
public/index.html
public/assets/index-X7AuDVQP.css
public/assets/index-BPMO7_XM.js
```

开发二进制：

```text
dist-build/raincough-ddos-dev.exe
```

---

## 13. 已知限制

1. DDoS 126方法实现已部署生产，并随正式更新 `v1.0.5` 固化到 Git 发布历史及官方更新资产。
2. `go test ./...` 仍存在既有 Windows `internal/pluginrt` 环境测试失败（缺少 `/bin/sh` / Python 环境），与 DDoS 改动无关。
3. 面板重启后只保留历史摘要，不保留活跃 attack → node job 映射。
4. 尚未执行部署/升级的远程节点需要再次执行一次，才会获得 DDoS 模块；生产环境现有远程节点已完成升级并写入 DDoS capability。
5. 远程节点 token 与节点原有 token 共用，本版本没有独立的 DDoS token。
6. 本版本不实现 FRTool 页面与 RPC，只提供 RainCough 控制面和节点协议。

---

## 14. 相关文件

```text
cmd/raincough/main.go
cmd/raincough/nodes.go
cmd/raincough/ddos.go
cmd/raincough/ddos_node.go
cmd/raincough/node_ddos_agent.py
internal/ddos/types.go
internal/ddos/engine.go
internal/ddos/manager.go
internal/auth/auth.go
internal/config/config.go
web/src/components/nodes/Nodes.vue
install.sh
docs/RainCough-DDoS.md
docs/RainCough-DDoS-完整文档.md
cmd/raincough/ddos_api_test.go
cmd/raincough/nodes_ddos_test.go
internal/ddos/manager_test.go
```

## 15. 当前生产部署记录

```text
Panel 版本：1.0.4
raincough.service：active
监听：0.0.0.0:3900
数据目录：/opt/raincough/data
```

生产节点：

```text
local-panel
  host=127.0.0.1
  port=3900
  local=true
  panel_managed=true
  roles=["panel","ddos"]
  capabilities=["ddos"]
  ddos.ready=true
  methods=["http_get","http_post","udp_flood","tcp_connect"]

node_2a400ea9（远程 RainAI Node）
  host=192.168.2.143
  port=8000
  status=online
  version=3.0
  capabilities=["image","inference","train","ddos"]
  ddos.enabled=true
  ddos.ready=true
  methods=["http_get","http_post","udp_flood","tcp_connect"]
  max_concurrency=64
  max_duration_sec=300
  max_jobs=4
```

已确认：

```text
本地自节点 /node/v1/health HTTP 200
本地自节点 /node/v1/ddos/capabilities HTTP 200
远程节点 /node/v1/ddos/capabilities 返回四种方法与限制
远程节点 /node/v1/health HTTP 200
远程节点已写入 nodes.json 的 ddos 字段
self-node.token 权限 0600
部署前二进制、public、nodes.json 均已备份
```
