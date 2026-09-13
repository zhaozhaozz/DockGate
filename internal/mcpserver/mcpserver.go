// Package mcpserver exposes the application service as MCP tools over the
// Streamable HTTP transport. Every tool maps to exactly one action and calls
// the same service methods as the REST API, so the grant engine is checked on
// every call. There is deliberately no generic "docker_command" tool.
package mcpserver

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"strings"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/self/dockgate/internal/compose"
	"github.com/self/dockgate/internal/docker"
	"github.com/self/dockgate/internal/service"
)

type ctxKey int

const agentKey ctxKey = 1

const instructions = `DockGate lets you manage specific Docker resources that an administrator has authorized for you.
Workflow:
1. If you were given an invite link (https://.../invite/iv_...), call claim_invite with it first. The grant becomes active for your agent identity.
2. Call list_authorized_resources to see exactly which containers, Compose projects and image repositories you may access and which actions are allowed.
3. Use the container_*, compose_* and image_* tools. Each tool corresponds to one permission; a call on a resource you are not authorized for fails with "resource not found or not authorized".
Rules: you cannot list or discover other resources on the host; container_exec runs a single non-interactive command with a timeout; deployment commands (compose_pull/up/down) only work for projects imported into DockGate; container_recreate only works for standalone containers that are not part of a Compose project.`

// Handler returns the /mcp endpoint. The bearer token must be an agent credential.
func Handler(svc *service.Service, logger *slog.Logger) http.Handler {
	if logger == nil {
		logger = slog.Default()
	}
	h := mcp.NewStreamableHTTPHandler(func(r *http.Request) *mcp.Server {
		p, _ := r.Context().Value(agentKey).(service.Principal)
		return newServer(svc, p)
	}, &mcp.StreamableHTTPOptions{Stateless: true, JSONResponse: true, Logger: logger})

	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		tok := ""
		if a := r.Header.Get("Authorization"); strings.HasPrefix(strings.ToLower(a), "bearer ") {
			tok = strings.TrimSpace(a[7:])
		}
		agent, err := svc.AuthenticateAgent(r.Context(), tok)
		if err != nil {
			w.Header().Set("WWW-Authenticate", `Bearer realm="dockgate", error="invalid_token"`)
			w.Header().Set("Content-Type", "application/json")
			code := http.StatusUnauthorized
			if errors.Is(err, service.ErrAgentDisabled) {
				code = http.StatusForbidden
			}
			w.WriteHeader(code)
			fmt.Fprintf(w, `{"error":%q}`, "DockGate MCP requires an agent credential: Authorization: Bearer dg_ak_...")
			return
		}
		ctx := context.WithValue(r.Context(), agentKey, service.AgentPrincipal(agent, "mcp"))
		h.ServeHTTP(w, r.WithContext(ctx))
	})
}

