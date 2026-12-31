// RainCough Core — 主系统入口。
// 组装: 配置/数据层/插件运行时/核心 API/静态前端。
package main

import (
	"bufio"
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"io/fs"
	"log"
	"mime"
	"net/http"
	"os"
	"os/signal"
	"path"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	"raincough"
	"raincough/internal/auth"
	"raincough/internal/config"
	"raincough/internal/core"
	"raincough/internal/ddos"
	"raincough/internal/legacy"
	"raincough/internal/pluginrt"
	"raincough/internal/pluginx"
	"raincough/internal/shared"
	"raincough/internal/supervisor"
)

type server struct {
	cfg         *config.Config
	sd          *shared.Shared
	sup         *supervisor.Supervisor
	ext         *extensionManager
	selfPort    int
	ddos        *ddos.Manager
	ddosMu      sync.Mutex
	ddosAttacks map[string]*panelAttack
	ddosHistory []panelAttackSummary
}

// globalPX 接口库 v4 运行时(插件自注册/接口总线/健康诊断)。
var globalPX *pluginx.PluginX

// globalSUP 插件进程 supervisor(纯 Go 标准库, fork/exec + backoff + 日志轮转)。
var globalSUP *supervisor.Supervisor

func main() {
	port := flag.Int("port", 3000, "监听端口")
	setPW := flag.Bool("set-password", false, "设置面板登录密码(从 stdin 读一行), 写入 <data>/secret/admin.pw 后退出")
	hashPW := flag.Bool("hash-password", false, "把 stdin 的一行密码算成 $6$ 哈希并打印后退出(供安装器使用)")
	verifyHash := flag.String("verify-hash", "", "诊断: 用 stdin 的一行密码验证给定的 $6$ 哈希, 匹配则退出码 0")
	migrateDB := flag.String("migrate-db", "", "从旧版 SQLite(rc.db)迁移数据到 <data>/kv 后退出; 传 rc.db 路径")
	migrateDry := flag.Bool("migrate-dry-run", false, "配合 -migrate-db: 只报告将要迁移什么, 不落盘")
	migrateForce := flag.Bool("migrate-force", false, "配合 -migrate-db: 覆盖已存在的键(默认跳过)")
	migrateAlso := flag.String("migrate-also", "", "配合 -migrate-db: 额外迁移的命名空间(逗号分隔), 含默认会被跳过的")
	flag.Parse()

	cfg := config.Load()
	// 多盘策略落盘：插件后端读 <DataDir>/storage-targets.json 决定新数据写哪
	writeStorageTargets(cfg.DataDir)

	// ---- 离线 CLI: 旧库迁移(不启动服务) ----
	if *migrateDB != "" {
		// KV 目录: 与 ResolveDSN 的解析保持一致(<data>/kv)
		dstDir := filepath.Join(dataDirForCLI(cfg), "kv")
		var also []string
		for _, s := range strings.Split(*migrateAlso, ",") {
			if s = strings.TrimSpace(s); s != "" {
				also = append(also, s)
			}
		}
		rep, err := legacy.Migrate(legacy.MigrateOptions{
			Src: *migrateDB, DstDir: dstDir,
			DryRun: *migrateDry, Force: *migrateForce, ForceNamespaces: also,
		})
		if err != nil {
			log.Fatalf("迁移失败: %v", err)
		}
		printMigrateReport(rep)
		return
	}

	// ---- 离线 CLI: 密码管理(不启动服务) ----
	// 注意: config.Load() 的 BaseDir 取的是【当前目录】, 服务由 systemd 设了
	// WorkingDirectory 所以正确; 但手工跑 CLI 时 cwd 可能是 ~ 或 /, 会写到
	// /root/data、/home/f/data 这种地方 —— 面板启动时根本不读它, 表现为
	// "我明明改了密码, 怎么还是旧的"。所以 CLI 一律走 dataDirForCLI()。
	if *verifyHash != "" {
		pw, err := readPasswordLine()
		if err != nil {
			log.Fatalf("读取密码失败: %v", err)
		}
		if err := auth.VerifySha512Crypt([]byte(pw), *verifyHash); err != nil {
			fmt.Fprintln(os.Stderr, "不匹配:", err)
			os.Exit(1)
		}
		fmt.Println("匹配")
		return
	}
	if *hashPW {
		pw, err := readPasswordLine()
		if err != nil {
			log.Fatalf("读取密码失败: %v", err)
		}
		h, err := auth.HashPassword(pw)
		if err != nil {
			log.Fatalf("生成哈希失败: %v", err)
		}
		fmt.Println(h)
		return
	}
	if *setPW {
		pw, err := readPasswordLine()
		if err != nil {
			log.Fatalf("读取密码失败: %v", err)
		}
		dir := dataDirForCLI(cfg)
		if err := auth.SetPassword(dir, pw); err != nil {
			log.Fatalf("设置密码失败: %v", err)
		}
		fmt.Printf("已更新面板密码: %s (mode 0600)\n", auth.PasswordPath(dir))
		fmt.Println("重启服务后生效: systemctl restart raincough.service")
		return
	}

	if os.Getenv("RC_PORT") != "" {
		if p, err := strconv.Atoi(os.Getenv("RC_PORT")); err == nil && p > 0 {
			*port = p
		}
	}

	// 数据层(纯标准库文件 KV, 无外部数据库)
	sd, err := shared.Open(cfg.ResolveDSN())
	if err != nil {
		log.Fatalf("数据层初始化失败: %v", err)
	}
	defer sd.Close()

	// 接口库 v4: 注册中心/接口总线/健康诊断(插件自注册, 无端口)
	regNS, _ := sd.Namespace("core_registry")
	probeEvery := 10 * time.Second
	if v := os.Getenv("RC_PROBE_SECONDS"); v != "" {
		if n, err := strconv.Atoi(v); err == nil && n > 0 {
			probeEvery = time.Duration(n) * time.Second
		}
	}
	globalPX = pluginx.New(pluginx.Options{
		PluginsDir: cfg.PluginsDir,
		UDSDir:     os.Getenv("RC_UDS_DIR"),
		Token:      os.Getenv("RC_REG_TOKEN"),
		ProbeEvery: probeEvery,
		PolicyFile: filepath.Join(cfg.DataDir, "interface-policy.json"),
		AuditFile:  filepath.Join(cfg.DataDir, "audit.jsonl"),
	}, regNS)
	if err := globalPX.Start(); err != nil {
		log.Fatalf("接口库启动失败: %v", err)
	}
	defer globalPX.Stop()

	// 任务队列(core_tasks namespace)
	taskNS, err := sd.Namespace("core_tasks")
	if err != nil {
		log.Fatalf("任务 namespace 初始化失败: %v", err)
	}
	globalTasks = core.NewTaskStore(taskNS)
	globalTasks.LoadPersisted()
	taskCleanupStop := make(chan struct{})
	go func() {
		t := time.NewTicker(time.Hour)
		defer t.Stop()
		for {
			select {
			case <-taskCleanupStop:
				return
			case <-t.C:
				globalTasks.Cleanup(7)
			}
		}
	}()

	// 终端管理器 + 闲置回收
	globalTerm = core.NewTermManager()
	go func() {
		t := time.NewTicker(5 * time.Minute)
		defer t.Stop()
		for {
			select {
			case <-taskCleanupStop:
				return
			case <-t.C:
				globalTerm.Cleanup(60)
			}
		}
	}()

	// 插件市场(回调: 安装/卸载后触发接口库重新扫描端点)
	storeNS, err := sd.Namespace("core_store")
	if err != nil {
		log.Fatalf("插件市场 namespace 初始化失败: %v", err)
	}
	globalStore = core.NewStore(storeNS, cfg.PluginsDir, func() {
		globalPX.Reload()
		if globalSUP != nil {
			globalSUP.Rescan()
		}
	})
	// 卸载前先停进程: 否则插件进程会变成持有已删文件的孤儿,
	// 且 supervisor 记录不消失 → 界面上看着像"卸载失败"。
	// ★ 这里必须在 globalSUP 创建【之前】就注册(store 先于 supervisor 初始化),
	//   所以闭包里对 globalSUP 做 nil 判断 —— 调用发生在运行期, 那时它已就绪。
	globalStore.SetRemoveHook(func(name string) {
		if globalSUP == nil {
			return
		}
		if err := globalSUP.RemovePlugin(name); err != nil {
			log.Printf("[store] 卸载前停止 %s 失败: %v", name, err)
		}
	})
	// 装完启动插件: 插件"装上却不跑"是最常见的困惑来源 ——
	// 用户看到"已安装"却没有任何反应, 还得自己去管理面板点启动。
	// 同时打开开机自启, 否则面板一重启它又静默停掉(踩过的坑)。
	globalStore.SetStartHook(func(name string) {
		if globalSUP == nil {
			return
		}
		if err := globalSUP.SetAutostart(name, true); err != nil {
			log.Printf("[store] %s 设置开机自启失败: %v", name, err)
		}
		if err := globalSUP.StartPlugin(name); err != nil {
			log.Printf("[store] %s 启动失败: %v", name, err)
		}
	})
	// 环境预检与报告: 落盘前查一遍(硬冲突就不装), 落盘后给一份报告。
	// 具体跑 shell 的实现留在 pluginrt 里, core 只管编排。
	globalStore.SetEnvHooks(
		func(dir string) (bool, string) {
			rep := buildEnvReportFor(dir, 0)
			if rep == nil {
				return true, ""
			}
			// 只有"端口被别人占"这种硬冲突才中止安装;
			// 缺依赖、缺外部客户端不中止 —— 装上去至少列表里能看到、能看懂缺什么。
			for _, it := range rep.Items {
				if it.Required && it.Status == pluginrt.StatusMissing && it.Kind == "port" {
					return false, fmt.Sprintf("%s: %s", it.Label, it.Detail)
				}
			}
			return true, ""
		},
		func(dir string) map[string]interface{} {
			rep := buildEnvReportFor(dir, 0)
			if rep == nil {
				return nil
			}
			b, err := json.Marshal(rep)
			if err != nil {
				return nil
			}
			var m map[string]interface{}
			if err := json.Unmarshal(b, &m); err != nil {
				return nil
			}
			return m
		},
	)

	// 移动端 REST 访问密钥: /<插件名>/api/... 这条前缀通道不走登录中间件,
	// 此前是裸奔的。现在一律要求密钥(App 携带), 密钥存 KV、可在设置里重置。
	if auth.RESTKeyRequired() {
		k, err := auth.LoadAPIKey(storeNS)
		if err != nil {
			// 与闸门同样的取舍: 不为一个密钥让面板起不来。但通道要默认拒绝,
			// 不能因为生成失败就悄悄放行。
			log.Printf("[restkey] 访问密钥初始化失败, 插件前缀通道将拒绝所有请求: %v", err)
		} else {
			globalAPIKey = k
			log.Printf("[restkey] 移动端访问密钥已启用(设置页可查看/重置)")
		}
	} else {
		log.Printf("[restkey] 警告: 访问密钥校验已关闭(RC_REST_KEY=off), 插件数据对局域网开放")
	}

	// 插件库口令闸门: 默认不启用 —— 不设环境变量时市场无需口令。
	// 需要挡插件内容的部署显式开启:
	//   Environment=RC_STORE_GATE=on
	//   Environment=RC_STORE_GATE_HASH=$6$...   (raincough -hash-password 生成)
	if auth.GateEnabled() {
		g, err := auth.NewStoreGate(storeNS)
		if err != nil {
			// 不 Fatalf: 配置写错不该让整个面板起不来。降级为"不锁"并大声提示,
			// 运维在 journal 里一眼能看到; 悄悄启动一个以为锁着其实没锁的闸门
			// 比直接不锁更危险。
			log.Printf("[gate] 闸门未启用: %v", err)
		} else {
			globalGate = g
			log.Printf("[gate] 插件库已上锁: 拉取清单/安装/更新需口令")
		}
	} else {
		log.Printf("[gate] 插件库闸门未启用(默认): 市场无需口令")
	}

	// 插件 supervisor(接管所有 v4 后端进程: fork/exec + backoff + 日志)
	globalSUP = supervisor.New(supervisor.Options{
		PluginsDir:  cfg.PluginsDir,
		LogDir:      filepath.Join(cfg.DataDir, "log", "plugins"),
		RestartMax:  cfg.PluginRestartMax,
		BackoffBase: time.Second,
		BackoffMax:  30 * time.Second,
		StartGrace:  5 * time.Second,
		UDSDir:      os.Getenv("RC_UDS_DIR"),
	}, sd)
	if err := globalSUP.Start(); err != nil {
		log.Printf("[supervisor] 启动失败(继续运行): %v", err)
	}
	defer globalSUP.Shutdown()

	// 握手桥接: PluginX.acceptLoop 接受到连接 → supervisor.ConnSeen(name)
	if globalPX != nil && globalSUP != nil {
		globalPX.SetOnConnSeen(func(name string) { globalSUP.ConnSeen(name) })
	}

	// 清理「面板内直接安装」中途崩溃留下的半成品目录(install 期临时目录)
	if n := core.CleanupStaleInstalling(cfg.PluginsDir); n > 0 {
		log.Printf("[store] 清理 %d 个安装残留目录", n)
	}

	// 终端主机/常用命令存储
	initTermNS(sd)

	// 系统功能注册为接口库内置 Provider(接口总览 source=system)
	registerSystemProviders(globalPX)

	// 工作台常驻历史: 每秒采样追加 data/workspace-history.ndjson
	globalWSH = core.NewWSHistory(filepath.Join(cfg.DataDir, "workspace-history.ndjson"))
	globalWSH.Start(sysMon)

	s := &server{cfg: cfg, sd: sd, sup: globalSUP, selfPort: *port,
		ddos:        ddos.NewManager(ddos.Limits{MaxConcurrency: 64, MaxDurationSec: 300, MaxJobs: 4}),
		ddosAttacks: make(map[string]*panelAttack)}
	if err := s.ensureSelfNode(*port); err != nil {
		log.Printf("[ddos] 本机节点注册失败(继续启动): %v", err)
	}
	s.loadDDoSHistory()
	s.ext = newExtensionManager(s)
	s.startScheduler()
	// 上次更新已应用且当前就跑在那个版本上 → 重启已生效, 清掉"待重启"标记。
	// 不做这件事的话, 外部 systemctl restart / 掉电重启后前端会永远提示"待重启"。
	s.reconcileUpdateState()
	mux := http.NewServeMux()

	// 鉴权: 除登录接口外的所有 /api/ 路由要求 session
	// session 长期有效(默认 30 天), 用户感知"永久保留"
	initPanelTokens(cfg.DataDir)
	authMgr, err := auth.New(auth.Options{
		DataDir:       cfg.DataDir,
		AdminPassword: os.Getenv("RC_ADMIN_PASSWORD"),
		TokenCheck: func(r *http.Request) bool {
			return panelTokens != nil && panelTokens.check(r)
		},
	})
	if err != nil {
		log.Fatalf("鉴权模块初始化失败: %v", err)
	}
	authMgr.Routes(mux)

	s.routes(mux)

	httpServer := &http.Server{
		Addr:              fmt.Sprintf("0.0.0.0:%d", *port),
		Handler:           s.ext.wrap(authMgr.Middleware(mux)),
		ReadHeaderTimeout: 10 * time.Second,
	}
	if cfg.HTTPReadTimeout > 0 {
		httpServer.ReadTimeout = time.Duration(cfg.HTTPReadTimeout) * time.Second
	}
	if cfg.HTTPWriteTimeout > 0 {
		// 0=不设(SSE 终端/大文件下载不能有写超时)
		httpServer.WriteTimeout = time.Duration(cfg.HTTPWriteTimeout) * time.Second
	}
	if cfg.HTTPIdleTimeout > 0 {
		httpServer.IdleTimeout = time.Duration(cfg.HTTPIdleTimeout) * time.Second
	}

	// 优雅退出
	sig := make(chan os.Signal, 1)
	signal.Notify(sig, os.Interrupt, syscall.SIGTERM)
	go func() {
		<-sig
		close(taskCleanupStop)
		if s.ddos != nil {
			s.ddos.StopAll()
		}
		if s.ext != nil {
			s.ext.stopAll()
		}
		if globalWSH != nil {
			globalWSH.Stop()
		}
		globalPX.Stop()
		sd.Close()
		ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer cancel()
		httpServer.Shutdown(ctx)
	}()

	log.Printf("RainCough Core v%s 已启动: http://0.0.0.0:%d", config.Version, *port)
	if err := httpServer.ListenAndServe(); err != nil && err != http.ErrServerClosed {
		log.Fatal(err)
	}
}

