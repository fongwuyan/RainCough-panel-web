// Package ddos contains the bounded HTTP load-test engine and its node-side
// job manager. Only http_get/http_post are implemented and advertised.
package ddos

// JobRequest is the common node protocol request.
type JobRequest struct {
	Target      string            `json:"target"`
	Method      string            `json:"method"`
	DurationSec int               `json:"duration_sec"`
	Concurrency int               `json:"concurrency"`
	RatePPS     int               `json:"rate_pps,omitempty"`
	Headers     map[string]string `json:"headers,omitempty"`
	Body        string            `json:"body,omitempty"`
	PayloadSize int               `json:"payload_size,omitempty"`
	Options     map[string]any    `json:"options,omitempty"`
	Reflectors  []string          `json:"reflectors,omitempty"`
	SpoofSource string            `json:"spoof_source,omitempty"`
	SpoofRange  string            `json:"spoof_range,omitempty"`
	Vectors     []VectorSpec      `json:"vectors,omitempty"`
}

type VectorSpec struct {
	Method  string         `json:"method"`
	Weight  int            `json:"weight,omitempty"`
	Options map[string]any `json:"options,omitempty"`
}

// JobStatus is the status returned by a node and aggregated by the panel.
type JobStatus struct {
	JobID         string  `json:"job_id"`
	State         string  `json:"state"`
	Target        string  `json:"target"`
	Method        string  `json:"method"`
	StartedAt     int64   `json:"started_at"`
	EndsAt        int64   `json:"ends_at,omitempty"`
	ElapsedSec    float64 `json:"elapsed_sec"`
	RemainingSec  float64 `json:"remaining_sec"`
	Concurrency   int     `json:"concurrency"`
	RatePPS       int     `json:"rate_pps"`
	RequestsSent  int64   `json:"requests_sent"`
	RequestsOK    int64   `json:"requests_ok"`
	RequestsErr   int64   `json:"requests_err"`
	BytesSent     int64   `json:"bytes_sent"`
	CurrentPPS    float64 `json:"current_pps"`
	ActiveWorkers int     `json:"active_workers"`
	StopReason    string  `json:"stop_reason,omitempty"`
	Error         string  `json:"error,omitempty"`

	Category          string `json:"category,omitempty"`
	Unit              string `json:"unit,omitempty"`
	PacketsSent       int64  `json:"packets_sent"`
	ConnectionsOpened int64  `json:"connections_opened"`
	ConnectionsActive int    `json:"connections_active"`
	SessionsActive    int    `json:"sessions_active"`
	StreamsOpened     int64  `json:"streams_opened"`
	FramesSent        int64  `json:"frames_sent"`
	HandshakesStarted int64  `json:"handshakes_started"`
	HandshakesOK      int64  `json:"handshakes_ok"`
	HandshakesFailed  int64  `json:"handshakes_failed"`
	Timeouts          int64  `json:"timeouts"`
	Dropped           int64  `json:"dropped"`
}

// Limits are the node-local safety bounds.
type Limits struct {
	MaxConcurrency int
	MaxPPS         int
	MaxDurationSec int
	MaxJobs        int
}
