# ADR-001: Go control API serving the embedded SPA

## Status

Accepted

## Context

Corvoicer needs a stateful HTTP control plane (rooms, participants, invite tokens, stream sessions, chat history) plus a browser UI. The product is a self-hosted single-node service: one deployment target, one SQLite file, and no separate CDN or static-hosting tier. The control plane APIs are simple JSON/REST handlers that mostly orchestrate SQLite and the LiveKit SDK. The system must ship as few artifacts as possible so operators can deploy it with systemd behind a reverse proxy (`DEPLOY.md`).

## Decision

Implement the control plane as a Go HTTP server (`server/internal/api/handlers`), and serve the React + TypeScript SPA from the same binary by embedding the Vite build output with `go:embed` (`server/cmd/server/main.go`, `webAssets`). The router uses the Go 1.22+ `http.ServeMux` pattern syntax, and unknown non-file paths fall back to `index.html` for client-side routing (`spaHandler`). In development the Vite dev server proxies `/api` and `/livekit` to the Go server instead of embedding a build.

## Consequences

- One deployable binary contains the API, routes and static assets; no separate web server is required for the SPA.
- The frontend build must be copied into `server/cmd/server/dist/` before `go build`; the Go build fails or serves stale assets if this step is skipped.
- Go and TypeScript share the same JSON field names, so a change to a handler response requires updating `web/src/types/index.ts` (see `contracts/web-server.md`).
- Server-side routing is tied to `http.ServeMux` path patterns and Go's `embed` package.

## Alternatives Considered

- **Separate frontend hosting (CDN / nginx) with API on another origin** — rejected: adds a second deployment artifact and cross-origin concerns (CORS, cookie/TLS setup) for a self-hosted single-node product.
- **A Node/TypeScript backend** — rejected: the control plane is a thin orchestration layer over SQLite and the LiveKit Go SDK (`lksdk`); Go gives a single static binary and direct SDK use.
- **SSR (server-rendered) UI** — rejected: the UI is LiveKit-driven and stateful in the browser (Zustand stores, WebRTC tracks); a client-side SPA fits the real-time model and avoids duplicating session state on the server.