// routes 注册全部路由。
// 保留范围: 工作台 / 文件管理 / 终端 / 插件 / 设置 / 面板更新(常驻浮窗)。
func (s *server) routes(mux *http.ServeMux) {
	// ---- 工作台 ----
	mux.HandleFunc("/api/system", s.handleSystem)
	mux.HandleFunc("/api/system/", s.handleSystemSub)
	mux.HandleFunc("/api/workspace/history", s.handleWSHistory)
	mux.HandleFunc("/api/disks", s.handleDisks)
	mux.HandleFunc("/api/disks/unmount", s.handleDiskUnmount)
	// 多盘存储策略：阈值到了自动切下一块盘（只影响新写入）
	mux.HandleFunc("/api/storage", s.handleStorage)
	mux.HandleFunc("/api/storage/target", s.handleStorageTarget)
	mux.HandleFunc("/api/net/status", s.handleNetStatus)

	// ---- 文件管理 ----
	mux.HandleFunc("/api/fm/ops", s.handleFmOps)  // 列表只在无子路径时生效
	mux.HandleFunc("/api/fm/ops/", s.handleFmOps) // {id}/cancel/download
	mux.HandleFunc("/api/fm/unzip", s.handleFmUnzip)
	mux.HandleFunc("/api/fm/", s.handleFm)

	// ---- 任务队列(插件安装/文件批量操作共用) ----
	mux.HandleFunc("/api/tasks", s.handleTasks)
	mux.HandleFunc("/api/tasks/", s.handleTaskDetail)
	mux.HandleFunc("/api/tasks/purge", s.handleTasksPurge)

	// 节点管理（生图/推理/训练节点）
	mux.HandleFunc("/api/nodes", s.handleNodes)
	mux.HandleFunc("/api/nodes/delete", s.handleNodeDelete)
	mux.HandleFunc("/api/nodes/test", s.handleNodeTest)
	mux.HandleFunc("/api/nodes/status", s.handleNodeStatus)
	mux.HandleFunc("/api/nodes/ssh-test", s.handleNodeSSHTest)
	mux.HandleFunc("/api/nodes/install", s.handleNodeInstall)
	mux.HandleFunc("/api/nodes/power", s.handleNodePower)
	mux.HandleFunc("/api/nodes/preflight", s.handleNodePreflight)
	mux.HandleFunc("/api/node-jobs", s.handleNodeJobs)
	mux.HandleFunc("/api/node-jobs/status", s.handleNodeJobStatus)
	mux.HandleFunc("/api/node-jobs/models", s.handleNodeModels)
	mux.HandleFunc("/api/node-jobs/cancel", s.handleNodeJobCancel)
	mux.HandleFunc("/api/node-jobs/image", s.handleNodeJobImage)
	mux.HandleFunc("/api/node-train", s.handleNodeTrainState)
	mux.HandleFunc("/api/node-train/start", s.handleNodeTrainStart)
	mux.HandleFunc("/api/node-train/stop", s.handleNodeTrainStop)
	mux.HandleFunc("/api/node-datasets", s.handleNodeDatasets)
	mux.HandleFunc("/api/node-datasets/create", s.handleNodeDatasetCreate)
	mux.HandleFunc("/api/node-datasets/upload", s.handleNodeDatasetUpload)
	mux.HandleFunc("/api/node-datasets/caption", s.handleNodeDatasetCaption)
	mux.HandleFunc("/api/node-datasets/delete", s.handleNodeDatasetDelete)

	// ---- DDoS 控制面(FRTool 使用 X-RC-Key；节点管理仍 session-only) ----
	mux.HandleFunc("/api/ddos/nodes", s.handleDDoSNodes)
	mux.HandleFunc("/api/ddos/methods", s.handleDDoSMethods)
	mux.HandleFunc("/api/ddos/jobs", s.handleDDoSJobs)
	mux.HandleFunc("/api/ddos/jobs/", s.handleDDoSJobSub)
	mux.HandleFunc("/api/ddos/history", s.handleDDoSHistory)
	// ---- 本机节点端点(独立 Bearer node token，不走 session) ----
	mux.HandleFunc("/node/v1/", s.handleNodeV1)

	// ---- 终端 ----
	mux.HandleFunc("/api/terminal/open", s.handleTermOpen)
	mux.HandleFunc("/api/terminal/stream", s.handleTermStream)
	mux.HandleFunc("/api/terminal/input", s.handleTermInput)
	mux.HandleFunc("/api/terminal/resize", s.handleTermResize)
	mux.HandleFunc("/api/terminal/close", s.handleTermClose)
	mux.HandleFunc("/api/terminal/hosts", s.handleTermHosts)
	mux.HandleFunc("/api/terminal/hosts/set_sort", s.handleTermHostsSetSort)
	mux.HandleFunc("/api/terminal/commands", s.handleTermCommands)
	mux.HandleFunc("/api/terminal/ws_token", s.handleWsToken)

	// ---- 插件市场 ----
	mux.HandleFunc("/api/store/gate", s.handleStoreGate)  // 闸门状态(需口令才可拉清单/装插件)
	mux.HandleFunc("/api/store/gate/", s.handleStoreGate) // /unlock  /lock
	mux.HandleFunc("/api/store/settings", s.handleStoreSettings)
	mux.HandleFunc("/api/store/ping", s.handleStorePing)
	mux.HandleFunc("/api/store/github-check", s.handleStoreGitHubCheck)
	mux.HandleFunc("/api/store/registry", s.handleStoreRegistry)
	mux.HandleFunc("/api/store/changelog", s.handleStoreChangelog)
	mux.HandleFunc("/api/store/plugin/install", s.handleStorePluginInstall)
	mux.HandleFunc("/api/store/plugin/upload", s.handleStorePluginUpload) // 面板内直接安装(本地包)
	mux.HandleFunc("/api/store/plugin/update", s.handleStorePluginUpdate)
	mux.HandleFunc("/api/store/plugin/remove", s.handleStorePluginRemove)

	// ---- 面板版本与更新(常驻浮窗) ----
	mux.HandleFunc("/api/panel/version", s.handlePanelVersion)
	mux.HandleFunc("/api/panel/restkey", s.handleRESTKey) // 移动端访问密钥(查看/重置)
	mux.HandleFunc("/api/panel/install-command", s.handlePanelInstallCommand)
	mux.HandleFunc("/api/panel/update/check", s.handlePanelUpdateCheck)
	mux.HandleFunc("/api/panel/update/state", s.handlePanelUpdateState)
	mux.HandleFunc("/api/panel/update/apply", s.handlePanelUpdateApply)
	mux.HandleFunc("/api/panel/update/upload", s.handlePanelUpdateUpload) // 本地上传面板包(不走 GitHub Release)
	mux.HandleFunc("/api/panel/update/restart", s.handlePanelUpdateRestart)
	mux.HandleFunc("/api/panel/update/log", s.handlePanelUpdateLog)
	mux.HandleFunc("/api/panel/update/rollback", s.handlePanelUpdateRollback)

	// ---- 插件 ----
	mux.HandleFunc("/api/plugins", s.handlePlugins)        // 列表
	mux.HandleFunc("/api/plugins/rescan", s.handlePlugins) // 重新扫描插件目录
	mux.HandleFunc("/api/extensions", s.handleExtensions)
	mux.HandleFunc("/api/extensions/", s.handleExtensionSub)
	mux.HandleFunc("/api/ext/", s.ext.handleProxy)
	mux.HandleFunc("/api/response-codes/", s.handleResponseCodes)
	mux.HandleFunc("/api/response-codes/core", s.handleCoreResponseCodes)
	// 运行时能力(支持哪些语言 / 各解释器是否就绪)。前端据此判断"语言是否受支持",
	// 不再自己硬编码白名单 —— 两处各写一份必然脱节(曾导致 JMComic 被误标"不兼容 v6")。
	mux.HandleFunc("/api/plugins/runtime", s.handlePluginsRuntime)
	mux.HandleFunc("/api/plugins/", s.handlePlugin) // 网关+资产+删除

	// ---- 接口库 v4(自注册/接口总线/健康) ----
	mux.HandleFunc("/api/interfaces", globalPX.HandleIfacesCatalog)
	mux.HandleFunc("/api/interfaces/", globalPX.HandleIfacesRoutes)
	mux.HandleFunc("/api/services/health", globalPX.HandleServicesHealth)
	mux.HandleFunc("/api/audit", globalPX.HandleAudit)
	mux.HandleFunc("/api/plugin-config", s.handlePluginConfig)
	mux.HandleFunc("/api/plugin-config/list", s.handlePluginConfigList)
	mux.HandleFunc("/api/plugin-deps", s.handlePluginDeps)
	mux.HandleFunc("/api/tokens", s.handleTokens)
	mux.HandleFunc("/api/assets", s.handleAssets)
	mux.HandleFunc("/api/assets/delete", s.handleAssetDelete)
	mux.HandleFunc("/api/assets/rename", s.handleAssetRename)
	mux.HandleFunc("/api/assets/archive", s.handleAssetArchive)
	mux.HandleFunc("/api/assets/archive/entry", s.handleAssetArchiveEntry)
	mux.HandleFunc("/api/assets/doc", s.handleAssetDoc)
	mux.HandleFunc("/api/assets/zip", s.handleAssetsZip)
	mux.HandleFunc("/api/secrets", s.handleSecrets)
	mux.HandleFunc("/api/backup", s.handleBackup)
	mux.HandleFunc("/api/backup/download", s.handleBackupDownload)
	mux.HandleFunc("/api/backup/restore", s.handleBackupRestore)
	mux.HandleFunc("/api/schedules", s.handleSchedules)
	mux.HandleFunc("/api/schedules/run", s.handleScheduleRun)
	mux.HandleFunc("/api/notifications/state", s.handleNotificationState)
	mux.HandleFunc("/api/services/health/log", globalPX.HandleServiceLog)
	mux.HandleFunc("/api/services/list", s.handleServicesList)
	mux.HandleFunc("/api/services/action", s.handleServicesAction)
	mux.HandleFunc("/api/services/log", s.handleServicesLog)
	mux.HandleFunc("/api/services/autostart", s.handleServicesAutostart)

	// ---- 静态前端(public/) ----
	webDir := filepath.Join(s.cfg.BaseDir, "public")
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		// ★ 插件 REST 桥的"前缀式"入口: /<插件名>/api/plugins/...
		//
		// 背景: 配套 Android App(JMReader)把 baseUrl 和固定路径拼起来用, 即
		//   App 里填 http://host:3910/JMComic
		//   实际请求 http://host:3910/JMComic/api/plugins/jmcomic/search?...
		// 这里把 "/<插件名>" 剥掉还原成 "/api/plugins/...", 再交给正常分发。
		//
		// 为什么用这个前缀而不是直接放开 /api/plugins 的鉴权:
		//   /api/ 前缀会经过登录中间件, 而 App 没有登录能力; 走非 /api/ 前缀
		//   就完全不用动鉴权逻辑 —— 少改一处就少一处风险。
		if s.rewritePluginPrefix(w, r) {
			return
		}
		serveStatic(w, r, webDir)
	})
}

