// Package service is the single application service behind the Web UI, the
// REST API and the MCP server. Every operation takes a Principal, is checked
// by the grant engine (for agents) and is written to the audit log.
package service

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"time"

	"github.com/self/dockgate/internal/audit"
	"github.com/self/dockgate/internal/compose"
	"github.com/self/dockgate/internal/docker"
	"github.com/self/dockgate/internal/grant"
	"github.com/self/dockgate/internal/model"
	"github.com/self/dockgate/internal/store"
)

var (
	ErrDenied        = grant.ErrDenied
	ErrAgentDisabled = grant.ErrAgentDisabled
	ErrNotFound      = errors.New("not found")
	ErrInvalid       = errors.New("invalid request")
	ErrUnauthorized  = errors.New("unauthorized")
)

// Principal identifies who is calling: the admin (Web UI) or an agent.
type Principal struct {
	Admin   bool
	Agent   *model.Agent
	Channel string // web | rest | mcp
}

func AdminPrincipal(channel string) Principal { return Principal{Admin: true, Channel: channel} }

func AgentPrincipal(a *model.Agent, channel string) Principal {
	return Principal{Agent: a, Channel: channel}
}

type Config struct {
	PublicURL      string
	InviteTTL      time.Duration
	ExecTimeoutMax time.Duration
	ExecOutputMax  int
	AdminTokenEnv  string // admin token from the environment; overrides the stored hash
}

type Service struct {
	cfg     Config
	store   *store.Store
	docker  *docker.Client
	compose *compose.Adapter
	engine  *grant.Engine
	audit   *audit.Recorder
	logger  *slog.Logger
	now     func() time.Time
}

func New(cfg Config, s *store.Store, d *docker.Client, c *compose.Adapter, logger *slog.Logger) *Service {
	if cfg.InviteTTL <= 0 {
		cfg.InviteTTL = 10 * time.Minute
	}
	if cfg.ExecTimeoutMax <= 0 {
		cfg.ExecTimeoutMax = 5 * time.Minute
	}
	if cfg.ExecOutputMax <= 0 {
		cfg.ExecOutputMax = 64 * 1024
	}
	if logger == nil {
		logger = slog.Default()
	}
	return &Service{cfg: cfg, store: s, docker: d, compose: c, engine: grant.New(s), audit: audit.New(s, logger), logger: logger, now: time.Now}
}

func (s *Service) Config() Config { return s.cfg }

// authorize returns nil for the admin and the covering grant for an agent.
func (s *Service) authorize(ctx context.Context, p Principal, ref grant.ResourceRef, action model.Action) (*model.Grant, error) {
	if p.Admin {
		return nil, nil
	}
	return s.engine.Authorize(ctx, p.Agent, ref, action)
}

// record writes an audit entry for an operation that has finished.
func (s *Service) record(ctx context.Context, p Principal, g *model.Grant, ref grant.ResourceRef, label string, action string, params map[string]any, start time.Time, err error) {
	e := &model.AuditEntry{
		Time:          start,
		ActorType:     "admin",
		ResourceType:  ref.Type,
		ResourceKey:   ref.Key,
		ResourceLabel: label,
		Action:        action,
		Result:        model.AuditSuccess,
		Params:        params,
		DurationMS:    time.Since(start).Milliseconds(),
		Channel:       p.Channel,
	}
	if p.Agent != nil {
		e.ActorType = "agent"
		e.AgentID = p.Agent.ID
		e.AgentName = p.Agent.Name
	}
	if g != nil {
		e.GrantID = g.ID
	}
	if err != nil {
		e.Error = err.Error()
		if errors.Is(err, ErrDenied) || errors.Is(err, ErrAgentDisabled) {
			e.Result = model.AuditDenied
		} else {
			e.Result = model.AuditError
		}
	}
	s.audit.Record(ctx, e)
}

// notFoundFor maps a missing Docker resource to the right error for the caller:
// admins learn it does not exist, agents get the uniform denial.
func (s *Service) notFoundFor(p Principal, err error) error {
	if errors.Is(err, docker.ErrNotFound) || errors.Is(err, compose.ErrNotFound) {
		if p.Admin {
			return fmt.Errorf("%w: %s", ErrNotFound, strings.TrimPrefix(err.Error(), "not found: "))
		}
		return ErrDenied
	}
	return err
}

// --- audit query (admin) ----------------------------------------------------

func (s *Service) ListAudit(ctx context.Context, p Principal, f store.AuditFilter) ([]*model.AuditEntry, int, error) {
	if !p.Admin {
		return nil, 0, ErrDenied
	}
	entries, total, err := s.store.ListAudit(ctx, f)
	if entries == nil {
		entries = []*model.AuditEntry{}
	}
	return entries, total, err
}

// HostInfo returns Docker host details for the settings page (admin only).
func (s *Service) HostInfo(ctx context.Context, p Principal) (*docker.HostInfo, error) {
	if !p.Admin {
		return nil, ErrDenied
	}
	return s.docker.Info(ctx)
}
