package main

import (
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

func (s *server) handleExtensions(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		writeJSON(w, http.StatusMethodNotAllowed, map[string]any{"error": "method not allowed", "code": "RC-EXTMGR-008"})
		return
	}
	m := s.ext
	m.mu.RLock()
	feedErr := m.feedErr
	conflicts := append([]string(nil), m.conflicts...)
	m.mu.RUnlock()
	payload := map[string]any{
		"ok":        true,
		"code":      "RC-OK-000",
		"core":      minimalResponseCodes(),
		"installed": m.installed(),
		"available": m.available(),
		"updates":   m.updates(),
		"conflicts": conflicts,
		"sources":   m.sources(),
		"feed": map[string]any{
			"last_checked": latestChecked(m.sources()),
			"stale":        false,
			"channel":      "stable",
			"error":        feedErr,
		},
		"catalog_version": m.state.CatalogVersion,
	}
	writeJSON(w, http.StatusOK, payload)
}

func latestChecked(srcs []extensionSource) int64 {
	var n int64
	for _, s := range srcs {
		if s.LastChecked > n {
			n = s.LastChecked
		}
	}
	return n
}

func (s *server) handleExtensionSub(w http.ResponseWriter, r *http.Request) {
	m := s.ext
	path := strings.TrimPrefix(r.URL.Path, "/api/extensions/")
	switch {
	case path == "refresh":
		if r.Method != http.MethodPost {
			writeJSON(w, http.StatusMethodNotAllowed, map[string]any{"error": "method not allowed"})
			return
		}
		err := m.refreshAll()
		if err != nil {
			writeJSON(w, http.StatusBadGateway, map[string]any{"error": err.Error(), "code": "RC-EXTMGR-001"})
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"ok": true, "code": "RC-OK-000"})
	case path == "sources" || strings.HasPrefix(path, "sources/"):
		s.handleExtensionSources(w, r, strings.TrimPrefix(path, "sources"))
	case path == "install":
		s.handleExtensionInstall(w, r)
	case path == "response-codes/catalog":
		s.handleExtensionResponseCatalog(w, r)
	case path == "audit":
		if r.Method != http.MethodGet {
			writeJSON(w, http.StatusMethodNotAllowed, map[string]any{"error": "method not allowed"})
			return
		}
		limit := 100
		if v := r.URL.Query().Get("limit"); v != "" {
			if n, err := strconv.Atoi(v); err == nil {
				limit = n
			}
		}
		writeJSON(w, http.StatusOK, map[string]any{"ok": true, "code": "RC-OK-000", "events": s.ext.auditList(limit, r.URL.Query().Get("action"), r.URL.Query().Get("id"))})
	default:
		parts := strings.Split(strings.Trim(path, "/"), "/")
		if len(parts) == 0 || parts[0] == "" {
			writeJSON(w, http.StatusNotFound, map[string]any{"error": "not found"})
			return
		}
		if len(parts) >= 3 && parts[1] == "ui" {
			s.ext.serveUI(w, r, parts[0], strings.Join(parts[2:], "/"))
			return
		}
		if len(parts) >= 3 && parts[1] == "settings" {
			s.ext.serveSettings(w, r, parts[0], strings.Join(parts[2:], "/"))
			return
		}
		if len(parts) >= 2 && parts[1] == "config" {
			s.handleExtensionConfig(w, r, parts[0])
			return
		}
		id := parts[0]
		action := ""
		if len(parts) > 1 {
			action = parts[1]
		}
		s.handleExtensionAction(w, r, id, action)
	}
}