// rewritePluginPrefix 处理 /<插件名>/api/... 形式的请求, 返回 true 表示已处理。
//
// 只改写"第一段是已注册插件名、第二段起是 api/"的路径, 其余(含正常 SPA 路由)
// 一律不动 —— 避免把 /settings、/plugins 这类前端路由误当成插件前缀。
func (s *server) rewritePluginPrefix(w http.ResponseWriter, r *http.Request) bool {
	p := strings.TrimPrefix(r.URL.Path, "/")
	seg, rest, found := strings.Cut(p, "/")
	if !found || seg == "" {
		return false
	}
	// 必须是 <插件名>/api/... 形态
	if !strings.HasPrefix(rest, "api/") {
		return false
	}
	name := globalPX.ResolveName(seg)
	if name == "" {
		return false // 不是插件名 → 交给静态/SPA
	}

	// ★ 访问密钥: 前缀通道绕开了登录中间件, 这里是唯一的关卡。
	//   不开这个口子的话, 局域网内知道地址就能把插件数据全拉走。
	if auth.RESTKeyRequired() {
		if globalAPIKey == nil || !globalAPIKey.Check(r) {
			writeJSON(w, http.StatusUnauthorized, map[string]interface{}{
				"error": "缺少或错误的访问密钥",
				"hint":  "面板「设置 → 移动端访问」里查看密钥；App 里填同一个值(请求头 " + auth.RESTKeyHeader + " 或 ?" + auth.RESTKeyQuery + "=)",
			})
			return true
		}
	}
	// 还原成面板标准路径并就地分发(不改 http.Request 的不可变字段之外的东西,
	// 直接调目标 handler 更省事; URL.Path 需要临时改写以便各 handler 解析)
	orig := r.URL.Path
	r.URL.Path = "/" + rest
	defer func() { r.URL.Path = orig }()

	switch {
	case r.URL.Path == "/api/plugins" || r.URL.Path == "/api/plugins/":
		s.handlePlugins(w, r)
		return true
	case strings.HasPrefix(r.URL.Path, "/api/plugins/"):
		s.handlePlugin(w, r)
		return true
	}
	r.URL.Path = orig
	return false
}