// newServer registers the full tool set for one authenticated request. All
// tools are always listed (the transport is stateless, so a tools/list_changed
// notification after claim_invite would not reach the client); authorization
// is enforced inside every handler instead.
func newServer(svc *service.Service, p service.Principal) *mcp.Server {
	s := mcp.NewServer(&mcp.Implementation{Name: "dockgate", Version: "1.0.0"}, &mcp.ServerOptions{Instructions: instructions})
	t := &tools{svc: svc, p: p}

	mcp.AddTool(s, &mcp.Tool{Name: "claim_invite", Description: "Redeem a DockGate invite link or code (iv_...) so its grant becomes active for this agent. Call this first whenever you are given an invite."}, t.claimInvite)
	mcp.AddTool(s, &mcp.Tool{Name: "list_authorized_resources", Description: "List the containers, Compose projects and image repositories this agent is currently authorized to access, with the allowed actions. This is the only way to discover resources.", Annotations: ro()}, t.listResources)
	mcp.AddTool(s, &mcp.Tool{Name: "list_active_grants", Description: "List this agent's active grants (resource, actions, expiry).", Annotations: ro()}, t.listGrants)

	mcp.AddTool(s, &mcp.Tool{Name: "container_get", Description: "Get sanitized status and details of an authorized container (state, image, ports, restart count, networks). Requires container.read.", Annotations: ro()}, t.containerGet)
	mcp.AddTool(s, &mcp.Tool{Name: "container_logs", Description: "Read recent log lines of an authorized container. Requires container.logs.", Annotations: ro()}, t.containerLogs)
	mcp.AddTool(s, &mcp.Tool{Name: "container_stats", Description: "Get a one-shot CPU / memory / network / block-IO sample of an authorized container. Requires container.stats.", Annotations: ro()}, t.containerStats)
	mcp.AddTool(s, &mcp.Tool{Name: "container_start", Description: "Start an authorized container. Requires container.start."}, t.containerStart)
	mcp.AddTool(s, &mcp.Tool{Name: "container_stop", Description: "Stop an authorized container. Requires container.stop."}, t.containerStop)
	mcp.AddTool(s, &mcp.Tool{Name: "container_restart", Description: "Restart an authorized container. Requires container.restart."}, t.containerRestart)
	mcp.AddTool(s, &mcp.Tool{Name: "container_recreate", Description: "Update a standalone (non-Compose) container in place: optionally pull its image, then recreate it with the same name and configuration; volumes and your grant carry over to the new container. Requires container.recreate."}, t.containerRecreate)
	mcp.AddTool(s, &mcp.Tool{Name: "container_exec", Description: "Run one non-interactive command inside an authorized container with a timeout; output is size-limited. Requires container.exec (high risk, rarely granted)."}, t.containerExec)
	mcp.AddTool(s, &mcp.Tool{Name: "container_remove", Description: "Remove an authorized container. Requires container.remove (high risk).", Annotations: &mcp.ToolAnnotations{DestructiveHint: ptr(true)}}, t.containerRemove)

	mcp.AddTool(s, &mcp.Tool{Name: "compose_get", Description: "Get the services and container states of an authorized Compose project. Requires compose.read.", Annotations: ro()}, t.composeGet)
	mcp.AddTool(s, &mcp.Tool{Name: "compose_logs", Description: "Read recent merged logs of all services in an authorized Compose project. Requires compose.logs.", Annotations: ro()}, t.composeLogs)
	mcp.AddTool(s, &mcp.Tool{Name: "compose_start", Description: "Start all containers of an authorized Compose project. Requires compose.start."}, t.composeStart)
	mcp.AddTool(s, &mcp.Tool{Name: "compose_stop", Description: "Stop all containers of an authorized Compose project. Requires compose.stop."}, t.composeStop)
	mcp.AddTool(s, &mcp.Tool{Name: "compose_restart", Description: "Restart all containers of an authorized Compose project. Requires compose.restart."}, t.composeRestart)
	mcp.AddTool(s, &mcp.Tool{Name: "compose_pull", Description: "Pull the latest images of a managed Compose project (docker compose pull). Requires compose.pull."}, t.composePull)
	mcp.AddTool(s, &mcp.Tool{Name: "compose_up", Description: "Deploy a managed Compose project (docker compose up -d); set recreate=true to force-recreate containers. Requires compose.up."}, t.composeUp)
	mcp.AddTool(s, &mcp.Tool{Name: "compose_down", Description: "Take a managed Compose project down (docker compose down). Requires compose.down (high risk).", Annotations: &mcp.ToolAnnotations{DestructiveHint: ptr(true)}}, t.composeDown)

	mcp.AddTool(s, &mcp.Tool{Name: "image_get", Description: "Inspect a local image (by tag or id) in an authorized repository. Requires image.read.", Annotations: ro()}, t.imageGet)
	mcp.AddTool(s, &mcp.Tool{Name: "image_pull", Description: "Pull an image tag from an authorized repository, e.g. ghcr.io/org/app:1.2. Requires image.pull."}, t.imagePull)
	mcp.AddTool(s, &mcp.Tool{Name: "image_remove", Description: "Remove a local image tag in an authorized repository (repo:tag). Requires image.remove (high risk).", Annotations: &mcp.ToolAnnotations{DestructiveHint: ptr(true)}}, t.imageRemove)
	return s
}

