# Product Scope

## Context

Corvoicer is an invite-only web application for co-watching movies, game streaming, voice chat and text chat. It is a thin control plane around self-hosted LiveKit: it is not a content platform, not a social network and does not record streams. This spec fixes what the product is and, importantly, what it is not — so agents do not add features that were deliberately excluded.

## User Flow

1. A user with the admin token creates a room.
2. The creator shares an invite link or the raw invite token with others.
3. Other users join by opening the invite link (the join form is prefilled) or by pasting the invite token, then choosing a display name.
4. The room owner starts a stream; the server returns WHIP URL + bearer token to configure OBS.
5. Participants watch the same stream; everyone can use voice and text chat.
6. Leaving / stream end / room expiry releases resources.

Each room supports **exactly one active stream** at a time.

## Fixed Product Decisions

- **Invite-only rooms**, no registration, no persistent accounts.
- **Room creation requires `ADMIN_TOKEN`**; joining requires only a valid invite token.
- **Invite sharing**: the creator shares an invite link (`${origin}${pathname}?token=<url-encoded raw token>`) or the raw token; both work. The SPA reads the token from `?token=` (search parameter) first and falls back to `#token=` (hash); after reading, the parameter is removed with `history.replaceState`. This changes the earlier "raw token, not a URL" decision (roadmap D-07).
- **Room identity**: UUID `room_id`, signed `invite_token`, TTL default **24h** (`ROOM_DEFAULT_TTL`), max **16 simultaneous participants**.
- **Roles**: `owner` (creator) and `member`. "Broadcaster" is derived from the active stream, not stored as a role.
- **Single stream slot per room**: a second start attempt is rejected (`409 STREAM_SLOT_OCCUPIED`); the slot is freed when the stream ends or the broadcaster leaves — `TestStartStreamRejectsOccupiedSlot`, `TestStopStreamEndsSessionAndFreesSlot`, `TestLeaveByBroadcasterEndsStreamAndClearsSlot` (service suite).
- **Only the room owner can start a stream**; the broadcaster (owner) can stop it — `TestStartStreamRequiresOwner`, `TestStopStreamRequiresBroadcaster` (service suite).
- **Owner moderation**: the owner can mute/unmute other participants (forces their mic off) — `TestMuteRequiresOwner` (service suite).
- **Client**: web SPA (React + TypeScript + Tailwind CSS + Vite) embedded in the Go server via `go:embed`; works in browsers on Windows, macOS, Linux.
- **Streaming**: the streamer uses their own external OBS Studio with WHIP output; the app displays WHIP URL + bearer token; capture/encoding/scenes are the user's responsibility.
- **Realtime**: self-hosted LiveKit for rooms, voice, video delivery and chat transport; Redis is a LiveKit dependency.
- **Ingest**: LiveKit Ingress, WHIP only, `BypassTranscoding: true`.
- **NAT traversal**: server's public IPv4 host candidate + IPv4-only ICE candidates; no TURN server.
- **Control API**: Go (`/api/v1/...`) serving the SPA and REST API.
- **Persistence**: SQLite, applied via embedded migrations.
- **Chat**: real-time via LiveKit + persisted via Control API; retention 30 days, max 5000 messages per room — the two limits are enforced by `TestConfigConstants` (config suite).

## Non-Functional Requirements

- Video latency (streamer -> viewer): target **<= 1500 ms** under a normal connection.
- Voice latency: target **<= 400 ms** end-to-end.
- A viewer's disconnect does not affect other participants.
- Loss of connectivity to LiveKit is surfaced by a separate `reconnecting` flag (`RoomEvent.Reconnecting` → `true`, `RoomEvent.Reconnected` → `false`; the status bar shows "Reconnecting...") while LiveKit's built-in reconnect runs. LiveKit refreshes the client's JWT over the signal channel during the session, so the built-in reconnect keeps working even after the original 1-hour token expires. When the built-in reconnect is exhausted or rejected (an unrecoverable `Disconnected`), the SPA auto-rejoins without a page reload: `POST /api/v1/rooms/rejoin` → fresh LiveKit params → reconnect, up to 3 attempts with 1 s / 2 s / 4 s backoff; terminal API errors (400/403/404/409/410) or exhausted attempts return the user to the landing screen with a message, and server-side removals (kick, room closed) never trigger auto-rejoin. The room store's `DISCONNECTED` state is defined in the type and status-bar colors but is not currently entered.
- Loss of the ingest connection is detected from LiveKit events (the `stream:<room_id>` participant leaving) and sets the client stream state to `FAILED`; the server slot is freed by the `ingress_ended` webhook or by the broadcaster leaving.
- When the broadcaster leaves, the Control API ends the active stream and frees the slot.
- Audio/video desynchronization across viewers is minimized by WHIP ingest and bypassed transcoding.

## UI Behavior