func (s *server) handlePlugins(w http.ResponseWriter, r *http.Request) {
	// POST /api/plugins/rescan —— 重新扫描插件目录。
	//
	// ★ 为什么需要: 插件目录被外部改动(手工改文件、部署脚本覆盖、
	//   面板重启时正好在写文件)后, supervisor 里的登记是旧的,
	//   新装的插件不会出现、消失的插件也还在 —— 只能重启面板才自愈。
	//   实测踩过: 面板重启时插件文件写到一半 → 启动扫描跳过了它 →
	//   之后插件一直"不存在", 但文件是好的。
	if r.Method == http.MethodPost && strings.HasSuffix(r.URL.Path, "/rescan") {
		globalPX.Reload()
		if globalSUP != nil {
			globalSUP.Rescan()
		}
		writeJSON(w, http.StatusOK, map[string]interface{}{
			"ok":     true,
			"reload": globalPX.ListPlugins(),
		})
		return
	}
	if r.Method != http.MethodGet {
		writeJSON(w, http.StatusMethodNotAllowed, map[string]interface{}{"error": "仅支持 GET"})
		return
	}
	writeJSON(w, http.StatusOK, globalPX.ListPlugins())
}

// handlePluginsRuntime GET /api/plugins/runtime
//
// 返回面板支持的插件后端语言与各解释器就绪状态。
// 前端用它判断"某插件的语言是否受支持", 而不是自己维护一份白名单 ——
// 两处各写一份判断必然脱节(2026-10-17: 前端写着 lang!=='go' 即不兼容,
// 后端其实已支持 py/php/java/node, 导致 JMComic 被误标"不兼容 v6")。
//
// 结果缓存 30s: 探测要遍历 PATH, 不必每个页面都跑; 但装了解释器后能较快反映。
func (s *server) handlePluginsRuntime(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		writeJSON(w, http.StatusMethodNotAllowed, map[string]interface{}{"error": "仅支持 GET"})
		return
	}
	pluginsRuntimeMu.Lock()
	if pluginsRuntimeAt.IsZero() || time.Since(pluginsRuntimeAt) > 30*time.Second {
		pluginsRuntimeCache = pluginrt.Probe()
		pluginsRuntimeAt = time.Now()
	}
	info := pluginsRuntimeCache
	pluginsRuntimeMu.Unlock()
	writeJSON(w, http.StatusOK, info)
}

