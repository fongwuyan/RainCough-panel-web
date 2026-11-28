package main

import (
	"archive/zip"
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
)

// 官方扩展源默认放在面板仓的 extensions 分支。
// 支持改源；官方源默认仍指向这里。
const (
	officialExtRepo = "fongwuyan/RainCough-panel-web"
	officialExtRef  = "extensions"
	officialExtURL  = "https://raw.githubusercontent.com/" + officialExtRepo + "/" + officialExtRef + "/"
)

var officialExtURLs = []string{
	officialExtURL,
	"https://cdn.jsdelivr.net/gh/" + officialExtRepo + "@" + officialExtRef + "/",
	"https://ghproxy.net/" + officialExtURL,
	"https://gh-proxy.com/" + officialExtURL,
}

type extensionSource struct {
	ID          string   `json:"id"`
	Name        string   `json:"name"`
	URLs        []string `json:"urls"`
	Trust       string   `json:"trust"` // official / trusted / dev
	KeyID       string   `json:"key_id,omitempty"`
	PublicKey   string   `json:"public_key,omitempty"`
	Enabled     bool     `json:"enabled"`
	Priority    int      `json:"priority"`
	LastChecked int64    `json:"last_checked,omitempty"`
	ETag        string   `json:"etag,omitempty"`
	Status      string   `json:"status,omitempty"`
	LastError   string   `json:"last_error,omitempty"`
}

type extensionIntegration struct {
	Mode    string   `json:"mode"` // isolated / integrated
	Impacts []string `json:"impacts,omitempty"`
}

type extensionFeedItem struct {
	ID           string               `json:"id"`
	Name         string               `json:"name"`
	Version      string               `json:"version"`
	Kind         string               `json:"kind"`
	Summary      string               `json:"summary"`
	Description  string               `json:"description"`
	PanelMin     string               `json:"panel_min"`
	PanelMax     string               `json:"panel_max"`
	Size         int64                `json:"size"`
	SHA256       string               `json:"sha256"`
	Package      string               `json:"package"`
	PackageURL   string               `json:"package_url"`
	PublishedAt  int64                `json:"published_at"`
	Permissions  []string             `json:"permissions"`
	Integration  extensionIntegration `json:"integration"`
	Runtime      map[string]any       `json:"runtime,omitempty"`
	Capabilities []string             `json:"capabilities,omitempty"`
	SourceID     string               `json:"source_id,omitempty"`
}

type extensionFeed struct {
	Schema      int                 `json:"schema"`
	Channel     string              `json:"channel"`
	GeneratedAt int64               `json:"generated_at"`
	KeyID       string              `json:"key_id"`
	Extensions  []extensionFeedItem `json:"extensions"`
}

type extensionRecord struct {
	ID           string               `json:"id"`
	Name         string               `json:"name"`
	Version      string               `json:"version"`
	Kind         string               `json:"kind"`
	Summary      string               `json:"summary"`
	SourceID     string               `json:"source_id"`
	Integration  extensionIntegration `json:"integration"`
	Permissions  []string             `json:"permissions"`
	InstalledAt  int64                `json:"installed_at"`
	Enabled      bool                 `json:"enabled"`
	Running      bool                 `json:"running"`
	Dir          string               `json:"dir"`
	Runtime      map[string]any       `json:"runtime,omitempty"`
	Contributes  map[string]any       `json:"contributes,omitempty"`
	Capabilities []string             `json:"capabilities,omitempty"`
	Previous     string               `json:"previous,omitempty"`
	// CatalogVersion 仅响应码扩展使用
	CatalogVersion string `json:"catalog_version,omitempty"`
}

type extensionState struct {
	Sources        []extensionSource          `json:"sources"`
	Active         map[string]extensionRecord `json:"active"`
	Pins           map[string]string          `json:"pins,omitempty"`
	CatalogVersion string                     `json:"catalog_version,omitempty"`
}

type responseCodeDef struct {
	Code       string `json:"code"`
	Kind       string `json:"kind"`
	HTTP       int    `json:"http"`
	Severity   string `json:"severity"`
	Retryable  bool   `json:"retryable"`
	Action     string `json:"action"`
	MessageKey string `json:"message_key"`
	Message    string `json:"message,omitempty"`
}

