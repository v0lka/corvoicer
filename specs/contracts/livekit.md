# Contract: Corvoicer <-> LiveKit

## Boundary Rule

The Control API talks to LiveKit only through the Go SDK (`github.com/livekit/server-sdk-go/v2` and `github.com/livekit/protocol`) using `LIVEKIT_API_KEY`/`LIVEKIT_API_SECRET`; browsers talk to LiveKit only through `livekit-client` using a short-lived JWT minted by the Control API. Both sides depend on fixed naming conventions (room name, participant identity, metadata JSON, track sources); neither may invent alternatives.

## Interfaces

| Interface | Package / file | Consumed By | Purpose |
| --- | --- | --- | --- |
| `TokenService.GenerateToken` | `server/internal/livekit/tokens.go` | room join/create/rejoin handlers | Mint a 1-hour LiveKit JWT (`VideoGrant{RoomJoin, Room}`) |
| `TokenService.GetURL` | `server/internal/livekit/tokens.go` | handlers | Return `livekit_url` |
| `IngressService.CreateWHIPIngress` | `server/internal/livekit/ingress.go` | `StreamService.StartWithVersion` | Create WHIP Ingress with `BypassTranscoding` |
| `IngressService.DeleteIngress` | `server/internal/livekit/ingress.go` | `StreamService` | Retire a known Ingress and old WHIP key |
| `IngressService.RetireRoomIngress` | `server/internal/livekit/ingress.go` | `StreamService` | Reconcile an interrupted claim with no known Ingress ID |
| `StreamService.EndActiveStreamByIngress` | `server/internal/service/stream.go` | `main.livekitWebhook` (via `streamTerminator`) | Resolve the stream by ingress id and run the full retirement sequence |
| `RoomServiceClient.MuteParticipantTrack` | `server/internal/livekit/roomservice.go` | `RoomService.MuteParticipant` | Mute any published microphone without forcing remote unmute |
| `RoomServiceClient.UpdateParticipantMetadata` | `server/internal/livekit/roomservice.go` | `RoomService.MuteParticipant` | Mirror `muted_by_owner` |
| `RoomServiceClient.RemoveParticipant` | `server/internal/livekit/roomservice.go` | `RoomService.CloseRoom`, `RoomService.KickParticipant` | Disconnect a participant (room close, kick); lists participants first — a missing identity is a nil error, so removal is idempotent |
| `RoomServiceClient.ListRooms` | `server/internal/livekit/roomservice.go` | `main.healthReady` (readiness probe, via `lkChecker`) | LiveKit Server API reachability check (empty room-list request, error-only return) |
| `DefaultCallTimeout` | `server/internal/livekit/ingress.go` | `IngressService`, `RoomServiceClient` | Bound every outbound LiveKit SDK call (`10s`) |
| `StreamIdentityPrefix` | `server/internal/livekit/ingress.go` | `IngressService.CreateWHIPIngress`, `main.livekitWebhook` | Prefix of the stream ingress participant identity (`"stream:"`) |
| `STREAM_IDENTITY_PREFIX` | `web/src/types/index.ts` | `useLiveKitRoom` | Client mirror of `StreamIdentityPrefix` (`'stream:'`) |
| `webhook.ReceiveWebhookEvent` | `server/cmd/server/main.go` | LiveKit Server | Verify and decode `ingress_ended` |
| `livekit-client` Room API | `web/src/hooks/useLiveKitRoom.ts`, `web/src/hooks/useChat.ts`, `web/src/hooks/useVoiceChat.ts` | SPA | Connect, subscribe tracks, send chat, mic control |
| `api.rejoinRoom` | `web/src/services/api.ts` | `useSessionActions.handleAutoRejoin`, `useSessionActions.handleRemoved`, `useSessionRestore` | Request a fresh LiveKit JWT for an existing participant session (`POST /api/v1/rooms/rejoin`); used on mount, for auto-rejoin after an unrecoverable disconnect, and as the one-shot diagnostic that classifies a server-side removal for the landing notice |


### Naming and Data Conventions

