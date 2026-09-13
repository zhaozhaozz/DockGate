// Package httpapi exposes the application service as a REST API. The same
// resource handlers are mounted twice: under /api/admin (admin token) and
// under /api/agent (agent credential); the service decides what each
// principal may see and do.
package httpapi

import (
	"context"
	"encoding/json"
	"errors"
	"io/fs"
	"log/slog"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/self/dockgate/internal/compose"
	"github.com/self/dockgate/internal/docker"
	"github.com/self/dockgate/internal/model"
	"github.com/self/dockgate/internal/service"
	"github.com/self/dockgate/internal/store"
)

type ctxKey int

const principalKey ctxKey = 1

func principalFrom(r *http.Request) service.Principal {
	p, _ := r.Context().Value(principalKey).(service.Principal)
	return p
}

type API struct {
	svc     *service.Service
	logger  *slog.Logger
	version string
}

// New builds the full HTTP handler: REST API, MCP endpoint and the embedded SPA.
func New(svc *service.Service, mcpHandler http.Handler, static fs.FS, version string, logger *slog.Logger) http.Handler {
	a := &API{svc: svc, logger: logger, version: version}
	mux := http.NewServeMux()

	mux.HandleFunc("GET /api/health", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, 200, map[string]any{"ok": true, "version": version})
	})
	mux.HandleFunc("GET /api/meta", a.meta)
	mux.Handle("POST /api/agent/invites/claim", a.optionalAgent(http.HandlerFunc(a.claimInvite)))

	admin := http.NewServeMux()
	a.registerResources(admin)
	admin.HandleFunc("GET /me", func(w http.ResponseWriter, r *http.Request) { writeJSON(w, 200, map[string]any{"role": "admin"}) })
	admin.HandleFunc("GET /host", a.host)
	admin.HandleFunc("POST /containers", a.createContainer)
	admin.HandleFunc("GET /containers/{id}/spec", a.containerSpec)
	admin.HandleFunc("GET /agents", a.listAgents)
	admin.HandleFunc("POST /agents", a.createAgent)
	admin.HandleFunc("GET /agents/{id}", a.getAgent)
	admin.HandleFunc("PATCH /agents/{id}", a.updateAgent)
	admin.HandleFunc("DELETE /agents/{id}", a.deleteAgent)
	admin.HandleFunc("POST /agents/{id}/rotate", a.rotateAgent)
	admin.HandleFunc("POST /agents/{id}/revoke-all", a.revokeAgentGrants)
	admin.HandleFunc("GET /grants", a.listGrants)
	admin.HandleFunc("POST /grants", a.createGrant)
	admin.HandleFunc("GET /grants/{id}", a.getGrant)
	admin.HandleFunc("PATCH /grants/{id}", a.updateGrant)
	admin.HandleFunc("DELETE /grants/{id}", a.deleteGrant)
	admin.HandleFunc("POST /grants/{id}/pause", a.grantStatus(model.GrantPaused))
	admin.HandleFunc("POST /grants/{id}/resume", a.grantStatus(model.GrantActive))
	admin.HandleFunc("POST /grants/{id}/revoke", a.grantStatus(model.GrantRevoked))
	admin.HandleFunc("POST /grants/{id}/reinvite", a.reinvite)
	admin.HandleFunc("GET /audit", a.listAudit)
	admin.HandleFunc("POST /compose", a.saveCompose)
	admin.HandleFunc("GET /compose/{name}/definition", a.composeDefinition)
	admin.HandleFunc("GET /compose/{name}/import-hint", a.composeImportHint)
	admin.HandleFunc("DELETE /compose/{name}", a.forgetCompose)
	mux.Handle("/api/admin/", http.StripPrefix("/api/admin", a.requireAdmin(admin)))

	agent := http.NewServeMux()
	a.registerResources(agent)
	agent.HandleFunc("GET /me", a.agentMe)
	agent.HandleFunc("GET /resources", a.agentResources)
	agent.HandleFunc("GET /grants", a.agentGrants)
	mux.Handle("/api/agent/", http.StripPrefix("/api/agent", a.requireAgent(agent)))

	mux.HandleFunc("/api/", func(w http.ResponseWriter, r *http.Request) { writeError(w, 404, "unknown api route") })
	if mcpHandler != nil {
		mux.Handle("/mcp", mcpHandler)
		mux.Handle("/mcp/", mcpHandler)
	}
	mux.Handle("/", spaHandler(static))
	return logRequests(logger, mux)
}

