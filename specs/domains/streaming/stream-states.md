# Stream States

## Role

Defines the client-side stream state machine and the server-side stream session states, including how viewer clients and broadcaster clients observe transitions.

## Key Files

- `web/src/stores/streamStore.ts` — slot, source and playback state
- `web/src/components/VideoPanel.tsx` — local playback and picture-in-picture
- `web/src/components/RoomDeck.tsx` — fullscreen, sidebar and notifications
- `web/src/components/StatusBar.tsx` — diagnostics and manual preview
- `web/src/utils/diagnostics.ts` — measurements and report allowlist
- `web/src/hooks/useStreamActions.ts` — transitions around start/stop API calls
- `web/src/hooks/useLiveKitRoom.ts` — transitions driven by LiveKit participant/track events
- `server/internal/service/stream.go` — provisioning, finalization and retirement
- `server/internal/repository/sqlite/rooms.go` — slot claim and conditional release
- `server/internal/repository/sqlite/broadcast.go` — recovery and pending stops
- `server/internal/service/delegation.go` — authority and cleanup worker
- `web/src/hooks/useDelegation.ts` — reconcile local controls and slot occupancy
- `server/internal/repository/sqlite/streams.go` — `End` sets state `stopped`
- `server/internal/domain/stream.go` — `StreamSession.State`

## Behavior

### Client stream state machine

The server reservation, LiveKit source and local playback have independent lifetimes.

| Event | Result |
| --- | --- |
| Broadcaster prepares an empty slot | `PROVISIONING` locks out duplicate starts. On failure enter `FAILED` and reconcile permissions and occupancy before preparing again. |
| Start succeeds | Persist the session and WHIP settings together. Enter `AWAITING_STREAM` unless the source already arrived. |
| Join, restore or automatic rejoin | `restoreSlot` treats `starting` and `active` as `AWAITING_STREAM`. Clear absent or ended sessions. Only restore WHIP settings for the authorized broadcaster and matching stream. |
| Ingress present on connect, reconnect or track subscription | Record its join time. Enter `LIVE` from `IDLE`, `AWAITING_STREAM` or `FAILED`. Preserve in-flight API transitions. |
| Ingress leaves | Clear local tracks and timing. Move `LIVE` or `AWAITING_STREAM` to `FAILED`. A replacement source can recover directly. |
| Broadcaster cancels setup or stops | Enter `STOPPING`. Clear the reservation on `stopped: true` or verified free slot. An unconfirmed stop preserves the session for status check and retry. |
| Explicit leave | The owner or a verified delegate with a local slot attempts stop before leave. LeaveRoom handles both sides of delegation. Disconnect voice and drop local OBS data immediately. Persist the exit intent and retry only leave after temporary failures or reload. Warn the user to stop OBS until exit is confirmed. |

`LIVE` describes source presence. The player independently checks reception policy, pause, browser audio rejection, tracks and video playback. Losing a track can leave only video or audio. Waiting time starts at local reservation observation. Broadcast duration uses the current ingress join time, falling back to local observation. The room expiry warning starts 15 minutes before `expires_at`.

Playing and disabled preview skip both broadcast tracks. An explicit temporary broadcaster check requests video only. Closing the check restores the previous reception policy. Pausing detaches video and silences broadcast sound until resuming live. Picture-in-picture uses the same video element and exits on detach. Microphones and chat remain independent.

### Local diagnostics

Only the open dialog samples an available incoming track once per second, preferring broadcast video, then audio, then voice. Candidate-pair RTT is the media server round trip. Loss uses cumulative received and lost packets. Incoming video kbit/s uses two byte counters on the same track. Unavailable measurements render as “No data” and become JSON `null`. A manual preview freezes a projection of `time`, `category`, `rttMs`, `lossPercent`, `width`, `height`, `fps`, `kbps` and `dropped`. Copy requires a separate click. Raw reports, identifiers, text, endpoints and secrets are excluded. There is no upload.

### Server stream session states

```
claim + insert -> provisioning -> starting -> stopped (ended_at set)
                       |             |
                       |             +-> stopping -> stopped
                       +-> recovering -> stopped
                       +-> stopping -> stopped (known Ingress, failed finalization)
                       +-> stopped (successful compensation)
```

