package service

import (
	"context"
	"errors"
	"fmt"
	"io"
	"strings"
	"time"

	"github.com/self/dockgate/internal/docker"
	"github.com/self/dockgate/internal/grant"
	"github.com/self/dockgate/internal/model"
)

// resolveContainer inspects a container and builds its ResourceRef. For
// agents an unknown name yields the same ErrDenied as an unauthorized one.
func (s *Service) resolveContainer(ctx context.Context, p Principal, idOrName string) (*docker.ContainerDetail, grant.ResourceRef, error) {
	d, err := s.docker.InspectContainer(ctx, idOrName)
	if err != nil {
		return nil, grant.ResourceRef{}, s.notFoundFor(p, err)
	}
	return d, grant.ResourceRef{Type: model.ResourceContainer, Key: grant.ContainerKey(d.ID), ComposeProject: d.ComposeProject}, nil
}

// ListContainers returns every container for the admin and only authorized
// ones for an agent (visibility is a permission too).
func (s *Service) ListContainers(ctx context.Context, p Principal) ([]docker.ContainerSummary, error) {
	all, err := s.docker.ListContainers(ctx)
	if err != nil {
		return nil, err
	}
	if p.Admin {
		return all, nil
	}
	grants, err := s.engine.UsableGrants(ctx, p.Agent.ID)
	if err != nil {
		return nil, err
	}
	out := []docker.ContainerSummary{}
	for _, c := range all {
		ref := grant.ResourceRef{Type: model.ResourceContainer, Key: grant.ContainerKey(c.ID), ComposeProject: c.ComposeProject}
		for _, g := range grants {
			if grant.Covers(g, ref, model.ContainerRead) {
				out = append(out, *c.Redact())
				break
			}
		}
	}
	return out, nil
}

func (s *Service) GetContainer(ctx context.Context, p Principal, id string) (*docker.ContainerDetail, error) {
	start := s.now()
	d, ref, err := s.resolveContainer(ctx, p, id)
	if err != nil {
		return nil, err
	}
	g, err := s.authorize(ctx, p, ref, model.ContainerRead)
	if err != nil {
		s.record(ctx, p, nil, ref, d.Name, string(model.ContainerRead), nil, start, err)
		return nil, err
	}
	if p.Admin {
		return d, nil // admin reads are not audited to keep the log focused on changes
	}
	s.record(ctx, p, g, ref, d.Name, string(model.ContainerRead), nil, start, nil)
	return d.Redact(), nil
}

func (s *Service) ContainerLogs(ctx context.Context, p Principal, id string, o docker.LogOptions) (io.ReadCloser, error) {
	start := s.now()
	d, ref, err := s.resolveContainer(ctx, p, id)
	if err != nil {
		return nil, err
	}
	g, err := s.authorize(ctx, p, ref, model.ContainerLogs)
	if err != nil {
		s.record(ctx, p, nil, ref, d.Name, string(model.ContainerLogs), nil, start, err)
		return nil, err
	}
	if o.Tail <= 0 || o.Tail > 5000 {
		o.Tail = 200
	}
	r, err := s.docker.Logs(ctx, d.ID, o)
	if !p.Admin {
		s.record(ctx, p, g, ref, d.Name, string(model.ContainerLogs), map[string]any{"tail": o.Tail, "follow": o.Follow}, start, err)
	}
	return r, err
}

func (s *Service) ContainerStats(ctx context.Context, p Principal, id string) (*docker.ContainerStats, error) {
	start := s.now()
	d, ref, err := s.resolveContainer(ctx, p, id)
	if err != nil {
		return nil, err
	}
	g, err := s.authorize(ctx, p, ref, model.ContainerStats)
	if err != nil {
		s.record(ctx, p, nil, ref, d.Name, string(model.ContainerStats), nil, start, err)
		return nil, err
	}
	if d.State != "running" {
		return &docker.ContainerStats{ID: d.ID, Read: s.now()}, nil
	}
	st, err := s.docker.Stats(ctx, d.ID)
	if !p.Admin {
		s.record(ctx, p, g, ref, d.Name, string(model.ContainerStats), nil, start, err)
	}
	return st, err
}

