# Contract: Corvoicer <-> LiveKit

## Boundary Rule

The Control API talks to LiveKit only through the Go SDK (`github.com/livekit/server-sdk-go/v2` and `github.com/livekit/protocol`) using `LIVEKIT_API_KEY`/`LIVEKIT_API_SECRET`; browsers talk to LiveKit only through `livekit-client` using a short-lived JWT minted by the Control API. Both sides depend on fixed naming conventions (room name, participant identity, metadata JSON, track sources); neither may invent alternatives.

## Interfaces

| Interface | Package / file | Consumed By | Purpose |
| --- | --- | --- | --- |
| `TokenService.GenerateToken` | `server/internal/livekit/tokens.go` | room join/create/rejoin handlers | Mint a 1-hour LiveKit JWT (`VideoGrant{RoomJoin, Room}`) |
| `TokenService.GetURL` | `server/internal/livekit/tokens.go` | handlers | Return `livekit_url` |
| `IngressService.CreateWHIPIngress` | `server/internal/livekit/ingress.go` | `StreamService.StartStream` | Create WHIP ingress with `BypassTranscoding` |
| `IngressService.DeleteIngress` | `server/internal/livekit/ingress.go` | `StreamService.EndActiveStream` (stop, broadcaster leave) | Tear down ingress (skipped on the webhook path, where the ingress already ended) |
| `StreamService.EndActiveStreamByIngress` | `server/internal/service/stream.go` | `main.livekitWebhook` (via `streamTerminator`) | Resolve the stream by ingress id and run the persistence termination sequence (no outbound `DeleteIngress`) |
| `RoomServiceClient.MuteParticipantTrack` | `server/internal/livekit/roomservice.go` | `RoomService.MuteParticipant` | Mute/unmute a participant's microphone track |
| `RoomServiceClient.UpdateParticipantMetadata` | `server/internal/livekit/roomservice.go` | `RoomService.MuteParticipant` | Mirror `muted_by_owner` |
| `RoomServiceClient.ListRooms` | `server/internal/livekit/roomservice.go` | `main.healthReady` (readiness probe, via `lkChecker`) | LiveKit Server API reachability check (empty room-list request, error-only return) |
| `DefaultCallTimeout` | `server/internal/livekit/ingress.go` | `IngressService`, `RoomServiceClient` | Bound every outbound LiveKit SDK call (`10s`) |
| `StreamIdentityPrefix` | `server/internal/livekit/ingress.go` | `IngressService.CreateWHIPIngress`, `main.livekitWebhook` | Prefix of the stream ingress participant identity (`"stream:"`) |
| `STREAM_IDENTITY_PREFIX` | `web/src/types/index.ts` | `useLiveKitRoom` | Client mirror of `StreamIdentityPrefix` (`'stream:'`) |
| `webhook.ReceiveWebhookEvent` | `server/cmd/server/main.go` | LiveKit Server | Verify and decode `ingress_ended` |
| `livekit-client` Room API | `web/src/hooks/useLiveKitRoom.ts`, `web/src/hooks/useChat.ts`, `web/src/hooks/useVoiceChat.ts` | SPA | Connect, subscribe tracks, send chat, mic control |


### Naming and Data Conventions

| Concept | Value |
| --- | --- |
| LiveKit room name | Corvoicer `room_id` (UUID) |
| Participant identity | `participant_session_id` (UUID) |
| Participant name | `display_name` |
| Stream ingress identity | `StreamIdentityPrefix + room_id` = `stream:<room_id>` (client matches `STREAM_IDENTITY_PREFIX`) |
| Stream ingress name | `stream-<room_id>` |
| Stream ingress participant name | `Stream` |
| Ingress input | `IngressInput_WHIP_INPUT` |
| Ingress transcoding | `BypassTranscoding: true` (`enable_transcoding: false` in `deploy/config/ingress.yaml`) |
| Participant metadata | JSON `{"muted_by_owner": <bool>}` |
| Stream track sources | Video/Audio from identity `stream:*` |
| Voice track source | `Track.Source.Microphone` from `participant_session_id` identities |

## Initialization

- `server/cmd/server/main.go` builds `lk.NewTokenService(key, secret, host)`, `lk.NewIngressService(host, key, secret)` and `lk.NewRoomServiceClient(host, key, secret)` from `LIVEKIT_HOST`, `LIVEKIT_API_KEY`, `LIVEKIT_API_SECRET`. Both adapters start with `timeout = DefaultCallTimeout` (`10s`); tests construct them with an injected fake client and a short timeout (`newIngressServiceWithTimeout`, `newRoomServiceClientWithClientAndTimeout`).
- The webhook handler gets `auth.NewSimpleKeyProvider(cfg.LiveKitAPIKey, cfg.LiveKitAPISecret)` for signature verification and a `streamTerminator` (`EndActiveStreamByIngress`) satisfied by `*service.StreamService`; it receives no repositories. The handler performs no outbound LiveKit call: `ingress_ended` means the ingress is already gone, so `EndActiveStreamByIngress` skips `DeleteIngress` and runs only the persistence cleanup (end session -> clear slot) on a detached bounded context.
- Browser connection: `useLiveKitRoom` connects to `wss://<host>/livekit` when the page is `https:`, otherwise to the server-provided `livekit_url`, using the `livekit_token` returned by create/join/rejoin.
- `livekit-client` `Room` is configured with `audioCaptureDefaults {noiseSuppression, echoCancellation, autoGainControl:true}`, `adaptiveStream: true`, `dynacast: true`.

## Data Flow Across Boundary

### Control API -> LiveKit (server side)