// registerResources mounts the container / compose / image routes shared by
// the admin and agent APIs.
func (a *API) registerResources(m *http.ServeMux) {
	m.HandleFunc("GET /containers", a.listContainers)
	m.HandleFunc("GET /containers/{id}", a.getContainer)
	m.HandleFunc("GET /containers/{id}/logs", a.containerLogs)
	m.HandleFunc("GET /containers/{id}/stats", a.containerStats)
	m.HandleFunc("POST /containers/{id}/start", a.containerAction("start"))
	m.HandleFunc("POST /containers/{id}/stop", a.containerAction("stop"))
	m.HandleFunc("POST /containers/{id}/restart", a.containerAction("restart"))
	m.HandleFunc("POST /containers/{id}/exec", a.containerExec)
	m.HandleFunc("POST /containers/{id}/recreate", a.recreateContainer)
	m.HandleFunc("DELETE /containers/{id}", a.removeContainer)

	m.HandleFunc("GET /compose", a.listCompose)
	m.HandleFunc("GET /compose/{name}", a.getCompose)
	m.HandleFunc("GET /compose/{name}/logs", a.composeLogs)
	for _, v := range []string{"start", "stop", "restart", "pull", "up", "recreate", "down"} {
		m.HandleFunc("POST /compose/{name}/"+v, a.composeAction(v))
	}

	m.HandleFunc("GET /images", a.listImages)
	m.HandleFunc("GET /images/inspect", a.getImage)
	m.HandleFunc("POST /images/pull", a.pullImage)
	m.HandleFunc("POST /images/remove", a.removeImage)
}

// --- middleware ----------------------------------------------------------------

func bearer(r *http.Request) string {
	h := r.Header.Get("Authorization")
	if strings.HasPrefix(strings.ToLower(h), "bearer ") {
		return strings.TrimSpace(h[7:])
	}
	return ""
}

func (a *API) requireAdmin(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !a.svc.AuthenticateAdmin(r.Context(), bearer(r)) {
			writeError(w, 401, "admin token required")
			return
		}
		ctx := context.WithValue(r.Context(), principalKey, service.AdminPrincipal("web"))
		next.ServeHTTP(w, r.WithContext(ctx))
	})
}

func (a *API) requireAgent(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		ag, err := a.svc.AuthenticateAgent(r.Context(), bearer(r))
		if err != nil {
			if errors.Is(err, service.ErrAgentDisabled) {
				writeError(w, 403, err.Error())
				return
			}
			w.Header().Set("WWW-Authenticate", `Bearer realm="dockgate"`)
			writeError(w, 401, "agent credential required")
			return
		}
		ctx := context.WithValue(r.Context(), principalKey, service.AgentPrincipal(ag, "rest"))
		next.ServeHTTP(w, r.WithContext(ctx))
	})
}

// optionalAgent authenticates if a credential is present; used for claiming
// unbound invites, which may register a brand-new agent.
func (a *API) optionalAgent(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		p := service.Principal{Channel: "rest"}
		if tok := bearer(r); tok != "" {
			ag, err := a.svc.AuthenticateAgent(r.Context(), tok)
			if err != nil {
				writeError(w, 401, "invalid agent credential")
				return
			}
			p = service.AgentPrincipal(ag, "rest")
		}
		next.ServeHTTP(w, r.WithContext(context.WithValue(r.Context(), principalKey, p)))
	})
}

func logRequests(logger *slog.Logger, next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		start := time.Now()
		sw := &statusWriter{ResponseWriter: w, status: 200}
		next.ServeHTTP(sw, r)
		if strings.HasPrefix(r.URL.Path, "/api/") || strings.HasPrefix(r.URL.Path, "/mcp") {
			logger.Debug("http", "method", r.Method, "path", r.URL.Path, "status", sw.status, "ms", time.Since(start).Milliseconds())
		}
	})
}

