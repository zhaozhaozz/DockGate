package service

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"sort"
	"strings"
	"time"

	"github.com/self/dockgate/internal/compose"
	"github.com/self/dockgate/internal/docker"
	"github.com/self/dockgate/internal/grant"
	"github.com/self/dockgate/internal/model"
	"github.com/self/dockgate/internal/store"
)

// ErrInviteInvalid is uniform for unknown, expired and already-claimed invites.
var ErrInviteInvalid = errors.New("invite is invalid, expired or already used")

// CreateGrantInput is the "create AI authorization" form.
type CreateGrantInput struct {
	AgentID      string             `json:"agent_id"` // empty = unbound invite (a new agent is registered on claim)
	ResourceType model.ResourceType `json:"resource_type"`
	// ResourceID is the user-facing identifier: container id/name, compose
	// project name, or image repository/reference.
	ResourceID       string          `json:"resource_id"`
	Preset           model.Preset    `json:"preset"`
	Actions          []model.Action  `json:"actions"`
	Mode             model.GrantMode `json:"mode"`
	DurationSeconds  int64           `json:"duration_seconds"`
	InviteTTLSeconds int64           `json:"invite_ttl_seconds"`
	Note             string          `json:"note"`
}

// GrantWithInvite is returned once at creation: the invite code is not stored.
type GrantWithInvite struct {
	Grant           *model.Grant `json:"grant"`
	InviteURL       string       `json:"invite_url"`
	InviteExpiresAt time.Time    `json:"invite_expires_at"`
	Sentence        string       `json:"sentence"`
	SentenceEN      string       `json:"sentence_en"`
}

// resolveResource turns a user-facing identifier into the canonical key/label.
func (s *Service) resolveResource(ctx context.Context, rt model.ResourceType, id string) (key, label string, err error) {
	id = strings.TrimSpace(id)
	if id == "" {
		return "", "", fmt.Errorf("%w: resource id is required", ErrInvalid)
	}
	switch rt {
	case model.ResourceContainer:
		d, err := s.docker.InspectContainer(ctx, id)
		if err != nil {
			return "", "", s.notFoundFor(AdminPrincipal(""), err)
		}
		return grant.ContainerKey(d.ID), d.Name, nil
	case model.ResourceCompose:
		p, err := s.compose.Get(ctx, id)
		if err != nil {
			return "", "", s.notFoundFor(AdminPrincipal(""), err)
		}
		return grant.ComposeKey(p.Name), p.Name, nil
	case model.ResourceImage:
		repo, err := docker.NormalizeRepo(id)
		if err != nil {
			return "", "", fmt.Errorf("%w: bad image reference: %v", ErrInvalid, err)
		}
		return grant.ImageKey(repo), docker.FamiliarRepo(repo), nil
	}
	return "", "", fmt.Errorf("%w: unknown resource type %q", ErrInvalid, rt)
}

func normalizeActions(rt model.ResourceType, preset model.Preset, actions []model.Action) ([]model.Action, error) {
	set := map[model.Action]bool{}
	if len(actions) == 0 {
		if preset == "" {
			preset = model.PresetReadOnly
		}
		for _, a := range model.PresetActions(rt, preset) {
			if !model.HighRisk[a] { // high-risk actions must be ticked explicitly
				set[a] = true
			}
		}
	}
	for _, a := range actions {
		if !model.ValidAction(rt, a) {
			return nil, fmt.Errorf("%w: action %q is not valid for %s", ErrInvalid, a, rt)
		}
		set[a] = true
	}
	if len(set) == 0 {
		return nil, fmt.Errorf("%w: at least one action is required", ErrInvalid)
	}
	var out []model.Action
	for _, a := range model.ActionsFor(rt) { // keep canonical order
		if set[a] {
			out = append(out, a)
		}
	}
	return out, nil
}

