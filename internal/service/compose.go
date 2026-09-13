package service

import (
	"context"
	"errors"
	"fmt"
	"io"

	"github.com/self/dockgate/internal/compose"
	"github.com/self/dockgate/internal/docker"
	"github.com/self/dockgate/internal/grant"
	"github.com/self/dockgate/internal/model"
)

func composeRef(name string) grant.ResourceRef {
	return grant.ResourceRef{Type: model.ResourceCompose, Key: grant.ComposeKey(name)}
}

func (s *Service) resolveCompose(ctx context.Context, p Principal, name string) (*compose.ProjectView, error) {
	pv, err := s.compose.Get(ctx, name)
	if err != nil {
		return nil, s.notFoundFor(p, err)
	}
	return pv, nil
}

func (s *Service) ListCompose(ctx context.Context, p Principal) ([]compose.ProjectView, error) {
	all, err := s.compose.List(ctx)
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
	out := []compose.ProjectView{}
	for i := range all {
		for _, g := range grants {
			if grant.Covers(g, composeRef(all[i].Name), model.ComposeRead) {
				out = append(out, *all[i].Redact())
				break
			}
		}
	}
	return out, nil
}

func (s *Service) GetCompose(ctx context.Context, p Principal, name string) (*compose.ProjectView, error) {
	start := s.now()
	pv, err := s.resolveCompose(ctx, p, name)
	if err != nil {
		return nil, err
	}
	g, err := s.authorize(ctx, p, composeRef(name), model.ComposeRead)
	if err != nil {
		s.record(ctx, p, nil, composeRef(name), name, string(model.ComposeRead), nil, start, err)
		return nil, err
	}
	if p.Admin {
		return pv, nil
	}
	s.record(ctx, p, g, composeRef(name), name, string(model.ComposeRead), nil, start, nil)
	return pv.Redact(), nil
}

// GetManagedCompose returns the stored definition (admin only; contains env values).
func (s *Service) GetManagedCompose(ctx context.Context, p Principal, name string) (*model.ComposeProject, error) {
	if !p.Admin {
		return nil, ErrDenied
	}
	mp, err := s.compose.Managed(ctx, name)
	if errors.Is(err, compose.ErrNotManaged) {
		return nil, fmt.Errorf("%w: %v", ErrNotFound, err)
	}
	return mp, err
}

func (s *Service) ComposeLogs(ctx context.Context, p Principal, name string, o docker.LogOptions) (io.ReadCloser, error) {
	start := s.now()
	if _, err := s.resolveCompose(ctx, p, name); err != nil {
		return nil, err
	}
	g, err := s.authorize(ctx, p, composeRef(name), model.ComposeLogs)
	if err != nil {
		s.record(ctx, p, nil, composeRef(name), name, string(model.ComposeLogs), nil, start, err)
		return nil, err
	}
	if o.Tail <= 0 || o.Tail > 5000 {
		o.Tail = 100
	}
	r, err := s.compose.Logs(ctx, name, o)
	if !p.Admin {
		s.record(ctx, p, g, composeRef(name), name, string(model.ComposeLogs), map[string]any{"tail": o.Tail, "follow": o.Follow}, start, err)
	}
	return r, err
}

func (s *Service) composeOp(ctx context.Context, p Principal, name string, action model.Action, params map[string]any, do func() error) (*compose.ProjectView, error) {
	start := s.now()
	if _, err := s.resolveCompose(ctx, p, name); err != nil {
		return nil, err
	}
	g, err := s.authorize(ctx, p, composeRef(name), action)
	if err != nil {
		s.record(ctx, p, nil, composeRef(name), name, string(action), params, start, err)
		return nil, err
	}
	err = do()
	s.record(ctx, p, g, composeRef(name), name, string(action), params, start, err)
	if err != nil {
		return nil, err
	}
	pv, err := s.compose.Get(ctx, name)
	if err != nil {
		return &compose.ProjectView{Name: name, Services: []compose.ServiceView{}, Status: "empty"}, nil
	}
	if !p.Admin {
		return pv.Redact(), nil
	}
	return pv, nil
}

func (s *Service) StartCompose(ctx context.Context, p Principal, name string) (*compose.ProjectView, error) {
	return s.composeOp(ctx, p, name, model.ComposeStart, nil, func() error { return s.compose.Start(ctx, name) })
}

func (s *Service) StopCompose(ctx context.Context, p Principal, name string) (*compose.ProjectView, error) {
	return s.composeOp(ctx, p, name, model.ComposeStop, nil, func() error { return s.compose.Stop(ctx, name) })
}

func (s *Service) RestartCompose(ctx context.Context, p Principal, name string) (*compose.ProjectView, error) {
	return s.composeOp(ctx, p, name, model.ComposeRestart, nil, func() error { return s.compose.Restart(ctx, name) })
}

// ComposeDeploy runs pull / up / recreate / down on a managed project.
func (s *Service) ComposeDeploy(ctx context.Context, p Principal, name string, verb compose.Verb) (*compose.RunResult, error) {
	var action model.Action
	switch verb {
	case compose.VerbPull:
		action = model.ComposePull
	case compose.VerbUp, compose.VerbRecreate:
		action = model.ComposeUp
	case compose.VerbDown:
		action = model.ComposeDown
	default:
		return nil, fmt.Errorf("%w: unknown verb %q", ErrInvalid, verb)
	}
	var res *compose.RunResult
	_, err := s.composeOp(ctx, p, name, action, map[string]any{"verb": verb}, func() error {
		var err error
		res, err = s.compose.Run(ctx, name, verb)
		if errors.Is(err, compose.ErrNotManaged) {
			return fmt.Errorf("%w: %v", ErrInvalid, err)
		}
		return err
	})
	return res, err
}

type SaveComposeInput struct {
	Name        string `json:"name"`
	ComposeYAML string `json:"compose_yaml"`
	EnvFile     string `json:"env_file"`
}

// SaveCompose imports or updates a managed project (admin only).
func (s *Service) SaveCompose(ctx context.Context, p Principal, in SaveComposeInput) (*model.ComposeProject, error) {
	if !p.Admin {
		return nil, ErrDenied
	}
	start := s.now()
	mp, err := s.compose.Save(ctx, in.Name, in.ComposeYAML, in.EnvFile)
	if errors.Is(err, compose.ErrInvalidName) {
		err = fmt.Errorf("%w: %v", ErrInvalid, err)
	}
	s.record(ctx, p, nil, composeRef(in.Name), in.Name, "compose.save", nil, start, err)
	if err != nil {
		return nil, err
	}
	// Never echo env values back through the generic API response.
	mp.EnvFile = in.EnvFile
	return mp, nil
}

func (s *Service) ForgetCompose(ctx context.Context, p Principal, name string) error {
	if !p.Admin {
		return ErrDenied
	}
	start := s.now()
	err := s.compose.Forget(ctx, name)
	if errors.Is(err, compose.ErrNotManaged) {
		err = fmt.Errorf("%w: %v", ErrNotFound, err)
	}
	s.record(ctx, p, nil, composeRef(name), name, "compose.forget", nil, start, err)
	return err
}

func (s *Service) ComposeImportHint(ctx context.Context, p Principal, name string) (composeYAML, envFile string, err error) {
	if !p.Admin {
		return "", "", ErrDenied
	}
	return s.compose.ImportHint(ctx, name)
}
