// Package model holds the domain types shared by the store, grant engine,
// application service, REST API and MCP server. It deliberately contains no
// Docker types: everything an agent can see is a sanitized view built here.
package model

import (
	"time"
)

// HostID identifies the (single) Docker host managed by this instance. Resource
// keys are prefixed with it so that a multi-host version can extend the model
// without changing the grant table.
const HostID = "local"

// ResourceType is one of the three Docker-native resource kinds of the MVP.
type ResourceType string

const (
	ResourceContainer ResourceType = "container"
	ResourceCompose   ResourceType = "compose"
	ResourceImage     ResourceType = "image"
)

// Action is a fine-grained permission such as "container.restart". Every REST
// endpoint and MCP tool maps to exactly one action.
type Action string

const (
	ContainerRead    Action = "container.read"
	ContainerLogs    Action = "container.logs"
	ContainerStats   Action = "container.stats"
	ContainerStart   Action = "container.start"
	ContainerStop    Action = "container.stop"
	ContainerRestart Action = "container.restart"
	// ContainerRecreate pulls the image and recreates a standalone container
	// with its existing configuration (the single-container analogue of
	// compose pull + up). Grants follow the container to its new ID.
	ContainerRecreate Action = "container.recreate"
	ContainerExec     Action = "container.exec"
	ContainerRemove   Action = "container.remove"

	ComposeRead    Action = "compose.read"
	ComposeLogs    Action = "compose.logs"
	ComposeStart   Action = "compose.start"
	ComposeStop    Action = "compose.stop"
	ComposeRestart Action = "compose.restart"
	ComposePull    Action = "compose.pull"
	ComposeUp      Action = "compose.up"
	ComposeDown    Action = "compose.down"

	ImageRead   Action = "image.read"
	ImagePull   Action = "image.pull"
	ImageRemove Action = "image.remove"
)

// ActionsFor lists every action that exists for a resource type, in display order.
func ActionsFor(rt ResourceType) []Action {
	switch rt {
	case ResourceContainer:
		return []Action{ContainerRead, ContainerLogs, ContainerStats, ContainerStart, ContainerStop, ContainerRestart, ContainerRecreate, ContainerExec, ContainerRemove}
	case ResourceCompose:
		return []Action{ComposeRead, ComposeLogs, ComposeStart, ComposeStop, ComposeRestart, ComposePull, ComposeUp, ComposeDown}
	case ResourceImage:
		return []Action{ImageRead, ImagePull, ImageRemove}
	}
	return nil
}

// Preset is a UI-level bundle of actions. The backend always stores the
// concrete action list; presets are only a convenience for building it.
type Preset string

const (
	PresetReadOnly Preset = "readonly"
	PresetOperate  Preset = "operate"
	PresetFull     Preset = "full"
)

// HighRisk lists actions that are never selected by a preset automatically and
// must be ticked explicitly in the UI ("advanced permissions").
var HighRisk = map[Action]bool{
	ContainerExec:   true,
	ContainerRemove: true,
	ComposeDown:     true,
	ImageRemove:     true,
}

// PresetActions expands a preset for a resource type. High-risk actions are
// included only for PresetFull; callers may still remove them.
func PresetActions(rt ResourceType, p Preset) []Action {
	var read, operate, full []Action
	switch rt {
	case ResourceContainer:
		read = []Action{ContainerRead, ContainerLogs, ContainerStats}
		operate = []Action{ContainerStart, ContainerStop, ContainerRestart, ContainerRecreate}
		full = []Action{ContainerExec, ContainerRemove}
	case ResourceCompose:
		read = []Action{ComposeRead, ComposeLogs}
		operate = []Action{ComposeStart, ComposeStop, ComposeRestart, ComposePull, ComposeUp}
		full = []Action{ComposeDown}
	case ResourceImage:
		read = []Action{ImageRead}
		operate = []Action{ImagePull}
		full = []Action{ImageRemove}
	}
	switch p {
	case PresetReadOnly:
		return read
	case PresetOperate:
		return append(read, operate...)
	case PresetFull:
		return append(append(read, operate...), full...)
	}
	return nil
}