// CreateGrant creates a pending grant plus its one-time invite and the
// sentence to paste to the agent.
func (s *Service) CreateGrant(ctx context.Context, p Principal, in CreateGrantInput) (*GrantWithInvite, error) {
	if !p.Admin {
		return nil, ErrDenied
	}
	key, label, err := s.resolveResource(ctx, in.ResourceType, in.ResourceID)
	if err != nil {
		return nil, err
	}
	actions, err := normalizeActions(in.ResourceType, in.Preset, in.Actions)
	if err != nil {
		return nil, err
	}
	if in.Mode == "" {
		in.Mode = model.ModeTemporary
	}
	switch in.Mode {
	case model.ModeTemporary:
		if in.DurationSeconds <= 0 {
			in.DurationSeconds = 3600
		}
	case model.ModePersistent:
		if in.AgentID == "" {
			return nil, fmt.Errorf("%w: persistent grants must be bound to a registered agent", ErrInvalid)
		}
		in.DurationSeconds = 0
	default:
		return nil, fmt.Errorf("%w: bad mode %q", ErrInvalid, in.Mode)
	}
	if in.AgentID != "" {
		if _, err := s.GetAgent(ctx, p, in.AgentID); err != nil {
			return nil, err
		}
	}
	now := s.now()
	g := &model.Grant{
		ID: newID("gr_"), AgentID: in.AgentID, ResourceType: in.ResourceType, ResourceKey: key, ResourceLabel: label,
		Actions: actions, Mode: in.Mode, DurationSeconds: in.DurationSeconds, Status: model.GrantPending,
		CreatedAt: now, UpdatedAt: now, Note: in.Note,
	}
	if err := s.store.CreateGrant(ctx, g); err != nil {
		return nil, err
	}
	out, err := s.issueInvite(ctx, g, time.Duration(in.InviteTTLSeconds)*time.Second)
	if err != nil {
		return nil, err
	}
	s.record(ctx, p, g, grant.ResourceRef{Type: g.ResourceType, Key: g.ResourceKey}, label, "grant.create",
		map[string]any{"grant_id": g.ID, "agent_id": g.AgentID, "actions": g.Actions, "mode": g.Mode, "duration_seconds": g.DurationSeconds}, now, nil)
	return out, nil
}

func (s *Service) issueInvite(ctx context.Context, g *model.Grant, ttl time.Duration) (*GrantWithInvite, error) {
	if ttl <= 0 {
		ttl = s.cfg.InviteTTL
	}
	now := s.now()
	code := newInviteCode()
	hash := hashToken(code)
	iv := &model.Invite{ID: hash[:10], GrantID: g.ID, TokenHash: hash, BoundAgentID: g.AgentID, ExpiresAt: now.Add(ttl), CreatedAt: now}
	if err := s.store.ExpireOpenInvites(ctx, g.ID, now); err != nil {
		return nil, err
	}
	if err := s.store.CreateInvite(ctx, iv); err != nil {
		return nil, err
	}
	link := strings.TrimRight(s.cfg.PublicURL, "/") + "/invite/" + code
	g.Invite = &model.InviteInfo{ID: iv.ID, ExpiresAt: iv.ExpiresAt}
	g.EffectiveStatus = g.ComputeEffectiveStatus(now)
	return &GrantWithInvite{
		Grant: g, InviteURL: link, InviteExpiresAt: iv.ExpiresAt,
		Sentence:   Sentence(g, link, ttl, "zh"),
		SentenceEN: Sentence(g, link, ttl, "en"),
	}, nil
}

