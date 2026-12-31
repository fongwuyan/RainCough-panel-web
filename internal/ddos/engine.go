package ddos

import "context"

// Engine is the replaceable node job engine interface.
type Engine interface {
	Capabilities() []string
	Start(ctx context.Context, req JobRequest, onStats func(JobStatus)) (string, error)
	Stop(jobID string) error
	Status(jobID string) (JobStatus, bool)
}
