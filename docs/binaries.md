# Binaries

isola runs two Go programs: the host process (UI, API, WebSocket relay) and `isola-streamer`, which runs inside each session container. `backend/cmd/` has two versions of the host process, described below.

Build output is ignored by git. See the "Binaries and build artifacts" block in [`.gitignore`](../.gitignore).

## What Docker builds

`docker compose up --build` does not produce a binary on the host. It builds two images:

| Image | Binary inside | Source |
| :--- | :--- | :--- |
| `isola` | `/isola` | [`backend/cmd/single-user`](../backend/cmd/single-user) |
| `isola-browser:electron` | `/usr/local/bin/isola-streamer` (path in the image) | [`browsers/isola-streamer`](../browsers/isola-streamer) |

`isola` is the host process. The Dockerfile copies `frontend/dist` into `backend/cmd/single-user/frontend-dist/` and builds `/isola` with [`backend/scripts/build.sh`](../backend/scripts/build.sh). `//go:embed frontend-dist/*` includes the UI in the binary, so one process serves everything on one port (`8080`).

`isola-streamer` never runs on the host. In each session container it encodes H.264 and serves the stream on container port `5900`. See [Transport](transport.md).

## Host process versions

There are two `main` packages for the host process. They share the API, orchestrator and relay, and differ only in how the UI is served.

| On-disk name | Package | UI | Who uses it |
| :--- | :--- | :--- | :--- |
| `isola` (in the image) / `backend/isola-su` | `backend/cmd/single-user` | Embedded (`frontend-dist`) | Compose; `scripts/dev-rebuild.sh` |
| `backend/isola` | `backend/cmd/server` | None (API and WS only) | `just build-backend` |

`cmd/single-user` is the complete product, with an in-memory store and the UI built in. If the embed folder only contains `.gitkeep`, it logs `frontend not embedded` and serves only the API.

`cmd/server` is the same backend without the UI. Use it behind Vite (`just up` / [`deploy/docker-compose.yml`](../deploy/docker-compose.yml)) or when you only need the API.

Run from `backend/`, `go build ./cmd/server` creates a file named `server` and `go build ./cmd/single-user` one named `single-user`. Both names are ignored by git.

### Build the host process with the UI locally

```bash
# UI into the embed dir, then the binary (scripts/dev-rebuild.sh does both)
cd frontend && npm run build
rsync -a dist/ ../backend/cmd/single-user/frontend-dist/
cd ../backend && ./scripts/build.sh ./isola-su ./cmd/single-user
```

`frontend-dist` is generated. Git only tracks `backend/cmd/single-user/frontend-dist/.gitkeep`, so `//go:embed` always has a folder to read. Do not commit anything else in that folder, such as the hashed JS and CSS files.

### Build the API-only host process

```bash
just build-backend
# equivalent:
cd backend && ./scripts/build.sh isola ./cmd/server
```

Output: `backend/isola`.

## `isola-streamer`

```bash
cd browsers/isola-streamer && go build -o isola-streamer .
```

This file is ignored by git. Session containers use the copy built by [`browsers/browser-node-electron/Dockerfile`](../browsers/browser-node-electron/Dockerfile), not this one.

## Version stamps

The version comes from git tags. The release workflow removes the leading `v`
from the pushed tag and writes it into `pkg/version` with `-ldflags`. Docker and
`backend/scripts/build.sh` get the same values from `git describe --tags`, which
returns the nearest tag, plus the number of commits since it when `HEAD` has no
tag. `GET /api/config` returns `version`, `commit` and `build_time`, and the UI
shows them.

Nothing in the source tree changes per release. A plain `go build` reports
`dev`, and `frontend/package.json` stays at `0.0.0`; that number is not the
product version and is not included in the build. How release numbers are
chosen is in [Versioning](versioning.md).