// Sentence builds the one line the admin pastes to the agent.
func Sentence(g *model.Grant, link string, inviteTTL time.Duration, lang string) string {
	labels := make([]string, 0, len(g.Actions))
	for _, a := range g.Actions {
		labels = append(labels, model.ActionLabel(a, lang))
	}
	if lang == "en" {
		kind := map[model.ResourceType]string{model.ResourceContainer: "container", model.ResourceCompose: "Compose project", model.ResourceImage: "image repository"}[g.ResourceType]
		validity := "no expiry (persistent)"
		if g.Mode == model.ModeTemporary {
			validity = "valid for " + humanDuration(time.Duration(g.DurationSeconds)*time.Second, "en")
		}
		return fmt.Sprintf("Please manage the Docker %s %q via DockGate. Allowed: %s; %s. Claim this one-time invite first (expires in %s): %s",
			kind, g.ResourceLabel, strings.Join(labels, ", "), validity, humanDuration(inviteTTL, "en"), link)
	}
	kind := map[model.ResourceType]string{model.ResourceContainer: "容器", model.ResourceCompose: "Compose 项目", model.ResourceImage: "镜像仓库"}[g.ResourceType]
	validity := "长期有效"
	if g.Mode == model.ModeTemporary {
		validity = "有效期 " + humanDuration(time.Duration(g.DurationSeconds)*time.Second, "zh")
	}
	return fmt.Sprintf("请使用 DockGate 管理 Docker %s %s，允许%s，%s。请先兑换这个一次性邀请链接（%s内有效）：%s",
		kind, g.ResourceLabel, strings.Join(labels, "、"), validity, humanDuration(inviteTTL, "zh"), link)
}

func humanDuration(d time.Duration, lang string) string {
	type unit struct {
		d      time.Duration
		zh, en string
	}
	units := []unit{{24 * time.Hour, "天", "day"}, {time.Hour, "小时", "hour"}, {time.Minute, "分钟", "minute"}}
	for _, u := range units {
		if d >= u.d && d%u.d == 0 {
			n := int(d / u.d)
			if lang == "en" {
				if n == 1 {
					return fmt.Sprintf("1 %s", u.en)
				}
				return fmt.Sprintf("%d %ss", n, u.en)
			}
			return fmt.Sprintf("%d %s", n, u.zh)
		}
	}
	if lang == "en" {
		return d.String()
	}
	return fmt.Sprintf("%d 秒", int(d.Seconds()))
}

// --- grant management (admin) ------------------------------------------------

func (s *Service) attachInvite(ctx context.Context, g *model.Grant) {
	iv, err := s.store.LatestInviteForGrant(ctx, g.ID)
	if err != nil {
		return
	}
	now := s.now()
	g.Invite = &model.InviteInfo{ID: iv.ID, ExpiresAt: iv.ExpiresAt, ClaimedAt: iv.ClaimedAt, Expired: iv.ClaimedAt == nil && !now.Before(iv.ExpiresAt)}
}

func (s *Service) ListGrants(ctx context.Context, p Principal, f store.GrantFilter) ([]*model.Grant, error) {
	if !p.Admin {
		return nil, ErrDenied
	}
	list, err := s.store.ListGrants(ctx, f)
	if err != nil {
		return nil, err
	}
	if list == nil {
		list = []*model.Grant{}
	}
	for _, g := range list {
		if g.Status == model.GrantPending {
			s.attachInvite(ctx, g)
		}
	}
	return list, nil
}

func (s *Service) GetGrant(ctx context.Context, p Principal, id string) (*model.Grant, error) {
	if !p.Admin {
		return nil, ErrDenied
	}
	g, err := s.store.GetGrant(ctx, id)
	if errors.Is(err, store.ErrNotFound) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	s.attachInvite(ctx, g)
	return g, nil
}

type UpdateGrantInput struct {
	Actions []model.Action `json:"actions"`
	Note    *string        `json:"note"`
}

// UpdateGrant changes the action list of a live grant; it takes effect on the
// agent's next request.
func (s *Service) UpdateGrant(ctx context.Context, p Principal, id string, in UpdateGrantInput) (*model.Grant, error) {
	g, err := s.GetGrant(ctx, p, id)
	if err != nil {
		return nil, err
	}
	if len(in.Actions) > 0 {
		actions, err := normalizeActions(g.ResourceType, "", in.Actions)
		if err != nil {
			return nil, err
		}
		g.Actions = actions
	}
	if in.Note != nil {
		g.Note = *in.Note
	}
	g.UpdatedAt = s.now()
	if err := s.store.UpdateGrant(ctx, g); err != nil {
		return nil, err
	}
	s.record(ctx, p, g, grant.ResourceRef{Type: g.ResourceType, Key: g.ResourceKey}, g.ResourceLabel, "grant.update", map[string]any{"grant_id": g.ID, "actions": g.Actions}, g.UpdatedAt, nil)
	return g, nil
}