func ro() *mcp.ToolAnnotations { return &mcp.ToolAnnotations{ReadOnlyHint: true} }
func ptr[T any](v T) *T        { return &v }

type tools struct {
	svc *service.Service
	p   service.Principal
}

// --- inputs -------------------------------------------------------------------

type claimIn struct {
	Invite    string `json:"invite" jsonschema:"invite link (https://host/invite/iv_...) or bare invite code"`
	AgentName string `json:"agent_name,omitempty" jsonschema:"ignored for authenticated agents"`
}

type containerIn struct {
	Container string `json:"container" jsonschema:"container id or name"`
}

type containerLogsIn struct {
	Container  string `json:"container" jsonschema:"container id or name"`
	Tail       int    `json:"tail,omitempty" jsonschema:"number of trailing lines (default 100, max 2000)"`
	Since      string `json:"since,omitempty" jsonschema:"only lines newer than this duration, e.g. 10m or 2h"`
	Timestamps bool   `json:"timestamps,omitempty" jsonschema:"prefix lines with timestamps"`
}

type containerStopIn struct {
	Container string `json:"container" jsonschema:"container id or name"`
	Timeout   int    `json:"timeout,omitempty" jsonschema:"seconds to wait before killing (default: container's stop timeout)"`
}

type containerExecIn struct {
	Container      string   `json:"container" jsonschema:"container id or name"`
	Cmd            []string `json:"cmd" jsonschema:"command and arguments as an argv array, e.g. [\"ls\",\"-la\",\"/app\"]"`
	WorkingDir     string   `json:"working_dir,omitempty"`
	User           string   `json:"user,omitempty"`
	TimeoutSeconds int      `json:"timeout_seconds,omitempty" jsonschema:"default 30, server enforces a maximum"`
}

type containerRecreateIn struct {
	Container string `json:"container" jsonschema:"container id or name"`
	Pull      bool   `json:"pull,omitempty" jsonschema:"pull the latest image before recreating (default false)"`
}

type containerRemoveIn struct {
	Container string `json:"container" jsonschema:"container id or name"`
	Force     bool   `json:"force,omitempty" jsonschema:"kill a running container before removing"`
	Volumes   bool   `json:"volumes,omitempty" jsonschema:"also remove anonymous volumes"`
}

type composeIn struct {
	Project string `json:"project" jsonschema:"compose project name"`
}

type composeLogsIn struct {
	Project    string `json:"project" jsonschema:"compose project name"`
	Tail       int    `json:"tail,omitempty" jsonschema:"trailing lines per service (default 100, max 2000)"`
	Since      string `json:"since,omitempty" jsonschema:"only lines newer than this duration, e.g. 10m"`
	Timestamps bool   `json:"timestamps,omitempty"`
}

type composeUpIn struct {
	Project  string `json:"project" jsonschema:"compose project name"`
	Recreate bool   `json:"recreate,omitempty" jsonschema:"force-recreate containers even if unchanged"`
}

type imageIn struct {
	Ref string `json:"ref" jsonschema:"image reference such as nginx:1.25 or ghcr.io/org/app:tag"`
}

// --- handlers -----------------------------------------------------------------

type H[In any] func(ctx context.Context, req *mcp.CallToolRequest, in In) (*mcp.CallToolResult, any, error)

func (t *tools) claimInvite(ctx context.Context, _ *mcp.CallToolRequest, in claimIn) (*mcp.CallToolResult, any, error) {
	res, err := t.svc.ClaimInvite(ctx, t.p, service.ClaimInput{Invite: in.Invite, AgentName: in.AgentName})
	if err != nil {
		return nil, nil, err
	}
	return nil, res, nil
}

