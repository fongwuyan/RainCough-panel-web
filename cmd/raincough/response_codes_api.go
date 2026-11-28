package main

import (
	"encoding/json"
	"net/http"
	"strings"
	"sync"
)

type pluginCodeRegistration struct {
	Plugin string            `json:"plugin"`
	Codes  []responseCodeDef `json:"codes"`
}

var (
	pluginCodeMu   sync.RWMutex
	pluginCodeSets = map[string][]responseCodeDef{}
)

func (s *server) handleResponseCodes(w http.ResponseWriter, r *http.Request) {
	path := strings.TrimPrefix(r.URL.Path, "/api/response-codes/")
	switch {
	case path == "catalog" || path == "core":
		if r.Method != http.MethodGet {
			writeJSON(w, http.StatusMethodNotAllowed, map[string]any{"error": "method not allowed"})
			return
		}
		s.writeResponseCodeCatalog(w)
	case path == "plugins":
		if r.Method != http.MethodGet {
			writeJSON(w, http.StatusMethodNotAllowed, map[string]any{"error": "method not allowed"})
			return
		}
		sources := pluginResponseCodes(s.cfg.PluginsDir)
		pluginCodeMu.RLock()
		for k, v := range pluginCodeSets {
			sources[k] = append([]responseCodeDef(nil), v...)
		}
		pluginCodeMu.RUnlock()
		out := map[string]int{}
		for k, v := range sources {
			out[k] = len(v)
		}
		writeJSON(w, http.StatusOK, map[string]any{"ok": true, "code": "RC-OK-000", "plugins": out})
	case path == "register":
		if r.Method != http.MethodPost {
			writeJSON(w, http.StatusMethodNotAllowed, map[string]any{"error": "method not allowed"})
			return
		}
		var req pluginCodeRegistration
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil || strings.TrimSpace(req.Plugin) == "" {
			writeJSON(w, http.StatusBadRequest, map[string]any{"error": "plugin required", "code": "RC-PLUGIN-019"})
			return
		}
		valid := make([]responseCodeDef, 0, len(req.Codes))
		for _, c := range req.Codes {
			if !strings.HasPrefix(c.Code, "RC-"+strings.ToUpper(strings.ReplaceAll(req.Plugin, "-", "_"))+"-") {
				writeJSON(w, http.StatusBadRequest, map[string]any{
					"error": "plugin code must use RC-<PLUGIN>-<NNN> namespace",
					"code":  "RC-PLUGIN-022",
				})
				return
			}
			valid = append(valid, c)
		}
		pluginCodeMu.Lock()
		pluginCodeSets[req.Plugin] = valid
		pluginCodeMu.Unlock()
		writeJSON(w, http.StatusOK, map[string]any{"ok": true, "code": "RC-OK-000", "count": len(valid)})
	default:
		writeJSON(w, http.StatusNotFound, map[string]any{"error": "unknown response-code route", "code": "RC-HTTP-004"})
	}
}

func (s *server) writeResponseCodeCatalog(w http.ResponseWriter) {
	codes := coreResponseCodes()
	sources := map[string]int{"core": len(codes)}
	bySource := pluginResponseCodes(s.cfg.PluginsDir)
	pluginCodeMu.RLock()
	for k, v := range pluginCodeSets {
		bySource[k] = append([]responseCodeDef(nil), v...)
	}
	pluginCodeMu.RUnlock()
	seen := map[string]bool{}
	for _, c := range codes {
		seen[c.Code] = true
	}
	for name, list := range bySource {
		sources[name] = len(list)
		for _, c := range list {
			if !seen[c.Code] {
				seen[c.Code] = true
				codes = append(codes, c)
			}
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"ok": true, "code": "RC-OK-000",
		"catalog_version": coreCatalogVersion(),
		"codes":           codes,
		"sources":         sources,
	})
}