var (
	pluginsRuntimeMu    sync.Mutex
	pluginsRuntimeCache pluginrt.RuntimeInfo
	pluginsRuntimeAt    time.Time
)

func (s *server) handlePlugin(w http.ResponseWriter, r *http.Request) {
	rest := strings.TrimPrefix(r.URL.Path, "/api/plugins/")
	rest = strings.Trim(rest, "/")
	if rest == "" {
		writeJSON(w, http.StatusOK, globalPX.ListPlugins())
		return
	}

	// ★ 声明式 REST 桥最先尝试: 插件在 plugin.json 的 backend.rest 里声明的路由
	//   (/api/plugins/<name>/album/{aid}、/cover/{aid} …) 给移动端 App 用。
	//   未声明则返回 false, 继续走下面的 assets / cache / invoke 等分支。
	//   放在 HasPlugin 之前, 是因为 App 传的插件名是小写(jmcomic), 而目录名是 JMComic,
	//   REST 层自己做大小写不敏感解析。
	if globalPX.HandlePluginREST(w, r) {
		return
	}

	parts := strings.SplitN(rest, "/", 2)
	name := parts[0]
	sub := ""
	if len(parts) > 1 {
		sub = parts[1]
	}
	if !globalPX.HasPlugin(name) {
		writeJSON(w, http.StatusNotFound, map[string]interface{}{"error": "插件未注册: " + name})
		return
	}

	// ★ 声明式 REST 桥优先: 插件在 plugin.json 里声明的路由(/api/plugins/<name>/album/{aid} …)
	//   供移动端 App 使用。未声明则返回 false, 继续走下面的 assets/cache/invoke 等分支。
	if globalPX.HandlePluginREST(w, r) {
		return
	}

	switch {
	case r.Method == http.MethodGet && sub == "backups":
		s.handlePluginBackups(w, r, name)

	case r.Method == http.MethodPost && sub == "rollback":
		s.handlePluginRollback(w, r, name)

	case r.Method == http.MethodGet && sub == "":
		// 单插件信息(GenericPlugin 回退卡片用)
		for _, p := range globalPX.ListPlugins() {
			if p["name"] == name {
				writeJSON(w, http.StatusOK, p)
				return
			}
		}
		writeJSON(w, http.StatusNotFound, map[string]interface{}{"error": "插件信息不可用: " + name})

	case r.Method == http.MethodDelete && sub == "":
		// 删除插件目录(外部进程由用户自行停用)
		dir := filepath.Join(s.cfg.PluginsDir, name)
		if err := os.RemoveAll(dir); err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]interface{}{"error": err.Error()})
			return
		}
		writeJSON(w, http.StatusOK, map[string]interface{}{"message": "已移除插件目录: " + name})

	case r.Method == http.MethodGet && sub == "environment":
		// 环境检查(只读): 读 plugin.json 的 environment 块并逐项探测。
		// 放在 REST 桥之后、其他子路径之前 —— 未注册插件也能查,
		// 因为"插件起不来的时候"正是最需要看环境报告的时候。
		s.handlePluginEnvReport(w, r, name)

	case r.Method == http.MethodPost && sub == "environment/apply":
		// 环境准备(写操作): 执行清单里声明的 apply[] 步骤。
		// 与只读检查分开成两个端点, 是为了让"会不会改系统"这件事
		// 在路由层就一目了然 —— 审这个接口的人不用翻到函数体里才知道。
		s.handlePluginEnvApply(w, r, name)

	case sub == "invoke" && r.Method == http.MethodPost:
		globalPX.HandlePluginsInvoke(w, r)

	case r.Method == http.MethodGet && strings.HasPrefix(sub, "assets/"):
		globalPX.ServeAsset(w, r, name, strings.TrimPrefix(sub, "assets/"))

	case r.Method == http.MethodGet &&
		(strings.HasPrefix(sub, "cache/") || strings.HasPrefix(sub, "output/") || strings.HasPrefix(sub, "work/")):
		subdir := "cache"
		switch {
		case strings.HasPrefix(sub, "output/"):
			subdir = "output"
		case strings.HasPrefix(sub, "work/"):
			subdir = "work"
		}
		globalPX.ServePluginFile(w, r, name, subdir, strings.TrimPrefix(sub, subdir+"/"))

	default:
		writeJSON(w, http.StatusNotFound, map[string]interface{}{"error": "不支持的插件路径/方法: " + r.Method + " " + sub})
	}
}