// containerLifecycle runs start/stop/restart/remove with a uniform check+audit.
func (s *Service) containerLifecycle(ctx context.Context, p Principal, id string, action model.Action, params map[string]any, do func(d *docker.ContainerDetail) error) (*docker.ContainerDetail, error) {
	start := s.now()
	d, ref, err := s.resolveContainer(ctx, p, id)
	if err != nil {
		return nil, err
	}
	g, err := s.authorize(ctx, p, ref, action)
	if err != nil {
		s.record(ctx, p, nil, ref, d.Name, string(action), params, start, err)
		return nil, err
	}
	err = do(d)
	s.record(ctx, p, g, ref, d.Name, string(action), params, start, err)
	if err != nil {
		return nil, err
	}
	// Removal has no post-operation inspect; other actions can race with an
	// external removal. Both fallback paths must keep the same redaction.
	if action != model.ContainerRemove {
		if after, err := s.docker.InspectContainer(ctx, d.ID); err == nil {
			d = after
		}
	}
	if !p.Admin {
		return d.Redact(), nil
	}
	return d, nil
}

func (s *Service) StartContainer(ctx context.Context, p Principal, id string) (*docker.ContainerDetail, error) {
	return s.containerLifecycle(ctx, p, id, model.ContainerStart, nil, func(d *docker.ContainerDetail) error {
		return s.docker.StartContainer(ctx, d.ID)
	})
}

func (s *Service) StopContainer(ctx context.Context, p Principal, id string, timeoutSec int) (*docker.ContainerDetail, error) {
	return s.containerLifecycle(ctx, p, id, model.ContainerStop, map[string]any{"timeout": timeoutSec}, func(d *docker.ContainerDetail) error {
		return s.docker.StopContainer(ctx, d.ID, timeoutSec)
	})
}

func (s *Service) RestartContainer(ctx context.Context, p Principal, id string, timeoutSec int) (*docker.ContainerDetail, error) {
	return s.containerLifecycle(ctx, p, id, model.ContainerRestart, map[string]any{"timeout": timeoutSec}, func(d *docker.ContainerDetail) error {
		return s.docker.RestartContainer(ctx, d.ID, timeoutSec)
	})
}

func (s *Service) RemoveContainer(ctx context.Context, p Principal, id string, force, volumes bool) (*docker.ContainerDetail, error) {
	return s.containerLifecycle(ctx, p, id, model.ContainerRemove, map[string]any{"force": force, "volumes": volumes}, func(d *docker.ContainerDetail) error {
		return s.docker.RemoveContainer(ctx, d.ID, force, volumes)
	})
}

type ExecInput struct {
	Cmd            []string `json:"cmd"`
	WorkingDir     string   `json:"working_dir"`
	User           string   `json:"user"`
	TimeoutSeconds int      `json:"timeout_seconds"`
}

// ExecContainer runs one non-interactive command. The command, exit code and
// duration are audited; output is bounded and never stored.
func (s *Service) ExecContainer(ctx context.Context, p Principal, id string, in ExecInput) (*docker.ExecResult, error) {
	start := s.now()
	if len(in.Cmd) == 0 {
		return nil, fmt.Errorf("%w: cmd is required", ErrInvalid)
	}
	timeout := time.Duration(in.TimeoutSeconds) * time.Second
	if timeout <= 0 {
		timeout = 30 * time.Second
	}
	if timeout > s.cfg.ExecTimeoutMax {
		timeout = s.cfg.ExecTimeoutMax
	}
	d, ref, err := s.resolveContainer(ctx, p, id)
	if err != nil {
		return nil, err
	}
	params := map[string]any{"cmd": in.Cmd, "timeout_seconds": int(timeout.Seconds())}
	g, err := s.authorize(ctx, p, ref, model.ContainerExec)
	if err != nil {
		s.record(ctx, p, nil, ref, d.Name, string(model.ContainerExec), params, start, err)
		return nil, err
	}
	res, err := s.docker.Exec(ctx, d.ID, docker.ExecOptions{Cmd: in.Cmd, WorkingDir: in.WorkingDir, User: in.User, Timeout: timeout, MaxOutput: s.cfg.ExecOutputMax})
	if res != nil {
		params["exit_code"] = res.ExitCode
		params["timed_out"] = res.TimedOut
	}
	s.record(ctx, p, g, ref, d.Name, string(model.ContainerExec), params, start, err)
	return res, err
}

// --- standalone (non-Compose) containers ---------------------------------------

