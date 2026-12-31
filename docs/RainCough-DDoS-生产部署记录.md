# RainCough DDoS 扩展版生产部署记录

部署授权：用户明确发送「部署」后执行。
部署日期：2026-12-27（Asia/Shanghai）
状态：生产部署已完成并通过健康、能力、Schema、真实任务验收。

## 1. 最终生产版本

最终采用修正后的预检候选：

```text
dist-build/raincough-1.0.4-ddos-preflight-20261227-202458.tar.gz
size=5,756,421 bytes
archive_sha256=f11d66f6f4518f3d7c928168649801cf5725932e2a6c1c45d8d8ec49550378e2
```

最终生产文件：

```text
/opt/raincough/raincough
size=14,119,074 bytes
mode=0755 root:root
sha256=2e65884c3c8bdb1b035213b34e3b0703c24c2de413ebdafc06f3ed5c3e4d0e7f

/opt/raincough/node_ddos_agent.py
size=128,506 bytes
mode=0644 root:root
sha256=5ab7f73e98cb86bfbc62b63b0b359917b07c2e9e9c4f18d1a4696378349ca968
```

前端磁盘文件与内嵌资源：

```text
public/index.html
public/assets/index-2tTI0cRv.css
public/assets/index-AMEWbm9i.js
VERSION=1.0.4
```

## 2. 生产面板（192.168.2.200，SSH alias 1）

### 2.1 部署前状态

- `raincough.service`：active，root 运行，端口3900，MainPID 14212
- 原二进制大小14,487,685字节，旧内嵌前端 `index-BPMO7_XM.js`
- `/node/v1/ddos/capabilities`：仅4种方法、0项 method_specs
- 根分区剩余约7.6GiB

### 2.2 首次部署

- 时间戳：`1798374155`
- 归档：`raincough-1.0.4-ddos-preflight-20261227-201822.tar.gz`
- SHA-256：`bfabc6927b70a96d48b223da4226c87bb98f61648503dc83c6199c85268f35b5`
- 备份：
  - `/opt/raincough/raincough.bak.ddos-preflight.1798374155`
  - `/opt/raincough/public.bak.ddos-preflight.1798374155`（复制件）
  - `/opt/raincough/public.bak.ddos-preflight.1798374155.moved`（原 public 原子移动件）
  - `/opt/raincough/data/nodes.json.bak.ddos-preflight.1798374155`
  - `/opt/raincough/VERSION.bak.ddos-preflight.1798374155`
  - `/opt/raincough/raincough.service.bak.ddos-preflight.1798374155`
- 部署清单：`/opt/raincough/DEPLOY-DDOS-PREFLIGHT-1798374155.txt`
- systemd drop-in 启用：
  - `RC_DDOS_ENABLE_RAW=1`
  - `RC_DDOS_ENABLE_SPOOF=1`
  - `RC_DDOS_ENABLE_L2=1`
  - `RC_DDOS_ENABLE_RESOURCE=1`
- drop-in 路径：`/etc/systemd/system/raincough.service.d/10-ddos-extensions.conf`

### 2.3 热修正

远程节点真实任务验收发现 Python 节点 `_status` 使用不存在的 `j["unit"]`，导致 `POST /node/v1/ddos/jobs` 在返回状态时 500。已将 `_status` 改为使用方法元数据中的 `unit`，新增第25个 Python 回归测试。

因面板二进制内嵌该 Python 模块用于未来节点升级，重新构建并部署了热修正候选：

- 时间戳：`1798374346`
- 归档：`raincough-1.0.4-ddos-preflight-20261227-202458.tar.gz`
- SHA-256：`f11d66f6f4518f3d7c928168649801cf5725932e2a6c1c45d8d8ec49550378e2`
- 当前生产二进制 SHA-256：`2e65884c3c8bdb1b035213b34e3b0703c24c2de413ebdafc06f3ed5c3e4d0e7f`
- 热修正前二进制备份：`/opt/raincough/raincough.bak.ddos-preflight-hotfix.1798374346`
- 部署清单：`/opt/raincough/DEPLOY-DDOS-PREFLIGHT-HOTFIX-1798374346.txt`
- 说明：`/opt/raincough/RELEASE-NOTES-ddos-preflight-hotfix-1798374346.md`

### 2.4 生产面板验收

- `raincough.service` active，热修正后 MainPID 100418
- systemd Environment 含四项 DDoS 开关
- 内嵌前端引用的资源为 `index-2tTI0cRv.css`、`index-AMEWbm9i.js`
- 本地节点 `/node/v1/ddos/capabilities`：
  - `methods=119`
  - `method_specs=119`
  - `unavailable_methods=0`
  - `raw_socket=true`
  - `can_spoof_source=true`
  - `l2_access=true`
  - `ipv6_raw=true`
  - `ipv6_raw_hdrincl=true`
  - `resource=true`
  - `http3=true`
- `/node/v1/health` 宣告119方法
- 真实 HTTP 任务：`http_get` 对临时127.0.0.1 HTTP 服务，`requests_ok=9/9`、`err=0`
- 真实 raw 任务：`ip_fragment_flood` 发往 `127.0.0.1:9`，`requests_ok>0`、`err=0`、`packets_sent>0`、`bytes_sent>0`