type extensionManager struct {
	mu        sync.RWMutex
	procMu    sync.Mutex
	server    *server
	dataDir   string
	baseDir   string
	state     extensionState
	feed      []extensionFeedItem
	feedErr   string
	conflicts []string
	codes     []responseCodeDef
	procs     map[string]*sidecarProc
}

type sidecarProc struct {
	pid   int
	port  int
	token string
	cmd   *exec.Cmd
}

func newExtensionManager(s *server) *extensionManager {
	m := &extensionManager{
		server:  s,
		dataDir: filepath.Join(s.cfg.DataDir, "extensions"),
		baseDir: s.cfg.BaseDir,
		state: extensionState{
			Active: map[string]extensionRecord{},
		},
		procs: map[string]*sidecarProc{},
	}
	_ = os.MkdirAll(filepath.Join(m.dataDir, ".staging"), 0o755)
	m.load()
	if len(m.state.Sources) == 0 {
		m.state.Sources = []extensionSource{defaultOfficialSource()}
		m.save()
	}
	m.reloadActive()
	go func() {
		time.Sleep(300 * time.Millisecond)
		_ = m.refreshAll()
		m.startEnabledSidecars()
	}()
	return m
}

func (m *extensionManager) startEnabledSidecars() {
	installed := m.installed()
	for _, rec := range installed {
		if rec.Enabled && runtimeType(rec) == "sidecar" {
			_ = m.startExtension(rec.ID)
		}
	}
}

func defaultOfficialSource() extensionSource {
	return extensionSource{
		ID:        "official",
		Name:      "RainCough 官方",
		URLs:      append([]string(nil), officialExtURLs...),
		Trust:     "official",
		KeyID:     "official-2026",
		PublicKey: "TVVd5kl5KpUXzcRZUQvRDZ3EFTK+mrDTrhYJp189LWo=",
		Enabled:   true,
		Priority:  0,
		Status:    "unchecked",
	}
}

func (m *extensionManager) statePath() string { return filepath.Join(m.dataDir, "state.json") }
func (m *extensionManager) catalogPath(id, version string) string {
	return filepath.Join(m.dataDir, safeExtensionID(id), safeExtensionVersion(version), "codes", "core.json")
}

func (m *extensionManager) load() {
	b, err := os.ReadFile(m.statePath())
	if err == nil {
		_ = json.Unmarshal(b, &m.state)
	}
	if m.state.Active == nil {
		m.state.Active = map[string]extensionRecord{}
	}
	if m.state.Pins == nil {
		m.state.Pins = map[string]string{}
	}
	m.applySourceDefaults()
}

func (m *extensionManager) applySourceDefaults() {
	for i := range m.state.Sources {
		if m.state.Sources[i].ID == "official" {
			if len(m.state.Sources[i].URLs) <= 2 {
				m.state.Sources[i].URLs = append([]string(nil), officialExtURLs...)
			}
			if m.state.Sources[i].Name == "" {
				m.state.Sources[i].Name = "RainCough 官方"
			}
			if m.state.Sources[i].PublicKey == "" {
				m.state.Sources[i].PublicKey = "TVVd5kl5KpUXzcRZUQvRDZ3EFTK+mrDTrhYJp189LWo="
			}
		}
	}
}

func (m *extensionManager) save() {
	b, err := json.MarshalIndent(m.state, "", "  ")
	if err != nil {
		return
	}
	_ = os.MkdirAll(m.dataDir, 0o755)
	_ = os.WriteFile(m.statePath(), b, 0o600)
}

func (m *extensionManager) reloadActive() {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.codes = nil
	m.state.CatalogVersion = ""
	for id, rec := range m.state.Active {
		if !rec.Enabled || rec.ID != "response-codes" {
			continue
		}
		if !extensionHas(rec, "response_codes.read", "response_codes") {
			continue
		}
		b, err := os.ReadFile(filepath.Join(rec.Dir, "codes", "core.json"))
		if err != nil {
			continue
		}
		var cat struct {
			Schema         int               `json:"schema"`
			CatalogVersion string            `json:"catalog_version"`
			Codes          []responseCodeDef `json:"codes"`
		}
		if json.Unmarshal(b, &cat) != nil {
			continue
		}
		m.codes = cat.Codes
		m.state.CatalogVersion = cat.CatalogVersion
		rec.CatalogVersion = cat.CatalogVersion
		m.state.Active[id] = rec
	}
}