// ValidAction reports whether a is a known action for rt.
func ValidAction(rt ResourceType, a Action) bool {
	for _, x := range ActionsFor(rt) {
		if x == a {
			return true
		}
	}
	return false
}

// ActionLabel returns short human labels used when composing the invite sentence.
func ActionLabel(a Action, lang string) string {
	zh := map[Action]string{
		ContainerRead: "查看状态", ContainerLogs: "查看日志", ContainerStats: "查看资源占用",
		ContainerStart: "启动", ContainerStop: "停止", ContainerRestart: "重启", ContainerRecreate: "更新重建",
		ContainerExec: "执行命令", ContainerRemove: "删除容器",
		ComposeRead: "查看状态", ComposeLogs: "查看日志", ComposeStart: "启动", ComposeStop: "停止",
		ComposeRestart: "重启", ComposePull: "拉取镜像", ComposeUp: "部署更新", ComposeDown: "下线项目",
		ImageRead: "查看镜像", ImagePull: "拉取镜像", ImageRemove: "删除镜像",
	}
	en := map[Action]string{
		ContainerRead: "inspect", ContainerLogs: "read logs", ContainerStats: "read stats",
		ContainerStart: "start", ContainerStop: "stop", ContainerRestart: "restart", ContainerRecreate: "pull and recreate",
		ContainerExec: "exec commands", ContainerRemove: "remove",
		ComposeRead: "inspect", ComposeLogs: "read logs", ComposeStart: "start", ComposeStop: "stop",
		ComposeRestart: "restart", ComposePull: "pull", ComposeUp: "up/recreate", ComposeDown: "down",
		ImageRead: "inspect", ImagePull: "pull", ImageRemove: "remove",
	}
	if lang == "en" {
		return en[a]
	}
	return zh[a]
}

// GrantMode distinguishes temporary (fixed duration) from persistent grants.
type GrantMode string

const (
	ModeTemporary  GrantMode = "temporary"
	ModePersistent GrantMode = "persistent"
)

// GrantStatus is the stored lifecycle state. "expired" is never stored; it is
// derived from expires_at by EffectiveStatus.
type GrantStatus string

const (
	GrantPending GrantStatus = "pending" // created, waiting for the agent to claim the invite
	GrantActive  GrantStatus = "active"
	GrantPaused  GrantStatus = "paused"
	GrantRevoked GrantStatus = "revoked"
	GrantExpired GrantStatus = "expired" // derived only
)

type AgentStatus string

const (
	AgentActive   AgentStatus = "active"
	AgentDisabled AgentStatus = "disabled"
)

// Agent is a registered AI client such as "Claude Code / MacBook". Its
// credential only proves identity; what it may do is decided by grants.
type Agent struct {
	ID               string      `json:"id"`
	Name             string      `json:"name"`
	Type             string      `json:"type"`
	CredentialPrefix string      `json:"credential_prefix"`
	Status           AgentStatus `json:"status"`
	CreatedAt        time.Time   `json:"created_at"`
	LastSeenAt       *time.Time  `json:"last_seen_at,omitempty"`
	Note             string      `json:"note"`
	// GrantCount is filled by list queries for the UI.
	GrantCount int `json:"grant_count"`
}