func (s *server) handleExtensionSources(w http.ResponseWriter, r *http.Request, rest string) {
	m := s.ext
	rest = strings.Trim(rest, "/")
	if rest == "" {
		switch r.Method {
		case http.MethodGet:
			writeJSON(w, http.StatusOK, map[string]any{"ok": true, "code": "RC-OK-000", "sources": m.sources()})
		case http.MethodPost:
			var src extensionSource
			if err := json.NewDecoder(r.Body).Decode(&src); err != nil {
				writeJSON(w, http.StatusBadRequest, map[string]any{"error": "bad json", "code": "RC-EXTMGR-021"})
				return
			}
			if src.ID == "" {
				src.ID = fmt.Sprintf("src-%d", time.Now().UnixNano())
			}
			if err := validateExtensionSource(&src); err != nil {
				writeJSON(w, http.StatusBadRequest, map[string]any{"error": err.Error(), "code": "RC-EXTMGR-021"})
				return
			}
			m.mu.Lock()
			for _, x := range m.state.Sources {
				if x.ID == src.ID {
					m.mu.Unlock()
					writeJSON(w, http.StatusConflict, map[string]any{"error": "source already exists", "code": "RC-EXTMGR-014"})
					return
				}
			}
			m.state.Sources = append(m.state.Sources, src)
			m.mu.Unlock()
			m.save()
			writeJSON(w, http.StatusOK, map[string]any{"ok": true, "code": "RC-OK-001", "source": src})
		default:
			writeJSON(w, http.StatusMethodNotAllowed, map[string]any{"error": "method not allowed"})
		}
		return
	}
	id, action, _ := strings.Cut(rest, "/")
	switch action {
	case "refresh":
		src, ok := m.findSource(id)
		if !ok {
			writeJSON(w, http.StatusNotFound, map[string]any{"error": "source not found", "code": "RC-EXTMGR-003"})
			return
		}
		if err := m.refreshSource(src); err != nil {
			writeJSON(w, http.StatusBadGateway, map[string]any{"error": err.Error(), "code": "RC-EXTMGR-001"})
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"ok": true, "code": "RC-OK-000"})
	case "test":
		src, ok := m.findSource(id)
		if !ok {
			writeJSON(w, http.StatusNotFound, map[string]any{"error": "source not found"})
			return
		}
		_, _, err := m.fetchFeed(src)
		if err != nil {
			writeJSON(w, http.StatusBadGateway, map[string]any{"ok": false, "code": "RC-EXTMGR-001", "error": err.Error()})
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"ok": true, "code": "RC-OK-000"})
	case "":
		switch r.Method {
		case http.MethodPut:
			var patch extensionSource
			if err := json.NewDecoder(r.Body).Decode(&patch); err != nil {
				writeJSON(w, http.StatusBadRequest, map[string]any{"error": "bad json"})
				return
			}
			patch.ID = id
			if err := validateExtensionSource(&patch); err != nil {
				writeJSON(w, http.StatusBadRequest, map[string]any{"error": err.Error(), "code": "RC-EXTMGR-021"})
				return
			}
			m.mu.Lock()
			for i := range m.state.Sources {
				if m.state.Sources[i].ID == id {
					m.state.Sources[i] = patch
					m.mu.Unlock()
					m.save()
					writeJSON(w, http.StatusOK, map[string]any{"ok": true, "code": "RC-OK-000", "source": patch})
					return
				}
			}
			m.mu.Unlock()
			writeJSON(w, http.StatusNotFound, map[string]any{"error": "source not found", "code": "RC-EXTMGR-003"})
		case http.MethodDelete:
			if id == "official" {
				writeJSON(w, http.StatusBadRequest, map[string]any{"error": "official source cannot be removed", "code": "RC-EXTMGR-020"})
				return
			}
			m.mu.Lock()
			next := m.state.Sources[:0]
			found := false
			for _, x := range m.state.Sources {
				if x.ID == id {
					found = true
					continue
				}
				next = append(next, x)
			}
			m.state.Sources = next
			m.mu.Unlock()
			if !found {
				writeJSON(w, http.StatusNotFound, map[string]any{"error": "source not found"})
				return
			}
			m.save()
			writeJSON(w, http.StatusOK, map[string]any{"ok": true, "code": "RC-OK-000"})
		default:
			writeJSON(w, http.StatusMethodNotAllowed, map[string]any{"error": "method not allowed"})
		}
	default:
		writeJSON(w, http.StatusNotFound, map[string]any{"error": "not found"})
	}
}