// ---- 静态前端 ----
// 优先用二进制内嵌的 public/(单文件分发); 内嵌缺失时回退磁盘目录(开发期)。
var webFS fs.FS

func init() {
	if sub, err := fs.Sub(raincough.WebFS, "public"); err == nil {
		if _, err := fs.Stat(sub, "index.html"); err == nil {
			webFS = sub
		}
	}
}

func serveStatic(w http.ResponseWriter, r *http.Request, webDir string) {
	p := r.URL.Path
	// API 未知路径返回 JSON 404, 不落入 SPA fallback(否则缺路由伪装成 200 HTML)
	if strings.HasPrefix(p, "/api/") {
		writeJSON(w, http.StatusNotFound, map[string]interface{}{"error": "not found: " + p})
		return
	}
	if p == "/" {
		p = "/index.html"
	}
	// index.html 与静态资源都禁缓存(否则升级后仍拿旧 bundle)
	w.Header().Set("Cache-Control", "no-cache, no-store, must-revalidate")

	if webFS != nil {
		name := strings.TrimPrefix(path.Clean(p), "/")
		if _, err := fs.Stat(webFS, name); err != nil {
			name = "index.html" // SPA fallback
		}
		b, err := fs.ReadFile(webFS, name)
		if err != nil {
			http.NotFound(w, r)
			return
		}
		if ct := mime.TypeByExtension(path.Ext(name)); ct != "" {
			w.Header().Set("Content-Type", ct)
		}
		_, _ = w.Write(b)
		return
	}

	full := filepath.Join(webDir, filepath.Clean(p))
	// 防穿越
	if !strings.HasPrefix(full, webDir) {
		http.NotFound(w, r)
		return
	}
	if _, err := os.Stat(full); err != nil {
		// SPA fallback
		full = filepath.Join(webDir, "index.html")
	}
	http.ServeFile(w, r, full)
}

