# Streaming

## Purpose

The Streaming domain enforces the single stream slot per room and drives the lifecycle of the WHIP ingress: starting a stream (returning WHIP credentials for OBS), stopping it, and cleaning up when the broadcaster leaves or the ingress ends.

## Key Files

- `server/internal/service/delegation.go` — permissions, transitions and retirement retries
- `server/internal/repository/sqlite/broadcast.go` — serialized assignment changes and pending stops
- `server/cmd/server/delegation_test.go` — HTTP, SQLite, races and lifecycle tests
- `web/src/hooks/useDelegation.ts` — synchronized personal controls
- `web/src/components/Delegation.tsx` — offers, response and revoke
- `server/internal/service/stream.go` — `StartWithVersion`, `StopStream`, `EndActiveStream`, `EndActiveStreamByIngress`
- `server/internal/livekit/ingress.go` — `CreateWHIPIngress`, `DeleteIngress` and room-scoped `RetireRoomIngress`
- `server/internal/api/handlers/stream.go` — start/stop handlers
- `server/internal/domain/stream.go` — `StreamSession` entity
- `server/internal/repository/sqlite/streams.go` — stream session SQL
- `server/internal/service/room.go` — `LeaveRoom` and `CloseRoom` end the active stream through `StreamEnder`
- `server/cmd/server/main.go` — `livekitWebhook` (`ingress_ended` cleanup through `StreamService.EndActiveStreamByIngress`)
- `web/src/hooks/useLiveKitRoom.ts` — detects `stream:<room_id>` participant and tracks
- `web/src/components/BroadcastControls.tsx` — start/stop UI and WHIP credentials
- `web/src/hooks/useStreamActions.ts` — `startStream`, `stopStream` and `checkStream`
- `web/src/hooks/useSessionActions.ts` — leave handling
- `web/src/stores/streamStore.ts` — client stream state

## Core Types

- `domain.StreamSession` — `server/internal/domain/stream.go`.
- `service.StartStreamResult` — the start endpoint payload (`server/internal/service/stream.go`); its `whip_url`/`whip_bearer_token` are the `WhipInfo` fields in `web/src/types/index.ts`.
- `service.IngressManager` — `CreateWHIPIngress`, `DeleteIngress` and `RetireRoomIngress`. The LiveKit adapter implements this service interface.
- `service.StreamEnder` — narrow interface (`EndActiveStream`) defined by `RoomService` for broadcaster-leave cleanup; satisfied by `*StreamService` (`server/internal/service/room.go`).
- `main.streamTerminator` — narrow interface (`EndActiveStreamByIngress`) the webhook handler depends on; satisfied by `*StreamService` (`server/cmd/server/main.go`).
- `StreamState` — the client state union in `web/src/types/index.ts`.
- `livekit.StreamIdentityPrefix` — the `stream:` prefix of the ingress participant identity (`server/internal/livekit/ingress.go`), used by ingress creation and the webhook filter in `server/cmd/server/main.go`.
- `STREAM_IDENTITY_PREFIX` — the client mirror of `livekit.StreamIdentityPrefix` in `web/src/types/index.ts`, used by `useLiveKitRoom` stream-participant detection.

## Flow

### Delegation decision and acceptance matrix (UX-D02)

The room role stays `owner` or `member`. A single room-scoped assignment controls the OBS source. An offer requires a free slot and an active member of this room. Use the public participant label for selection and the private session for authorization. Compare the assignment version on mutations and delegated starts. Check membership and authority again when claiming the slot and after provisioning.