type statusWriter struct {
	http.ResponseWriter
	status int
}

func (s *statusWriter) WriteHeader(code int) { s.status = code; s.ResponseWriter.WriteHeader(code) }
func (s *statusWriter) Flush() {
	if f, ok := s.ResponseWriter.(http.Flusher); ok {
		f.Flush()
	}
}

// --- helpers -----------------------------------------------------------------------

func writeJSON(w http.ResponseWriter, code int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(code)
	_ = json.NewEncoder(w).Encode(v)
}

func writeError(w http.ResponseWriter, code int, msg string) {
	writeJSON(w, code, map[string]any{"error": msg})
}

// fail maps service errors to HTTP status codes.
func (a *API) fail(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, service.ErrInvalid), errors.Is(err, service.ErrInviteInvalid):
		writeError(w, 400, err.Error())
	case errors.Is(err, service.ErrUnauthorized):
		writeError(w, 401, err.Error())
	case errors.Is(err, service.ErrDenied), errors.Is(err, service.ErrAgentDisabled):
		writeError(w, 403, err.Error())
	case errors.Is(err, service.ErrNotFound):
		writeError(w, 404, err.Error())
	default:
		a.logger.Warn("request failed", "err", err)
		writeError(w, 500, err.Error())
	}
}

func decode(r *http.Request, v any) error {
	if r.Body == nil {
		return nil
	}
	dec := json.NewDecoder(http.MaxBytesReader(nil, r.Body, 4<<20))
	if err := dec.Decode(v); err != nil && !errors.Is(err, errEmptyBody) && err.Error() != "EOF" {
		return err
	}
	return nil
}

var errEmptyBody = errors.New("empty body")

func queryInt(r *http.Request, key string, def int) int {
	if v := r.URL.Query().Get(key); v != "" {
		if n, err := strconv.Atoi(v); err == nil {
			return n
		}
	}
	return def
}

func queryBool(r *http.Request, key string) bool {
	v := strings.ToLower(r.URL.Query().Get(key))
	return v == "1" || v == "true" || v == "yes"
}

func logOptions(r *http.Request) docker.LogOptions {
	o := docker.LogOptions{Tail: queryInt(r, "tail", 200), Follow: queryBool(r, "follow"), Timestamps: queryBool(r, "timestamps")}
	if s := r.URL.Query().Get("since"); s != "" {
		if d, err := time.ParseDuration(s); err == nil {
			o.Since = d
		}
	}
	return o
}

// --- meta --------------------------------------------------------------------------

func (a *API) meta(w http.ResponseWriter, r *http.Request) {
	type actionMeta struct {
		Action   model.Action `json:"action"`
		LabelZH  string       `json:"label_zh"`
		LabelEN  string       `json:"label_en"`
		HighRisk bool         `json:"high_risk"`
	}
	out := map[string]any{"version": a.version, "public_url": a.svc.Config().PublicURL, "actions": map[string][]actionMeta{}, "presets": map[string]map[string][]model.Action{}}
	actions := out["actions"].(map[string][]actionMeta)
	presets := out["presets"].(map[string]map[string][]model.Action)
	for _, rt := range []model.ResourceType{model.ResourceContainer, model.ResourceCompose, model.ResourceImage} {
		for _, act := range model.ActionsFor(rt) {
			actions[string(rt)] = append(actions[string(rt)], actionMeta{Action: act, LabelZH: model.ActionLabel(act, "zh"), LabelEN: model.ActionLabel(act, "en"), HighRisk: model.HighRisk[act]})
		}
		presets[string(rt)] = map[string][]model.Action{}
		for _, p := range []model.Preset{model.PresetReadOnly, model.PresetOperate, model.PresetFull} {
			presets[string(rt)][string(p)] = model.PresetActions(rt, p)
		}
	}
	writeJSON(w, 200, out)
}