// SetGrantStatus pauses, resumes or revokes a grant.
func (s *Service) SetGrantStatus(ctx context.Context, p Principal, id string, st model.GrantStatus) (*model.Grant, error) {
	g, err := s.GetGrant(ctx, p, id)
	if err != nil {
		return nil, err
	}
	switch st {
	case model.GrantPaused:
		if g.Status != model.GrantActive {
			return nil, fmt.Errorf("%w: only active grants can be paused", ErrInvalid)
		}
	case model.GrantActive:
		if g.Status != model.GrantPaused {
			return nil, fmt.Errorf("%w: only paused grants can be resumed", ErrInvalid)
		}
	case model.GrantRevoked:
		if g.Status == model.GrantRevoked {
			return g, nil
		}
	default:
		return nil, fmt.Errorf("%w: bad status %q", ErrInvalid, st)
	}
	g.Status = st
	g.UpdatedAt = s.now()
	g.EffectiveStatus = g.ComputeEffectiveStatus(g.UpdatedAt)
	if err := s.store.UpdateGrant(ctx, g); err != nil {
		return nil, err
	}
	s.record(ctx, p, g, grant.ResourceRef{Type: g.ResourceType, Key: g.ResourceKey}, g.ResourceLabel, "grant."+string(st), map[string]any{"grant_id": g.ID}, g.UpdatedAt, nil)
	return g, nil
}

func (s *Service) DeleteGrant(ctx context.Context, p Principal, id string) error {
	g, err := s.GetGrant(ctx, p, id)
	if err != nil {
		return err
	}
	if err := s.store.DeleteGrant(ctx, id); err != nil {
		return err
	}
	s.record(ctx, p, g, grant.ResourceRef{Type: g.ResourceType, Key: g.ResourceKey}, g.ResourceLabel, "grant.delete", map[string]any{"grant_id": g.ID}, s.now(), nil)
	return nil
}

// ReissueInvite creates a fresh invite for a grant that has not been claimed yet.
func (s *Service) ReissueInvite(ctx context.Context, p Principal, id string, ttlSeconds int64) (*GrantWithInvite, error) {
	g, err := s.GetGrant(ctx, p, id)
	if err != nil {
		return nil, err
	}
	if g.Status != model.GrantPending {
		return nil, fmt.Errorf("%w: only pending grants can be re-invited", ErrInvalid)
	}
	out, err := s.issueInvite(ctx, g, time.Duration(ttlSeconds)*time.Second)
	if err != nil {
		return nil, err
	}
	s.record(ctx, p, g, grant.ResourceRef{Type: g.ResourceType, Key: g.ResourceKey}, g.ResourceLabel, "grant.reinvite", map[string]any{"grant_id": g.ID}, s.now(), nil)
	return out, nil
}

// --- claiming (agent) ---------------------------------------------------------

type ClaimInput struct {
	Invite    string `json:"invite"` // full URL or bare code
	AgentName string `json:"agent_name"`
	AgentType string `json:"agent_type"`
}

type ClaimResult struct {
	Grant      *model.Grant `json:"grant"`
	Agent      *model.Agent `json:"agent"`
	Credential string       `json:"credential,omitempty"` // only when a new agent was registered
	Message    string       `json:"message"`
}

// ParseInviteCode extracts the invite code from a pasted URL or bare code.
func ParseInviteCode(s string) (string, error) {
	s = strings.TrimSpace(s)
	if strings.Contains(s, "://") {
		u, err := url.Parse(s)
		if err != nil {
			return "", fmt.Errorf("%w: bad invite url", ErrInvalid)
		}
		s = strings.TrimSuffix(u.Path, "/")
		s = s[strings.LastIndex(s, "/")+1:]
	}
	s = strings.TrimPrefix(s, "/invite/")
	if !strings.HasPrefix(s, "iv_") || len(s) < 10 {
		return "", fmt.Errorf("%w: not an invite code", ErrInvalid)
	}
	return s, nil
}

