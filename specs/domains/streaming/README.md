# Streaming

## Purpose

The Streaming domain enforces the single stream slot per room and drives the lifecycle of the WHIP ingress: starting a stream (returning WHIP credentials for OBS), stopping it, and cleaning up when the broadcaster leaves or the ingress ends.

## Key Files

- `server/internal/service/stream.go` — `StreamService.StartStream`, `StopStream`, `EndActiveStream`, `EndActiveStreamByIngress`
- `server/internal/livekit/ingress.go` — `CreateWHIPIngress`, `DeleteIngress`
- `server/internal/api/handlers/stream.go` — start/stop handlers
- `server/internal/domain/stream.go` — `StreamSession` entity
- `server/internal/repository/sqlite/streams.go` — stream session SQL
- `server/internal/service/room.go` — `LeaveRoom` and `CloseRoom` end the active stream through `StreamEnder`
- `server/cmd/server/main.go` — `livekitWebhook` (`ingress_ended` cleanup through `StreamService.EndActiveStreamByIngress`)
- `web/src/hooks/useLiveKitRoom.ts` — detects `stream:<room_id>` participant and tracks
- `web/src/components/BroadcastControls.tsx` — start/stop UI and WHIP credentials
- `web/src/hooks/useStreamActions.ts` — `handleStartStream`, `handleStopStream`; `web/src/hooks/useSessionActions.ts` — leave handling
- `web/src/stores/streamStore.ts` — client stream state

## Core Types

- `domain.StreamSession` — `server/internal/domain/stream.go`.
- `service.StartStreamResult` — the start endpoint payload (`server/internal/service/stream.go`); its `whip_url`/`whip_bearer_token` are the `WhipInfo` fields in `web/src/types/index.ts`.
- `service.IngressManager` — narrow ingress interface (`CreateWHIPIngress`, `DeleteIngress`) consumed by `StreamService`; satisfied by `*livekit.IngressService` (`server/internal/service/stream.go`).
- `service.StreamEnder` — narrow interface (`EndActiveStream`) defined by `RoomService` for broadcaster-leave cleanup; satisfied by `*StreamService` (`server/internal/service/room.go`).
- `main.streamTerminator` — narrow interface (`EndActiveStreamByIngress`) the webhook handler depends on; satisfied by `*StreamService` (`server/cmd/server/main.go`).
- `StreamState` — the client state union in `web/src/types/index.ts`.
- `livekit.StreamIdentityPrefix` — the `stream:` prefix of the ingress participant identity (`server/internal/livekit/ingress.go`), used by ingress creation and the webhook filter in `server/cmd/server/main.go`.
- `STREAM_IDENTITY_PREFIX` — the client mirror of `livekit.StreamIdentityPrefix` in `web/src/types/index.ts`, used by `useLiveKitRoom` stream-participant detection.

## Flow

```
Start:
  Browser "Start Stream" (owner only)
    -> POST /api/v1/rooms/{id}/stream/start {participant_session_id}
    -> StartStream: owner check, fast slot-free pre-check
    -> stream_session_id = uuid; atomic slot claim: UPDATE rooms SET active_stream_session_id=? WHERE room_id=? AND active_stream_session_id IS NULL (0 rows -> ErrStreamSlotOccupied)
    -> create WHIP ingress (room=room_id, identity=stream:<room_id>, BypassTranscoding=true)
    -> INSERT stream_sessions(state='starting', ingress_id, ingress_participant_identity)
    <- {stream_session_id, whip_url, whip_bearer_token, ingress_id, ingress_participant_identity}
    -> UI shows WHIP URL + bearer token for manual OBS configuration (state AWAITING_STREAM)
    -> OBS publishes to WHIP -> ingress joins LiveKit as stream:<room_id> -> state LIVE

Stop:
  Browser "Stop Stream" (broadcaster)
    -> POST .../stream/stop {participant_session_id, stream_session_id}
    -> require stream.participant_session_id == requester, else ErrNotBroadcaster
    -> require stream.room_id == path room, else ErrStreamNotActive
    -> StreamService.EndActiveStream(stream):
         -> DeleteIngress(ingress_id) (log-and-continue on failure)
         -> on a detached bounded context (context.WithoutCancel + timeout):
              -> stream_sessions: ended_at=now, state='stopped'
              -> ClearActiveStream(room_id, stream_session_id): rooms.active_stream_session_id = NULL (only if still held by this stream; always attempted, even when End fails)

Automatic cleanup (same termination sequence):
  Broadcaster leaves      -> LeaveRoom -> StreamEnder.EndActiveStream (conditional on owning stream id)
  Owner closes the room   -> CloseRoom -> StreamEnder.EndActiveStream (failures logged, close continues)
  Ingress ends (webhook)  -> livekitWebhook on ingress_ended -> EndActiveStreamByIngress -> persistence termination (skips outbound DeleteIngress because the ingress already ended; conditional on owning stream id)
  Ingress participant gone in client -> local state FAILED (useLiveKitRoom)
```