func (a *API) host(w http.ResponseWriter, r *http.Request) {
	info, err := a.svc.HostInfo(r.Context(), principalFrom(r))
	if err != nil {
		a.fail(w, err)
		return
	}
	writeJSON(w, 200, map[string]any{"host": info, "public_url": a.svc.Config().PublicURL, "version": a.version})
}

// --- containers ----------------------------------------------------------------------

func (a *API) listContainers(w http.ResponseWriter, r *http.Request) {
	list, err := a.svc.ListContainers(r.Context(), principalFrom(r))
	if err != nil {
		a.fail(w, err)
		return
	}
	writeJSON(w, 200, list)
}

func (a *API) getContainer(w http.ResponseWriter, r *http.Request) {
	d, err := a.svc.GetContainer(r.Context(), principalFrom(r), r.PathValue("id"))
	if err != nil {
		a.fail(w, err)
		return
	}
	writeJSON(w, 200, d)
}

func (a *API) containerLogs(w http.ResponseWriter, r *http.Request) {
	o := logOptions(r)
	rc, err := a.svc.ContainerLogs(r.Context(), principalFrom(r), r.PathValue("id"), o)
	if err != nil {
		a.fail(w, err)
		return
	}
	streamLogs(w, r, rc, o.Follow)
}

func (a *API) containerStats(w http.ResponseWriter, r *http.Request) {
	st, err := a.svc.ContainerStats(r.Context(), principalFrom(r), r.PathValue("id"))
	if err != nil {
		a.fail(w, err)
		return
	}
	writeJSON(w, 200, st)
}

func (a *API) containerAction(verb string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var in struct {
			Timeout int `json:"timeout"`
		}
		_ = decode(r, &in)
		p := principalFrom(r)
		id := r.PathValue("id")
		var d *docker.ContainerDetail
		var err error
		switch verb {
		case "start":
			d, err = a.svc.StartContainer(r.Context(), p, id)
		case "stop":
			d, err = a.svc.StopContainer(r.Context(), p, id, in.Timeout)
		case "restart":
			d, err = a.svc.RestartContainer(r.Context(), p, id, in.Timeout)
		}
		if err != nil {
			a.fail(w, err)
			return
		}
		writeJSON(w, 200, d)
	}
}

func (a *API) containerExec(w http.ResponseWriter, r *http.Request) {
	var in service.ExecInput
	if err := decode(r, &in); err != nil {
		writeError(w, 400, err.Error())
		return
	}
	res, err := a.svc.ExecContainer(r.Context(), principalFrom(r), r.PathValue("id"), in)
	if err != nil {
		a.fail(w, err)
		return
	}
	writeJSON(w, 200, res)
}

func (a *API) createContainer(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Spec docker.ContainerSpec `json:"spec"`
		Pull bool                 `json:"pull"`
	}
	if err := decode(r, &in); err != nil {
		writeError(w, 400, err.Error())
		return
	}
	d, err := a.svc.CreateContainer(r.Context(), principalFrom(r), in.Spec, in.Pull)
	if err != nil {
		a.fail(w, err)
		return
	}
	writeJSON(w, 201, d)
}

func (a *API) containerSpec(w http.ResponseWriter, r *http.Request) {
	sp, err := a.svc.GetContainerSpec(r.Context(), principalFrom(r), r.PathValue("id"))
	if err != nil {
		a.fail(w, err)
		return
	}
	writeJSON(w, 200, sp)
}

func (a *API) recreateContainer(w http.ResponseWriter, r *http.Request) {
	var in service.RecreateInput
	if err := decode(r, &in); err != nil {
		writeError(w, 400, err.Error())
		return
	}
	out, err := a.svc.RecreateContainer(r.Context(), principalFrom(r), r.PathValue("id"), in)
	if err != nil {
		a.fail(w, err)
		return
	}
	writeJSON(w, 200, out)
}

func (a *API) removeContainer(w http.ResponseWriter, r *http.Request) {
	d, err := a.svc.RemoveContainer(r.Context(), principalFrom(r), r.PathValue("id"), queryBool(r, "force"), queryBool(r, "volumes"))
	if err != nil {
		a.fail(w, err)
		return
	}
	writeJSON(w, 200, map[string]any{"removed": d.ID, "name": d.Name})
}