// ClaimInvite redeems an invite. p.Agent may be nil for unbound invites, in
// which case a new agent is registered and its credential returned once.
func (s *Service) ClaimInvite(ctx context.Context, p Principal, in ClaimInput) (*ClaimResult, error) {
	start := s.now()
	code, err := ParseInviteCode(in.Invite)
	if err != nil {
		return nil, err
	}
	hash := hashToken(code)
	iv, err := s.store.GetInviteByTokenHash(ctx, hash)
	if err != nil {
		if errors.Is(err, store.ErrNotFound) {
			return nil, ErrInviteInvalid
		}
		return nil, err
	}
	if iv.ClaimedAt != nil || !start.Before(iv.ExpiresAt) {
		return nil, ErrInviteInvalid
	}
	g, err := s.store.GetGrant(ctx, iv.GrantID)
	if err != nil || g.Status != model.GrantPending {
		return nil, ErrInviteInvalid
	}
	ref := grant.ResourceRef{Type: g.ResourceType, Key: g.ResourceKey}

	var agent *model.Agent
	var credential string
	switch {
	case iv.BoundAgentID != "":
		if p.Agent == nil {
			return nil, fmt.Errorf("%w: this invite is bound to a registered agent; authenticate with that agent's credential", ErrUnauthorized)
		}
		if p.Agent.ID != iv.BoundAgentID {
			s.record(ctx, p, g, ref, g.ResourceLabel, "invite.claim", map[string]any{"invite_id": iv.ID}, start, ErrDenied)
			return nil, fmt.Errorf("%w: this invite is bound to a different agent", ErrDenied)
		}
		agent = p.Agent
	case p.Agent != nil:
		agent = p.Agent
	default:
		name := strings.TrimSpace(in.AgentName)
		if name == "" {
			return nil, fmt.Errorf("%w: agent_name is required when registering a new agent", ErrInvalid)
		}
		created, err := s.createAgent(ctx, p, CreateAgentInput{Name: name, Type: in.AgentType, Note: "registered via invite"})
		if err != nil {
			return nil, err
		}
		agent, credential = created.Agent, created.Credential
		p = AgentPrincipal(agent, p.Channel)
	}

	// The store update is atomic: two concurrent claims cannot both succeed.
	if _, err := s.store.ClaimInvite(ctx, hash, agent.ID, start); err != nil {
		if errors.Is(err, store.ErrNotFound) {
			return nil, ErrInviteInvalid
		}
		return nil, err
	}
	g.AgentID = agent.ID
	g.Status = model.GrantActive
	g.ClaimedAt = &start
	g.UpdatedAt = start
	if g.Mode == model.ModeTemporary {
		exp := start.Add(time.Duration(g.DurationSeconds) * time.Second)
		g.ExpiresAt = &exp
	}
	if err := s.store.UpdateGrant(ctx, g); err != nil {
		return nil, err
	}
	g.AgentName = agent.Name
	g.EffectiveStatus = model.GrantActive
	s.record(ctx, p, g, ref, g.ResourceLabel, "invite.claim", map[string]any{"invite_id": iv.ID, "grant_id": g.ID}, start, nil)

	msg := fmt.Sprintf("Grant %s is now active for %s %q with actions: %s.", g.ID, g.ResourceType, g.ResourceLabel, joinActions(g.Actions))
	if g.ExpiresAt != nil {
		msg += " It expires at " + g.ExpiresAt.Format(time.RFC3339) + "."
	}
	if credential != "" {
		msg += " A new agent was registered; store the credential securely, it will not be shown again."
	}
	return &ClaimResult{Grant: g, Agent: agent, Credential: credential, Message: msg}, nil
}

func joinActions(as []model.Action) string {
	ss := make([]string, len(as))
	for i, a := range as {
		ss[i] = string(a)
	}
	return strings.Join(ss, ", ")
}

