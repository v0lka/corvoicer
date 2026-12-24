# ADR-002: Self-hosted LiveKit SFU with WHIP-only ingress

## Status

Accepted

## Context

Corvoicer must deliver one live video stream plus voice chat to up to 16 participants in a room, on a single self-hosted server, with minimal latency and no external media service. Streams are produced by the streamer's own OBS Studio. The system needs an SFU for voice/video fan-out and a way to ingest a WHIP feed into the room. LiveKit provides both an SFU and its Ingress component; LiveKit's SFU requires Redis for coordination.

## Decision

- Use **self-hosted LiveKit Server** as the SFU for room presence, voice, video delivery and built-in chat transport (`deploy/config/livekit.yaml`).
- Ingest video with **LiveKit Ingress** using the **WHIP protocol only** (`livekit.IngressInput_WHIP_INPUT`), created with `BypassTranscoding: true` so no server-side transcoding or simulcast layers are produced (`server/internal/livekit/ingress.go`).
- The ingress joins the LiveKit room as a dedicated participant with identity `stream:<room_id>`, and only that participant's video/audio tracks are treated as the stream (`web/src/hooks/useLiveKitRoom.ts`).
- NAT traversal uses the server's public host candidate (`node_ip`) and IPv4-only candidate advertisement; a TURN server is not deployed (`deploy/config/ingress.yaml`, `DEPLOY.md`).

## Consequences

- One media component (plus Redis) to operate, and the Control API drives it through the official Go SDK.
- The streamer must use OBS (or equivalent) with WHIP output; RTMP/RTMPS ingest is not available.
- Because transcoding is bypassed, the streamer's encoder settings (codec, resolution, bitrate) directly determine viewer quality; the application cannot transcode or downscale a non-conforming feed.
- The fixed participant identity `stream:<room_id>` becomes part of the client contract: it is how the UI detects stream start/end.
- Codec compatibility and latency depend on the client and OBS; the server cannot normalize incompatible streams.

## Alternatives Considered

- **Custom SFU built on Pion** — rejected: large amount of WebRTC infrastructure (SFU, simulcast, reconnection, client SDK) to own and maintain.
- **P2P mesh** — rejected: does not scale to 16 participants (full-mesh bandwidth and connection count), and cannot cleanly ingest a single WHIP feed for everyone.
- **RTMP/RTMPS ingest** — rejected: adds protocol/transcoding surface; WHIP is lower latency and terminates without transcoding.
- **Ingress with transcoding enabled** — rejected: adds CPU cost and latency and requires a transcoding profile; the product relies on the streamer's own encoder.
- **Hosted LiveKit Cloud** — rejected: the product is self-hosted with a dedicated server; external media services would break the deployment model.
- **Dedicated TURN server (coturn)** — rejected: the deployment uses a public IPv4 host candidate and IPv4-only ICE candidates, which covers the target NAT scenarios without an extra service.
