package store

import (
	"context"
	"errors"
	"path/filepath"
	"testing"
	"time"

	"github.com/self/dockgate/internal/model"
)

func TestInviteClaimIsOneTime(t *testing.T) {
	ctx := context.Background()
	s, err := Open(filepath.Join(t.TempDir(), "t.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	now := time.Now()
	ag := &model.Agent{ID: "ag_1", Name: "a", Status: model.AgentActive, CreatedAt: now}
	if err := s.CreateAgent(ctx, ag, "h1"); err != nil {
		t.Fatal(err)
	}
	g := &model.Grant{ID: "gr_1", ResourceType: model.ResourceContainer, ResourceKey: "local/x", Actions: []model.Action{model.ContainerRead}, Mode: model.ModeTemporary, DurationSeconds: 60, Status: model.GrantPending, CreatedAt: now, UpdatedAt: now}
	if err := s.CreateGrant(ctx, g); err != nil {
		t.Fatal(err)
	}
	iv := &model.Invite{ID: "iv1", GrantID: g.ID, TokenHash: "th1", ExpiresAt: now.Add(10 * time.Minute), CreatedAt: now}
	if err := s.CreateInvite(ctx, iv); err != nil {
		t.Fatal(err)
	}
	if _, err := s.ClaimInvite(ctx, "th1", ag.ID, now); err != nil {
		t.Fatalf("first claim: %v", err)
	}
	if _, err := s.ClaimInvite(ctx, "th1", ag.ID, now); !errors.Is(err, ErrNotFound) {
		t.Fatalf("second claim should fail, got %v", err)
	}
	// expired invite
	iv2 := &model.Invite{ID: "iv2", GrantID: g.ID, TokenHash: "th2", ExpiresAt: now.Add(-time.Second), CreatedAt: now}
	_ = s.CreateInvite(ctx, iv2)
	if _, err := s.ClaimInvite(ctx, "th2", ag.ID, now); !errors.Is(err, ErrNotFound) {
		t.Fatalf("expired claim should fail, got %v", err)
	}
	// grant round trip
	got, err := s.GetGrant(ctx, g.ID)
	if err != nil || got.ResourceKey != "local/x" || len(got.Actions) != 1 || got.AgentID != "" {
		t.Fatalf("round trip: %+v %v", got, err)
	}
	// deleting the agent cascades to its grants
	got.AgentID = ag.ID
	_ = s.UpdateGrant(ctx, got)
	if err := s.DeleteAgent(ctx, ag.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := s.GetGrant(ctx, g.ID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("grant should cascade-delete, got %v", err)
	}
}

func TestAuditFilter(t *testing.T) {
	ctx := context.Background()
	s, err := Open(filepath.Join(t.TempDir(), "t.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	for i, res := range []model.AuditResult{model.AuditSuccess, model.AuditDenied, model.AuditSuccess} {
		_ = s.AppendAudit(ctx, &model.AuditEntry{Time: time.Now().Add(time.Duration(i) * time.Second), ActorType: "agent", AgentID: "ag_1", Action: "container.logs", Result: res, Params: map[string]any{"i": i}})
	}
	entries, total, err := s.ListAudit(ctx, AuditFilter{Result: "success"})
	if err != nil || total != 2 || len(entries) != 2 {
		t.Fatalf("filter: %d %d %v", total, len(entries), err)
	}
	if entries[0].Params["i"].(float64) != 2 {
		t.Fatalf("newest first expected, got %v", entries[0].Params)
	}
}