| Concept | Value |
| --- | --- |
| LiveKit room name | Corvoicer `room_id` (UUID) |
| Participant identity | `public_id` (independent opaque label prefixed with `p_`) |
| Participant name | `display_name` |
| Stream ingress identity | `StreamIdentityPrefix + room_id` = `stream:<room_id>` (client matches `STREAM_IDENTITY_PREFIX`) |
| Stream ingress name | `stream-<room_id>` |
| Stream ingress participant name | `Stream` |
| Ingress input | `IngressInput_WHIP_INPUT` |
| Ingress transcoding | `BypassTranscoding: true` (`enable_transcoding: false` in `deploy/config/ingress.yaml`) |
| Participant metadata | Optional JSON `{"muted_by_owner": <bool>}`. A restricted session gets `true` in its JWT. |
| Stream track sources | Video/Audio from identity `stream:*` |
| Voice track source | `Track.Source.Microphone` from `public_id` identities |

## Initialization

- `server/cmd/server/main.go` builds `lk.NewTokenService(key, secret, host)`, `lk.NewIngressService(host, key, secret)` and `lk.NewRoomServiceClient(host, key, secret)` from `LIVEKIT_HOST`, `LIVEKIT_API_KEY`, `LIVEKIT_API_SECRET`. Both adapters start with `timeout = DefaultCallTimeout` (`10s`); tests construct them with an injected fake client and a short timeout (`newIngressServiceWithTimeout`, `newRoomServiceClientWithClientAndTimeout`).
- When Ingress creation has an unknown outcome, the start path or recovery worker uses `ListIngress` filtered by room and removes only matching Corvoicer WHIP sources (room, name and participant identity). A failed lookup or deletion keeps the slot reserved.
- The webhook verifies signatures with `auth.NewSimpleKeyProvider(cfg.LiveKitAPIKey, cfg.LiveKitAPISecret)`. It passes the Ingress ID to `streamTerminator.EndActiveStreamByIngress` for retirement and persistence.
- The browser connects with `autoSubscribe: false`. On connect, track publication, view change and reconnect, request microphones. Watching also requests both `stream:` tracks unless preview is disabled. A temporary broadcaster check in Playing or with preview disabled requests only video alongside microphones. Local view never grants any additional rights.
- Browser connection: `useLiveKitRoom` connects to `wss://<host>/livekit` when the page is `https:`, otherwise to the server-provided `livekit_url`, using the `livekit_token` returned by create/join/rejoin.
- `useLiveKitRoom` takes two disconnect callbacks from the session layer: `onRemoved` (server-side removal — `PARTICIPANT_REMOVED` / `ROOM_CLOSED`) and `onUnrecoverableDisconnect` (any other reason except `CLIENT_INITIATED` and `DUPLICATE_IDENTITY`, an absent reason included). Both are held in refs because the `Room` event handlers are registered once per `connect()`.
- `livekit-client` `Room` is configured with `audioCaptureDefaults {noiseSuppression, echoCancellation, autoGainControl:true}`, `adaptiveStream: true`, `dynacast: true`.

## Data Flow Across Boundary

### Control API -> LiveKit (server side)

- Join/create/rejoin: JWT `SetIdentity(public_id)`, `SetName(displayName)`, `SetValidFor(time.Hour)`, `VideoGrant{RoomJoin:true, Room:roomID}`.
- Stream start: `CreateIngressRequest{InputType: WHIP_INPUT, Name:"stream-<room>", RoomName: roomID, ParticipantIdentity:StreamIdentityPrefix+roomID, ParticipantName:"Stream", BypassTranscoding:true}` -> `{IngressId, StreamKey, Url}`; returned to the browser as `whip_bearer_token` and `whip_url` (or `WHIP_BASE_URL`).
- Mute: `ListParticipants` -> find identity -> on restriction mute an existing `MICROPHONE` via `MutePublishedTrack` -> `UpdateParticipant(metadata JSON)` even for a text-only participant. Lifting a restriction leaves the microphone off. Rejoin JWTs include `{"muted_by_owner":true}` while restricted. Grants are unchanged.
- For signed `ingress_ended` events with a `stream:` identity, resolve the still active stream by Ingress ID, retire that Ingress and clear only the matching slot. No new LiveKit permissions or data events are required for delegation.

### LiveKit -> Browser (client side)