func (m *extensionManager) catalogVersion() string {
	m.mu.RLock()
	defer m.mu.RUnlock()
	if m.state.CatalogVersion == "" {
		return "core-min"
	}
	return m.state.CatalogVersion
}

func (m *extensionManager) sources() []extensionSource {
	m.mu.RLock()
	defer m.mu.RUnlock()
	out := append([]extensionSource(nil), m.state.Sources...)
	sort.Slice(out, func(i, j int) bool { return out[i].Priority < out[j].Priority })
	return out
}

func (m *extensionManager) installed() []extensionRecord {
	m.mu.RLock()
	defer m.mu.RUnlock()
	out := make([]extensionRecord, 0, len(m.state.Active))
	for _, v := range m.state.Active {
		if runtimeType(v) == "sidecar" {
			v.Running = m.sidecarPort(v.ID) > 0
		} else {
			v.Running = v.Enabled
		}
		out = append(out, v)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	return out
}

func (m *extensionManager) available() []extensionFeedItem {
	m.mu.RLock()
	defer m.mu.RUnlock()
	installed := map[string]bool{}
	for id := range m.state.Active {
		installed[id] = true
	}
	out := make([]extensionFeedItem, 0)
	for _, it := range m.feed {
		if !installed[it.ID] {
			out = append(out, it)
		}
	}
	return out
}

func (m *extensionManager) normalizeFeed() {
	m.mu.Lock()
	defer m.mu.Unlock()
	groups := map[string][]extensionFeedItem{}
	for _, it := range m.feed {
		groups[it.ID] = append(groups[it.ID], it)
	}
	priorities := map[string]int{}
	for _, s := range m.state.Sources {
		priorities[s.ID] = s.Priority
	}
	var out []extensionFeedItem
	var conflicts []string
	for id, items := range groups {
		sort.SliceStable(items, func(i, j int) bool {
			if items[i].Version != items[j].Version {
				return versionLess(items[j].Version, items[i].Version)
			}
			return priorities[items[i].SourceID] < priorities[items[j].SourceID]
		})
		best := items[0]
		if pin := m.state.Pins[id]; pin != "" {
			for _, it := range items {
				if it.SourceID == pin {
					best = it
					break
				}
			}
		}
		out = append(out, best)
		for _, other := range items[1:] {
			if other.Version == best.Version && !strings.EqualFold(other.SHA256, best.SHA256) {
				conflicts = append(conflicts, fmt.Sprintf("%s %s: %s 与 %s 哈希不一致", id, best.Version, best.SourceID, other.SourceID))
			}
		}
	}
	m.feed = out
	m.conflicts = conflicts
}

func (m *extensionManager) updates() []extensionFeedItem {
	m.mu.RLock()
	defer m.mu.RUnlock()
	out := make([]extensionFeedItem, 0)
	for id, rec := range m.state.Active {
		for _, it := range m.feed {
			if it.ID == id && versionLess(rec.Version, it.Version) {
				out = append(out, it)
				break
			}
		}
	}
	return out
}

func versionLess(a, b string) bool {
	pa := strings.Split(strings.TrimPrefix(a, "v"), ".")
	pb := strings.Split(strings.TrimPrefix(b, "v"), ".")
	for i := 0; i < len(pa) || i < len(pb); i++ {
		var x, y int
		if i < len(pa) {
			x, _ = strconv.Atoi(pa[i])
		}
		if i < len(pb) {
			y, _ = strconv.Atoi(pb[i])
		}
		if x != y {
			return x < y
		}
	}
	return false
}

func (m *extensionManager) findFeed(id, version string) (extensionFeedItem, bool) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	for _, it := range m.feed {
		if it.ID == id && (version == "" || it.Version == version) {
			return it, true
		}
	}
	return extensionFeedItem{}, false
}

func (m *extensionManager) findSource(id string) (extensionSource, bool) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	for _, s := range m.state.Sources {
		if s.ID == id {
			return s, true
		}
	}
	return extensionSource{}, false
}

func (m *extensionManager) refreshAll() error {
	m.mu.RLock()
	srcs := append([]extensionSource(nil), m.state.Sources...)
	m.mu.RUnlock()
	var errs []string
	for _, s := range srcs {
		if !s.Enabled {
			continue
		}
		if err := m.refreshSource(s); err != nil {
			errs = append(errs, s.ID+": "+err.Error())
		}
	}
	m.mu.Lock()
	m.feedErr = strings.Join(errs, "; ")
	m.mu.Unlock()
	if len(errs) > 0 {
		return errors.New(m.feedErr)
	}
	return nil
}