// --- what an agent can see -----------------------------------------------------

type AuthorizedContainer struct {
	Grant     grantRef                 `json:"grant"`
	Actions   []model.Action           `json:"actions"`
	Container *docker.ContainerSummary `json:"container,omitempty"`
	Missing   bool                     `json:"missing,omitempty"` // container no longer exists; grant is dead
}

type AuthorizedCompose struct {
	Grant   grantRef             `json:"grant"`
	Actions []model.Action       `json:"actions"`
	Project *compose.ProjectView `json:"project,omitempty"`
	Missing bool                 `json:"missing,omitempty"`
}

type AuthorizedImageRepo struct {
	Grant      grantRef              `json:"grant"`
	Actions    []model.Action        `json:"actions"`
	Repository string                `json:"repository"`
	Images     []docker.ImageSummary `json:"images"`
}

type grantRef struct {
	ID        string          `json:"id"`
	Mode      model.GrantMode `json:"mode"`
	ExpiresAt *time.Time      `json:"expires_at,omitempty"`
}

type AuthorizedResources struct {
	Agent      *model.Agent          `json:"agent"`
	Containers []AuthorizedContainer `json:"containers"`
	Compose    []AuthorizedCompose   `json:"compose_projects"`
	Images     []AuthorizedImageRepo `json:"image_repositories"`
}

// AuthorizedResources is the only listing an agent ever gets.
func (s *Service) AuthorizedResources(ctx context.Context, p Principal) (*AuthorizedResources, error) {
	if p.Agent == nil {
		return nil, ErrDenied
	}
	grants, err := s.engine.UsableGrants(ctx, p.Agent.ID)
	if err != nil {
		return nil, err
	}
	out := &AuthorizedResources{Agent: p.Agent, Containers: []AuthorizedContainer{}, Compose: []AuthorizedCompose{}, Images: []AuthorizedImageRepo{}}
	var images []docker.ImageSummary
	for _, g := range grants {
		ref := grantRef{ID: g.ID, Mode: g.Mode, ExpiresAt: g.ExpiresAt}
		switch g.ResourceType {
		case model.ResourceContainer:
			ac := AuthorizedContainer{Grant: ref, Actions: g.Actions}
			if d, err := s.docker.InspectContainer(ctx, grant.KeyName(g.ResourceKey)); err == nil {
				ac.Container = d.Redact().ContainerSummary.Redact()
			} else {
				ac.Missing = true
			}
			out.Containers = append(out.Containers, ac)
		case model.ResourceCompose:
			acp := AuthorizedCompose{Grant: ref, Actions: g.Actions}
			if pv, err := s.compose.Get(ctx, grant.KeyName(g.ResourceKey)); err == nil {
				acp.Project = pv.Redact()
			} else {
				acp.Missing = true
			}
			out.Compose = append(out.Compose, acp)
		case model.ResourceImage:
			if images == nil {
				images, _ = s.docker.ListImages(ctx)
			}
			repo := grant.KeyName(g.ResourceKey)
			air := AuthorizedImageRepo{Grant: ref, Actions: g.Actions, Repository: docker.FamiliarRepo(repo), Images: []docker.ImageSummary{}}
			for _, im := range images {
				for _, r := range im.Repositories {
					if r == repo {
						air.Images = append(air.Images, im)
						break
					}
				}
			}
			out.Images = append(out.Images, air)
		}
	}
	sort.Slice(out.Containers, func(i, j int) bool { return out.Containers[i].Grant.ID < out.Containers[j].Grant.ID })
	return out, nil
}

// ActiveGrants lists the agent's own usable grants.
func (s *Service) ActiveGrants(ctx context.Context, p Principal) ([]*model.Grant, error) {
	if p.Agent == nil {
		return nil, ErrDenied
	}
	list, err := s.engine.UsableGrants(ctx, p.Agent.ID)
	if list == nil {
		list = []*model.Grant{}
	}
	return list, err
}