| Event | Effect in SPA |
| --- | --- |
| `TrackSubscribed` (identity `stream:*`) | video -> `streamTrack`, audio -> `streamAudioTrack` |
| `TrackSubscribed` (mic, non-stream) | attach remote audio element for voice |
| `ParticipantConnected` (`stream:*`) | record source presence and recover `IDLE`, `AWAITING_STREAM` or `FAILED` to `LIVE` |
| `ParticipantDisconnected` (`stream:*`) | if state is `LIVE`/`AWAITING_STREAM` and not `STOPPING`, set `FAILED` |
| Text streams | `corvoicer.chat.v2` delivers live messages. `corvoicer.chat.signal.v1` carries typing or sync hints. |
| `DataReceived` | Cinema clients validate and display short-lived film reactions. |
| `ChatMessage` | Legacy inbound text only. Skip own identity. |
| `ParticipantMetadataChanged` | parse `muted_by_owner`, update participant store, force mic off and cancel speech from the muted author |
| `TrackMuted` / `TrackUnmuted` | refresh microphone state or remove/restore the corresponding received ingress track |
| `ActiveSpeakersChanged` | update speaking indicators |
| `Reconnecting` / `Reconnected` | set/clear `reconnecting` in room store |
| `Disconnected` | clear tracks, participants and the `reconnecting` flag, then route by reason — see "Reconnect and token expiry" below |

### Reconnect and token expiry

**Experiment (D-04 follow-up).** `livekit-server` 1.14.1 + `livekit-client` 2.17.2, local Redis + LiveKit (`deploy/config/livekit.yaml`), a headless-Chrome page connecting with an 8-second JWT (`devkey`) and logging every `RoomEvent`; the reconnect was forced by restarting `livekit-server`.

| Scenario | Observed behaviour |
| --- | --- |
| JWT TTL 8 s, token expired while connected, `livekit-server` restarted at t+9 s | `SignalReconnecting` (t+12.0 s) -> `Reconnecting` (t+20.2 s) -> `Reconnected` (t+22.2 s): the reconnect **succeeds** after the original JWT expired. `livekit-server` pushes a refreshed token (`refresh_token` signal response, ~10 min TTL — the reconnect session log shows `TokenExpiresAt` = connect time + 10 min) and `livekit-client` stores it (`onTokenRefresh` -> engine token) for reconnects. |
| Valid token (120 s), `livekit-server` restarted at t+2.8 s and back at t+8.9 s | `SignalReconnecting` -> `Reconnecting` (t+16.2 s) -> `Reconnected` (t+18.2 s) — control run. |
| `livekit-server` killed and kept down | `SignalReconnecting` (t+5.8 s) -> `Reconnecting` (t+23.5 s) -> `SignalReconnecting` (t+30.1 s) -> `Disconnected` with **no reason argument** (t+53.0 s, ~47 s after the outage began): the default reconnect policy (10 attempts, delays 0/300 ms/1.2 s/2.7 s/4.8 s then 5 s) is exhausted and the client gives up. |
| Reconnect rejected by the server (401/`NotAllowed`, e.g. the refreshed token also expired while disconnected) | `livekit-client` throws `UnexpectedConnectionState("could not reconnect, token might be expired")` inside `restartConnection`, gives up **immediately** (no further attempts) and emits `Disconnected` without a reason. |

**Decision.** The JWT validity stays **1 hour** (D-04): a short TTL does not break reconnects because LiveKit refreshes the token over the signal channel during the session, so the 1-hour token is only used for the initial join and cannot cause a reconnect failure while the client stays connected. `livekit-client` alone cannot recover from an exhausted reconnect loop or a rejected token (it stops retrying and emits `Disconnected` with no reason), so the SPA restores the connection itself: `useLiveKitRoom` reports the unrecoverable disconnect, `useSessionActions.handleAutoRejoin` calls `POST /api/v1/rooms/rejoin` for a fresh JWT and feeds the new `LiveKitParams` back to `useLiveKitRoom`, which reconnects without a page reload. One attempt is the full cycle: the rejoin call, the reconnect, and a wait for the connection to actually establish — the rejoin endpoint never touches LiveKit, so `handleAutoRejoin` waits for the room store's `liveConnected` flag (set when `room.connect` resolves, cleared on connect failure and disconnect) for up to 10 s (`REJOIN_CONNECT_TIMEOUT_MS`); a connect failure or timeout burns the attempt instead of leaving an optimistic CONNECTED. The client tries up to three times with waits of 1 s and 2 s. Terminal responses (400/403/404/410) clear the session. A full room (409) or exhausted attempts leave the session available for manual retry or local discard.