func (m *extensionManager) refreshSource(src extensionSource) error {
	feed, body, err := m.fetchFeed(src)
	if err != nil {
		m.setSourceError(src.ID, err)
		return err
	}
	if err := m.verifyFeed(src, body); err != nil {
		m.setSourceError(src.ID, err)
		return err
	}
	m.mu.Lock()
	for i := range feed.Extensions {
		feed.Extensions[i].SourceID = src.ID
	}
	// 先移除该源旧项，再追加本次 feed。
	filtered := m.feed[:0]
	for _, it := range m.feed {
		if it.SourceID != src.ID {
			filtered = append(filtered, it)
		}
	}
	m.feed = append(filtered, feed.Extensions...)
	for i := range m.state.Sources {
		if m.state.Sources[i].ID == src.ID {
			m.state.Sources[i].LastChecked = time.Now().Unix()
			m.state.Sources[i].Status = "ok"
			m.state.Sources[i].LastError = ""
		}
	}
	m.mu.Unlock()
	m.normalizeFeed()
	m.save()
	return nil
}

func (m *extensionManager) fetchFeed(src extensionSource) (extensionFeed, []byte, error) {
	// 开发工作区优先读面板仓里的 extensions/，避免 raw 网络不可达时等待。
	if src.ID == "official" {
		p := filepath.Join(m.baseDir, "extensions", "index.json")
		if b, err := os.ReadFile(p); err == nil {
			var f extensionFeed
			if json.Unmarshal(b, &f) == nil {
				return f, b, nil
			}
		}
	}
	var lastErr error
	for _, base := range src.URLs {
		if strings.HasPrefix(base, "file://") || strings.HasPrefix(base, "/") {
			p := fileURLPath(base)
			p = filepath.Join(p, "index.json")
			b, err := os.ReadFile(p)
			if err != nil {
				lastErr = err
				continue
			}
			var f extensionFeed
			if err := json.Unmarshal(b, &f); err != nil {
				lastErr = err
				continue
			}
			return f, b, nil
		}
		u := strings.TrimRight(base, "/") + "/index.json"
		req, _ := http.NewRequest(http.MethodGet, u, nil)
		if src.ETag != "" {
			req.Header.Set("If-None-Match", src.ETag)
		}
		client := &http.Client{Timeout: 8 * time.Second}
		resp, err := client.Do(req)
		if err != nil {
			lastErr = err
			continue
		}
		b, _ := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
		resp.Body.Close()
		if resp.StatusCode == http.StatusNotModified {
			return extensionFeed{}, nil, nil
		}
		if resp.StatusCode != http.StatusOK {
			lastErr = fmt.Errorf("%s: HTTP %d", u, resp.StatusCode)
			continue
		}
		var f extensionFeed
		if err := json.Unmarshal(b, &f); err != nil {
			lastErr = err
			continue
		}
		return f, b, nil
	}
	// 本地开发回退：面板仓工作区有 extensions/ 时直接读。
	if src.ID == "official" {
		p := filepath.Join(m.baseDir, "extensions", "index.json")
		if b, err := os.ReadFile(p); err == nil {
			var f extensionFeed
			if json.Unmarshal(b, &f) == nil {
				return f, b, nil
			}
		}
	}
	if lastErr == nil {
		lastErr = errors.New("no source URL")
	}
	return extensionFeed{}, nil, lastErr
}