| Scenario | Owner | Selected member | Other guest | Expected server outcome |
| --- | --- | --- | --- | --- |
| Owner control, free slot | Offer or prepare | No start | No start | At most one wins |
| Pending | Cancel | Accept or decline | Observe | No start or replacement |
| Declined or cancelled | Prepare again | No rights | No rights | Stale acceptance fails |
| Accepted | Revoke | Prepare, stop or restart | Observe | Only the current broadcaster receives the new WHIP data |
| Delegate preparing or live | Revoke with stop | No second start | No start | No offer or second ingress |
| Stop or OBS ends | Assignment persists | Can prepare again | Observe | Delete old ingress before releasing the slot |
| Revoke during setup or live | Wait for cleanup | Lose authority immediately | Keep voice | No key from a revoked setup, reject previous grant, retry failed deletion |
| Transport outage | Same rights on recovery | Resync before controls or credentials | Keep membership | No implicit exit, offline revocation wins |
| Explicit exit of either party, delegate kicked | Assignment cancelled | Rejoin does not restore grant | Unrelated exit has no effect | Stop delegated source even on rapid rejoin |
| Room closed or expired | No new actions | No new actions | No new actions | Closure cancels the assignment. Expiry blocks use. Both queue any remaining source for retirement. |
| Cinema | Control phases, requests, polls and finish | Source only, ordinary guest responses | Guest responses | Finishing retires the active source and revokes any delegation to stop the broadcast |

Moderation and room close remain owner-only. Creating a room still requires an admin token. No room role, API credentials or LiveKit grants transfer with OBS. A copy already in OBS or on the clipboard cannot be erased remotely. Delete the ingress on every termination, including the end webhook. Keep the slot blocked until deletion succeeds or LiveKit confirms absence.

```
Start:
  Browser "Set up OBS" -> "Prepare broadcast" (authorized broadcaster)
    -> POST /api/v1/rooms/{id}/stream/start {participant_session_id, version}
    -> StartWithVersion: verify OBS authority, version, room lifetime and slot. The version is mandatory for a delegate.
    -> atomic claim checks active membership, slot, room, authority and version and records provisioning
    -> create WHIP ingress (room=room_id, identity=stream:<room_id>, BypassTranscoding=true)
    -> Finalize provisioning row in stream_sessions(state='starting', ingress_id, ingress_participant_identity)
    -> recheck before returning secrets, abort and retire if uncertain
    <- {stream_session_id, whip_url, whip_bearer_token, ingress_id, ingress_participant_identity}
    -> UI shows WHIP URL and a masked, separately copyable bearer token for manual OBS configuration (state AWAITING_STREAM)
    -> OBS publishes to WHIP -> ingress joins LiveKit as stream:<room_id> -> state LIVE

Stop:
  Browser "Cancel preparation" or "Stop broadcast" (broadcaster)
    -> POST .../stream/stop {participant_session_id, stream_session_id}
    -> require stream.participant_session_id == requester, else ErrNotBroadcaster
    -> require stream.room_id == path room, else ErrStreamNotActive
    -> require open unexpired room, current OBS authority and active session
    -> reject provisioning or recovering, ended row or mismatched slot
    -> StreamService.EndActiveStream(stream):
         -> DeleteIngress(ingress_id), reserve slot and retry on failure
         -> on a detached bounded context (context.WithoutCancel + timeout):
              -> stream_sessions: ended_at=now, state='stopped'
              -> ClearActiveStream(room_id, stream_session_id): rooms.active_stream_session_id = NULL (only if still held by this stream; always attempted, even when End fails)

Automatic cleanup (same termination sequence):
  Owner or delegate exits -> LeaveRoom -> invalidate assignment and retire current source
  Owner closes the room   -> CloseRoom -> StreamEnder.EndActiveStream (failures logged, close continues)
  Ingress ends (webhook)  -> EndActiveStreamByIngress -> full retirement sequence
  Ingress disappears locally -> LIVE or AWAITING_STREAM becomes FAILED. No server slot write.
```

The response uses `WHIP_BASE_URL` when set, otherwise the Ingress URL. When creation fails, the server may lack an Ingress ID. It lists the room’s resources and retires only matching WHIP sources (room, `stream-<room_id>` name and `stream:<room_id>` identity). If that check fails, mark the row `recovering`. When finalization fails with a known ID, try deletion and record `stopping` if deletion fails. Keep the reservation until retirement succeeds. See the [state machine](stream-states.md).

