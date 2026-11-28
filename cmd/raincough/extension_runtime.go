package main

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"net/http/httputil"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"
)

func runtimeType(rec extensionRecord) string {
	if rec.Runtime == nil {
		return "declarative"
	}
	if s, ok := rec.Runtime["type"].(string); ok && s != "" {
		return s
	}
	return "declarative"
}

func runtimeString(rec extensionRecord, key string) string {
	if rec.Runtime == nil {
		return ""
	}
	if s, ok := rec.Runtime[key].(string); ok {
		return s
	}
	return ""
}

func (m *extensionManager) startExtension(id string) error {
	m.mu.RLock()
	rec, ok := m.state.Active[id]
	m.mu.RUnlock()
	if !ok || !rec.Enabled {
		return fmt.Errorf("extension not enabled")
	}
	if runtimeType(rec) != "sidecar" {
		return nil
	}
	command := runtimeString(rec, "command")
	if command == "" {
		return fmt.Errorf("sidecar command missing")
	}
	if !filepath.IsAbs(command) {
		if p, err := exec.LookPath(command); err == nil {
			command = p
		} else {
			command = filepath.Join(rec.Dir, filepath.FromSlash(command))
		}
	}
	port, err := freeLocalPort()
	if err != nil {
		return err
	}
	args := []string{}
	if raw, ok := rec.Runtime["args"].([]any); ok {
		for _, v := range raw {
			s := fmt.Sprint(v)
			s = strings.ReplaceAll(s, "${PORT}", fmt.Sprint(port))
			s = strings.ReplaceAll(s, "${DATA}", filepath.Join(m.dataDir, "data", safeExtensionID(id)))
			args = append(args, s)
		}
	}
	_ = os.MkdirAll(filepath.Join(m.dataDir, "data", safeExtensionID(id)), 0o755)
	_ = os.MkdirAll(filepath.Join(m.dataDir, "logs"), 0o755)
	logPath := filepath.Join(m.dataDir, "logs", safeExtensionID(id)+".log")
	logFile, _ := os.OpenFile(logPath, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o644)
	token := randomExtToken()
	cmd := exec.Command(command, args...)
	cmd.Dir = rec.Dir
	cmd.Env = append(os.Environ(),
		"RC_EXT_ID="+id,
		"RC_EXT_PORT="+fmt.Sprint(port),
		"RC_EXT_DATA="+filepath.Join(m.dataDir, "data", safeExtensionID(id)),
		"RC_EXT_TOKEN="+token,
	)
	if logFile != nil {
		cmd.Stdout = logFile
		cmd.Stderr = logFile
	}
	if err := cmd.Start(); err != nil {
		if logFile != nil {
			logFile.Close()
		}
		return err
	}
	p := &sidecarProc{pid: cmd.Process.Pid, port: port, token: token, cmd: cmd}
	m.procMu.Lock()
	if old := m.procs[id]; old != nil && old.cmd.Process != nil {
		_ = old.cmd.Process.Kill()
	}
	m.procs[id] = p
	m.procMu.Unlock()
	go func() {
		_ = cmd.Wait()
		m.procMu.Lock()
		if m.procs[id] == p {
			delete(m.procs, id)
		}
		m.procMu.Unlock()
		if logFile != nil {
			logFile.Close()
		}
	}()
	// 有 health 时最多等 8 秒；没有 health 给 500ms 启动窗口。
	health := runtimeString(rec, "health")
	if health == "" {
		time.Sleep(500 * time.Millisecond)
		return nil
	}
	deadline := time.Now().Add(8 * time.Second)
	for time.Now().Before(deadline) {
		resp, err := http.Get(fmt.Sprintf("http://127.0.0.1:%d%s", port, health))
		if err == nil {
			resp.Body.Close()
			if resp.StatusCode >= 200 && resp.StatusCode < 400 {
				return nil
			}
		}
		time.Sleep(250 * time.Millisecond)
	}
	_ = m.stopExtension(id)
	return fmt.Errorf("sidecar health check timeout")
}

func (m *extensionManager) stopExtension(id string) error {
	m.procMu.Lock()
	p := m.procs[id]
	delete(m.procs, id)
	m.procMu.Unlock()
	if p == nil || p.cmd.Process == nil {
		return nil
	}
	_ = p.cmd.Process.Kill()
	return nil
}

func (m *extensionManager) sidecarPort(id string) int {
	m.procMu.Lock()
	defer m.procMu.Unlock()
	if p := m.procs[id]; p != nil {
		return p.port
	}
	return 0
}

