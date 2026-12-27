# Contract: Web SPA <-> Control API Server (embed, proxy, types)

## Boundary Rule

The production SPA is built by Vite into `web/dist` and embedded into the Go binary at `server/cmd/server/dist` via `go:embed all:dist`; it is served same-origin by the Control API. In development the Vite dev server proxies `/api` and `/livekit` to the Go server and LiveKit. Go JSON field names (`snake_case`) and TypeScript wire types in `web/src/types/index.ts` are a single contract that must change together — enforced by `TestWireTypesMatchTS` (handlers suite).

## Interfaces

| Interface | Location | Consumed By | Purpose |
| --- | --- | --- | --- |
| `webAssets embed.FS` + `fs.Sub(webAssets, "dist")` | `server/cmd/server/main.go` | `spaHandler` + `http.FileServer` | Serve embedded SPA assets |
| `spaHandler(fileServer, distFS)` | `server/cmd/server/main.go` | `GET /` route | Serve file if present, else fall back to `index.html` |
| `web/src/services/api.ts` | `web/src/services/api.ts` | Session, stream, delegation, Cinema and chat hooks, invitation preview and moderation UI | All SPA REST calls |
| `web/src/types/index.ts` | `web/src/types/index.ts` | stores, hooks, components | Mirror Go response shapes |
| Vite dev proxy | `web/vite.config.ts` | dev only | `/api` -> Control API, `/livekit` -> LiveKit WS |
| `localStorage` key `corvoicer_session` | `web/src/stores/roomStore.ts` | session restore in `web/src/hooks/useSessionRestore.ts` | Persist room/participant/stream info across reloads |

### Wire shapes

`TestWireTypesMatchTS` compares the following Go shapes with exported interfaces in `web/src/types/index.ts`. See the [HTTP contract](http-api.md) for all request bodies, including those built inline.

`createRoomResponse` ↔ `RoomInfo`, `service.RoomPreview` ↔ `RoomPreview`,
`joinRoomResponse` ↔ `JoinResult`, `rejoinRoomResponse` ↔ `RejoinResult`,
`domain.ChatPage` ↔ `ChatHistoryResponse`, `domain.ChatItem` ↔ `ChatMessage`, `domain.ChatCommand` ↔ `ChatCommand`, `domain.Reaction` ↔ `Reaction`,
`service.CinemaCommand`, `CinemaView`, `CinemaPerson`, `CinemaPoll`, `service.DelegationCommand` and `DelegationView` ↔ same-named interfaces,
`startStreamRequest` ↔ `StartStreamRequest`, `service.StartStreamResult` ↔ `WhipInfo` and `StartStreamResult`,
`validateAdminTokenResponse` ↔ `ValidateAdminTokenResult`,
`stopStreamResponse` ↔ `StopStreamResult`, `leaveRoomResponse` ↔ `LeaveResult`,
`muteResponse` ↔ `MuteResult`, `closeRoomResponse` ↔ `CloseRoomResult`,
`kickResponse` ↔ `KickResult`, `service.SendMessageResult` ↔ `SendMessageResult`,
`api.ErrorResponse` ↔ `ApiErrorBody`.

`TestWireTypesMatchTS` compares top-level field names. It checks `active_stream` and `error` by their parent field names only. `ChatMessage.not_persisted` is client-only. `WhipInfo` contains just the URL and bearer token, while `StartStreamResult` also carries `stream_session_id`, `ingress_id` and `ingress_participant_identity`. Every exported interface must have a Go counterpart or appear in the client-only list (`LiveKitParams`).

## Initialization

- From the repository root, run `(cd web && npm ci && npm run build)`, copy the contents of `web/dist/` into `server/cmd/server/dist/`, then run `(cd server && go build ./cmd/server/)`. Deploy API and embedded SPA together and reload open tabs. The embed directory must be nonempty even for `run.sh --server` and Go tests.
- **Routing**: `spaHandler` trims `/`; if `fs.Open(path)` succeeds it serves the file, otherwise it rewrites the path to `/` and serves `index.html`.
- **Development**: `npm run dev` starts Vite. `web/vite.config.ts` reads `VITE_API_HOST` (default `localhost`), `VITE_API_PORT` (default `8080`), `VITE_API_SECURE` (`true` -> `https`), `VITE_LIVEKIT_HOST` (default `ws://localhost:7880`). It proxies `/api` to `<apiProtocol>://<host>:<port>` and `/livekit` (ws) to LiveKit with the `/livekit` prefix rewritten away. Vite HTTPS uses `web/.cert/cert.pem` and `web/.cert/key.pem` if present, else falls back to HTTP.
- **`run.sh`** sets `VITE_API_HOST=$DEV_HOST_IP`, `VITE_API_PORT=$SERVER_PORT`, `VITE_LIVEKIT_HOST`, `VITE_API_SECURE=true` when `USE_HTTPS=true`.