- Join/create/rejoin: JWT `SetIdentity(participant_session_id)`, `SetName(displayName)`, `SetValidFor(time.Hour)`, `VideoGrant{RoomJoin:true, Room:roomID}`.
- Stream start: `CreateIngressRequest{InputType: WHIP_INPUT, Name:"stream-<room>", RoomName: roomID, ParticipantIdentity:StreamIdentityPrefix+roomID, ParticipantName:"Stream", BypassTranscoding:true}` -> `{IngressId, StreamKey, Url}`; returned to the browser as `whip_bearer_token` and `whip_url` (or `WHIP_BASE_URL`).
- Mute: `ListParticipants` -> find identity -> find track with `Source == MICROPHONE` -> `MutePublishedTrack(room, identity, trackSid, muted)` -> `UpdateParticipant(metadata JSON)`.
- Webhook: LiveKit sends `ingress_ended`; handler checks signature, requires `event.Event == "ingress_ended"`, `ingress.ParticipantIdentity` prefixed `livekit.StreamIdentityPrefix`, then calls `StreamService.EndActiveStreamByIngress(ingress.IngressId)`, which resolves the stream by `ingress_id` (`ended_at IS NULL`) and runs the persistence termination sequence (end session -> clear `rooms.active_stream_session_id`). The ingress is already gone, so no outbound `DeleteIngress` is issued; the handler performs no LiveKit call before answering `200`.

### LiveKit -> Browser (client side)

| Event | Effect in SPA |
| --- | --- |
| `TrackSubscribed` (identity `stream:*`) | video -> `streamTrack`, audio -> `streamAudioTrack` |
| `TrackSubscribed` (mic, non-stream) | attach remote audio element for voice |
| `ParticipantConnected` (`stream:*`) | if stream state is `AWAITING_STREAM` or `IDLE`, set `LIVE` |
| `ParticipantDisconnected` (`stream:*`) | if state is `LIVE`/`AWAITING_STREAM` and not `STOPPING`, set `FAILED` |
| `ChatMessage` | add message (skip own identity) |
| `ParticipantMetadataChanged` | parse `muted_by_owner`, update participant store, force mic off |
| `ActiveSpeakersChanged` | update speaking indicators |
| `Reconnecting` / `Reconnected` | set/clear `reconnecting` in room store |
| `Disconnected` | clear tracks, participants, reconnecting |

### Browser -> LiveKit

- `localParticipant.setMicrophoneEnabled(bool)` publishes the microphone track.
- `localParticipant.sendChatMessage(text)` sends chat over the data channel.
- `localParticipant.sendChatMessage` is not used for history; history comes from the Control API.

## Error Propagation

- SDK errors are wrapped with `fmt.Errorf("<action>: %w", err)` in `internal/livekit` and `internal/service`.
- Every outbound LiveKit SDK call runs under `context.WithTimeout(ctx, timeout)` with `defer cancel()` (`IngressService.CreateWHIPIngress`, `IngressService.DeleteIngress`, `RoomServiceClient.MuteParticipantTrack`, `RoomServiceClient.UpdateParticipantMetadata`, `RoomServiceClient.ListRooms`). A hung LiveKit API surfaces as `context.DeadlineExceeded` wrapped as `<action>: %w`; a caller-supplied shorter deadline is preserved (e.g. the readiness probe's ~3 s budget caps `ListRooms` below `DefaultCallTimeout`). `MuteParticipantTrack` runs `ListParticipants` and `MutePublishedTrack` under one shared deadline.
- Stream start claims the room slot before creating the ingress. An ingress creation failure releases the claim (`ClearActiveStream`, no stream row exists); a stream row insert failure deletes the ingress and releases the claim. Both compensations run on a detached, bounded context (`context.WithoutCancel` + timeout) so a cancelled request context cannot leak the slot.
- Stream termination is `StreamService.EndActiveStream` (delete ingress -> end session -> clear slot); the webhook path (`EndActiveStreamByIngress`) skips the outbound `DeleteIngress` because `ingress_ended` means the ingress is already gone. The persistence steps run on a detached, bounded context, and the slot is released even when `streams.End` fails.
- Mute: a LiveKit failure rolls back `muted_by_owner` in SQLite before returning an error.
- Webhook: signature or decode failure is logged and answered with `200` (no retries); an unknown ingress (`ErrStreamNotActive`) is ignored; the handler performs no outbound LiveKit call and cleanup failures are logged.
- Client: `room.connect` failure is logged and leaves the room unconnected; state transitions are driven by LiveKit events, not errors thrown to the UI.

## Breaking Change Checklist

- Change room name or participant identity -> update `useLiveKitRoom` detection, `TokenService`, `IngressService`, and `docs`/specs.
- Change the stream identity prefix (`livekit.StreamIdentityPrefix` in Go, `STREAM_IDENTITY_PREFIX` in TS) -> update ingress creation, webhook filter, client detection, `Participant` handling in `useLiveKitRoom`.
- Change the metadata JSON shape (`muted_by_owner`) -> update `RoomService.MuteParticipant`, `useLiveKitRoom`, `useVoiceChat`, `participantStore`, `Participants`.
- Change the JWT grant/validity -> re-check `useLiveKitRoom` connection and `SECURITY.md` token rules.
- Change `BypassTranscoding` or ingress input type -> update `server/internal/livekit/ingress.go`, `deploy/config/ingress.yaml`, and the streaming spec.
- Change webhook event handling or path -> update `server/cmd/server/main.go`, LiveKit webhook configuration, and the HTTP API contract.
- Change track sources (microphone/video) -> update `useLiveKitRoom`, `useVoiceChat`, `server/internal/livekit/roomservice.go` (mute lookup), and `VideoPanel`.
- Change `DefaultCallTimeout` -> re-check the handler and cleanup budgets that call LiveKit and the timeout tests in `server/internal/livekit`.