// --- compose ---------------------------------------------------------------------------

func (a *API) listCompose(w http.ResponseWriter, r *http.Request) {
	list, err := a.svc.ListCompose(r.Context(), principalFrom(r))
	if err != nil {
		a.fail(w, err)
		return
	}
	writeJSON(w, 200, list)
}

func (a *API) getCompose(w http.ResponseWriter, r *http.Request) {
	pv, err := a.svc.GetCompose(r.Context(), principalFrom(r), r.PathValue("name"))
	if err != nil {
		a.fail(w, err)
		return
	}
	writeJSON(w, 200, pv)
}

func (a *API) composeLogs(w http.ResponseWriter, r *http.Request) {
	o := logOptions(r)
	rc, err := a.svc.ComposeLogs(r.Context(), principalFrom(r), r.PathValue("name"), o)
	if err != nil {
		a.fail(w, err)
		return
	}
	streamLogs(w, r, rc, o.Follow)
}

func (a *API) composeAction(verb string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		p := principalFrom(r)
		name := r.PathValue("name")
		var out any
		var err error
		switch verb {
		case "start":
			out, err = a.svc.StartCompose(r.Context(), p, name)
		case "stop":
			out, err = a.svc.StopCompose(r.Context(), p, name)
		case "restart":
			out, err = a.svc.RestartCompose(r.Context(), p, name)
		default:
			out, err = a.svc.ComposeDeploy(r.Context(), p, name, compose.Verb(verb))
		}
		if err != nil {
			if res, ok := out.(*compose.RunResult); ok && res != nil {
				writeJSON(w, 500, map[string]any{"error": err.Error(), "result": res})
				return
			}
			a.fail(w, err)
			return
		}
		writeJSON(w, 200, out)
	}
}

func (a *API) saveCompose(w http.ResponseWriter, r *http.Request) {
	var in service.SaveComposeInput
	if err := decode(r, &in); err != nil {
		writeError(w, 400, err.Error())
		return
	}
	mp, err := a.svc.SaveCompose(r.Context(), principalFrom(r), in)
	if err != nil {
		a.fail(w, err)
		return
	}
	writeJSON(w, 200, mp)
}

func (a *API) composeDefinition(w http.ResponseWriter, r *http.Request) {
	mp, err := a.svc.GetManagedCompose(r.Context(), principalFrom(r), r.PathValue("name"))
	if err != nil {
		a.fail(w, err)
		return
	}
	writeJSON(w, 200, mp)
}

func (a *API) composeImportHint(w http.ResponseWriter, r *http.Request) {
	y, e, err := a.svc.ComposeImportHint(r.Context(), principalFrom(r), r.PathValue("name"))
	if err != nil {
		writeJSON(w, 200, map[string]any{"available": false, "error": err.Error()})
		return
	}
	writeJSON(w, 200, map[string]any{"available": true, "compose_yaml": y, "env_file": e})
}

func (a *API) forgetCompose(w http.ResponseWriter, r *http.Request) {
	if err := a.svc.ForgetCompose(r.Context(), principalFrom(r), r.PathValue("name")); err != nil {
		a.fail(w, err)
		return
	}
	writeJSON(w, 200, map[string]any{"ok": true})
}

// --- images -------------------------------------------------------------------------------

func (a *API) listImages(w http.ResponseWriter, r *http.Request) {
	list, err := a.svc.ListImages(r.Context(), principalFrom(r))
	if err != nil {
		a.fail(w, err)
		return
	}
	writeJSON(w, 200, list)
}

func (a *API) getImage(w http.ResponseWriter, r *http.Request) {
	d, err := a.svc.GetImage(r.Context(), principalFrom(r), r.URL.Query().Get("ref"))
	if err != nil {
		a.fail(w, err)
		return
	}
	writeJSON(w, 200, d)
}

