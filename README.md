# DockGate

DockGate is a lightweight Docker manager that treats AI agents as first-class clients. An administrator manages containers, Compose projects and images in a web UI, grants an agent scoped and optionally time-limited access to one resource, and gets back a single sentence to paste into the agent:

```text
请使用 DockGate 管理 Docker 容器 nginx，允许查看状态、查看日志、重启，有效期 1 小时。
请先兑换这个一次性邀请链接（10 分钟内有效）：https://docker.example.com/invite/iv_7FKs92…
```

The agent redeems the invite through MCP or the `dockai` helper and can immediately read logs, inspect and restart that container, and nothing else. DockGate does not run any model itself; it provides resource management, authorization, safe execution and an audit trail.

## How it fits together

```text
Web UI ──┐
REST API ─┼─► application service ─► grant engine ─► Docker adapter ─► Docker Engine
MCP ─────┘        │                                    compose adapter ─► docker compose CLI
                  └─► audit log (SQLite)
```

- **Agents never touch `docker.sock`.** They authenticate with a credential (`dg_ak_…`) that only proves identity. What they may do is decided per request by grants: *agent × resource × action*, with expiry, pause and revoke taking effect on the very next call.
- **Resources are Docker-native only**: a container (bound to its container ID, so a recreated container with the same name is a new resource), a Compose project (`com.docker.compose.project` label; covers all its containers), or an image repository (`ghcr.io/org/app`, all tags).
- **Visibility is a permission.** `list_authorized_resources` is the only listing an agent gets; unknown and unauthorized resources return the same "not found or not authorized" error.
- **Responses are sanitized.** Agents never receive raw `inspect` output: no environment variable values, host paths or non-Compose labels.
- **Every operation is audited**, including denied ones, with agent, grant, action, parameters and duration. `exec` records the command and exit code, never the output.

## Running

```bash
docker compose up -d --build
docker compose logs dockgate | grep "admin token"   # printed once on first start
```

The compose file publishes the UI on port 27180 (override with `DOCKGATE_PORT`) and reads `DOCKGATE_PUBLIC_URL` from a `.env` file next to it. Open `http://<host>:27180`, log in with the admin token, then:

1. **Agents → 注册 Agent**: create an identity for each agent installation (e.g. "Claude Code / MacBook"). The credential is shown once, together with the MCP config and `dockai connect` command.
2. Open a container, Compose project or image and use the **AI Access** panel → **创建 AI 授权**: pick the agent, a permission preset (只读 / 运行 / 完整管理), optionally high-risk actions (exec, remove, down), and a validity (10 min / 1 h / 24 h / 7 d / 长期).
3. Copy the generated sentence to the agent.

Container and Compose pages show readable state and health badges, with Docker's original status in the tooltip. An agent's detail page shows its 10 most recent operations and links to the full audit log. Audit filters include the agent, resource type, action, result and a start/end time range.

Environment variables:

| Variable | Default | Meaning |
| --- | --- | --- |
| `DOCKGATE_LISTEN` | `:8080` | bind address |
| `DOCKGATE_DATA_DIR` | `/data` (image) / `./data` | SQLite database and managed compose files |
| `DOCKGATE_PUBLIC_URL` | `http://localhost:8080` | base URL used in invite links and snippets |
| `DOCKGATE_ADMIN_TOKEN` | generated | fixed admin token; otherwise one is generated and stored hashed (`dockgate reset-admin-token` prints a new one) |
| `DOCKGATE_INVITE_TTL_SECONDS` | `600` | invite link validity |
| `DOCKGATE_EXEC_TIMEOUT_MAX_SECONDS` | `300` | hard cap for `container.exec` |
| `DOCKER_HOST` | socket | standard Docker client settings |

Mounting `docker.sock` makes the DockGate process root-equivalent on the host. Put the port behind an HTTPS reverse proxy, restrict access, and keep the image updated.

Example `.env` for the compose file:

