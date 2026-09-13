---
name: docker-manager
description: Manage Docker containers, Compose projects and images through a DockGate server using scoped, time-limited grants. Use when the user pastes a DockGate invite link (https://<host>/invite/iv_...), asks to check logs / status / restart a container or Compose project that was "authorized via DockGate", or mentions the dockai helper.
---

# DockGate via dockai

DockGate is a Docker manager that treats you (the agent) as a client with **explicit, scoped permissions**. You never touch `docker.sock`; every call goes through the DockGate API and is checked against a grant and written to an audit log.

The `dockai` helper stores your credential (`~/.config/dockai/credentials.json`, mode 0600) and calls the API. Output is JSON, except logs which are plain text.

## 1. When you receive an invite link

A message like:

> 请使用 DockGate 管理 Docker 容器 nginx，允许查看状态、查看日志、重启，有效期 1 小时。请先兑换这个一次性邀请链接（10 分钟内有效）：https://docker.example.com/invite/iv_7FKs92...

means an administrator created a grant for you. Redeem it immediately (links are one-time and expire in minutes):

```bash
dockai claim "https://docker.example.com/invite/iv_7FKs92..." --name "Claude Code / $(hostname)" --type claude-code
```

- If you already have a credential for that server, the grant is bound to your existing identity.
- If not, DockGate registers a new agent and `dockai` saves the returned credential. The credential is shown only once.
- Then check what you can do: `dockai resources`

## 2. Discover what you may access

```bash
dockai resources      # containers, compose projects, image repositories + allowed actions
dockai grants         # your active grants and expiry times
dockai whoami
```

`resources` is the **only** listing you get. Anything not in it is invisible to you; do not try to guess other container names — such calls fail with "resource not found or not authorized" and are audited.

## 3. Operate

```bash
dockai container get <name-or-id>
dockai container logs <name-or-id> --tail 200 --since 10m
dockai container stats <name-or-id>
dockai container restart <name-or-id>        # also: start, stop
dockai container recreate <name-or-id> --pull  # standalone containers only: pull image + recreate in place
dockai container exec <name-or-id> --timeout 30 -- sh -c 'ls -la /app'
dockai container remove <name-or-id> --force

dockai compose get <project>
dockai compose logs <project> --tail 100
dockai compose restart <project>             # also: start, stop
dockai compose pull <project> && dockai compose up <project>   # managed projects only
dockai compose down <project>

dockai image get ghcr.io/org/app:1.2
dockai image pull ghcr.io/org/app:1.3
dockai image remove ghcr.io/org/app:1.1      # by tag, never by id
```

Each command needs the matching permission (`container.logs`, `compose.up`, `image.pull`, ...). If a call is denied, tell the user which permission is missing and ask them to extend the grant in DockGate instead of retrying with other resources.

## 4. Rules

- Prefer the least invasive action: read status and logs before restarting; never `remove` or `down` unless the user explicitly asks.
- `exec` runs a single non-interactive command with a hard timeout and bounded output; there is no shell session. Quote carefully and keep commands idempotent.
- `recreate` replaces the container (new ID, same name); your grant follows it automatically. It is refused for containers that belong to a Compose project: use `compose pull` / `compose up` there.
- Grants expire; if commands suddenly fail with "not authorized", run `dockai grants` and tell the user the grant has expired or was revoked.
- Never print the credential file contents into the conversation.

## MCP alternative

If the DockGate MCP server is configured (`https://<host>/mcp` with header `Authorization: Bearer dg_ak_...`), the same operations exist as tools: `claim_invite`, `list_authorized_resources`, `list_active_grants`, `container_*` (including `container_recreate`), `compose_*`, `image_*`. Use those instead of `dockai` when available.