func (m *extensionManager) handleProxy(w http.ResponseWriter, r *http.Request) {
	rest := strings.TrimPrefix(r.URL.Path, "/api/ext/")
	id, tail, ok := strings.Cut(rest, "/")
	if !ok || id == "" {
		writeJSON(w, http.StatusNotFound, map[string]any{"error": "extension route not found", "code": "RC-PLUGIN-008"})
		return
	}
	port := m.sidecarPort(id)
	if port == 0 {
		writeJSON(w, http.StatusServiceUnavailable, map[string]any{"error": "extension sidecar not running", "code": "RC-PLUGIN-002"})
		return
	}
	m.mu.RLock()
	rec, installed := m.state.Active[id]
	m.mu.RUnlock()
	if !installed || !rec.Enabled || !extensionHas(rec, "api.routes.register", "api.routes") {
		writeJSON(w, http.StatusForbidden, map[string]any{"error": "extension api permission denied", "code": "RC-PLUGIN-011"})
		return
	}
	m.procMu.Lock()
	extToken := ""
	if p := m.procs[id]; p != nil {
		extToken = p.token
	}
	m.procMu.Unlock()
	target, _ := url.Parse(fmt.Sprintf("http://127.0.0.1:%d", port))
	proxy := httputil.NewSingleHostReverseProxy(target)
	proxy.Director = func(req *http.Request) {
		req.URL.Scheme = target.Scheme
		req.URL.Host = target.Host
		req.URL.Path = "/" + tail
		req.Host = target.Host
		req.Header.Del("Cookie")
		req.Header.Set("X-RC-Ext-Id", id)
		if extToken != "" {
			req.Header.Set("X-RC-Ext-Token", extToken)
		}
	}
	proxy.ErrorHandler = func(w http.ResponseWriter, r *http.Request, err error) {
		writeJSON(w, http.StatusBadGateway, map[string]any{"error": err.Error(), "code": "RC-PLUGIN-010"})
	}
	proxy.ServeHTTP(w, r)
}

func (m *extensionManager) serveUI(w http.ResponseWriter, r *http.Request, id, rel string) {
	m.mu.RLock()
	rec, ok := m.state.Active[id]
	m.mu.RUnlock()
	if !ok || !rec.Enabled {
		http.NotFound(w, r)
		return
	}
	if !extensionHas(rec, "ui.page.register", "ui.page") {
		http.Error(w, "extension ui permission denied", http.StatusForbidden)
		return
	}
	root := rec.Dir
	m.serveExtensionFile(w, r, root, rel)
}

func (m *extensionManager) serveSettings(w http.ResponseWriter, r *http.Request, id, rel string) {
	m.mu.RLock()
	rec, ok := m.state.Active[id]
	m.mu.RUnlock()
	if !ok || !rec.Enabled {
		http.NotFound(w, r)
		return
	}
	if !extensionHas(rec, "settings.page.register", "settings.page") {
		http.Error(w, "extension settings permission denied", http.StatusForbidden)
		return
	}
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	root := rec.Dir
	m.serveExtensionFile(w, r, root, rel)
}

func (m *extensionManager) serveExtensionFile(w http.ResponseWriter, r *http.Request, root, rel string) {
	clean := filepath.Clean("/" + rel)
	target := filepath.Join(root, filepath.FromSlash(strings.TrimPrefix(clean, "/")))
	if !strings.HasPrefix(target, filepath.Clean(root)+string(os.PathSeparator)) && target != filepath.Clean(root) {
		http.Error(w, "forbidden", http.StatusForbidden)
		return
	}
	if st, err := os.Stat(target); err != nil || st.IsDir() {
		http.NotFound(w, r)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	f, err := os.Open(target)
	if err != nil {
		http.NotFound(w, r)
		return
	}
	defer f.Close()
	st, _ := f.Stat()
	http.ServeContent(w, r, st.Name(), st.ModTime(), f)
}

func (m *extensionManager) configPath(id string) string {
	return filepath.Join(m.dataDir, "config", safeExtensionID(id)+".json")
}

func (m *extensionManager) loadConfig(id string) map[string]any {
	b, err := os.ReadFile(m.configPath(id))
	if err != nil {
		return map[string]any{}
	}
	var out map[string]any
	if json.Unmarshal(b, &out) != nil {
		return map[string]any{}
	}
	return out
}

func (m *extensionManager) saveConfig(id string, cfg map[string]any) error {
	if cfg == nil {
		cfg = map[string]any{}
	}
	b, err := json.MarshalIndent(cfg, "", "  ")
	if err != nil {
		return err
	}
	_ = os.MkdirAll(filepath.Dir(m.configPath(id)), 0o755)
	return os.WriteFile(m.configPath(id), b, 0o600)
}

func freeLocalPort() (int, error) {
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return 0, err
	}
	defer l.Close()
	return l.Addr().(*net.TCPAddr).Port, nil
}

func randomExtToken() string {
	b := make([]byte, 24)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}

func (m *extensionManager) stopAll() {
	m.procMu.Lock()
	ids := make([]string, 0, len(m.procs))
	for id := range m.procs {
		ids = append(ids, id)
	}
	m.procMu.Unlock()
	for _, id := range ids {
		_ = m.stopExtension(id)
	}
}