// CreateContainer creates and starts a standalone container (admin only).
func (s *Service) CreateContainer(ctx context.Context, p Principal, spec docker.ContainerSpec, pull bool) (*docker.ContainerDetail, error) {
	if !p.Admin {
		return nil, ErrDenied
	}
	start := s.now()
	res, err := s.docker.CreateContainer(ctx, spec, pull)
	ref := grant.ResourceRef{Type: model.ResourceContainer}
	if res != nil {
		ref.Key = grant.ContainerKey(res.ID)
	}
	params := map[string]any{"image": spec.Image, "pull": pull, "ports": len(spec.Ports), "volumes": len(spec.Volumes)}
	if res != nil {
		params["warnings"] = res.Warnings
	}
	s.record(ctx, p, nil, ref, spec.Name, "container.create", params, start, err)
	if err != nil {
		if errors.Is(err, docker.ErrNotFound) || strings.Contains(err.Error(), "invalid") || strings.Contains(err.Error(), "bad ") || strings.Contains(err.Error(), "required") {
			return nil, fmt.Errorf("%w: %v", ErrInvalid, err)
		}
		return nil, err
	}
	return s.docker.InspectContainer(ctx, res.ID)
}

// GetContainerSpec returns the editable configuration including environment
// variable values, so it is admin only.
func (s *Service) GetContainerSpec(ctx context.Context, p Principal, id string) (*docker.ContainerSpec, error) {
	if !p.Admin {
		return nil, ErrDenied
	}
	sp, err := s.docker.ContainerSpec(ctx, id)
	if err != nil {
		return nil, s.notFoundFor(p, err)
	}
	return sp, nil
}

type RecreateInput struct {
	Pull bool                  `json:"pull"`
	Spec *docker.ContainerSpec `json:"spec,omitempty"` // admin only; nil keeps the current configuration
}

type RecreateOutput struct {
	Result         *docker.RecreateResult  `json:"result"`
	Container      *docker.ContainerDetail `json:"container"`
	MigratedGrants int64                   `json:"migrated_grants"`
}

// RecreateContainer pulls (optionally) and recreates a standalone container in
// place. Live grants on the old container ID are moved to the new one, since
// the recreation was performed by DockGate on the admin's or agent's behalf.
func (s *Service) RecreateContainer(ctx context.Context, p Principal, id string, in RecreateInput) (*RecreateOutput, error) {
	start := s.now()
	d, ref, err := s.resolveContainer(ctx, p, id)
	if err != nil {
		return nil, err
	}
	params := map[string]any{"pull": in.Pull, "edited": in.Spec != nil}
	g, err := s.authorize(ctx, p, ref, model.ContainerRecreate)
	if err != nil {
		s.record(ctx, p, nil, ref, d.Name, string(model.ContainerRecreate), params, start, err)
		return nil, err
	}
	if d.ComposeProject != "" {
		err := fmt.Errorf("%w: container belongs to compose project %q; use the project's pull/up instead", ErrInvalid, d.ComposeProject)
		s.record(ctx, p, g, ref, d.Name, string(model.ContainerRecreate), params, start, err)
		return nil, err
	}
	if !p.Admin && in.Spec != nil {
		return nil, fmt.Errorf("%w: agents cannot change container configuration", ErrInvalid)
	}
	res, err := s.docker.RecreateContainer(ctx, d.ID, docker.RecreateOptions{Pull: in.Pull, Spec: in.Spec})
	out := &RecreateOutput{Result: res}
	if err == nil {
		params["old_id"], params["new_id"] = res.OldID, res.NewID
		n, merr := s.store.MigrateGrantResource(ctx, model.ResourceContainer, grant.ContainerKey(res.OldID), grant.ContainerKey(res.NewID), s.now())
		if merr != nil {
			s.logger.Error("grant migration failed after recreate", "err", merr, "old", res.OldID, "new", res.NewID)
		}
		out.MigratedGrants = n
		params["migrated_grants"] = n
		if nd, ierr := s.docker.InspectContainer(ctx, res.NewID); ierr == nil {
			out.Container = nd
			if !p.Admin {
				out.Container = nd.Redact()
			}
		}
	}
	s.record(ctx, p, g, ref, d.Name, string(model.ContainerRecreate), params, start, err)
	if err != nil {
		if strings.Contains(err.Error(), "invalid") || strings.Contains(err.Error(), "bad ") {
			return nil, fmt.Errorf("%w: %v", ErrInvalid, err)
		}
		return nil, err
	}
	return out, nil
}