func (t *tools) listResources(ctx context.Context, _ *mcp.CallToolRequest, _ struct{}) (*mcp.CallToolResult, any, error) {
	res, err := t.svc.AuthorizedResources(ctx, t.p)
	return nil, res, err
}

func (t *tools) listGrants(ctx context.Context, _ *mcp.CallToolRequest, _ struct{}) (*mcp.CallToolResult, any, error) {
	res, err := t.svc.ActiveGrants(ctx, t.p)
	return nil, res, err
}

func (t *tools) containerGet(ctx context.Context, _ *mcp.CallToolRequest, in containerIn) (*mcp.CallToolResult, any, error) {
	res, err := t.svc.GetContainer(ctx, t.p, in.Container)
	return nil, res, err
}

func (t *tools) containerLogs(ctx context.Context, _ *mcp.CallToolRequest, in containerLogsIn) (*mcp.CallToolResult, any, error) {
	o := docker.LogOptions{Tail: clampTail(in.Tail), Timestamps: in.Timestamps, Since: parseSince(in.Since)}
	rc, err := t.svc.ContainerLogs(ctx, t.p, in.Container, o)
	if err != nil {
		return nil, nil, err
	}
	return textResult(rc)
}

func (t *tools) containerStats(ctx context.Context, _ *mcp.CallToolRequest, in containerIn) (*mcp.CallToolResult, any, error) {
	res, err := t.svc.ContainerStats(ctx, t.p, in.Container)
	return nil, res, err
}

func (t *tools) containerStart(ctx context.Context, _ *mcp.CallToolRequest, in containerIn) (*mcp.CallToolResult, any, error) {
	res, err := t.svc.StartContainer(ctx, t.p, in.Container)
	return nil, res, err
}

func (t *tools) containerStop(ctx context.Context, _ *mcp.CallToolRequest, in containerStopIn) (*mcp.CallToolResult, any, error) {
	res, err := t.svc.StopContainer(ctx, t.p, in.Container, in.Timeout)
	return nil, res, err
}

func (t *tools) containerRestart(ctx context.Context, _ *mcp.CallToolRequest, in containerStopIn) (*mcp.CallToolResult, any, error) {
	res, err := t.svc.RestartContainer(ctx, t.p, in.Container, in.Timeout)
	return nil, res, err
}

func (t *tools) containerExec(ctx context.Context, _ *mcp.CallToolRequest, in containerExecIn) (*mcp.CallToolResult, any, error) {
	res, err := t.svc.ExecContainer(ctx, t.p, in.Container, service.ExecInput{Cmd: in.Cmd, WorkingDir: in.WorkingDir, User: in.User, TimeoutSeconds: in.TimeoutSeconds})
	return nil, res, err
}

func (t *tools) containerRecreate(ctx context.Context, _ *mcp.CallToolRequest, in containerRecreateIn) (*mcp.CallToolResult, any, error) {
	res, err := t.svc.RecreateContainer(ctx, t.p, in.Container, service.RecreateInput{Pull: in.Pull})
	return nil, res, err
}

func (t *tools) containerRemove(ctx context.Context, _ *mcp.CallToolRequest, in containerRemoveIn) (*mcp.CallToolResult, any, error) {
	d, err := t.svc.RemoveContainer(ctx, t.p, in.Container, in.Force, in.Volumes)
	if err != nil {
		return nil, nil, err
	}
	return nil, map[string]any{"removed": d.ID, "name": d.Name}, nil
}

func (t *tools) composeGet(ctx context.Context, _ *mcp.CallToolRequest, in composeIn) (*mcp.CallToolResult, any, error) {
	res, err := t.svc.GetCompose(ctx, t.p, in.Project)
	return nil, res, err
}

func (t *tools) composeLogs(ctx context.Context, _ *mcp.CallToolRequest, in composeLogsIn) (*mcp.CallToolResult, any, error) {
	o := docker.LogOptions{Tail: clampTail(in.Tail), Timestamps: in.Timestamps, Since: parseSince(in.Since)}
	rc, err := t.svc.ComposeLogs(ctx, t.p, in.Project, o)
	if err != nil {
		return nil, nil, err
	}
	return textResult(rc)
}

