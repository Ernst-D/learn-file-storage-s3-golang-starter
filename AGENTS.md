# Tubely

## Setup and run

- Use Go 1.27.2 or newer; install modules with `go mod download`.
- Copy `.env.example` to `.env` and fill in the required values. When run from the repository root, the server loads `.env` from that directory.
- Optionally download course samples with `./samplesdownload.sh` (requires Bash, `curl`, and network access).
- Start the server with `go run .`. With the example `DB_PATH`, it creates `tubely.db` and `assets/`.

## Structure

- Root `package main`: HTTP server, routing, and handlers; routes are registered in `newRouter` in `main.go`.
- `internal/database`: SQLite access. `database.NewClient` auto-migrates the schema; there is no separate migration command.
- `internal/auth`: password hashing and JWT helpers.
- `app/`: static frontend served under `/app/`; `assets/` is served under `/assets/`.

## Verification

- Run all tests with `go test ./...`.
- Run one focused test with, for example, `go test . -run '^TestVideoIntegration$'`.
- Current integration tests use `httptest` and temporary databases/directories; they do not need a separately started app server or AWS credentials.

## Safety and current gaps

- `POST /admin/reset` is only allowed when `PLATFORM=dev` and deletes users, refresh tokens, and videos. Do not call it against real data.
- `handler_upload_video.go` is currently empty; video upload is not implemented.
- `.env`, `*.db`, `assets/`, and `samples/` are Git-ignored local/generated paths; do not commit them.
