package grant

import (
	"context"
	"path/filepath"
	"testing"
	"time"

	"github.com/self/dockgate/internal/model"
	"github.com/self/dockgate/internal/store"
)

func newTestStore(t *testing.T) *store.Store {
	t.Helper()
	s, err := store.Open(filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.Close() })
	return s
}

func mkGrant(t *testing.T, s *store.Store, agentID string, rt model.ResourceType, key string, actions []model.Action, exp *time.Time, status model.GrantStatus) *model.Grant {
	t.Helper()
	now := time.Now()
	g := &model.Grant{ID: "gr_" + key + string(rt) + string(status), AgentID: agentID, ResourceType: rt, ResourceKey: key, ResourceLabel: key,
		Actions: actions, Mode: model.ModeTemporary, ExpiresAt: exp, Status: status, CreatedAt: now, UpdatedAt: now}
	if err := s.CreateGrant(context.Background(), g); err != nil {
		t.Fatal(err)
	}
	return g
}

func TestCovers(t *testing.T) {
	cRef := ResourceRef{Type: model.ResourceContainer, Key: ContainerKey("abc"), ComposeProject: "immich"}
	cases := []struct {
		name   string
		g      model.Grant
		ref    ResourceRef
		action model.Action
		want   bool
	}{
		{"container exact", model.Grant{ResourceType: model.ResourceContainer, ResourceKey: ContainerKey("abc"), Actions: []model.Action{model.ContainerLogs}}, cRef, model.ContainerLogs, true},
		{"container other id", model.Grant{ResourceType: model.ResourceContainer, ResourceKey: ContainerKey("xyz"), Actions: []model.Action{model.ContainerLogs}}, cRef, model.ContainerLogs, false},
		{"container missing action", model.Grant{ResourceType: model.ResourceContainer, ResourceKey: ContainerKey("abc"), Actions: []model.Action{model.ContainerRead}}, cRef, model.ContainerRestart, false},
		{"compose covers container logs", model.Grant{ResourceType: model.ResourceCompose, ResourceKey: ComposeKey("immich"), Actions: []model.Action{model.ComposeLogs}}, cRef, model.ContainerLogs, true},
		{"compose covers stats via read", model.Grant{ResourceType: model.ResourceCompose, ResourceKey: ComposeKey("immich"), Actions: []model.Action{model.ComposeRead}}, cRef, model.ContainerStats, true},
		{"compose never covers exec", model.Grant{ResourceType: model.ResourceCompose, ResourceKey: ComposeKey("immich"), Actions: model.ActionsFor(model.ResourceCompose)}, cRef, model.ContainerExec, false},
		{"compose never covers remove", model.Grant{ResourceType: model.ResourceCompose, ResourceKey: ComposeKey("immich"), Actions: model.ActionsFor(model.ResourceCompose)}, cRef, model.ContainerRemove, false},
		{"other compose project", model.Grant{ResourceType: model.ResourceCompose, ResourceKey: ComposeKey("other"), Actions: []model.Action{model.ComposeLogs}}, cRef, model.ContainerLogs, false},
		{"image repo scope", model.Grant{ResourceType: model.ResourceImage, ResourceKey: ImageKey("docker.io/library/nginx"), Actions: []model.Action{model.ImagePull}},
			ResourceRef{Type: model.ResourceImage, Key: ImageKey("sha256:1"), ImageRepos: []string{"docker.io/library/nginx"}}, model.ImagePull, true},
		{"image other repo", model.Grant{ResourceType: model.ResourceImage, ResourceKey: ImageKey("docker.io/library/nginx"), Actions: []model.Action{model.ImagePull}},
			ResourceRef{Type: model.ResourceImage, Key: ImageKey("sha256:1"), ImageRepos: []string{"docker.io/library/redis"}}, model.ImagePull, false},
		{"type mismatch", model.Grant{ResourceType: model.ResourceContainer, ResourceKey: ComposeKey("immich"), Actions: []model.Action{model.ComposeLogs}}, ResourceRef{Type: model.ResourceCompose, Key: ComposeKey("immich")}, model.ComposeLogs, false},
	}
	for _, c := range cases {
		if got := Covers(&c.g, c.ref, c.action); got != c.want {
			t.Errorf("%s: got %v want %v", c.name, got, c.want)
		}
	}
}

func TestAuthorizeLifecycle(t *testing.T) {
	ctx := context.Background()
	s := newTestStore(t)
	agent := &model.Agent{ID: "ag_1", Name: "Claude", Status: model.AgentActive, CreatedAt: time.Now()}
	if err := s.CreateAgent(ctx, agent, "hash1"); err != nil {
		t.Fatal(err)
	}
	e := New(s)
	ref := ResourceRef{Type: model.ResourceContainer, Key: ContainerKey("c1")}

	if _, err := e.Authorize(ctx, agent, ref, model.ContainerLogs); err != ErrDenied {
		t.Fatalf("no grants: want ErrDenied, got %v", err)
	}

	future := time.Now().Add(time.Hour)
	g := mkGrant(t, s, agent.ID, model.ResourceContainer, ContainerKey("c1"), []model.Action{model.ContainerLogs}, &future, model.GrantActive)
	if got, err := e.Authorize(ctx, agent, ref, model.ContainerLogs); err != nil || got.ID != g.ID {
		t.Fatalf("active grant: got %v, %v", got, err)
	}
	if _, err := e.Authorize(ctx, agent, ref, model.ContainerRestart); err != ErrDenied {
		t.Fatalf("missing action: want ErrDenied, got %v", err)
	}

	// pending grants (not yet claimed) never authorize
	mkGrant(t, s, agent.ID, model.ResourceContainer, ContainerKey("c2"), []model.Action{model.ContainerLogs}, &future, model.GrantPending)
	if _, err := e.Authorize(ctx, agent, ResourceRef{Type: model.ResourceContainer, Key: ContainerKey("c2")}, model.ContainerLogs); err != ErrDenied {
		t.Fatalf("pending grant: want ErrDenied, got %v", err)
	}

	// expired grants never authorize
	past := time.Now().Add(-time.Minute)
	mkGrant(t, s, agent.ID, model.ResourceContainer, ContainerKey("c3"), []model.Action{model.ContainerLogs}, &past, model.GrantActive)
	if _, err := e.Authorize(ctx, agent, ResourceRef{Type: model.ResourceContainer, Key: ContainerKey("c3")}, model.ContainerLogs); err != ErrDenied {
		t.Fatalf("expired grant: want ErrDenied, got %v", err)
	}

	// pausing / revoking takes effect immediately
	g.Status = model.GrantPaused
	if err := s.UpdateGrant(ctx, g); err != nil {
		t.Fatal(err)
	}
	if _, err := e.Authorize(ctx, agent, ref, model.ContainerLogs); err != ErrDenied {
		t.Fatalf("paused grant: want ErrDenied, got %v", err)
	}
	g.Status = model.GrantRevoked
	_ = s.UpdateGrant(ctx, g)
	if _, err := e.Authorize(ctx, agent, ref, model.ContainerLogs); err != ErrDenied {
		t.Fatalf("revoked grant: want ErrDenied, got %v", err)
	}

	// disabled agents are rejected even with valid grants
	g.Status = model.GrantActive
	_ = s.UpdateGrant(ctx, g)
	agent.Status = model.AgentDisabled
	if _, err := e.Authorize(ctx, agent, ref, model.ContainerLogs); err != ErrAgentDisabled {
		t.Fatalf("disabled agent: want ErrAgentDisabled, got %v", err)
	}
}