```dotenv
DOCKGATE_PORT=27180
DOCKGATE_PUBLIC_URL=http://192.168.1.10:27180
```

## Connecting an agent

**MCP (recommended).** One-time setup per agent:

```bash
claude mcp add --transport http dockgate https://docker.example.com/mcp \
  --header "Authorization: Bearer dg_ak_..."
```

Tools: `claim_invite`, `list_authorized_resources`, `list_active_grants`, `container_get|logs|stats|start|stop|restart|recreate|exec|remove`, `compose_get|logs|start|stop|restart|pull|up|down`, `image_get|pull|remove`. All 23 tools are always listed (the transport is stateless, so a `tools/list_changed` notification could not follow a claim); every call is authorized individually.

**Skill + `dockai`.** Install `skill/docker-manager` into the agent's skills directory and put the `dockai` binary on `PATH`. The helper keeps the credential in `~/.config/dockai/credentials.json` (0600) and mirrors the REST API:

```bash
dockai claim "https://docker.example.com/invite/iv_…" --name "Claude Code / MacBook"
dockai resources
dockai container logs nginx --tail 200
```

An invite that is not bound to a registered agent (only possible for temporary grants) registers a new agent when claimed and returns its credential once; `dockai` stores it automatically.

## Permission model

| Resource | read | operate | high risk (never in a preset) |
| --- | --- | --- | --- |
| container | `container.read`, `container.logs`, `container.stats` | `container.start`, `container.stop`, `container.restart`, `container.recreate` | `container.exec`, `container.remove` |
| compose | `compose.read`, `compose.logs` | `compose.start`, `compose.stop`, `compose.restart`, `compose.pull`, `compose.up` | `compose.down` |
| image | `image.read` | `image.pull` | `image.remove` |

A Compose grant also covers the project's containers for read/logs/stats/start/stop/restart, but never for exec, remove or recreate.

**Standalone containers** (started with `docker run`, no Compose project) are first-class too: the admin can create one from the UI (image, command, env, ports, volumes, restart policy, network), edit that configuration, and *update* it, which pulls the image and recreates the container in place with the same name. Named and anonymous volumes are preserved, values that merely echoed the old image's defaults are dropped so the new image's defaults apply, and live grants move to the new container ID. Agents get the same update via `container.recreate` / `container_recreate` (configuration changes stay admin only). Containers that belong to a Compose project cannot be recreated individually. `compose.pull/up/down` need a **managed** project: import the compose file (Compose → 导入) so that DockGate can run the fixed command `docker compose --project-name X --project-directory … --file … up -d`; external projects only support status, logs and start/stop/restart of existing containers. Agents remove images by tag only, never by ID and never with force.

Invites: one-time, hashed at rest, 10 minutes by default, optionally bound to one agent. The grant's own validity starts when the invite is claimed.

## Development

```bash
make dev                         # API on :8080 (data in ./data)
cd web && npm install && npm run dev   # UI on :5173, proxied to :8080
make test                        # go vet + go test
python3 scripts/test_ship.py      # delivery failure and version checks, without changing Git or Docker
./scripts/smoke.sh               # end-to-end against the local Docker daemon (throwaway containers only)
./scripts/e2e.sh                 # browser tests of the web UI (Playwright, web/e2e) against a throwaway instance on :27190;
                                 # reads the local Docker daemon, never changes it; first run downloads headless Chromium
                                 # into temp/ms-playwright; screenshots in temp/e2e/shots
make web server                  # build UI, embed it, build bin/dockgate and bin/dockai
scripts/ship.sh "message"        # checks + commit + docker compose up -d --build (local deployment)
```

Layout: `cmd/dockgate` (server), `cmd/dockai` (agent helper), `internal/{model,store,docker,compose,grant,service,audit,httpapi,mcpserver}`, `web/` (React + TypeScript), `skill/docker-manager` (agent skill). See `first_design.md` for the original requirements.

Not in scope for this version: multiple hosts, Swarm/Kubernetes, volume and network grants, prune operations, registry management, interactive exec sessions.
