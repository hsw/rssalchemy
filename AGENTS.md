# Repository Guidelines

## Project Structure & Module Organization
- `cmd/` holds entrypoints: `webserver/`, `worker/`, and `extractor/` binaries.
- `internal/` contains core packages (API handlers, adapters, extractors, config, models, validators).
- `proto/` defines API specs (`specs.proto`); generated Go/TS code lives under `internal/api/http/pb/` and `frontend/wizard-vue/src/urlmaker/proto/`.
- `frontend/wizard-vue/` is the Vue + Vite wizard UI.
- `deploy/` provides Dockerfiles, `docker-compose.yml`, and runtime config.
- `presets/` contains shared feed presets and docs.

## Build, Test, and Development Commands
- `go mod download` installs Go deps.
- `make dist-stub && go test ./...` runs Go unit tests (see `*_test.go`); `dist-stub` creates a placeholder `frontend/wizard-vue/dist` needed by `go:embed`.
- `make proto` regenerates Go and TS protobufs after editing `proto/specs.proto`.
- `cd frontend/wizard-vue && npm install` installs UI deps.
- `cd frontend/wizard-vue && npm run dev` starts the Vite dev server.
- `cd deploy && cp .env.example .env` (set passwords), then `docker compose up -d` runs the full stack locally.

## Coding Style & Naming Conventions
- Go: standard `gofmt` formatting; package names are lowercase (`internal/limiter`).
- Tests: Go test files use `*_test.go`.
- Frontend: TypeScript/Vue; lint with `npm run lint`, format with `npm run format`.
- File naming: keep modules descriptive and lowercase; new CLI entrypoints belong in `cmd/<name>/`.

## Testing Guidelines
- Primary tests are Go unit tests under `internal/**` and `cmd/**` (`cmd/webserver`, `cmd/worker`).
- `cmd/webserver/render_compat_test.go` parses the presets in `presets/README.md` and renders each feed URL: editing or adding presets can break `go test`.
- Tests must not use the network: DNS-dependent cases in `internal/extractors/pwextractor` run only with `RSSALCHEMY_DNS_TESTS=1`.
- `internal/adapters/natsadapter` has an opt-in integration test against a real nats-server: `docker run --rm -p 127.0.0.1:14222:4222 nats:2.15.3 -js`, then `RSSALCHEMY_NATS_URL=nats://127.0.0.1:14222 go test ./internal/adapters/natsadapter -run Integration`.
- Run `make dist-stub && go test ./...` before submitting backend changes.
- CI (`.github/workflows/ci.yml`) runs gofmt, vet, `go test -race`, frontend build and Docker builds; `security.yml` runs govulncheck, `npm audit --audit-level=high` and CodeQL (also weekly).
- No dedicated frontend test runner is configured; validate UI changes with `npm run dev` and manual checks.

## Commit & Pull Request Guidelines
- Commit messages are short, lowercase, and descriptive (e.g., "small refactoring", "updated dependencies").
- PRs should explain scope, link relevant issues, and include steps to verify.
- Include screenshots or recordings for UI changes in `frontend/wizard-vue/`.

## Security & Configuration Notes
- Runtime config is via environment variables; see `internal/config/config.go` and `deploy/.env.example`.
- Dev requires Go 1.26+, Node.js 24, NATS (JetStream), and Redis.
- Docker deploy reads `deploy/.env` (gitignored); copy it from `deploy/.env.example` and set `NATS_PASSWORD`/`REDIS_PASSWORD`.