`whip_url` is `WHIP_BASE_URL` when configured, otherwise the URL returned by LiveKit Ingress. The slot is claimed before the ingress is created: when ingress creation fails the claim is released (`ClearActiveStream`) and no stream row exists; when the stream row insert fails the ingress is deleted and the claim released as compensation. Both compensations run on a detached bounded context (`context.WithoutCancel` + timeout), so a cancelled request context cannot leak the slot.

## Invariants

- At most one stream session is active per room, represented by `rooms.active_stream_session_id` (non-null means occupied). The slot is claimed atomically by `RoomRepository.ClaimActiveStream` (`UPDATE ... WHERE active_stream_session_id IS NULL`; zero rows -> `ErrStreamSlotOccupied`) and released only by the owning stream id via `RoomRepository.ClearActiveStream` (`UPDATE ... WHERE active_stream_session_id = ?`), so a stale cleanup never releases a newer stream's slot — `TestStartStreamRejectsOccupiedSlot`, `TestStartStreamConcurrentSingleWinner` (service suite), `TestClaimActiveStreamIsExclusive`, `TestClearActiveStreamOnlyReleasesOwningStream` (sqlite suite).
- The stream slot is claimed before the ingress is created; an ingress failure releases the claim and creates no stream row; a stream-row insert failure deletes the ingress and releases the claim; both compensations run on a detached bounded context so a cancelled request cannot leak the slot — `TestStartStreamIngressFailureReleasesSlot`, `TestStartStreamRowFailureDeletesIngressAndReleasesSlot`, `TestStartStreamIngressFailureReleasesSlotOnDetachedContext`, `TestStartStreamRowFailureCompensatesOnDetachedContext` (service suite).
- Only the room owner (`rooms.owner_session_id`) may start a stream; the check is done in `StreamService.StartStream` and returns `ErrNotOwner` — `TestStartStreamRequiresOwner` (service suite).
- Only the stream's broadcaster (`stream_sessions.participant_session_id`) may stop it; otherwise `ErrNotBroadcaster`, and the stream session must belong to the path room or `ErrStreamNotActive` — `TestStopStreamRequiresBroadcaster`, `TestStopStreamRejectsForeignRoom` (service suite).
- Stopping ends the session and frees the slot — `TestStopStreamEndsSessionAndFreesSlot` (service suite).
- Stream termination is one sequence in `StreamService` (`endStream`: `DeleteIngress` -> `streams.End` -> `rooms.ClearActiveStream`); `StopStream`, `LeaveRoom` and `CloseRoom` (through `StreamEnder`) run it, while the webhook (through `EndActiveStreamByIngress`) skips the outbound `DeleteIngress` because `ingress_ended` means the ingress already ended. The persistence steps run on a detached bounded context and the slot is always released, even when `streams.End` fails — `TestEndActiveStreamRunsDeleteEndClearInOrder`, `TestEndActiveStreamContinuesWhenIngressDeleteFails`, `TestEndActiveStreamReleasesSlotEvenWhenEndFails`, `TestEndActiveStreamPersistenceSurvivesCancelledCallerContext`, `TestStopStreamRunsDeleteEndClearInOrder`, `TestEndActiveStreamByIngressEndsStream`, `TestLeaveByBroadcasterDelegatesToStreamEnder`, `TestCloseRoomDelegatesToStreamEnder` (service suite).
- The ingress participant identity is always `livekit.StreamIdentityPrefix + room_id` (`stream:<room_id>`); the server and the SPA derive it from the constants `livekit.StreamIdentityPrefix` (Go) and `STREAM_IDENTITY_PREFIX` (TS) rather than inline literals; the ingress name is `stream-<room_id>` and its participant name is `Stream`.
- Ingress is created with `IngressInput_WHIP_INPUT` and `BypassTranscoding: true`.
- A new stream session starts in state `starting`; ending it sets `ended_at` and state `stopped`.
- The slot is freed on stop, on broadcaster leave, on room close and on the `ingress_ended` webhook — `TestLeaveByBroadcasterEndsStreamAndClearsSlot` (service suite) covers the leave path, `TestCloseRoomDelegatesToStreamEnder` the close path, and `TestEndActiveStreamByIngressEndsStream` the webhook path; the webhook path performs no outbound LiveKit call before returning.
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
- Additional termination triggers belong beside the existing four (`StopStream`, `LeaveRoom`, `CloseRoom` and the LiveKit webhook) and must invoke `StreamService.EndActiveStream` (or `EndActiveStreamByIngress` when only an ingress id is known).
- New client stream states extend `StreamState` in `web/src/types/index.ts` and the `useLiveKitRoom` transition logic.

## Related Specs

- [Stream States](stream-states.md) — client and server state machines
- [HTTP API](../../contracts/http-api.md) — stream start/stop endpoints
- [LiveKit Contract](../../contracts/livekit.md) — ingress creation, identity, webhook
- [Persistence](../../contracts/persistence.md) — `stream_sessions` schema
- [ADR-002](../../decisions/002-livekit-whip-ingress.md), [ADR-005](../../decisions/005-external-obs-whip-capture.md)