func (m *extensionManager) verifyFeed(src extensionSource, body []byte) error {
	if src.PublicKey == "" {
		// 本地开发源/尚未配置公钥时允许读取。
		return nil
	}
	if len(body) == 0 {
		return errors.New("feed body empty")
	}
	pk, err := base64.StdEncoding.DecodeString(src.PublicKey)
	if err != nil || len(pk) != ed25519.PublicKeySize {
		return errors.New("invalid source public key")
	}
	var candidates [][]byte
	// 本地工作区的官方 feed 优先用本地签名，避免先等远程 raw 超时。
	if src.ID == "official" {
		if b, err := os.ReadFile(filepath.Join(m.baseDir, "extensions", "index.sig")); err == nil {
			if sig, derr := base64.StdEncoding.DecodeString(strings.TrimSpace(string(b))); derr == nil &&
				ed25519.Verify(ed25519.PublicKey(pk), body, sig) {
				return nil
			}
			candidates = append(candidates, b)
		}
	}
	for _, base := range src.URLs {
		if strings.HasPrefix(base, "file://") || strings.HasPrefix(base, "/") {
			p := filepath.Join(fileURLPath(base), "index.sig")
			if b, err := os.ReadFile(p); err == nil {
				candidates = append(candidates, b)
			}
			continue
		}
		sigURL := strings.TrimRight(base, "/") + "/index.sig"
		req, _ := http.NewRequest(http.MethodGet, sigURL, nil)
		resp, err := (&http.Client{Timeout: 15 * time.Second}).Do(req)
		if err != nil {
			continue
		}
		b, _ := io.ReadAll(io.LimitReader(resp.Body, 64<<10))
		resp.Body.Close()
		if resp.StatusCode == http.StatusOK {
			candidates = append(candidates, b)
		}
	}
	// 官方源远程不可达时，本地签名已经放在 candidates 首位。
	for _, raw := range candidates {
		sig, err := base64.StdEncoding.DecodeString(strings.TrimSpace(string(raw)))
		if err == nil && ed25519.Verify(ed25519.PublicKey(pk), body, sig) {
			return nil
		}
	}
	return errors.New("feed signature verification failed")
}

func (m *extensionManager) setSourceError(id string, err error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	for i := range m.state.Sources {
		if m.state.Sources[i].ID == id {
			m.state.Sources[i].Status = "error"
			m.state.Sources[i].LastError = err.Error()
			m.state.Sources[i].LastChecked = time.Now().Unix()
		}
	}
	m.save()
}

func validateExtensionRuntime(item extensionFeedItem, runtime, contributes map[string]any) error {
	mode := item.Integration.Mode
	if mode == "" {
		mode = "isolated"
	}
	if mode != "isolated" && mode != "integrated" {
		return errors.New("invalid integration mode")
	}
	if mode == "isolated" && len(item.Integration.Impacts) > 0 {
		return errors.New("isolated extension cannot declare panel impacts")
	}
	for _, impact := range item.Integration.Impacts {
		switch impact {
		case "ui.settings":
			if !sliceHas(item.Permissions, "settings.page.register") {
				return errors.New("ui.settings impact requires settings.page.register")
			}
		case "ui.nav", "ui.home":
			if !sliceHas(item.Permissions, "ui.page.register") {
				return errors.New("ui.nav/ui.home impact requires ui.page.register")
			}
		case "http.response":
			if !sliceHas(item.Permissions, "http.response.register") {
				return errors.New("http.response impact requires http.response.register")
			}
		}
	}
	rt := "declarative"
	if runtime != nil {
		if s, ok := runtime["type"].(string); ok && s != "" {
			rt = s
		}
	}
	switch rt {
	case "declarative":
	case "frontend":
		if !hasContribution(contributes, "ui_pages") {
			return errors.New("frontend extension requires contributes.ui_pages")
		}
	case "sidecar":
		command, _ := runtime["command"].(string)
		if strings.TrimSpace(command) == "" {
			return errors.New("sidecar extension requires runtime.command")
		}
	default:
		return fmt.Errorf("unsupported runtime type: %s", rt)
	}
	return nil
}

func highRiskExtension(item extensionFeedItem) bool {
	for _, p := range item.Permissions {
		switch p {
		case "http.response.register", "api.routes.register", "filesystem.write", "shell.exec":
			return true
		}
	}
	return false
}

func sliceHas(items []string, want string) bool {
	for _, s := range items {
		if s == want {
			return true
		}
	}
	return false
}

func hasContribution(contributes map[string]any, key string) bool {
	if contributes == nil {
		return false
	}
	v, ok := contributes[key]
	if !ok {
		return false
	}
	switch x := v.(type) {
	case []any:
		return len(x) > 0
	case []map[string]any:
		return len(x) > 0
	default:
		return v != nil
	}
}