func (t *tools) composeStart(ctx context.Context, _ *mcp.CallToolRequest, in composeIn) (*mcp.CallToolResult, any, error) {
	res, err := t.svc.StartCompose(ctx, t.p, in.Project)
	return nil, res, err
}

func (t *tools) composeStop(ctx context.Context, _ *mcp.CallToolRequest, in composeIn) (*mcp.CallToolResult, any, error) {
	res, err := t.svc.StopCompose(ctx, t.p, in.Project)
	return nil, res, err
}

func (t *tools) composeRestart(ctx context.Context, _ *mcp.CallToolRequest, in composeIn) (*mcp.CallToolResult, any, error) {
	res, err := t.svc.RestartCompose(ctx, t.p, in.Project)
	return nil, res, err
}

func (t *tools) composePull(ctx context.Context, _ *mcp.CallToolRequest, in composeIn) (*mcp.CallToolResult, any, error) {
	return deployResult(t.svc.ComposeDeploy(ctx, t.p, in.Project, compose.VerbPull))
}

func (t *tools) composeUp(ctx context.Context, _ *mcp.CallToolRequest, in composeUpIn) (*mcp.CallToolResult, any, error) {
	verb := compose.VerbUp
	if in.Recreate {
		verb = compose.VerbRecreate
	}
	return deployResult(t.svc.ComposeDeploy(ctx, t.p, in.Project, verb))
}

func (t *tools) composeDown(ctx context.Context, _ *mcp.CallToolRequest, in composeIn) (*mcp.CallToolResult, any, error) {
	return deployResult(t.svc.ComposeDeploy(ctx, t.p, in.Project, compose.VerbDown))
}

func (t *tools) imageGet(ctx context.Context, _ *mcp.CallToolRequest, in imageIn) (*mcp.CallToolResult, any, error) {
	res, err := t.svc.GetImage(ctx, t.p, in.Ref)
	return nil, res, err
}

func (t *tools) imagePull(ctx context.Context, _ *mcp.CallToolRequest, in imageIn) (*mcp.CallToolResult, any, error) {
	res, err := t.svc.PullImage(ctx, t.p, in.Ref)
	return nil, res, err
}

func (t *tools) imageRemove(ctx context.Context, _ *mcp.CallToolRequest, in imageIn) (*mcp.CallToolResult, any, error) {
	out, err := t.svc.RemoveImage(ctx, t.p, in.Ref, false)
	if err != nil {
		return nil, nil, err
	}
	return nil, map[string]any{"result": out}, nil
}

// --- helpers -------------------------------------------------------------------

func deployResult(res *compose.RunResult, err error) (*mcp.CallToolResult, any, error) {
	if err != nil {
		if res != nil {
			return nil, nil, fmt.Errorf("%v\n--- output ---\n%s", err, res.Output)
		}
		return nil, nil, err
	}
	return nil, res, nil
}

func clampTail(n int) int {
	if n <= 0 {
		return 100
	}
	if n > 2000 {
		return 2000
	}
	return n
}

func parseSince(s string) (d docker.LogDuration) {
	return docker.ParseLogDuration(s)
}

const maxLogBytes = 256 * 1024

// textResult drains a log stream into a size-capped text content block.
func textResult(rc io.ReadCloser) (*mcp.CallToolResult, any, error) {
	defer rc.Close()
	b, err := io.ReadAll(io.LimitReader(rc, maxLogBytes+1))
	if err != nil {
		return nil, nil, err
	}
	text := string(b)
	if len(b) > maxLogBytes {
		text = text[:maxLogBytes] + "\n... [output truncated]"
	}
	if strings.TrimSpace(text) == "" {
		text = "(no log output)"
	}
	return &mcp.CallToolResult{Content: []mcp.Content{&mcp.TextContent{Text: text}}}, nil, nil
}