func (a *API) pullImage(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Ref string `json:"ref"`
	}
	if err := decode(r, &in); err != nil {
		writeError(w, 400, err.Error())
		return
	}
	res, err := a.svc.PullImage(r.Context(), principalFrom(r), in.Ref)
	if err != nil {
		a.fail(w, err)
		return
	}
	writeJSON(w, 200, res)
}

func (a *API) removeImage(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Ref   string `json:"ref"`
		Force bool   `json:"force"`
	}
	if err := decode(r, &in); err != nil {
		writeError(w, 400, err.Error())
		return
	}
	out, err := a.svc.RemoveImage(r.Context(), principalFrom(r), in.Ref, in.Force)
	if err != nil {
		a.fail(w, err)
		return
	}
	writeJSON(w, 200, map[string]any{"result": out})
}

// --- agents (admin) ----------------------------------------------------------------------

func (a *API) listAgents(w http.ResponseWriter, r *http.Request) {
	list, err := a.svc.ListAgents(r.Context(), principalFrom(r))
	if err != nil {
		a.fail(w, err)
		return
	}
	writeJSON(w, 200, list)
}

func (a *API) createAgent(w http.ResponseWriter, r *http.Request) {
	var in service.CreateAgentInput
	if err := decode(r, &in); err != nil {
		writeError(w, 400, err.Error())
		return
	}
	out, err := a.svc.CreateAgent(r.Context(), principalFrom(r), in)
	if err != nil {
		a.fail(w, err)
		return
	}
	writeJSON(w, 201, out)
}

func (a *API) getAgent(w http.ResponseWriter, r *http.Request) {
	p := principalFrom(r)
	ag, err := a.svc.GetAgent(r.Context(), p, r.PathValue("id"))
	if err != nil {
		a.fail(w, err)
		return
	}
	grants, err := a.svc.ListGrants(r.Context(), p, store.GrantFilter{AgentID: ag.ID})
	if err != nil {
		a.fail(w, err)
		return
	}
	writeJSON(w, 200, map[string]any{"agent": ag, "grants": grants})
}

func (a *API) updateAgent(w http.ResponseWriter, r *http.Request) {
	var in service.UpdateAgentInput
	if err := decode(r, &in); err != nil {
		writeError(w, 400, err.Error())
		return
	}
	ag, err := a.svc.UpdateAgent(r.Context(), principalFrom(r), r.PathValue("id"), in)
	if err != nil {
		a.fail(w, err)
		return
	}
	writeJSON(w, 200, ag)
}

func (a *API) deleteAgent(w http.ResponseWriter, r *http.Request) {
	if err := a.svc.DeleteAgent(r.Context(), principalFrom(r), r.PathValue("id")); err != nil {
		a.fail(w, err)
		return
	}
	writeJSON(w, 200, map[string]any{"ok": true})
}

func (a *API) rotateAgent(w http.ResponseWriter, r *http.Request) {
	out, err := a.svc.RotateAgentCredential(r.Context(), principalFrom(r), r.PathValue("id"))
	if err != nil {
		a.fail(w, err)
		return
	}
	writeJSON(w, 200, out)
}

func (a *API) revokeAgentGrants(w http.ResponseWriter, r *http.Request) {
	n, err := a.svc.RevokeAgentGrants(r.Context(), principalFrom(r), r.PathValue("id"))
	if err != nil {
		a.fail(w, err)
		return
	}
	writeJSON(w, 200, map[string]any{"revoked": n})
}

// --- grants (admin) --------------------------------------------------------------------------

func (a *API) listGrants(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	f := store.GrantFilter{AgentID: q.Get("agent_id"), ResourceType: model.ResourceType(q.Get("resource_type")), ResourceKey: q.Get("resource_key")}
	if st := q.Get("status"); st != "" {
		for _, s := range strings.Split(st, ",") {
			f.Statuses = append(f.Statuses, model.GrantStatus(s))
		}
	}
	list, err := a.svc.ListGrants(r.Context(), principalFrom(r), f)
	if err != nil {
		a.fail(w, err)
		return
	}
	writeJSON(w, 200, list)
}