- **Landing screen**: display name input; "I have an admin token" reveals the admin token input and "Unlock" (validated via `POST /api/v1/auth/validate-admin-token`), after which "Create Room" appears; "Join with Invite" reveals the invite token input and "Join Room". An invite link opened in the browser (`?token=` or `#token=`) prefills the invite token and reveals the join section on load, then strips the parameter from the address bar (`history.replaceState`); without a token the form behaves as before.
- **Room layout**: main video panel (left), with voice controls and status bar beneath it; right sidebar with the participants list and Leave button, the invite token block (when the user is the creator), the chat panel, and the broadcast controls.
- **Video panel**: attaches the stream video/audio tracks, pause/resume, volume slider (persisted in `localStorage['corvoicer-volume']`), fullscreen, click-to-enable-audio fallback when autoplay is blocked; context menu disabled.
- **Viewer mode (non-owner)**: watches the stream, controls pause/volume/fullscreen, can unmute/mic and send chat; the Broadcast section shows only status (no Start button) and displays the stream state while live/awaiting.
- **Broadcast block states**: `IDLE` -> "Start Stream"; `PROVISIONING` -> "Setting up stream..."; `AWAITING_STREAM` -> "WAITING" plus WHIP URL and Bearer Token in read-only copyable fields, OBS instruction, "Cancel"; `LIVE` -> "LIVE" indicator + "Stop Stream"; `STOPPING` -> "Stopping..."; `FAILED` -> "Stream failed" + "Try Again".
- **Invite sharing**: the raw invite token is shown in the sidebar with a Copy button and a "Copy invite link" button (creator only); "Copy invite link" copies `${origin}${pathname}?token=<url-encoded raw token>` (`URLSearchParams` encoding). Recipients either open the link — the SPA reads `?token=` then `#token=`, prefills the join form and strips the parameter — or paste the raw token manually into the join flow.
- **Chat**: sender name + text, `*` marker for `not_persisted` messages, emoji picker, Enter sends / Shift+Enter newline, autoscroll.
- **Participants**: local participant first, then alphabetical; speaking dot (green, pulsing), owner-muted dot (yellow with X); the owner sees a mute/unmute button on hover for non-local participants.
- **Voice controls**: Unmute/Mute button, microphone device selector (when more than one input device), Noise Suppression and Echo Cancellation toggles (disabled while the mic is live), "Muted by host" state.

## Explicitly Excluded Features

The following are not part of the product and must not be implemented:

- User registration, persistent accounts, friends list.
- Mobile client.
- Web camera publishing.
- Multiple simultaneous streamers in one room.
- Stream recording, VOD.
- Browser screen share via `getDisplayMedia()` (primary or fallback).
- Custom TURN/STUN server, custom SFU, P2P mesh.
- Embedded OBS management (WebSocket, process, scene/source configuration).
- Remote desktop control, mouse/keyboard forwarding, collaborative game control.
- DRM bypass.
- Importing local media files into a room without streaming.
- Layout selection for multiple streamers, streaming to external platforms.

## Streaming Quality Recommendations (advisory)

These guide the user's own OBS configuration; nothing enforces them:

- Video codec **H.264**, audio codec **Opus**.
- Max resolution **1920x1080**, max frame rate **60 FPS**, keyframe interval **2 s**.
- Audio: 48000 Hz, stereo, target bitrate ~160 kbps.
- Ingress transcoding is bypassed; simulcast/multi-layer encoding is not used.

## Compliance Criteria

An implementation is compliant only when all hold:

1. An admin-token holder can create a room; others join without an admin token.
2. Participants connect via browser on any OS.
3. Voice chat is available in the room.
4. Text chat has real-time delivery and persisted history.
5. Exactly one active stream per room.
6. The stream path is user OBS -> WHIP -> LiveKit Ingress -> LiveKit Room.
7. Browser screen-share APIs are not used.
8. The UI displays WHIP URL + bearer token for manual OBS configuration.
9. Production NAT traversal uses the server's IPv4 host candidate (no TURN).
10. Components are not substituted for alternatives.

## Invariants

- A room has exactly one stream slot.
- Room access is gated either by the admin token (creation) or a signed invite token (joining).
- An invite token is accepted both from an invite link (`?token=` first, then `#token=`, stripped from the URL after reading) and from manual paste.
- The SPA never requests the camera, publishes video, or uses browser screen share.
- The product does not record, store or replay streams.
- The streamer source is external OBS with WHIP; the application never manages OBS.
- An unrecoverable LiveKit disconnect is recovered in place via `/rooms/rejoin` with bounded retries (3 attempts, 1 s / 2 s / 4 s backoff); a kick or room close returns to the landing screen and never triggers auto-rejoin.

## Anti-Patterns

- **Adding accounts or passwords** — breaks invite-only scope and the stateless invite model.
- **Allowing any member to start a stream** — the implemented rule is owner-only.
- **Introducing RTMP ingest or transcoding** — violates the WHIP-only, bypass-transcoding decision.
- **Adding browser capture paths** — explicitly excluded; see ADR-005.
- **Making agents/managed OBS part of the API** — excluded by design.
