# Stream States

## Role

Defines the client-side stream state machine and the server-side stream session states, including how viewer clients and broadcaster clients observe transitions.

## Key Files

- `web/src/stores/streamStore.ts` — `State` + `StreamState` store
- `web/src/hooks/useStreamActions.ts` — transitions around start/stop API calls
- `web/src/hooks/useLiveKitRoom.ts` — transitions driven by LiveKit participant/track events
- `server/internal/service/stream.go` — creates session in `starting`
- `server/internal/repository/sqlite/streams.go` — `End` sets state `stopped`
- `server/internal/domain/stream.go` — `StreamSession.State`

## Behavior

### Client stream state machine

```
                click "Start Stream"
      IDLE ───────────────────────────► PROVISIONING
       ▲                                    │
       │                           WHIP credentials received
       │                                    ▼
       │                             AWAITING_STREAM ◄──┐
       │                                    │            │
       │             stream:<room_id> participant        │ (observer starts IDLE->LIVE)
       │                    appears in room             │
       │                                    ▼            │
       │                                  LIVE ──────────┘ (viewer who joined while LIVE)
       │                                    │
       │                       click "Stop Stream"
       │                                    ▼
       └──────────────────────────── STOPPING

  Error transitions:  PROVISIONING -> FAILED
                      AWAITING_STREAM -> FAILED
                      LIVE -> FAILED
  From FAILED: "Try Again" -> PROVISIONING (retries the start call); reset() -> IDLE
```

Transition triggers:

| From | To | Trigger |
| --- | --- | --- |
| `IDLE` | `PROVISIONING` | `useStreamActions.handleStartStream` sets it before the API call |
| `PROVISIONING` | `AWAITING_STREAM` | `startStream` returned WHIP info; stored via `setStreamStartInfo` |
| `PROVISIONING` | `FAILED` | `startStream` threw (error stored in `streamStore.error`) |
| `AWAITING_STREAM` | `LIVE` | `useLiveKitRoom`: `stream:` participant connected or already present |
| `IDLE` | `LIVE` | viewer: `stream:` participant present while `IDLE` |
| `LIVE` | `STOPPING` | `handleStopStream` before calling the API; the broadcaster's `useSessionActions.handleLeave` sets it before `stopStream` |
| `LIVE` | `FAILED` | `stream:` participant disconnected while not `STOPPING` |
| `AWAITING_STREAM` | `FAILED` | `stream:` participant disconnected while not `STOPPING` |
| `STOPPING` | `IDLE` | `streamStore.reset()` after stop/leave |
| `FAILED` | `PROVISIONING` | "Try Again" — `handleStartStream` sets `PROVISIONING` and calls the API |
| `FAILED` | `IDLE` | `reset()` (`resetStream` on leave) |

### Server stream session states

```
stream_sessions.state: "starting"  --End()-->  "stopped"
                                            (also sets ended_at)
```

- `StartStream` claims the room slot (`ClaimActiveStream`) before creating the ingress, then inserts `state = 'starting'` with `ingress_id` and `ingress_participant_identity = stream:<room_id>`.
- `End` (called by Stop, broadcaster Leave, and webhook) sets `ended_at = now` and `state = 'stopped'` — the stop path is enforced by `TestStopStreamEndsSessionAndFreesSlot` (service suite); on the webhook path no outbound `DeleteIngress` is issued (the ingress already ended) and the persistence steps run on a detached bounded context.
- Active-stream detection is by `ended_at IS NULL` (repository `GetActiveByRoom`, `GetByIngressID`).
- On join/rejoin the server returns `active_stream {stream_session_id, state}`; the client maps `starting|active` to `LIVE`, otherwise `IDLE`.

## Error Handling

- Start failures set `streamStore.error` and state `FAILED`; server error codes include `409 STREAM_SLOT_OCCUPIED`, `403 NOT_OWNER`, `404 ROOM_NOT_FOUND`, `500 START_STREAM_FAILED` — the two authorization/slot guards are enforced by `TestStartStreamRequiresOwner`, `TestStartStreamRejectsOccupiedSlot`, `TestStartStreamRequiresExistingRoom` (service suite). A lost concurrent slot race maps to `ErrStreamSlotOccupied` (`409 STREAM_SLOT_OCCUPIED`) — `TestStartStreamConcurrentSingleWinner` (service suite) — and an ingress creation failure releases the claimed slot on a detached bounded context — `TestStartStreamIngressFailureReleasesSlot`, `TestStartStreamIngressFailureReleasesSlotOnDetachedContext` (service suite).
- Stop failures are logged client-side; `resetStream()` still returns UI to `IDLE`.
- If the ingress participant disappears while the stream was `LIVE`/`AWAITING_STREAM` and state is not `STOPPING`, the client enters `FAILED`; the server slot is reclaimed by the webhook or by the broadcaster leaving.
- Client `stream_state` restoration is derived from the server `active_stream.state` on rejoin.

## Invariants

- `PROVISIONING` and `STOPPING` are transient states that only the local broadcaster client enters.
- `FAILED` is cleared only by a new start attempt ("Try Again" → `PROVISIONING`) or by `reset()` → `IDLE`.
- `streamStore.error` survives every transition except `IDLE` and `PROVISIONING`, which clear it.
- Viewers never enter `PROVISIONING`/`STOPPING`; they move `IDLE <-> LIVE <-> FAILED`. On explicit leave, only the owner (broadcaster) sets `STOPPING` and calls `stopStream` before `leaveRoom`; viewers only call `leaveRoom`.
- The server is authoritative for slot occupancy (`rooms.active_stream_session_id`); the client state is a projection — slot release on stop enforced by `TestStopStreamEndsSessionAndFreesSlot`, on broadcaster leave by `TestLeaveByBroadcasterEndsStreamAndClearsSlot` (service suite).
- A stream session row is created only after the slot is claimed and the ingress exists; the slot is released if ingress creation fails, and the ingress is deleted and the slot released if the row insert fails. Both compensations run on a detached bounded context so a cancelled request cannot leak the slot.

## Related Specs

- [Streaming](README.md) — lifecycle and invariants
- [LiveKit Contract](../../contracts/livekit.md) — the `stream:<room_id>` participant signal
- [HTTP API](../../contracts/http-api.md) — stream start/stop endpoints