func writeJSON(w http.ResponseWriter, code int, v interface{}) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	// 业务响应里带 code 时优先用作响应头；外层中间件不再覆盖。
	if m, ok := v.(map[string]any); ok {
		if c, ok := m["code"].(string); ok && strings.HasPrefix(c, "RC-") {
			w.Header().Set("X-RC-Code", c)
		}
	}
	w.WriteHeader(code)
	_ = json.NewEncoder(w).Encode(v)
}

// printMigrateReport 打印迁移报告(表格对齐, 中文宽度按 2 计)
func printMigrateReport(rep *legacy.Report) {
	mode := "迁移"
	if rep.DryRun {
		mode = "预演(不落盘)"
	}
	fmt.Printf("\n旧库 → KV %s\n", mode)
	fmt.Printf("  源: %s\n", rep.Src)
	fmt.Printf("  目标: %s\n\n", rep.Dst)
	if rep.WALWarning != "" {
		fmt.Printf("  ⚠ WAL: %s\n\n", rep.WALWarning)
	}

	fmt.Printf("  %-22s %-14s %6s %6s %6s  %s\n",
		"命名空间", "动作", "行数", "写入", "跳过", "说明")
	fmt.Printf("  %s\n", strings.Repeat("-", 92))
	for _, t := range rep.Tables {
		action := t.Action
		switch action {
		case "migrated":
			action = "已迁移"
		case "would-migrate":
			action = "将迁移"
		case "skipped":
			action = "跳过"
		}
		fmt.Printf("  %-22s %-14s %6d %6d %6d  %s\n",
			t.Namespace, action, t.Rows, t.Written, t.SkippedExisting, t.Reason)
	}
	fmt.Printf("  %s\n", strings.Repeat("-", 92))
	fmt.Printf("  合计: %d 行, 写入 %d 条, 耗时 %dms\n\n", rep.TotalRows, rep.TotalWritten, rep.DurationMS)

	if rep.DryRun {
		fmt.Println("这是预演。去掉 -migrate-dry-run 才会真正写入。")
		return
	}
	if rep.TotalWritten > 0 {
		fmt.Println("迁移完成。请确认面板已停止后重启: systemctl restart raincough.service")
	} else {
		fmt.Println("没有新数据需要迁移(目标已有这些键, 或已迁移过)。")
	}
}