// Grant is the unit of authorization: Agent × Resource × Actions × Expiry.
type Grant struct {
	ID            string       `json:"id"`
	AgentID       string       `json:"agent_id"` // empty until an unbound invite is claimed
	ResourceType  ResourceType `json:"resource_type"`
	ResourceKey   string       `json:"resource_key"`
	ResourceLabel string       `json:"resource_label"`
	Actions       []Action     `json:"actions"`
	Mode          GrantMode    `json:"mode"`
	// DurationSeconds applies to temporary grants; the expiry clock starts
	// when the invite is claimed (or immediately if activated directly).
	DurationSeconds int64       `json:"duration_seconds"`
	ExpiresAt       *time.Time  `json:"expires_at,omitempty"`
	Status          GrantStatus `json:"status"`
	CreatedAt       time.Time   `json:"created_at"`
	ClaimedAt       *time.Time  `json:"claimed_at,omitempty"`
	UpdatedAt       time.Time   `json:"updated_at"`
	Note            string      `json:"note"`

	// Presentation-only fields populated by the service layer.
	AgentName       string      `json:"agent_name,omitempty"`
	EffectiveStatus GrantStatus `json:"effective_status"`
	Invite          *InviteInfo `json:"invite,omitempty"`
}

// EffectiveStatus derives the live status from stored status and expiry.
func (g *Grant) ComputeEffectiveStatus(now time.Time) GrantStatus {
	if g.Status == GrantActive && g.ExpiresAt != nil && !now.Before(*g.ExpiresAt) {
		return GrantExpired
	}
	return g.Status
}

// IsUsable reports whether the grant currently authorizes anything.
func (g *Grant) IsUsable(now time.Time) bool {
	return g.ComputeEffectiveStatus(now) == GrantActive
}

// HasAction reports whether the grant contains the action.
func (g *Grant) HasAction(a Action) bool {
	for _, x := range g.Actions {
		if x == a {
			return true
		}
	}
	return false
}

// Invite is the one-time, short-lived ticket that lets an agent claim a grant.
// Only the hash of the secret code is persisted.
type Invite struct {
	ID           string     `json:"id"` // public short id for display
	GrantID      string     `json:"grant_id"`
	TokenHash    string     `json:"-"`
	BoundAgentID string     `json:"bound_agent_id,omitempty"`
	ExpiresAt    time.Time  `json:"expires_at"`
	CreatedAt    time.Time  `json:"created_at"`
	ClaimedAt    *time.Time `json:"claimed_at,omitempty"`
	ClaimedBy    string     `json:"claimed_by,omitempty"`
}

// InviteInfo is the invite view embedded in a Grant for the UI.
type InviteInfo struct {
	ID        string     `json:"id"`
	ExpiresAt time.Time  `json:"expires_at"`
	ClaimedAt *time.Time `json:"claimed_at,omitempty"`
	Expired   bool       `json:"expired"`
}

// ComposeProject is a managed Compose project whose definition is stored by
// DockGate so that pull/up/recreate/down can be executed with a fixed command.
type ComposeProject struct {
	Name        string    `json:"name"`
	ComposeYAML string    `json:"compose_yaml"`
	EnvFile     string    `json:"env_file"`
	WorkDir     string    `json:"work_dir"`
	CreatedAt   time.Time `json:"created_at"`
	UpdatedAt   time.Time `json:"updated_at"`
}

type AuditResult string

const (
	AuditSuccess AuditResult = "success"
	AuditDenied  AuditResult = "denied"
	AuditError   AuditResult = "error"
)

// AuditEntry records one operation, by an agent or by the admin UI.
type AuditEntry struct {
	ID            int64          `json:"id"`
	Time          time.Time      `json:"time"`
	ActorType     string         `json:"actor_type"` // agent | admin
	AgentID       string         `json:"agent_id,omitempty"`
	AgentName     string         `json:"agent_name,omitempty"`
	GrantID       string         `json:"grant_id,omitempty"`
	ResourceType  ResourceType   `json:"resource_type,omitempty"`
	ResourceKey   string         `json:"resource_key,omitempty"`
	ResourceLabel string         `json:"resource_label,omitempty"`
	Action        string         `json:"action"`
	Result        AuditResult    `json:"result"`
	Error         string         `json:"error,omitempty"`
	Params        map[string]any `json:"params,omitempty"`
	DurationMS    int64          `json:"duration_ms"`
	Channel       string         `json:"channel"` // web | rest | mcp
}