func (m *extensionManager) install(id, version string) (extensionRecord, error) {
	item, ok := m.findFeed(id, version)
	if !ok {
		return extensionRecord{}, fmt.Errorf("extension not found in feed")
	}
	if item.Integration.Mode == "" {
		item.Integration.Mode = "isolated"
	}
	if item.Integration.Mode == "integrated" && !strings.Contains(strings.Join(item.Permissions, ","), "http.response") && item.ID != "response-codes" {
		// no-op: 影响范围由 manifest 声明，安装确认在 UI 完成
	}
	src, ok := m.findSource(item.SourceID)
	if !ok {
		return extensionRecord{}, fmt.Errorf("source not found")
	}
	pkgPath, cleanup, err := m.downloadPackage(src, item)
	if err != nil {
		return extensionRecord{}, err
	}
	defer cleanup()
	sum, err := fileSHA256(pkgPath)
	if err != nil {
		return extensionRecord{}, err
	}
	if item.SHA256 != "" && !strings.EqualFold(sum, item.SHA256) {
		return extensionRecord{}, fmt.Errorf("package sha256 mismatch")
	}
	dest := filepath.Join(m.dataDir, safeExtensionID(id), safeExtensionVersion(item.Version))
	staging := filepath.Join(m.dataDir, ".staging", safeExtensionID(id)+"-"+safeExtensionVersion(item.Version))
	_ = os.RemoveAll(staging)
	if err := unzipSafe(pkgPath, staging); err != nil {
		_ = os.RemoveAll(staging)
		return extensionRecord{}, err
	}
	if _, err := os.Stat(filepath.Join(staging, "extension.json")); err != nil {
		_ = os.RemoveAll(staging)
		return extensionRecord{}, errors.New("extension.json missing")
	}
	var manifest struct {
		ID           string         `json:"id"`
		Version      string         `json:"version"`
		Runtime      map[string]any `json:"runtime"`
		Contributes  map[string]any `json:"contributes"`
		Capabilities []string       `json:"capabilities"`
	}
	if b, err := os.ReadFile(filepath.Join(staging, "extension.json")); err == nil {
		_ = json.Unmarshal(b, &manifest)
		if manifest.ID != "" && manifest.ID != id {
			_ = os.RemoveAll(staging)
			return extensionRecord{}, errors.New("manifest id mismatch")
		}
		if manifest.Version != "" && manifest.Version != item.Version {
			_ = os.RemoveAll(staging)
			return extensionRecord{}, errors.New("manifest version mismatch")
		}
	}
	if err := validateExtensionRuntime(item, manifest.Runtime, manifest.Contributes); err != nil {
		_ = os.RemoveAll(staging)
		return extensionRecord{}, err
	}
	_ = os.RemoveAll(dest)
	if err := os.MkdirAll(filepath.Dir(dest), 0o755); err != nil {
		return extensionRecord{}, err
	}
	if err := os.Rename(staging, dest); err != nil {
		return extensionRecord{}, err
	}
	rec := extensionRecord{
		ID: id, Name: item.Name, Version: item.Version, Kind: item.Kind,
		Summary: item.Summary, SourceID: item.SourceID, Integration: item.Integration,
		Permissions: item.Permissions, InstalledAt: time.Now().Unix(),
		Enabled: true, Dir: dest,
		Runtime: manifest.Runtime, Contributes: manifest.Contributes, Capabilities: manifest.Capabilities,
	}
	m.mu.RLock()
	oldRec, hadOld := m.state.Active[id]
	m.mu.RUnlock()
	if hadOld && oldRec.Version != rec.Version {
		rec.Previous = oldRec.Version
	}
	m.mu.Lock()
	m.state.Active[id] = rec
	m.mu.Unlock()
	m.save()
	m.reloadActive()
	m.cleanupVersions(id, map[string]bool{rec.Version: true, rec.Previous: true})
	return rec, nil
}

func (m *extensionManager) cleanupVersions(id string, keep map[string]bool) {
	root := filepath.Join(m.dataDir, safeExtensionID(id))
	entries, err := os.ReadDir(root)
	if err != nil {
		return
	}
	for _, e := range entries {
		if !e.IsDir() {
			continue
		}
		if !keep[e.Name()] {
			_ = os.RemoveAll(filepath.Join(root, e.Name()))
		}
	}
}

