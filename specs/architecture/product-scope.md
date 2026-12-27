# Product Scope

## Context

Corvoicer is an invite-only web application for co-watching movies, game streaming, voice chat and text chat. It is a thin control plane around self-hosted LiveKit: it is not a content platform, not a social network and does not record streams. This spec fixes what the product is and, importantly, what it is not — so agents do not add features that were deliberately excluded.

## User Flow

1. A user with a configured admin key selects Stream or Cinema and creates a room with an optional name.
2. The creator shares an invite link or the raw invite token with others.
3. Guests preview the invitation from a link or pasted token, then join with a display name.
4. The owner can invite a member to broadcast. The authorized broadcaster prepares the source and copies the WHIP URL and bearer token into OBS.
5. Players can opt out of receiving the broadcast. Everyone can use voice and text chat.
6. Explicit exit ends participation. Room expiry blocks new access. Source retirement can continue in the background.

Each room has one stream slot. It can be empty, reserved for setup, in use or awaiting cleanup.

## Fixed Product Decisions

- **Invite-only rooms**, no registration, no persistent accounts.
- **Room creation requires one configured key**; joining requires only a valid invite token.
- **Invite sharing**: the creator shares an invite link (`${origin}${pathname}?token=<url-encoded raw token>`) or the raw token; both work. The SPA reads the token from `?token=` (search parameter) first and falls back to `#token=` (hash); after reading, the parameter is removed with `history.replaceState`. This changes the earlier "raw token, not a URL" decision (roadmap D-07).
- **Room identity**: UUID `room_id`, signed `invite_token`, TTL default **24h** (`ROOM_DEFAULT_TTL`), max **16 simultaneous participants**.
- **Roles** — Owner and member are persistent room roles. The broadcast assignment is independent of both role and source presence. Only the owner moderates, closes the room and controls cinema phases.
- **One reservation** — A pending invitation blocks starts. An occupied slot prevents another reservation, including during recovery. See [stream states](../domains/streaming/stream-states.md).
- **One broadcaster** — the owner by default or one invited member after acceptance. Only that broadcaster can start and stop. Owner revocation retires the source.
- **Owner moderation** — Owners can remove another participant or restrict their microphone and speech requests. Lifting a restriction leaves the microphone off until the participant enables it.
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
- The UI indicates LiveKit reconnects. After an initial connection failure or an unrecoverable disconnect the client can [rejoin in place](../domains/rooms/README.md) with fresh credentials. A removal event triggers one diagnostic request without reconnecting. Temporary failures keep a manual recovery option.
- Loss of the Ingress participant clears local tracks and moves a live or waiting player to `FAILED`. A missing local track alone does not release the reservation.
- The server retires Ingress on stop, `ingress_ended` or explicit broadcaster exit. Unconfirmed deletion holds the slot for retry. A transient transport outage preserves the assignment.
- Audio/video desynchronization across viewers is minimized by WHIP ingest and bypassed transcoding.

## UI Behavior

- **Icon controls** — Use localized accessible names and show the action on hover or keyboard focus, including the current shortcut when assigned. Hints must fit the viewport in fullscreen and in scrollable toolbars. Keep leave, room closure, OBS actions and the two send options visibly labeled.

- **Landing screen** — Separate creation and invitation forms. Signed invitation preview precedes guest entry. Choose English or Russian in Settings.
- **Room layout** — Header with room name and fixed mode. Stream offers Playing (team and voice) and Watching (video). Cinema hides that choice. Both have a shared voice channel, mixer, chat and participant list.
- **Top toolbar** — Group the view selector, invitations, side panel openers, display controls and exit actions separately. When the panel is collapsed the chat icon shows up to `99+`, with the exact unread count in the hint and accessible name. In fullscreen, retain the side panel, fullscreen and overlay controls and exit actions.
- **Side panel** — Separate Chat and People from resize and collapse actions. Group message insertion tools, search and help, and the two labeled send options. Mark the current Enter action. Place read-aloud and message actions beside the message. In People, show the owner a named group of available handoff and moderation actions for each other participant. Confirm handoff and removal before submitting.
- **Bottom toolbar** — Group the microphone, deafen and push-to-talk controls together. Separate sound settings from shortcuts and connection diagnostics. Keep room details together and show the broadcast state, delegation and OBS actions in their own group. Groups wrap as space narrows.
- **Cinema** — [Film sessions](../domains/cinema.md) coordinate readiness, countdowns, breaks, playback reports, reactions and a next-film poll. The room owner directs the session. The broadcaster manually controls playback at the source.
- **Player** — Local pause and live return, volume, theater, fullscreen with chat and voice controls, and picture-in-picture where available. Hosts start muted. Watching after Playing offers silent video or sound. Cinema defaults to an unread counter over fullscreen video.
- **Broadcast** — The authorized broadcaster prepares or stops OBS. The wizard separates slot reservation, source presence and local playback. Check status and retry an unconfirmed stop. Everyone can inspect their own connection and preview a limited report before copying.
- **Invite sharing** — The Invite link icon copies a full link and changes to a check mark on success. The adjacent owner menu exposes the separate guest code, manual copy and expiry.
- **Chat**: multiline input, emoji, links, hidden spoilers, targeted mentions, replies, message reactions, typing, room search, one owner pin, author edits and deletion, separate live and storage retries, editable phrases and local speech for marked messages by default. Each listener can turn it off or select specific people.
- **Participants** — Avatars, numbered namesakes and text labels for speaker, microphone and host restriction. The owner can moderate other participants.
- **Voice controls** — The toolbar microphone icon indicates muted, live or restricted by host. Audio settings group microphone selection, noise suppression and echo cancellation (editable while muted), local input and output tests and media output selection. Shortcuts support remapping and push-to-talk.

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
5. At most one active stream per room.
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
- Recovery allows up to three attempts with delays of one and two seconds between them. A confirmed kick or closure ends the session. An unconfirmed explicit exit can retry only the leave operation.

## Anti-Patterns

- **Adding accounts or passwords** — breaks invite-only scope and the stateless invite model.
- **Letting a guest start without accepting a current assignment** — require the room-specific grant and version.
- **Introducing RTMP ingest or transcoding** — violates the WHIP-only, bypass-transcoding decision.
- **Adding browser capture paths** — explicitly excluded; see ADR-005.
- **Making agents/managed OBS part of the API** — excluded by design.