Closing the OBS dialog preserves the reservation. Starting the source remains a manual action in OBS. Source presence, local playback, recovery and diagnostics are detailed in [Stream States](stream-states.md).

## Invariants

- At most one stream session is active per room, represented by `rooms.active_stream_session_id` (non-null means occupied). The slot is claimed atomically by `RoomRepository.ClaimActiveStream` (`UPDATE ... WHERE active_stream_session_id IS NULL`; zero rows -> `ErrStreamSlotOccupied`) and released only by the owning stream id via `RoomRepository.ClearActiveStream` (`UPDATE ... WHERE active_stream_session_id = ?`), so a stale cleanup never releases a newer stream's slot — `TestStartStreamRejectsOccupiedSlot`, `TestStartStreamConcurrentSingleWinner` (service suite), `TestClaimActiveStreamIsExclusive`, `TestClearActiveStreamOnlyReleasesOwningStream` (sqlite suite).
- The initial claim and `provisioning` insert commit together. Compensation runs on detached, bounded contexts. See `TestStartStreamIngressFailureReleasesSlotOnDetachedContext`, `TestStartStreamStreamRowFailureDeletesIngressAndReleasesSlot`, `TestStartStreamRowFailureCompensatesOnDetachedContext` and `TestInterruptedBroadcast`.
- Only the current authorized broadcaster may prepare OBS. `TestDelegation` covers pending, accepted, stale and revoked rights, including a revoke during setup.
- Only the stream's broadcaster (`stream_sessions.participant_session_id`) may stop it; otherwise `ErrNotBroadcaster`, and the stream session must belong to the path room or `ErrStreamNotActive` — `TestStopStreamRequiresBroadcaster`, `TestStopStreamRejectsForeignRoom` (service suite).
- Stopping ends the session and frees the slot — `TestStopStreamEndsSessionAndFreesSlot` (service suite).
- `StreamService.EndActiveStream` retires the Ingress before ending the row and conditionally releasing the slot. This includes `ingress_ended` because a WHIP key can outlive a publication. LiveKit success or typed NotFound confirms retirement. On failure retain the slot, record `stopping` and retry. Detached bounded calls survive caller cancellation.
- The ingress participant identity is always `livekit.StreamIdentityPrefix + room_id` (`stream:<room_id>`); the server and the SPA derive it from the constants `livekit.StreamIdentityPrefix` (Go) and `STREAM_IDENTITY_PREFIX` (TS) rather than inline literals; the ingress name is `stream-<room_id>` and its participant name is `Stream`.
- Ingress is created with `IngressInput_WHIP_INPUT` and `BypassTranscoding: true`.
- Claim creates `provisioning`. Finalization records `starting`. The server does not infer a live signal from either state. `End` records `ended_at` and `stopped`.
- A late cleanup is conditional on stream ID. `TestEndActiveStreamRetainsSlotWhenIngressDeleteFails` and `TestDelegation/retry` cover the deletion barrier.
- An otherwise authorized start with a current version and an occupied slot returns `409 STREAM_SLOT_OCCUPIED`.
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

- Extend `domain.StreamSession` and migrations for new stream metadata. Keep WHIP as the only ingest protocol under the [product scope](../../architecture/product-scope.md).
- Additional termination triggers must use `StreamService.EndActiveStream` and preserve conditional release.
- New client stream states extend `StreamState` in `web/src/types/index.ts` and the `useLiveKitRoom` transition logic.

## Related Specs

- [Stream States](stream-states.md) — client and server state machines
- [HTTP API](../../contracts/http-api.md) — stream start/stop endpoints
- [LiveKit Contract](../../contracts/livekit.md) — ingress creation, identity, webhook
- [Persistence](../../contracts/persistence.md) — `stream_sessions` schema
- [ADR-002](../../decisions/002-livekit-whip-ingress.md), [ADR-005](../../decisions/005-external-obs-whip-capture.md)