func (m *extensionManager) downloadPackage(src extensionSource, item extensionFeedItem) (string, func(), error) {
	// 开发/本地工作区：官方源远程不可达时优先读面板仓工作区的 extensions/packages。
	if src.ID == "official" {
		local := filepath.Join(m.baseDir, "extensions", "packages", filepath.Base(item.Package))
		if st, err := os.Stat(local); err == nil && st.Mode().IsRegular() {
			return local, func() {}, nil
		}
	}
	pkg := item.Package
	if item.PackageURL != "" {
		pkg = item.PackageURL
	}
	if strings.HasPrefix(pkg, "http://") || strings.HasPrefix(pkg, "https://") {
		return m.downloadExtensionPackage(pkg)
	}
	// 相对包路径：逐个 URL 尝试，raw 失败时自动走镜像/gh-proxy。
	for _, base := range src.URLs {
		if strings.HasPrefix(base, "file://") || strings.HasPrefix(base, "/") {
			p := filepath.Join(fileURLPath(base), pkg)
			if _, err := os.Stat(p); err == nil {
				return p, func() {}, nil
			}
			continue
		}
		u := strings.TrimRight(base, "/") + "/" + strings.TrimLeft(pkg, "/")
		if path, cleanup, err := m.downloadExtensionPackage(u); err == nil {
			return path, cleanup, nil
		}
	}
	return "", func() {}, fmt.Errorf("package not found: %s", pkg)
}

func (m *extensionManager) downloadExtensionPackage(u string) (string, func(), error) {
	resp, err := (&http.Client{Timeout: 60 * time.Second}).Get(u)
	if err != nil {
		return "", func() {}, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return "", func() {}, fmt.Errorf("package HTTP %d", resp.StatusCode)
	}
	f, err := os.CreateTemp(m.dataDir, "ext-*.zip")
	if err != nil {
		return "", func() {}, err
	}
	if _, err := io.Copy(f, io.LimitReader(resp.Body, 64<<20)); err != nil {
		f.Close()
		_ = os.Remove(f.Name())
		return "", func() {}, err
	}
	f.Close()
	return f.Name(), func() { _ = os.Remove(f.Name()) }, nil
}

func unzipSafe(src, dst string) error {
	zr, err := zip.OpenReader(src)
	if err != nil {
		return err
	}
	defer zr.Close()
	for _, f := range zr.File {
		name := strings.ReplaceAll(f.Name, "\\", "/")
		if strings.HasPrefix(name, "/") || strings.Contains(name, "../") {
			return fmt.Errorf("unsafe zip path: %s", f.Name)
		}
		target := filepath.Join(dst, name)
		if !strings.HasPrefix(filepath.Clean(target), filepath.Clean(dst)+string(os.PathSeparator)) {
			return fmt.Errorf("unsafe zip path: %s", f.Name)
		}
		if f.FileInfo().IsDir() {
			_ = os.MkdirAll(target, 0o755)
			continue
		}
		if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
			return err
		}
		rc, err := f.Open()
		if err != nil {
			return err
		}
		out, err := os.OpenFile(target, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o644)
		if err != nil {
			rc.Close()
			return err
		}
		_, err = io.Copy(out, io.LimitReader(rc, 16<<20))
		out.Close()
		rc.Close()
		if err != nil {
			return err
		}
	}
	return nil
}

func fileSHA256(p string) (string, error) {
	b, err := os.ReadFile(p)
	if err != nil {
		return "", err
	}
	h := sha256.Sum256(b)
	return hex.EncodeToString(h[:]), nil
}

func fileURLPath(base string) string {
	p := strings.TrimPrefix(base, "file://")
	// Windows: file:///E:/path -> /E:/path -> E:/path
	if len(p) >= 3 && p[0] == '/' && p[2] == ':' {
		p = p[1:]
	}
	return p
}

func extensionHas(rec extensionRecord, permission, capability string) bool {
	if permission != "" {
		for _, p := range rec.Permissions {
			if p == permission {
				return true
			}
		}
	}
	if capability != "" {
		for _, c := range rec.Capabilities {
			if c == capability {
				return true
			}
		}
	}
	return false
}

func safeExtensionID(s string) string {
	s = strings.TrimSpace(s)
	if s == "" {
		return "unknown"
	}
	return strings.Map(func(r rune) rune {
		if (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') || r == '-' || r == '_' {
			return r
		}
		return '_'
	}, s)
}

func safeExtensionVersion(s string) string {
	s = strings.TrimSpace(s)
	if s == "" {
		return "0.0.0"
	}
	return strings.Map(func(r rune) rune {
		if (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') || r == '.' || r == '-' || r == '_' {
			return r
		}
		return '_'
	}, s)
}
