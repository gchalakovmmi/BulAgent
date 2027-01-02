# BulAgent

Gateway + container orchestrator that drives the `pi` coding agent (`pi --mode rpc`)
per chat. Go + templ + HTMX, SQLite storage. See `SPEC.md` / implementation spec
for the full design.

## Requirements

- Nix (flake dev shell provides Go 1.27 + templ) or a Go ≥1.22 toolchain
- Docker (only for the docker executor backend; optional otherwise)

## Quick start (dev)

```bash
nix develop            # enters the dev shell
make run               # generate templ, build, serve on :8080
```

Open http://localhost:8080 — first run shows the setup page (create the admin
account, password ≥10 chars), then log in.

Executor backends (env `EXECUTOR_BACKEND`):

| value    | behavior                                             |
|----------|------------------------------------------------------|
| `mock`   | canned agent replies — tests UI/SSE without pi/Docker |
| `local`  | runs real `pi --mode rpc` on the host (`PI_BIN`)     |
| `docker` | per-chat containers running `pi` (needs agent image) |
| unset    | auto-detect: docker if available, else local          |

## The agent image

Chat containers run `bulagent-agent:latest`, built from `deploy/Dockerfile.agent`
(node:22-slim + `@earendil-works/pi-coding-agent`, pinned; non-root `agent` user,
isolated from the gateway). Build it:

```bash
make image             # docker build -t bulagent-agent:latest -f deploy/Dockerfile.agent .
```

`make build` builds the image automatically when docker is available (skips
gracefully otherwise). Override the tag with `make image IMAGE=mytag:1`.

The gateway mounts, per container: the chat workspace at `/workspace`, and the
shared dirs under `SHARED_DIR` (`pi` credentials/settings → `/home/agent/.pi`,
`agents` skills → `/home/agent/.agents`, cache, read-only gitconfig). Put your
pi credentials in `$SHARED_DIR/pi` (default `data/shared/pi`).

## Deployment (Docker host)

```bash
cd deploy
docker compose up -d --build     # builds gateway image + starts it on :8080
```

`deploy/compose.yaml` runs the gateway with the docker socket mounted so it can
create per-chat containers on the `bulagent-net` network; data and shared dirs
live in named volumes. Set `SECURE_COOKIES=true` when terminating TLS in front.

## Configuration (env)

| var | default | meaning |
|-----|---------|---------|
| `PORT` | `8080` | listen port |
| `DATA_DIR` | `data` | DB + workspaces |
| `SHARED_DIR` | `$DATA_DIR/shared` | pi creds/skills/cache/gitconfig |
| `EXECUTOR_BACKEND` | auto | `mock` / `local` / `docker` |
| `AGENT_IMAGE` | `bulagent-agent:latest` | agent runtime image |
| `DOCKER_NETWORK` | — | network for agent containers |
| `SECURE_COOKIES` | `true` | mark session/CSRF cookies Secure |
| `IDLE_TIMEOUT_MINUTES` | `30` | idle container cleanup |

## Make targets

- `make generate` — templ codegen
- `make build` — templ + agent image (if docker) + `bin/bulagent`
- `make image` — build the agent image only
- `make test` — templ + `go test ./...`
- `make run` — templ + run the server