**Client handling of `Disconnected(reason)`** (`useLiveKitRoom` -> `useSessionActions`):

| `DisconnectReason` | Meaning | SPA action |
| --- | --- | --- |
| `CLIENT_INITIATED` (1) | local `Room.disconnect()` — explicit leave/close, unmount, `roomState` change | none |
| `PARTICIPANT_REMOVED` (4) | server removed this participant (kick, room close) | `onRemoved` -> landing screen: the neutral notice immediately, refined by a one-shot diagnostic rejoin (`403 PARTICIPANT_KICKED` -> "removed by the owner", `410 ROOM_UNAVAILABLE` -> "room closed by the owner", `410 ROOM_EXPIRED`/`404` -> "room no longer available", anything else keeps the neutral notice), **no** auto-rejoin |
| `ROOM_CLOSED` (10) | the LiveKit room ended server-side | `onRemoved` (same as above), **no** auto-rejoin |
| `DUPLICATE_IDENTITY` (2) | another client joined with the same identity | none — auto-rejoining would kick the other client back and forth |
| absent (`undefined`), `UNKNOWN_REASON` (0), `SERVER_SHUTDOWN` (3), `ROOM_DELETED` (5), `STATE_MISMATCH` (6), `JOIN_FAILURE` (7), `MIGRATION` (8), `SIGNAL_CLOSE` (9), `USER_UNAVAILABLE` (11), `USER_REJECTED` (12), `SIP_TRUNK_FAILURE` (13), `CONNECTION_TIMEOUT` (14), `MEDIA_FAILURE` (15) | built-in reconnect exhausted or the connection was rejected | `onUnrecoverableDisconnect` -> auto-rejoin: `POST /api/v1/rooms/rejoin` -> new `LiveKitParams` -> `useLiveKitRoom` reconnects (<= 3 attempts, 1 s and 2 s delays); 400/403/404/410 clear session, 409 or exhausted attempts offer manual recovery |

Pinned by `web/src/hooks/__tests__/useLiveKitRoom.test.tsx` (reason routing, `liveConnected` publication on connect success/failure/disconnect), `web/src/hooks/__tests__/useSessionActions.test.tsx` (`autoRejoin`: success, retries/backoff, terminal errors, exhausted attempts, connect-failure retries across the full rejoin+connect cycle; `handleRemoved`: the notice matrix of the diagnostic rejoin) and `web/src/App.test.tsx` (callback wiring).

### Browser -> LiveKit

- During Cinema viewing, lossy `publishData` on `corvoicer.cinema.reaction.v1` carries one byte. Values 0–3 denote heart, laughter, surprise and applause. Receivers require the current remote participant object and ignore ingress, unknown topics and malformed data. Both ends throttle per sender. No retransmission, chat row, speech or history. Previous clients ignore the topic. Phase changes use authenticated HTTP only.

- `localParticipant.setMicrophoneEnabled(bool)` publishes the microphone track.
- Chat signals use a separate `corvoicer.chat.signal.v1` text stream. A single ASCII digit means stopped (0), typing (1) or request an authenticated sync (2). Display only current participants, clear after 4 seconds or disconnect. No draft or state mutation travels here. Room clients ignore unsupported topics.
- Optional `reply_to` and `mention_id` attributes extend v2. Absent attributes retain plain-text behavior. The author comes from LiveKit. Never transmit a session credential in the stream.
- `localParticipant.sendText(text, {topic: "corvoicer.chat.v2", attributes: {client_message_id, tts}})` sends a UTF-8 text stream. The UUID v4 matches the REST request, independently of the SDK stream ID. `tts` is the string `"1"` or `"0"`. History retains message references and reactions but carries no speech request.
- `registerTextStreamHandler` resolves the sender from the LiveKit identity. Ignore incomplete, invalid, oversized or unknown-source messages. Never infer speech commands from text. The client also reads legacy chat as unmarked text. Legacy listeners need a reload to see live v2 traffic.
- `SignalReconnecting` and `Reconnecting` invalidate pending readers and interrupt push-to-talk and speech. On reconnect refresh the newest page silently.

## Error Propagation

