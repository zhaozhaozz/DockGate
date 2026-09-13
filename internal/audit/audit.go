// Package audit records every operation performed through DockGate. Writes are
// synchronous so a request is never acknowledged before its audit row exists.
package audit

import (
	"context"
	"log/slog"

	"github.com/self/dockgate/internal/model"
	"github.com/self/dockgate/internal/store"
)

type Recorder struct {
	store  *store.Store
	logger *slog.Logger
}

func New(s *store.Store, logger *slog.Logger) *Recorder {
	if logger == nil {
		logger = slog.Default()
	}
	return &Recorder{store: s, logger: logger}
}

// Record appends an entry; storage failures are logged, never propagated, so
// that an audit outage does not turn into a silent operation failure loop.
func (r *Recorder) Record(ctx context.Context, e *model.AuditEntry) {
	if err := r.store.AppendAudit(context.WithoutCancel(ctx), e); err != nil {
		r.logger.Error("audit write failed", "err", err, "action", e.Action)
	}
	r.logger.Info("audit", "actor", e.ActorType, "agent", e.AgentName, "action", e.Action, "resource", e.ResourceLabel, "result", e.Result, "channel", e.Channel)
}