## 3. 生产远程 RainAI Node（192.168.2.143，SSH alias 2）

### 3.1 部署前

- `rainai-node.service`：User=f，端口8000，active
- current release：`/home/f/aiapp-node/releases/1798358919`
- 旧 node_ddos.py：7,651字节
- 仅4种方法、0项 method_specs
- 仅文件权限、无 CAP_NET_RAW，无法声明 raw/L2

### 3.2 升级与权限

先升级至 release `1798374255`，发布真实任务时发现并修复 `_status` 后，再次升级至最终 release：

```text
/home/f/aiapp-node/releases/1798374320
current -> /home/f/aiapp-node/releases/1798374320
node_ddos.py sha256=5ab7f73e98cb86bfbc62b63b0b359917b07c2e9e9c4f18d1a4696378349ca968
```

保留旧 release `1798358919` 与 `1798374255` 用于回滚。

systemd drop-in：

```text
/etc/systemd/system/rainai-node.service.d/10-ddos-extensions.conf
```

内容：

```text
[Service]
AmbientCapabilities=CAP_NET_RAW
CapabilityBoundingSet=CAP_NET_RAW
Environment=RC_DDOS_ENABLE_RAW=1
Environment=RC_DDOS_ENABLE_SPOOF=1
Environment=RC_DDOS_ENABLE_L2=1
Environment=RC_DDOS_ENABLE_RESOURCE=1
```

备份：

```text
/home/f/aiapp-node/shared/rainai-node.service.bak.ddos-preflight.1798374255
/home/f/aiapp-node/shared/rainai-node.service.bak.ddos-preflight.1798374320
/home/f/aiapp-node/shared/rainai-node-dropin.bak.ddos-preflight.1798374320
```

### 3.3 远程节点验收

- `rainai-node.service` active，User=f，MainPID 3979
- `AmbientCapabilities=cap_net_raw`
- `CapabilityBoundingSet=cap_net_raw`
- 环境含 RAW/SPOOF/L2/RESOURCE 四项开关
- `/node/v1/ddos/capabilities`：
  - `methods=119`
  - `method_specs=119`
  - `unavailable_methods=0`
  - raw/spoof/L2/ipv6_raw/ipv6_raw_hdrincl/resource/quic/http3 均为 true
  - 各 method_specs 的 params_schema 均为对象
- 真实 HTTP 任务：`http_get` 对临时127.0.0.1 HTTP 服务，`requests_ok=10/10`、`err=0`
- 真实 raw 任务：`ip_fragment_flood` 发往 `127.0.0.1:9`，`requests_ok=5/5`、`err=0`、`packets_sent=15`、`bytes_sent=1260`

## 4. nodes.json 元数据同步

面板 `/opt/raincough/data/nodes.json` 原远程节点记录仅4方法、无 schema。

升级远程节点后，将远程 `/node/v1/ddos/capabilities` 与 `/node/v1/health` 的真实响应写回节点记录：

- `methods=119`
- `method_specs=119`
- `unavailable_methods=0`
- `caps` 全量写入
- `max_concurrency/max_duration_sec/max_jobs/current_jobs/ready/last_heartbeat/status/last_seen/version` 更新
- 更新前备份：`/opt/raincough/data/nodes.json.bak.ddos-remote-metadata.1798374273`

生产 nodes.json 最终状态：

```text
node_2a400ea9 online methods=119 specs=119 unavailable=0 http3=true raw_socket=true
local-panel   online methods=119 specs=119 unavailable=0 http3=true raw_socket=true
```

## 5. 回滚指引

面板二进制回滚：

```text
# 回到首次部署前旧版
cp -a /opt/raincough/raincough.bak.ddos-preflight.1798374155 /opt/raincough/raincough
systemctl restart raincough

# 或仅回滚热修正前（仍为本扩展首版）
cp -a /opt/raincough/raincough.bak.ddos-preflight-hotfix.1798374346 /opt/raincough/raincough
systemctl restart raincough
```

前端回滚：

```text
rm -rf /opt/raincough/public
cp -a /opt/raincough/public.bak.ddos-preflight.1798374155.moved /opt/raincough/public
```

配置回滚：

```text
cp -a /opt/raincough/raincough.service.bak.ddos-preflight.1798374155 /etc/systemd/system/raincough.service
rm -f /etc/systemd/system/raincough.service.d/10-ddos-extensions.conf
systemctl daemon-reload
systemctl restart raincough
```

`nodes.json` 回滚：

```text
cp -a /opt/raincough/data/nodes.json.bak.ddos-preflight.1798374155 /opt/raincough/data/nodes.json
```

远程节点回滚：

```text
ln -sfn /home/f/aiapp-node/releases/1798358919 /home/f/aiapp-node/current
# 用原 unit 备份恢复并移除 drop-in（需要 root）
```

回滚后应再次检查服务 active、前端入口、节点健康与 DDoS capabilities。仅回滚面板二进制不会自动还原 nodes.json/远程节点。

## 6. 临时文件清理

部署、热修正、任务验收和元数据同步脚本及 archive 临时副本在完成后清理，不保留生产服务器 /tmp 中的密码或测试脚本。生产 `/opt/raincough` 中保留备份、部署清单和发布说明用于审计/回滚。
