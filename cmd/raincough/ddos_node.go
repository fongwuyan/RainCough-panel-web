package main

import (
	"context"
	"crypto/subtle"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"
	"time"

	"raincough/internal/config"
	"raincough/internal/ddos"
)

func (s *server) ddosNodeAuthorized(r *http.Request) bool {
	h := strings.TrimSpace(r.Header.Get("Authorization"))
	if !strings.HasPrefix(h, "Bearer ") {
		return false
	}
	got := strings.TrimSpace(strings.TrimPrefix(h, "Bearer "))
	tok, err := s.selfNodeToken()
	if err != nil || tok == "" || got == "" {
		return false
	}
	return subtle.ConstantTimeCompare([]byte(got), []byte(tok)) == 1
}

func writeNodeJSON(w http.ResponseWriter, code int, v interface{}) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(code)
	_ = json.NewEncoder(w).Encode(v)
}

// handleNodeV1 serves the local-panel node protocol. Only Authorization:
// Bearer <self-node.token> is accepted; query-string tokens are ignored.
func (s *server) handleNodeV1(w http.ResponseWriter, r *http.Request) {
	if !s.ddosNodeAuthorized(r) {
		writeNodeJSON(w, http.StatusUnauthorized, map[string]interface{}{"ok": false, "error": "unauthorized"})
		return
	}
	if s.ddos == nil {
		s.ddos = ddos.NewManager(ddos.Limits{MaxConcurrency: 64, MaxDurationSec: 300, MaxJobs: 4})
	}
	p := strings.TrimPrefix(r.URL.Path, "/node/v1/")
	switch {
	case p == "health" && r.Method == http.MethodGet:
		lim := s.ddos.Limits()
		writeNodeJSON(w, 200, map[string]interface{}{"ok": true, "version": config.Version, "service": "raincough-node",
			"roles": []string{"panel", "ddos"}, "capabilities": []string{"ddos"},
			"ddos": map[string]interface{}{"ready": true, "methods": s.ddos.Capabilities(), "maxConcurrency": lim.MaxConcurrency,
				"maxRatePPS": lim.MaxPPS, "maxDurationSec": lim.MaxDurationSec, "maxJobs": lim.MaxJobs}})
	case p == "info" && r.Method == http.MethodGet:
		writeNodeJSON(w, 200, map[string]interface{}{"ok": true, "service": "raincough-node", "version": config.Version,
			"roles": []string{"panel", "ddos"}, "capabilities": []string{"ddos"}, "gpu": map[string]interface{}{"gpu": ""}})
	case p == "status" && r.Method == http.MethodGet:
		writeNodeJSON(w, 200, map[string]interface{}{"ok": true, "status": map[string]interface{}{"version": config.Version, "gpu": "", "jobs": len(s.ddos.List())}})
	case p == "models" && r.Method == http.MethodGet:
		writeNodeJSON(w, 200, map[string]interface{}{"ok": true, "models": []interface{}{}})
	case p == "ddos/capabilities" && r.Method == http.MethodGet:
		lim := s.ddos.Limits()
		writeNodeJSON(w, 200, map[string]interface{}{"ok": true, "methods": s.ddos.Capabilities(), "method_specs": s.ddos.MethodSpecs(),
			"unavailable_methods": s.ddos.UnavailableMethods(), "caps": s.ddos.Caps(),
			"maxConcurrency": lim.MaxConcurrency, "maxRatePPS": lim.MaxPPS, "maxDurationSec": lim.MaxDurationSec,
			"maxJobs": lim.MaxJobs, "currentJobs": len(s.ddos.List()), "nodeId": "local-panel"})
	case p == "ddos/jobs" && r.Method == http.MethodPost:
		var req ddos.JobRequest
		if err := json.NewDecoder(io.LimitReader(r.Body, 1<<20)).Decode(&req); err != nil {
			writeNodeJSON(w, 400, map[string]interface{}{"ok": false, "error": "bad json"})
			return
		}
		// 不能绑定 HTTP 请求 context：响应返回后 r.Context 会被取消，
		// 那样有界任务会立刻被终止。
		st, err := s.ddos.Start(context.Background(), req)
		if err != nil {
			if errors.Is(err, ddos.ErrBusy) {
				writeNodeJSON(w, http.StatusConflict, map[string]interface{}{"ok": false, "error": err.Error()})
			} else {
				writeNodeJSON(w, 400, map[string]interface{}{"ok": false, "error": err.Error()})
			}
			return
		}
		writeNodeJSON(w, 200, map[string]interface{}{"ok": true, "job": st})
	case p == "ddos/jobs" && r.Method == http.MethodGet:
		writeNodeJSON(w, 200, map[string]interface{}{"ok": true, "jobs": s.ddos.List(), "server_time": time.Now().Unix()})
	case strings.HasPrefix(p, "ddos/jobs/"):
		rest := strings.TrimPrefix(p, "ddos/jobs/")
		if rest == "" {
			writeNodeJSON(w, 404, map[string]interface{}{"ok": false, "error": "job not found"})
			return
		}
		if strings.HasSuffix(rest, "/stop") {
			if r.Method != http.MethodPost {
				writeNodeJSON(w, 405, map[string]interface{}{"ok": false, "error": "method not allowed"})
				return
			}
			id := strings.TrimSuffix(rest, "/stop")
			st, err := s.ddos.Stop(id)
			if err != nil {
				writeNodeJSON(w, 404, map[string]interface{}{"ok": false, "error": "job not found"})
				return
			}
			writeNodeJSON(w, 200, map[string]interface{}{"ok": true, "job_id": id, "state": st.State, "job": st})
			return
		}
		if r.Method != http.MethodGet {
			writeNodeJSON(w, 405, map[string]interface{}{"ok": false, "error": "method not allowed"})
			return
		}
		st, ok := s.ddos.Status(rest)
		if !ok {
			writeNodeJSON(w, 404, map[string]interface{}{"ok": false, "error": "job not found"})
			return
		}
		writeNodeJSON(w, 200, map[string]interface{}{"ok": true, "job": st, "status": st})
	default:
		writeNodeJSON(w, 404, map[string]interface{}{"ok": false, "error": "not found"})
	}
}
