# Streaming

## Purpose

The Streaming domain enforces the single stream slot per room and drives the lifecycle of the WHIP ingress: starting a stream (returning WHIP credentials for OBS), stopping it, and cleaning up when the broadcaster leaves or the ingress ends.

## Key Files

- `server/internal/service/stream.go` — `StreamService.StartStream`, `StopStream`
- `server/internal/livekit/ingress.go` — `CreateWHIPIngress`, `DeleteIngress`
- `server/internal/api/handlers/stream.go` — start/stop handlers
- `server/internal/domain/stream.go` — `StreamSession` entity
- `server/internal/repository/sqlite/streams.go` — stream session SQL
- `server/internal/service/room.go` — `LeaveRoom` ends the broadcaster's stream
- `server/cmd/server/main.go` — `livekitWebhook` (`ingress_ended` cleanup)
- `web/src/hooks/useLiveKitRoom.ts` — detects `stream:<room_id>` participant and tracks
- `web/src/components/BroadcastControls.tsx` — start/stop UI and WHIP credentials
- `web/src/hooks/useStreamActions.ts` — `handleStartStream`, `handleStopStream`; `web/src/hooks/useSessionActions.ts` — leave handling
- `web/src/stores/streamStore.ts` — client stream state

## Core Types

- `domain.StreamSession` — `server/internal/domain/stream.go`.
- `service.StartStreamResult` — the start endpoint payload (`server/internal/service/stream.go`); its `whip_url`/`whip_bearer_token` are the `WhipInfo` fields in `web/src/types/index.ts`.
- `StreamState` — the client state union in `web/src/types/index.ts`.

## Flow

```
Start:
  Browser "Start Stream" (owner only)
    -> POST /api/v1/rooms/{id}/stream/start {participant_session_id}
    -> StartStream: owner check, slot-free check
    -> create WHIP ingress (room=room_id, identity=stream:<room_id>, BypassTranscoding=true)
    -> INSERT stream_sessions(state='starting'); UPDATE rooms.active_stream_session_id
    <- {stream_session_id, whip_url, whip_bearer_token, ingress_id, ingress_participant_identity}
    -> UI shows WHIP URL + bearer token for manual OBS configuration (state AWAITING_STREAM)
    -> OBS publishes to WHIP -> ingress joins LiveKit as stream:<room_id> -> state LIVE

Stop:
  Browser "Stop Stream" (broadcaster)
    -> POST .../stream/stop {participant_session_id, stream_session_id}
    -> DeleteIngress(ingress_id) (log-and-continue on failure)
    -> stream_sessions: ended_at=now, state='stopped'
    -> rooms.active_stream_session_id = NULL

Automatic cleanup:
  Broadcaster leaves      -> LeaveRoom deletes ingress, ends stream, clears slot
  Ingress ends (webhook)  -> livekitWebhook on ingress_ended: ends stream, clears slot
  Ingress participant gone in client -> local state FAILED (useLiveKitRoom)
```

`whip_url` is `WHIP_BASE_URL` when configured, otherwise the URL returned by LiveKit Ingress. If persisting the stream session or setting the active stream fails after ingress creation, the ingress is deleted (and the orphaned stream row ended) as compensation.

## Invariants

- At most one stream session is active per room, represented by `rooms.active_stream_session_id` (non-null means occupied) — `TestStartStreamRejectsOccupiedSlot` (service suite).
- Only the room owner (`rooms.owner_session_id`) may start a stream; the check is done in `StreamService.StartStream` and returns `ErrNotOwner` — `TestStartStreamRequiresOwner` (service suite).
- Only the stream's broadcaster (`stream_sessions.participant_session_id`) may stop it; otherwise `ErrNotBroadcaster` — `TestStopStreamRequiresBroadcaster` (service suite).
- Stopping ends the session and frees the slot — `TestStopStreamEndsSessionAndFreesSlot` (service suite).
- The ingress participant identity is always `stream:<room_id>`; the ingress name is `stream-<room_id>` and its participant name is `Stream`.
- Ingress is created with `IngressInput_WHIP_INPUT` and `BypassTranscoding: true`.
- A new stream session starts in state `starting`; ending it sets `ended_at` and state `stopped`.
- The slot is freed on stop, on broadcaster leave, and on the `ingress_ended` webhook — `TestLeaveByBroadcasterEndsStreamAndClearsSlot` (service suite) covers the leave path.
- A second start attempt while the slot is occupied fails with `ErrStreamSlotOccupied` (`409 STREAM_SLOT_OCCUPIED`).
- The application never manages OBS; it only returns WHIP credentials.

## Configuration

| Parameter | Source | Default | Notes |
| --- | --- | --- | --- |
| `WHIP_BASE_URL` | env | empty | Overrides the ingress WHIP URL returned to the streamer |
| `LIVEKIT_API_KEY` / `LIVEKIT_API_SECRET` | env | dev defaults | Used by the ingress client and webhook verification |
| `LIVEKIT_HOST` | env | `ws://localhost:7880` | LiveKit API endpoint for ingress creation |
| `enable_transcoding` (ingress) | `deploy/config/ingress.yaml` | `false` | Matches `BypassTranscoding: true` |

The env defaults are enforced by `TestLoadDefaults` (config suite).

## Extension Points

- Add stream metadata (e.g. an alternate ingest protocol) by extending `domain.StreamSession` and migrations - but WHIP-only is a product invariant, see [product-scope](../../architecture/product-scope.md).
- Additional termination triggers belong beside the existing three: `StopStream`, `LeaveRoom`, and the LiveKit webhook.
- New client stream states extend `StreamState` in `web/src/types/index.ts` and the `useLiveKitRoom` transition logic.

## Related Specs

- [Stream States](stream-states.md) — client and server state machines
- [HTTP API](../../contracts/http-api.md) — stream start/stop endpoints
- [LiveKit Contract](../../contracts/livekit.md) — ingress creation, identity, webhook
- [Persistence](../../contracts/persistence.md) — `stream_sessions` schema
- [ADR-002](../../decisions/002-livekit-whip-ingress.md), [ADR-005](../../decisions/005-external-obs-whip-capture.md)
