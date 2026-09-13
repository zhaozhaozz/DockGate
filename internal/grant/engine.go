// Package grant is the Grant Engine: the single place that answers
// "may Agent X perform Action Y on Resource Z right now?". Both the REST API
// and the MCP server go through it on every call, so revoking a grant takes
// effect on the very next request.
package grant

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/self/dockgate/internal/model"
	"github.com/self/dockgate/internal/store"
)

// ErrDenied is returned for every authorization failure. The message is
// deliberately identical for "resource does not exist" and "not authorized"
// so that an agent cannot probe for the existence of other resources.
var ErrDenied = errors.New("resource not found or not authorized")

// ErrAgentDisabled is returned when the agent itself has been disabled.
var ErrAgentDisabled = errors.New("agent is disabled")

// ResourceRef describes the concrete resource an operation targets, plus the
// alternative identities under which a grant may cover it.
type ResourceRef struct {
	Type model.ResourceType
	Key  string // canonical key, e.g. "local/<container id>"
	// ComposeProject is set for containers that belong to a Compose project so
	// that a project-level grant covers them.
	ComposeProject string
	// ImageRepos lists the normalized repository names an image is tagged with
	// so that a repository-scoped grant covers it.
	ImageRepos []string
}

// Key builders keep the resource_key format in one place.
func ContainerKey(id string) string    { return model.HostID + "/" + id }
func ComposeKey(project string) string { return model.HostID + "/" + project }
func ImageKey(repo string) string      { return model.HostID + "/" + repo }
func KeyName(key string) string        { return key[len(model.HostID)+1:] }

// composeCovers maps container actions to the compose action that implies them.
// exec and remove are intentionally absent: a project grant never implies them.
var composeCovers = map[model.Action]model.Action{
	model.ContainerRead:    model.ComposeRead,
	model.ContainerLogs:    model.ComposeLogs,
	model.ContainerStats:   model.ComposeRead,
	model.ContainerStart:   model.ComposeStart,
	model.ContainerStop:    model.ComposeStop,
	model.ContainerRestart: model.ComposeRestart,
}

type Engine struct {
	store *store.Store
	now   func() time.Time
}

func New(s *store.Store) *Engine {
	return &Engine{store: s, now: time.Now}
}

// UsableGrants returns the agent's grants that authorize something right now.
func (e *Engine) UsableGrants(ctx context.Context, agentID string) ([]*model.Grant, error) {
	all, err := e.store.ListGrants(ctx, store.GrantFilter{AgentID: agentID, Statuses: []model.GrantStatus{model.GrantActive}})
	if err != nil {
		return nil, err
	}
	now := e.now()
	out := all[:0]
	for _, g := range all {
		if g.IsUsable(now) {
			out = append(out, g)
		}
	}
	return out, nil
}

// Authorize returns the grant that permits action on ref, or ErrDenied.
func (e *Engine) Authorize(ctx context.Context, agent *model.Agent, ref ResourceRef, action model.Action) (*model.Grant, error) {
	if agent == nil {
		return nil, ErrDenied
	}
	if agent.Status != model.AgentActive {
		return nil, ErrAgentDisabled
	}
	if !model.ValidAction(ref.Type, action) {
		return nil, fmt.Errorf("%w: unknown action %s for %s", ErrDenied, action, ref.Type)
	}
	grants, err := e.UsableGrants(ctx, agent.ID)
	if err != nil {
		return nil, err
	}
	for _, g := range grants {
		if Covers(g, ref, action) {
			return g, nil
		}
	}
	return nil, ErrDenied
}

// Covers is the pure matching rule, exported for tests and for visibility
// filtering (which reuses it with the resource's read action).
func Covers(g *model.Grant, ref ResourceRef, action model.Action) bool {
	switch ref.Type {
	case model.ResourceContainer:
		if g.ResourceType == model.ResourceContainer && g.ResourceKey == ref.Key && g.HasAction(action) {
			return true
		}
		if g.ResourceType == model.ResourceCompose && ref.ComposeProject != "" && g.ResourceKey == ComposeKey(ref.ComposeProject) {
			if ca, ok := composeCovers[action]; ok && g.HasAction(ca) {
				return true
			}
		}
	case model.ResourceCompose:
		return g.ResourceType == model.ResourceCompose && g.ResourceKey == ref.Key && g.HasAction(action)
	case model.ResourceImage:
		if g.ResourceType != model.ResourceImage || !g.HasAction(action) {
			return false
		}
		if g.ResourceKey == ref.Key {
			return true
		}
		for _, r := range ref.ImageRepos {
			if g.ResourceKey == ImageKey(r) {
				return true
			}
		}
	}
	return false
}