## Data Flow Across Boundary

- Only a Cinema room uses `api.cinema`. Reconnect aborts outstanding reads, reloads the snapshot and computes remaining time from server timestamps plus monotonic elapsed time.

- Browser fetch calls are relative (`/api/v1/...`), so the same code works against the embedded server and the dev proxy.
- `web/src/services/api.ts` checks `response.ok`, parses the error envelope when present and falls back to `response.statusText`. Session rejoin, leave and stream stop have a 15-second request timeout.
- `useLiveKitRoom` derives the LiveKit URL: `wss://${window.location.host}/livekit` on `https:` pages, else the server-provided `livekit_url`.
- `useDelegation` synchronizes on connect, reconnect, focus and periodically. Polling bases in milliseconds for N participants are max(3000, 500N) for delegation, max(2000, 250N) for cinema and max(4000, 675N) for chat. Multiply by `2^min(failures, 4)`, cap at 60 seconds, then add up to 15% jitter. Coalesced chat hints can advance a poll with a minimum interval of `400N` ms plus jitter. Only a verified `can_broadcast` enables the OBS wizard. Close it on lost verification. On authoritative loss, discard local credentials without touching microphone playback. A matching session may reuse its cached key on rejoin. Sync and rejoin never retransmit the key. If a start response is lost, the authorized client can recover the slot ID and stop before preparing again.
- `web/src/hooks/useSessionRestore.ts` reads `corvoicer_session` from localStorage. An ordinary record contains `roomId`, `participantId`, `role`, `inviteToken`, `whipInfo` and `streamSessionId`. Restore OBS data only after `rejoinRoom` confirms the same participant, room and active slot. With `leaving: true` the last three fields are null. Retry only `leaveRoom` until `left: true`, a definitive refusal or explicit local discard. Both paths use [bounded recovery](../domains/rooms/README.md).
- Stream sessions also store the optional boolean `playing` on entry and after each confirmed view change. After rejoin confirms the room and participant, restore Playing for `true` and Watching for `false`. Missing or invalid values use the [previous defaults](../domains/streaming/stream-states.md). Cinema and pending exits omit the field. The view does not store microphone or broadcast mute state.
- `corvoicer.preferences.v1` stores language, chat size, automatic theater preference, opt-in display name, allowlisted key bindings and two audio profiles including speech volume. Personal gains, local mutes and Playing survive in-place transport reconnects in memory. An invite takes precedence over ordinary restore, but pending exit takes precedence over both.
- Room and chat timestamps use RFC 3339. Cinema uses UTC `server_time` and nullable `deadline` to derive a local countdown. Only server responses advance the shared phase.

## Error Propagation

- Server errors use `{"error":{"code","message"}}`; `web/src/services/api.ts` throws `ApiError` (an `Error` subclass) whose text is `<Action> failed: <message>` and which carries the HTTP `status` and the envelope `code`, so callers branch on stable codes (terminal rejoin answers, the removal-notice probe) instead of parsing the message.
- Create/join failures return to the landing screen with localized guidance. Stream control failures use local categories. The SPA checks `active_stream` through `api.streamSlot` for reservation reconciliation. A failed or malformed response cannot confirm release. LiveKit statistics stay local.
- `useChat` and `useChatActions` expose separate history, live submission and storage retry controls. The flags and speech request belong to `ChatEntry` only. `useChatSync` merges server revisions and sends typing signals. `ChatMessage.author_id` is a public LiveKit identity. Only POST bodies carry session credentials. Drafts, phrases and speech consent are memory-only.
- TypeScript is the compile-time check for the contract: `npx tsc --noEmit` (and `npm run build`) must pass.

## Breaking Change Checklist

- Change a Go JSON tag or response field -> update `web/src/types/index.ts`, `web/src/services/api.ts`, the consuming components, and `specs/contracts/http-api.md`. `TestWireTypesMatchTS` fails until Go and TS agree.
- Add a new endpoint -> add the method to `web/src/services/api.ts` and its types to `web/src/types/index.ts`.
- Change the embedded assets path → update `go:embed`, `fs.Sub`, CI and build instructions. `run.sh` builds the server before starting Vite and does not copy the SPA.
- Change `localStorage` key or `StoredSession` shape -> keep backward compatibility or clear old data in `loadSessionFromStorage`.
- Change dev proxy env vars or paths -> update `web/vite.config.ts` and `run.sh` exports.
- Change the LiveKit URL derivation rule -> update `useLiveKitRoom.getLiveKitUrl` and `web/vite.config.ts`/nginx proxy config.
- Rename `web/src/stores/*` exports or `web/src/services/api.ts` method names -> update all callers in `web/src/App.tsx`, hooks and components.
