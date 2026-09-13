# DockGate

Lightweight Docker manager (Go + React) whose distinctive feature is scoped, time-limited grants for AI agents. Requirements live in `first_design.md`; user-facing docs in `README.md`.

## Architecture rules

- Every operation, from the Web UI, REST API or MCP, goes through `internal/service`. Do not call `internal/docker` or `internal/compose` from `httpapi` or `mcpserver` directly.
- Authorization happens per request in `internal/grant` (`Engine.Authorize`); never cache decisions. `ErrDenied` must stay identical for "not found" and "not authorized" when the caller is an agent.
- Agents only ever receive sanitized views (`Redact()` on container/compose views). Never return raw Docker inspect JSON, environment values or host paths to an agent.
- Each MCP tool and REST endpoint maps to exactly one `model.Action`. Do not add generic pass-through tools.
- Compose deployment commands are assembled by `internal/compose` from stored files; agents never supply CLI arguments.
- Secrets (admin token, agent credentials, invite codes) are stored only as SHA-256 hashes.

## Commands

- `make test` runs `go vet` and unit tests; `internal/grant` and `internal/store` tests need no Docker.
- `make web` builds the UI and copies it to `internal/webembed/dist` (embedded via `go:embed`, so rebuild the Go binary afterwards).
- `scripts/smoke.sh` runs an end-to-end check against the real Docker daemon on a free port with data under `temp/smoke`; it only mutates throwaway containers (`dockgate-smoke*`) and cleans them up. Port 18080 on the dev machine is taken by another service.
