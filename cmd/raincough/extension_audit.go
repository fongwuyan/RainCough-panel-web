package main

import (
	"bufio"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"time"
)

type extensionAuditEvent struct {
	Time   int64  `json:"time"`
	Action string `json:"action"`
	ID     string `json:"id,omitempty"`
	Source string `json:"source_id,omitempty"`
	OK     bool   `json:"ok"`
	Detail string `json:"detail,omitempty"`
}

func (m *extensionManager) auditPath() string {
	return filepath.Join(m.dataDir, "extensions", "audit.jsonl")
}

func (m *extensionManager) audit(action, id, source, detail string, ok bool) {
	ev := extensionAuditEvent{
		Time: time.Now().Unix(), Action: action, ID: id,
		Source: source, OK: ok, Detail: detail,
	}
	b, err := json.Marshal(ev)
	if err != nil {
		return
	}
	_ = os.MkdirAll(filepath.Dir(m.auditPath()), 0o755)
	f, err := os.OpenFile(m.auditPath(), os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600)
	if err != nil {
		return
	}
	defer f.Close()
	_, _ = f.Write(append(b, '\n'))
}

func (m *extensionManager) auditList(limit int, action, id string) []extensionAuditEvent {
	if limit <= 0 || limit > 500 {
		limit = 100
	}
	f, err := os.Open(m.auditPath())
	if err != nil {
		return nil
	}
	defer f.Close()
	var lines []string
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 4096), 1<<20)
	for sc.Scan() {
		if strings.TrimSpace(sc.Text()) == "" {
			continue
		}
		lines = append(lines, sc.Text())
		if len(lines) > limit*4 {
			lines = lines[len(lines)-limit*2:]
		}
	}
	out := make([]extensionAuditEvent, 0, limit)
	for _, line := range lines {
		var ev extensionAuditEvent
		if json.Unmarshal([]byte(line), &ev) != nil {
			continue
		}
		if action != "" && ev.Action != action {
			continue
		}
		if id != "" && ev.ID != id {
			continue
		}
		out = append(out, ev)
	}
	if len(out) > limit {
		out = out[len(out)-limit:]
	}
	return out
}
