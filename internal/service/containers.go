package service

import (
	"context"
	"fmt"
	"io"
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
	if action == model.ContainerRemove {
		return d, nil
	}
	after, err := s.docker.InspectContainer(ctx, d.ID)
	if err != nil {
		return d, nil
	}
	if !p.Admin {
		return after.Redact(), nil
	}
	return after, nil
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