func validateExtensionSource(src *extensionSource) error {
	if src.Name == "" {
		return fmt.Errorf("name required")
	}
	if len(src.URLs) == 0 {
		return fmt.Errorf("urls required")
	}
	if src.Trust == "" {
		src.Trust = "trusted"
	}
	if src.Trust != "official" && src.Trust != "trusted" && src.Trust != "dev" {
		return fmt.Errorf("invalid trust")
	}
	if src.Trust == "official" && src.ID != "" && src.ID != "official" {
		return fmt.Errorf("official trust is reserved for the built-in official source")
	}
	if src.Trust != "official" && src.PublicKey == "" && src.Trust != "dev" {
		return fmt.Errorf("custom source requires public_key")
	}
	for _, u := range src.URLs {
		if !strings.HasPrefix(u, "https://") && !strings.HasPrefix(u, "http://localhost") && !strings.HasPrefix(u, "file://") && !strings.HasPrefix(u, "/") {
			return fmt.Errorf("source URL must be https (or localhost/dev)")
		}
	}
	if src.Priority < 0 {
		src.Priority = 0
	}
	if !src.Enabled && src.Trust == "official" {
		src.Enabled = true
	}
	return nil
}

func (s *server) handleExtensionConfig(w http.ResponseWriter, r *http.Request, id string) {
	s.ext.mu.RLock()
	_, installed := s.ext.state.Active[id]
	s.ext.mu.RUnlock()
	if !installed {
		writeJSON(w, http.StatusNotFound, map[string]any{"error": "extension not installed", "code": "RC-EXTMGR-015"})
		return
	}
	switch r.Method {
	case http.MethodGet:
		writeJSON(w, http.StatusOK, map[string]any{"ok": true, "code": "RC-OK-000", "config": s.ext.loadConfig(id)})
	case http.MethodPost:
		var cfg map[string]any
		if err := json.NewDecoder(r.Body).Decode(&cfg); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]any{"error": "bad json", "code": "RC-EXTMGR-021"})
			return
		}
		if err := s.ext.saveConfig(id, cfg); err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]any{"error": err.Error(), "code": "RC-EXTMGR-022"})
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"ok": true, "code": "RC-OK-000"})
	default:
		writeJSON(w, http.StatusMethodNotAllowed, map[string]any{"error": "method not allowed"})
	}
}

