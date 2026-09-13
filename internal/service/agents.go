package service

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/self/dockgate/internal/grant"
	"github.com/self/dockgate/internal/model"
	"github.com/self/dockgate/internal/store"
)

// --- admin authentication ---------------------------------------------------

const settingAdminTokenHash = "admin_token_hash"

// EnsureAdminToken makes sure an admin token exists. It returns the plaintext
// token only when a new one was generated (to be printed once at startup).
func (s *Service) EnsureAdminToken(ctx context.Context) (generated string, err error) {
	if s.cfg.AdminTokenEnv != "" {
		return "", nil
	}
	h, err := s.store.Setting(ctx, settingAdminTokenHash)
	if err != nil {
		return "", err
	}
	if h != "" {
		return "", nil
	}
	return s.ResetAdminToken(ctx)
}

// ResetAdminToken generates and stores a fresh admin token, returning it.
func (s *Service) ResetAdminToken(ctx context.Context) (string, error) {
	tok := "dg_admin_" + randomString(40)
	if err := s.store.SetSetting(ctx, settingAdminTokenHash, hashToken(tok)); err != nil {
		return "", err
	}
	return tok, nil
}

// AuthenticateAdmin validates the admin bearer token.
func (s *Service) AuthenticateAdmin(ctx context.Context, token string) bool {
	if token == "" {
		return false
	}
	if s.cfg.AdminTokenEnv != "" {
		return constantTimeEqual(token, s.cfg.AdminTokenEnv)
	}
	h, err := s.store.Setting(ctx, settingAdminTokenHash)
	if err != nil || h == "" {
		return false
	}
	return constantTimeEqual(hashToken(token), h)
}

// --- agent authentication ---------------------------------------------------

// AuthenticateAgent resolves an agent credential. Disabled agents are rejected
// here so that no operation, not even claim_invite, is possible for them.
func (s *Service) AuthenticateAgent(ctx context.Context, token string) (*model.Agent, error) {
	if !strings.HasPrefix(token, "dg_ak_") {
		return nil, ErrUnauthorized
	}
	a, err := s.store.GetAgentByCredentialHash(ctx, hashToken(token))
	if err != nil {
		if errors.Is(err, store.ErrNotFound) {
			return nil, ErrUnauthorized
		}
		return nil, err
	}
	if a.Status != model.AgentActive {
		return nil, ErrAgentDisabled
	}
	now := s.now()
	if a.LastSeenAt == nil || now.Sub(*a.LastSeenAt) > time.Minute {
		_ = s.store.TouchAgent(ctx, a.ID, now)
		a.LastSeenAt = &now
	}
	return a, nil
}

// --- agent management (admin) ------------------------------------------------

type CreateAgentInput struct {
	Name string `json:"name"`
	Type string `json:"type"`
	Note string `json:"note"`
}

type AgentWithCredential struct {
	Agent      *model.Agent `json:"agent"`
	Credential string       `json:"credential"` // shown exactly once
}

func (s *Service) CreateAgent(ctx context.Context, p Principal, in CreateAgentInput) (*AgentWithCredential, error) {
	if !p.Admin {
		return nil, ErrDenied
	}
	return s.createAgent(ctx, p, in)
}

func (s *Service) createAgent(ctx context.Context, p Principal, in CreateAgentInput) (*AgentWithCredential, error) {
	in.Name = strings.TrimSpace(in.Name)
	if in.Name == "" {
		return nil, fmt.Errorf("%w: agent name is required", ErrInvalid)
	}
	cred := newCredential()
	a := &model.Agent{ID: newID("ag_"), Name: in.Name, Type: strings.TrimSpace(in.Type), CredentialPrefix: cred[:12], Status: model.AgentActive, CreatedAt: s.now(), Note: in.Note}
	if err := s.store.CreateAgent(ctx, a, hashToken(cred)); err != nil {
		return nil, err
	}
	s.record(ctx, p, nil, grant.ResourceRef{}, a.Name, "agent.create", map[string]any{"agent_id": a.ID}, s.now(), nil)
	return &AgentWithCredential{Agent: a, Credential: cred}, nil
}