// readPasswordLine 从 stdin 读一行密码(去尾部换行); 空则报错。
// 供 -set-password / -hash-password 使用(install.sh 通过管道传入, 避免密码出现在进程参数里)。
// dataDirForCLI 解析离线 CLI 应该写入的数据目录。
//
// 服务进程的 DataDir = <cwd>/data, 靠 systemd 的 WorkingDirectory 指到安装目录。
// 手工跑 CLI 时没有这层保证: 在 ~ 下执行会写到 ~/data, 面板永远读不到 ——
// 表现是"改了密码但没生效"。这里按以下顺序判定:
//  1. RC_DATA_DIR 显式指定 → 直接用它
//  2. cwd/data 已存在 → 说明就在安装目录里跑的, 用它
//  3. 否则退到可执行文件所在目录的 data(安装布局: <dir>/raincough + <dir>/data)
//
// 同时打印实际落点, 免得改了半天改到别处去。
func dataDirForCLI(cfg *config.Config) string {
	if os.Getenv("RC_DATA_DIR") != "" {
		return cfg.DataDir
	}
	if st, err := os.Stat(cfg.DataDir); err == nil && st.IsDir() {
		return cfg.DataDir
	}
	if exe, err := os.Executable(); err == nil {
		if real, err2 := filepath.EvalSymlinks(exe); err2 == nil {
			exe = real
		}
		alt := filepath.Join(filepath.Dir(exe), "data")
		if st, err := os.Stat(filepath.Dir(exe)); err == nil && st.IsDir() {
			fmt.Fprintf(os.Stderr,
				"[cli] 当前目录 %s 下没有 data/, 改用安装目录: %s\n", cfg.BaseDir, alt)
			return alt
		}
	}
	return cfg.DataDir
}

func readPasswordLine() (string, error) {
	r := bufio.NewReader(os.Stdin)
	line, err := r.ReadString('\n')
	if err != nil && line == "" {
		return "", fmt.Errorf("stdin 无输入: %w", err)
	}
	pw := strings.TrimRight(line, "\r\n")
	if pw == "" {
		return "", fmt.Errorf("密码不能为空")
	}
	return pw, nil
}