- `StartWithVersion` records `provisioning` with the claim before creating an Ingress and finalizing the row as `starting`. Missing or inconclusive membership, slot or authorization checks during setup abort delivery of the credentials. See `TestStartStreamFailsClosedWhenBroadcasterCheckFails`.
- `StreamService.EndActiveStream` retires the Ingress before ending the row and conditionally releasing the slot. This includes `ingress_ended` because a WHIP key can outlive a publication. LiveKit success or typed NotFound confirms retirement. On failure retain the slot, record `stopping` and retry. Detached bounded calls survive caller cancellation.
- `GetActiveByRoom` and `GetByIngressID` use `ended_at IS NULL`. Slot occupancy uses `rooms.active_stream_session_id`. An ended row can still hold the slot after a failed clear. The worker retries conditional release. `active` is accepted by the client for compatibility. LiveKit drives `LIVE`.
- Join can include a reservation. Rejoin returns `active_stream` only to its authorized broadcaster. Reconcile with `stream/delegation` on reconnect. A viewer can keep playing even as OBS control changes.

## Error Handling

- Preflight checks authority, version, status, expiry and occupancy. A stale version yields `409 BROADCAST_CHANGED`. When the conditional slot claim loses a race, the failure is classified by re-reading the room and participant rather than always reported as an occupied slot: a closed room yields `410 ROOM_UNAVAILABLE`, an expired room `410 ROOM_EXPIRED`, a departed, kicked or foreign participant `403 NOT_OWNER`, a stale version or lost broadcast control `409 BROADCAST_CHANGED`, and `409 STREAM_SLOT_OCCUPIED` only when the slot is genuinely occupied or the room cannot be re-read. Room state and membership are checked before the version because the `broadcast_close` and `broadcast_exit` triggers bump `broadcast_version` in the same commit as a close, an owner or delegate leave and a kick; checking the version first would mask all of those races. See `TestStartStreamClassifiesLostClaim`. Creation or finalization failure yields `500 START_STREAM_FAILED`. A failed membership, slot or authorization recheck after finalization yields `409 BROADCASTER_GONE` and initiates retirement without returning credentials. See [HTTP errors](../../contracts/http-api.md) and `TestStartStreamAbortsWhenBroadcasterLeftDuringStart`.
- On a stop failure the broadcaster may retry or check `GET /api/v1/rooms/{room_id}`. The client also checks three seconds after source loss. Until the first verified delegation snapshot, viewers with a join reservation check every 15 seconds because a cancelled reservation can produce no LiveKit event. Ignore stale results after a change of room, session, state or source.
- Source loss alone does not release a reservation. The end webhook, stop, revoke, exit, kick, room closure, expiry or film finish can initiate cleanup.
- If recording a cleanup failure also fails, the interrupted preparation is queued for recovery immediately and the slot stays claimed; a slot whose recovery write fails too can still remain in `provisioning`, and startup recovery converts it to `recovering` before the worker retries. The claim and its `provisioning` row commit in one transaction, so an interrupted preparation already has a row to mark; when a claim has no row (a legacy claim recorded before slot and row were written together, or a row removed outside the service), a `recovering` row is created for it so the worker can reconcile it without a restart. The worker also ends a `recovering` row whose slot was already released, retiring no Ingress because a newer broadcast may own the room by then. See `TestRetryStopEndsRecoveringRowWhoseSlotWasReleased`, `TestPendingStopsIncludesRecoveringRowWhoseSlotWasReleased` and `TestStartStreamIngressFailureReleasesSlotWhenEndFails`.

Viewer snapshots use `occupied` even without a stream ID. Occupancy without a signal means waiting. On reload, Stream restores the last confirmed Playing or Watching choice for the [same session](../../contracts/web-server.md). Without a valid saved choice, guests without an authorized source start in Playing and owners and returning broadcasters start in Watching. Owners and returning broadcasters start with broadcast audio muted in either view. Cinema always uses Watching.

## Invariants

- `PROVISIONING` and `STOPPING` are transient states that only the local broadcaster client enters.
- Observers can wait for a reservation, lose the source and recover. The client can clear an obsolete reservation without a start or stop request.
- The server is authoritative for slot occupancy (`rooms.active_stream_session_id`); the client state is a projection — slot release on stop enforced by `TestStopStreamEndsSessionAndFreesSlot`, on broadcaster leave by `TestLeaveByBroadcasterEndsStreamAndClearsSlot` (service suite).
- An interrupted preparation or missing legacy row enters `recovering` on startup. `EndActiveStream` skips `provisioning` and `recovering`. The start path handles in-flight provisioning. The worker checks a recovering slot against the current room reservation before room-scoped Ingress retirement. A failed check keeps the slot reserved. `RetryStops` runs immediately and every ten seconds. Closed-room reconciliation also checks for orphan streams. See `TestInterruptedBroadcast` and `TestReconcileClosedRoomsEndsOrphanStream`.

## Related Specs

- [Streaming](README.md) — lifecycle and invariants
- [LiveKit Contract](../../contracts/livekit.md) — the `stream:<room_id>` participant signal
- [HTTP API](../../contracts/http-api.md) — stream start/stop endpoints