- SDK errors are wrapped with `fmt.Errorf("<action>: %w", err)` in `internal/livekit` and `internal/service`.
- Every outbound LiveKit SDK call runs under `context.WithTimeout(ctx, timeout)` with `defer cancel()` (`IngressService.CreateWHIPIngress`, `IngressService.RetireRoomIngress`, `IngressService.DeleteIngress`, `RoomServiceClient.MuteParticipantTrack`, `RoomServiceClient.UpdateParticipantMetadata`, `RoomServiceClient.ListRooms`, `RoomServiceClient.RemoveParticipant`). A hung LiveKit API surfaces as `context.DeadlineExceeded` wrapped as `<action>: %w`; a caller-supplied shorter deadline is preserved (e.g. the readiness probe's ~3 s budget caps `ListRooms` below `DefaultCallTimeout`). `MuteParticipantTrack` runs `ListParticipants` and `MutePublishedTrack` under one shared deadline, and `RemoveParticipant` runs `ListParticipants` and the removal RPC under one shared deadline.
- Stream start reserves the slot and creates its `provisioning` row atomically. An uncertain create requires `RetireRoomIngress`. A failed finalization with a known ID requires `DeleteIngress`. Compensation uses a detached, bounded context. When retirement cannot be confirmed the slot stays reserved for [recovery](../domains/streaming/stream-states.md).
- `StreamService.EndActiveStream` retires the Ingress before ending the row and conditionally releasing the slot. This includes `ingress_ended` because a WHIP key can outlive a publication. LiveKit success or typed NotFound confirms retirement. On failure retain the slot, record `stopping` and retry. Detached bounded calls survive caller cancellation.
- Mute: a track RPC failure rolls back `muted_by_owner`. A metadata failure is reported and the same request retries the mirror without repeating the track action.
- Kick: a LiveKit `RemoveParticipant` failure aborts before the DB write (the session is not marked kicked or left); a participant already absent from the LiveKit room is a success — `RemoveParticipant` lists the room first and returns nil for a missing identity (`TestRemoveParticipantMissingParticipantIsNil`, livekit suite), so a stale target does not block the kick.
- Webhook: signature or decode failure is logged and answered with `200` (no retries); an unknown ingress (`ErrStreamNotActive`) is ignored; cleanup failures are logged and retried locally.
- `liveConnected` becomes true only after `room.connect` resolves. A rejected initial connection sets it to false and requests automatic recovery even when the SDK emits no `Disconnected`. Inside a recovery attempt the failure consumes that attempt without starting another loop.
- `useSessionActions.handleAutoRejoin` counts network failures, 429, 5xx and failed or timed-out LiveKit connections against the retry limit. Leave, removal or unmount cancels the loop. A pending explicit exit takes precedence over session restoration on reload. See [room recovery](../domains/rooms/README.md).

## Breaking Change Checklist

- Change room name or participant identity -> update `useLiveKitRoom` detection, `TokenService`, `IngressService`, and `docs`/specs.
- Change the stream identity prefix (`livekit.StreamIdentityPrefix` in Go, `STREAM_IDENTITY_PREFIX` in TS) -> update ingress creation, webhook filter, client detection, `Participant` handling in `useLiveKitRoom`.
- Change the metadata JSON shape (`muted_by_owner`) -> update `RoomService.MuteParticipant`, `useLiveKitRoom`, `useVoiceChat`, `participantStore`, `Participants`.
- Change the JWT grant/validity -> re-check `useLiveKitRoom` connection, the auto-rejoin flow (`handleAutoRejoin` / `/rooms/rejoin`) and `SECURITY.md` token rules.
- Change the `Disconnected(reason)` routing, the rejoin retry policy (attempts/backoff) or the terminal rejoin statuses -> update the client table and decision in this contract, `specs/domains/rooms/README.md`, and the web tests (`useLiveKitRoom`, `useSessionActions`, `App`).
- Change `BypassTranscoding` or ingress input type -> update `server/internal/livekit/ingress.go`, `deploy/config/ingress.yaml`, and the streaming spec.
- Change webhook event handling or path -> update `server/cmd/server/main.go`, LiveKit webhook configuration, and the HTTP API contract.
- Change track sources (microphone/video) -> update `useLiveKitRoom`, `useVoiceChat`, `server/internal/livekit/roomservice.go` (mute lookup), and `VideoPanel`.
- Change `DefaultCallTimeout` -> re-check the handler and cleanup budgets that call LiveKit and the timeout tests in `server/internal/livekit`.