func (s *server) handleExtensionInstall(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeJSON(w, http.StatusMethodNotAllowed, map[string]any{"error": "method not allowed"})
		return
	}
	var req struct {
		ID          string `json:"id"`
		Version     string `json:"version"`
		Confirm     bool   `json:"confirm"`
		ConfirmText string `json:"confirm_text"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil || req.ID == "" {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "id required", "code": "RC-EXTMGR-003"})
		return
	}
	if item, ok := s.ext.findFeed(req.ID, req.Version); ok && item.Integration.Mode == "integrated" && !req.Confirm {
		writeJSON(w, http.StatusConflict, map[string]any{
			"error": "integrated extension requires confirmation", "code": "RC-EXTMGR-016",
			"permissions": item.Permissions, "impacts": item.Integration.Impacts,
		})
		return
	}
	if item, ok := s.ext.findFeed(req.ID, req.Version); ok && highRiskExtension(item) && req.ConfirmText != item.ID {
		writeJSON(w, http.StatusConflict, map[string]any{
			"error": "high-risk permissions require typing the extension id", "code": "RC-EXTMGR-017",
			"permissions": item.Permissions,
		})
		return
	}
	rec, err := s.ext.install(req.ID, req.Version)
	if err != nil {
		writeJSON(w, http.StatusBadGateway, map[string]any{"error": err.Error(), "code": "RC-EXTMGR-008"})
		return
	}
	if runtimeType(rec) == "sidecar" {
		if err := s.ext.startExtension(rec.ID); err != nil {
			writeJSON(w, http.StatusBadGateway, map[string]any{"error": err.Error(), "code": "RC-EXTMGR-009", "extension": rec})
			return
		}
	}
	s.ext.audit("install", rec.ID, rec.SourceID, rec.Version, true)
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "code": "RC-OK-001", "extension": rec})
}

func (s *server) handleExtensionAction(w http.ResponseWriter, r *http.Request, id, action string) {
	if r.Method != http.MethodPost && !(r.Method == http.MethodDelete && action == "") {
		writeJSON(w, http.StatusMethodNotAllowed, map[string]any{"error": "method not allowed"})
		return
	}
	m := s.ext
	switch {
	case r.Method == http.MethodDelete && action == "":
		m.mu.Lock()
		_, ok := m.state.Active[id]
		if ok {
			delete(m.state.Active, id)
		}
		m.mu.Unlock()
		if !ok {
			writeJSON(w, http.StatusNotFound, map[string]any{"error": "extension not installed", "code": "RC-EXTMGR-015"})
			return
		}
		_ = m.stopExtension(id)
		_ = os.RemoveAll(filepath.Join(m.dataDir, safeExtensionID(id)))
		m.save()
		m.reloadActive()
		m.audit("uninstall", id, "", "", true)
		writeJSON(w, http.StatusOK, map[string]any{"ok": true, "code": "RC-OK-000"})
	case action == "enable" || action == "disable":
		m.mu.Lock()
		rec, ok := m.state.Active[id]
		if ok {
			rec.Enabled = action == "enable"
			m.state.Active[id] = rec
		}
		m.mu.Unlock()
		if !ok {
			writeJSON(w, http.StatusNotFound, map[string]any{"error": "extension not installed", "code": "RC-EXTMGR-015"})
			return
		}
		if action == "enable" {
			if err := m.startExtension(id); err != nil && runtimeType(rec) == "sidecar" {
				writeJSON(w, http.StatusBadGateway, map[string]any{"error": err.Error(), "code": "RC-EXTMGR-009"})
				return
			}
		} else {
			_ = m.stopExtension(id)
		}
		m.save()
		m.reloadActive()
		m.audit(action, id, rec.SourceID, rec.Version, true)
		writeJSON(w, http.StatusOK, map[string]any{"ok": true, "code": "RC-OK-000"})
	case action == "start":
		if err := m.startExtension(id); err != nil {
			writeJSON(w, http.StatusBadGateway, map[string]any{"error": err.Error(), "code": "RC-EXTMGR-009"})
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"ok": true, "code": "RC-OK-000"})
	case action == "stop":
		_ = m.stopExtension(id)
		writeJSON(w, http.StatusOK, map[string]any{"ok": true, "code": "RC-OK-000"})
	case action == "rollback":
		m.mu.RLock()
		rec, ok := m.state.Active[id]
		m.mu.RUnlock()
		if !ok || rec.Previous == "" {
			writeJSON(w, http.StatusBadRequest, map[string]any{"error": "no previous version", "code": "RC-EXTMGR-013"})
			return
		}
		oldDir := filepath.Join(m.dataDir, safeExtensionID(id), safeExtensionVersion(rec.Previous))
		if st, err := os.Stat(oldDir); err != nil || !st.IsDir() {
			writeJSON(w, http.StatusNotFound, map[string]any{"error": "previous version files missing", "code": "RC-EXTMGR-013"})
			return
		}
		_ = m.stopExtension(id)
		curVersion := rec.Version
		rec.Version = rec.Previous
		rec.Previous = curVersion
		rec.Dir = oldDir
		m.mu.Lock()
		m.state.Active[id] = rec
		m.mu.Unlock()
		m.save()
		m.reloadActive()
		m.cleanupVersions(id, map[string]bool{rec.Version: true, rec.Previous: true})
		if rec.Enabled && runtimeType(rec) == "sidecar" {
			_ = m.startExtension(id)
		}
		m.audit("rollback", id, rec.SourceID, rec.Version, true)
		writeJSON(w, http.StatusOK, map[string]any{"ok": true, "code": "RC-OK-000", "extension": rec})
	case action == "pin":
		var req struct {
			SourceID string `json:"source_id"`
		}
		_ = json.NewDecoder(r.Body).Decode(&req)
		if req.SourceID == "" {
			m.mu.Lock()
			delete(m.state.Pins, id)
			m.mu.Unlock()
			m.save()
			m.normalizeFeed()
			writeJSON(w, http.StatusOK, map[string]any{"ok": true, "code": "RC-OK-000"})
			return
		}
		if _, ok := m.findSource(req.SourceID); !ok {
			writeJSON(w, http.StatusNotFound, map[string]any{"error": "source not found", "code": "RC-EXTMGR-003"})
			return
		}
		m.mu.Lock()
		m.state.Pins[id] = req.SourceID
		m.mu.Unlock()
		m.save()
		m.normalizeFeed()
		m.audit("pin", id, req.SourceID, "", true)
		writeJSON(w, http.StatusOK, map[string]any{"ok": true, "code": "RC-OK-000"})
	default:
		writeJSON(w, http.StatusNotFound, map[string]any{"error": "unknown extension action"})
	}
}

func removeAllSafe(path, root string) error {
	clean := filepathClean(path)
	rootClean := filepathClean(root)
	if clean == rootClean || !strings.HasPrefix(clean, rootClean+string(os.PathSeparator)) {
		return fmt.Errorf("refuse to remove outside extension root")
	}
	return os.RemoveAll(clean)
}

func filepathClean(p string) string {
	return strings.TrimRight(strings.ReplaceAll(p, "\\", "/"), "/")
}

func (s *server) handleExtensionResponseCatalog(w http.ResponseWriter, r *http.Request) {
	s.ext.mu.RLock()
	codes := append([]responseCodeDef(nil), s.ext.codes...)
	version := s.ext.state.CatalogVersion
	s.ext.mu.RUnlock()
	if len(codes) == 0 {
		codes = minimalResponseCodes()
		version = "core-min"
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"ok": true, "code": "RC-OK-000", "catalog_version": version,
		"codes": codes,
	})
}

func (s *server) handleCoreResponseCodes(w http.ResponseWriter, r *http.Request) {
	s.handleExtensionResponseCatalog(w, r)
}

func minimalResponseCodes() []responseCodeDef {
	return []responseCodeDef{
		{Code: "RC-OK-000", Kind: "success", HTTP: 200, Severity: "INFO", Action: "NONE", MessageKey: "ok"},
		{Code: "RC-AUTH-001", Kind: "error", HTTP: 401, Severity: "WARN", Action: "REAUTH", MessageKey: "auth.unauthenticated"},
		{Code: "RC-HTTP-001", Kind: "error", HTTP: 400, Severity: "WARN", Action: "NONE", MessageKey: "http.bad_request"},
		{Code: "RC-HTTP-004", Kind: "error", HTTP: 404, Severity: "WARN", Action: "NONE", MessageKey: "http.not_found"},
		{Code: "RC-SYS-001", Kind: "error", HTTP: 500, Severity: "ERROR", Action: "RETRY", MessageKey: "sys.internal"},
		{Code: "RC-EXTMGR-001", Kind: "error", HTTP: 502, Severity: "WARN", Retryable: true, Action: "RETRY", MessageKey: "ext.feed"},
		{Code: "RC-EXTMGR-003", Kind: "error", HTTP: 404, Severity: "WARN", Action: "NONE", MessageKey: "ext.not_found"},
		{Code: "RC-EXTMGR-008", Kind: "error", HTTP: 502, Severity: "ERROR", Action: "RETRY", MessageKey: "ext.install_failed"},
	}
}

func (m *extensionManager) wrap(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		rw := &rcResponseWriter{ResponseWriter: w, catalogVersion: m.catalogVersion()}
		next.ServeHTTP(rw, r)
	})
}

type rcResponseWriter struct {
	http.ResponseWriter
	status         int
	wrote          bool
	catalogVersion string
}

func (w *rcResponseWriter) WriteHeader(code int) {
	if w.wrote {
		return
	}
	w.wrote = true
	w.status = code
	if w.Header().Get("X-RC-Code") == "" {
		w.Header().Set("X-RC-Code", responseCodeForHTTP(code))
	}
	w.Header().Set("X-RC-Source", "panel")
	w.Header().Set("X-RC-Catalog-Version", w.catalogVersion)
	w.Header().Set("X-RC-Request-Id", fmt.Sprintf("req_%d", time.Now().UnixNano()))
	w.ResponseWriter.WriteHeader(code)
}

func (w *rcResponseWriter) Write(b []byte) (int, error) {
	if !w.wrote {
		w.WriteHeader(http.StatusOK)
	}
	return w.ResponseWriter.Write(b)
}

func (w *rcResponseWriter) Flush() {
	if f, ok := w.ResponseWriter.(http.Flusher); ok {
		if !w.wrote {
			w.WriteHeader(http.StatusOK)
		}
		f.Flush()
	}
}

func (w *rcResponseWriter) Unwrap() http.ResponseWriter { return w.ResponseWriter }

func responseCodeForHTTP(code int) string {
	switch {
	case code >= 200 && code < 300:
		return "RC-OK-000"
	case code == http.StatusUnauthorized:
		return "RC-AUTH-001"
	case code == http.StatusForbidden:
		return "RC-AUTH-004"
	case code == http.StatusNotFound:
		return "RC-HTTP-004"
	case code == http.StatusTooManyRequests:
		return "RC-HTTP-008"
	case code >= 500:
		return "RC-SYS-001"
	default:
		return "RC-HTTP-001"
	}
}