func (a *API) createGrant(w http.ResponseWriter, r *http.Request) {
	var in service.CreateGrantInput
	if err := decode(r, &in); err != nil {
		writeError(w, 400, err.Error())
		return
	}
	out, err := a.svc.CreateGrant(r.Context(), principalFrom(r), in)
	if err != nil {
		a.fail(w, err)
		return
	}
	writeJSON(w, 201, out)
}

func (a *API) getGrant(w http.ResponseWriter, r *http.Request) {
	g, err := a.svc.GetGrant(r.Context(), principalFrom(r), r.PathValue("id"))
	if err != nil {
		a.fail(w, err)
		return
	}
	writeJSON(w, 200, g)
}

func (a *API) updateGrant(w http.ResponseWriter, r *http.Request) {
	var in service.UpdateGrantInput
	if err := decode(r, &in); err != nil {
		writeError(w, 400, err.Error())
		return
	}
	g, err := a.svc.UpdateGrant(r.Context(), principalFrom(r), r.PathValue("id"), in)
	if err != nil {
		a.fail(w, err)
		return
	}
	writeJSON(w, 200, g)
}

func (a *API) deleteGrant(w http.ResponseWriter, r *http.Request) {
	if err := a.svc.DeleteGrant(r.Context(), principalFrom(r), r.PathValue("id")); err != nil {
		a.fail(w, err)
		return
	}
	writeJSON(w, 200, map[string]any{"ok": true})
}

func (a *API) grantStatus(st model.GrantStatus) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		g, err := a.svc.SetGrantStatus(r.Context(), principalFrom(r), r.PathValue("id"), st)
		if err != nil {
			a.fail(w, err)
			return
		}
		writeJSON(w, 200, g)
	}
}

func (a *API) reinvite(w http.ResponseWriter, r *http.Request) {
	var in struct {
		InviteTTLSeconds int64 `json:"invite_ttl_seconds"`
	}
	_ = decode(r, &in)
	out, err := a.svc.ReissueInvite(r.Context(), principalFrom(r), r.PathValue("id"), in.InviteTTLSeconds)
	if err != nil {
		a.fail(w, err)
		return
	}
	writeJSON(w, 200, out)
}

func (a *API) listAudit(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	f := store.AuditFilter{AgentID: q.Get("agent_id"), ResourceType: q.Get("resource_type"), ResourceKey: q.Get("resource_key"), Action: q.Get("action"), Result: q.Get("result"), Limit: queryInt(r, "limit", 100), Offset: queryInt(r, "offset", 0)}
	if v := q.Get("from"); v != "" {
		if t, err := time.Parse(time.RFC3339, v); err == nil {
			f.From = &t
		}
	}
	if v := q.Get("to"); v != "" {
		if t, err := time.Parse(time.RFC3339, v); err == nil {
			f.To = &t
		}
	}
	entries, total, err := a.svc.ListAudit(r.Context(), principalFrom(r), f)
	if err != nil {
		a.fail(w, err)
		return
	}
	writeJSON(w, 200, map[string]any{"entries": entries, "total": total, "limit": f.Limit, "offset": f.Offset})
}

// --- agent self-service ------------------------------------------------------------------------

func (a *API) claimInvite(w http.ResponseWriter, r *http.Request) {
	var in service.ClaimInput
	if err := decode(r, &in); err != nil {
		writeError(w, 400, err.Error())
		return
	}
	res, err := a.svc.ClaimInvite(r.Context(), principalFrom(r), in)
	if err != nil {
		a.fail(w, err)
		return
	}
	writeJSON(w, 200, res)
}

func (a *API) agentMe(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, 200, principalFrom(r).Agent)
}

func (a *API) agentResources(w http.ResponseWriter, r *http.Request) {
	res, err := a.svc.AuthorizedResources(r.Context(), principalFrom(r))
	if err != nil {
		a.fail(w, err)
		return
	}
	writeJSON(w, 200, res)
}

func (a *API) agentGrants(w http.ResponseWriter, r *http.Request) {
	list, err := a.svc.ActiveGrants(r.Context(), principalFrom(r))
	if err != nil {
		a.fail(w, err)
		return
	}
	writeJSON(w, 200, list)
}