func (s *Service) ListAgents(ctx context.Context, p Principal) ([]*model.Agent, error) {
	if !p.Admin {
		return nil, ErrDenied
	}
	list, err := s.store.ListAgents(ctx)
	if list == nil {
		list = []*model.Agent{}
	}
	return list, err
}

func (s *Service) GetAgent(ctx context.Context, p Principal, id string) (*model.Agent, error) {
	if !p.Admin {
		return nil, ErrDenied
	}
	a, err := s.store.GetAgent(ctx, id)
	if errors.Is(err, store.ErrNotFound) {
		return nil, ErrNotFound
	}
	return a, err
}

type UpdateAgentInput struct {
	Name   *string            `json:"name"`
	Type   *string            `json:"type"`
	Note   *string            `json:"note"`
	Status *model.AgentStatus `json:"status"`
}

func (s *Service) UpdateAgent(ctx context.Context, p Principal, id string, in UpdateAgentInput) (*model.Agent, error) {
	if !p.Admin {
		return nil, ErrDenied
	}
	a, err := s.GetAgent(ctx, p, id)
	if err != nil {
		return nil, err
	}
	if in.Name != nil && strings.TrimSpace(*in.Name) != "" {
		a.Name = strings.TrimSpace(*in.Name)
	}
	if in.Type != nil {
		a.Type = strings.TrimSpace(*in.Type)
	}
	if in.Note != nil {
		a.Note = *in.Note
	}
	if in.Status != nil {
		if *in.Status != model.AgentActive && *in.Status != model.AgentDisabled {
			return nil, fmt.Errorf("%w: bad status", ErrInvalid)
		}
		a.Status = *in.Status
	}
	if err := s.store.UpdateAgent(ctx, a); err != nil {
		return nil, err
	}
	s.record(ctx, p, nil, grant.ResourceRef{}, a.Name, "agent.update", map[string]any{"agent_id": a.ID, "status": a.Status}, s.now(), nil)
	return a, nil
}

// RotateAgentCredential invalidates the old credential immediately.
func (s *Service) RotateAgentCredential(ctx context.Context, p Principal, id string) (*AgentWithCredential, error) {
	if !p.Admin {
		return nil, ErrDenied
	}
	a, err := s.GetAgent(ctx, p, id)
	if err != nil {
		return nil, err
	}
	cred := newCredential()
	if err := s.store.RotateAgentCredential(ctx, id, hashToken(cred), cred[:12]); err != nil {
		return nil, err
	}
	a.CredentialPrefix = cred[:12]
	s.record(ctx, p, nil, grant.ResourceRef{}, a.Name, "agent.rotate_credential", map[string]any{"agent_id": a.ID}, s.now(), nil)
	return &AgentWithCredential{Agent: a, Credential: cred}, nil
}

func (s *Service) RevokeAgentGrants(ctx context.Context, p Principal, id string) (int64, error) {
	if !p.Admin {
		return 0, ErrDenied
	}
	a, err := s.GetAgent(ctx, p, id)
	if err != nil {
		return 0, err
	}
	n, err := s.store.RevokeAgentGrants(ctx, id, s.now())
	if err != nil {
		return 0, err
	}
	s.record(ctx, p, nil, grant.ResourceRef{}, a.Name, "agent.revoke_all", map[string]any{"agent_id": a.ID, "revoked": n}, s.now(), nil)
	return n, nil
}

func (s *Service) DeleteAgent(ctx context.Context, p Principal, id string) error {
	if !p.Admin {
		return ErrDenied
	}
	a, err := s.GetAgent(ctx, p, id)
	if err != nil {
		return err
	}
	if err := s.store.DeleteAgent(ctx, id); err != nil {
		return err
	}
	s.record(ctx, p, nil, grant.ResourceRef{}, a.Name, "agent.delete", map[string]any{"agent_id": a.ID}, s.now(), nil)
	return nil
}
