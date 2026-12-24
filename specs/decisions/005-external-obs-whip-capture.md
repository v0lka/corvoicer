# ADR-005: External OBS capture with manually entered WHIP credentials

## Status

Accepted

## Context

A streamer must publish video into their room. The product could capture video in the browser (camera or screen share), bundle or remote-control OBS, or rely on the streamer's own encoder. The product targets game and window capture at up to 1080p/60fps with low latency, which needs a native encoder; the browser cannot capture arbitrary windows/games with system audio through the LiveKit SDK. The application also wants to avoid managing processes, scenes and encoder settings.

## Decision

The streamer uses their **own external OBS Studio** with **WHIP output**. The Control API creates a LiveKit WHIP ingress and returns a **WHIP URL and bearer token**; the UI displays these in read-only copyable fields (`BroadcastControls`) and the streamer enters them in OBS manually. The application does not launch OBS, connect to OBS over WebSocket, configure scenes/sources, or monitor the OBS process.

## Consequences

- The application remains a thin control plane: no process management, no encoder configuration, no capture permissions beyond the microphone.
- Setup is manual: the streamer copies credentials into OBS and starts the stream from OBS. The streamer is responsible for codec/bitrate/resolution choices (guidance is documented but not enforced).
- Stream liveness is inferred from LiveKit events (the `stream:<room_id>` participant appearing/leaving, plus the `ingress_ended` webhook), not from OBS state.
- Browser camera and browser screen-share are excluded from the product (`architecture/product-scope.md`), so the streamer path is OBS-only on every OS.

## Alternatives Considered

- **Browser screen share via `getDisplayMedia()`** — rejected: cannot capture games/windows with system audio reliably, and the product's streamer path is native capture; the old specification explicitly excludes browser screen share as a primary or fallback path.
- **App-managed OBS (WebSocket remote control / bundled OBS)** — rejected: couples the app to OBS versions, requires process management and scene configuration, and expands the attack surface (e.g. OBS WebSocket credentials).
- **Bundled media pipeline / desktop client** — rejected: a web SPA is the sole client; a native capture client is explicitly out of scope.
- **Server-side capture or relay from browser media** — rejected: adds media servers and latency, and does not solve arbitrary window/game capture.
