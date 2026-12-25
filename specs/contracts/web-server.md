# Contract: Web SPA <-> Control API Server (embed, proxy, types)

## Boundary Rule

The production SPA is built by Vite into `web/dist` and embedded into the Go binary at `server/cmd/server/dist` via `go:embed all:dist`; it is served same-origin by the Control API. In development the Vite dev server proxies `/api` and `/livekit` to the Go server and LiveKit. Go JSON field names (`snake_case`) and TypeScript wire types in `web/src/types/index.ts` are a single contract that must change together — enforced by `TestWireTypesMatchTS` (handlers suite).

## Interfaces

| Interface | Location | Consumed By | Purpose |
| --- | --- | --- | --- |
| `webAssets embed.FS` + `fs.Sub(webAssets, "dist")` | `server/cmd/server/main.go` | `spaHandler` + `http.FileServer` | Serve embedded SPA assets |
| `spaHandler(fileServer, distFS)` | `server/cmd/server/main.go` | `GET /` route | Serve file if present, else fall back to `index.html` |
| `web/src/services/api.ts` | `web/src/services/api.ts` | hooks (`useChat`, `useChatActions`, `useSessionActions`, `useSessionRestore`, `useStreamActions`) and `web/src/components/Participants.tsx` | All REST calls to `/api/v1/...` |
| `web/src/types/index.ts` | `web/src/types/index.ts` | stores, hooks, components | Mirror Go response shapes |
| Vite dev proxy | `web/vite.config.ts` | dev only | `/api` -> Control API, `/livekit` -> LiveKit WS |
| `localStorage` key `corvoicer_session` | `web/src/stores/roomStore.ts` | session restore in `web/src/hooks/useSessionRestore.ts` | Persist room/participant/stream info across reloads |

### Wire shapes

The Go request/response structs named in [`http-api.md`](http-api.md) have TS
counterparts in `web/src/types/index.ts`: `createRoomResponse` ↔ `RoomInfo`,
`joinRoomResponse` ↔ `JoinResult`, `rejoinRoomResponse` ↔ `RejoinResult`,
`getMessagesResponse` ↔ `ChatHistoryResponse`, `messageItem` ↔ `ChatMessage`,
`service.StartStreamResult` ↔ `WhipInfo` and `StartStreamResult`,
`validateAdminTokenResponse` ↔ `ValidateAdminTokenResult`,
`stopStreamResponse` ↔ `StopStreamResult`, `leaveRoomResponse` ↔ `LeaveResult`,
`muteResponse` ↔ `MuteResult`, `closeRoomResponse` ↔ `CloseRoomResult`,
`kickResponse` ↔ `KickResult`, `service.SendMessageResult` ↔ `SendMessageResult`,
`api.ErrorResponse` ↔ `ApiErrorBody`. `TestWireTypesMatchTS` pins the top-level
fields of every pair (apart from explicit client-only/server-only fields;
nested object fields such as `active_stream` and `error` are matched by their
parent field name only) and fails if an exported interface in
`web/src/types/index.ts` is neither paired nor listed as client-only
(`LiveKitParams`).

## Initialization

- **Production build**: `cd web && npm run build` (runs `tsc && vite build`), then copy `web/dist/` to `server/cmd/server/dist/`; `go build ./cmd/server/`. The Go binary embeds `dist` and serves it from `GET /`.
- **Routing**: `spaHandler` trims `/`; if `fs.Open(path)` succeeds it serves the file, otherwise it rewrites the path to `/` and serves `index.html`.
- **Development**: `npm run dev` starts Vite. `web/vite.config.ts` reads `VITE_API_HOST` (default `localhost`), `VITE_API_PORT` (default `8080`), `VITE_API_SECURE` (`true` -> `https`), `VITE_LIVEKIT_HOST` (default `ws://localhost:7880`). It proxies `/api` to `<apiProtocol>://<host>:<port>` and `/livekit` (ws) to LiveKit with the `/livekit` prefix rewritten away. Vite HTTPS uses `web/.cert/cert.pem` and `web/.cert/key.pem` if present, else falls back to HTTP.
- **`run.sh`** sets `VITE_API_HOST=$DEV_HOST_IP`, `VITE_API_PORT=$SERVER_PORT`, `VITE_LIVEKIT_HOST`, `VITE_API_SECURE=true` when `USE_HTTPS=true`.

## Data Flow Across Boundary

- Browser fetch calls are relative (`/api/v1/...`), so the same code works against the embedded server and the dev proxy.
- `web/src/services/api.ts` checks `response.ok`; on failure it reads `body.error.message` (falling back to `response.statusText` when the body is not the JSON envelope or the message is absent) and throws `Error("<Action> failed: <msg>")`.
- `useLiveKitRoom` derives the LiveKit URL: `wss://${window.location.host}/livekit` on `https:` pages, else the server-provided `livekit_url`.
- Session restore: `web/src/hooks/useSessionRestore.ts` reads `localStorage['corvoicer_session']` (`{roomId, participantId, inviteToken, role, whipInfo, streamSessionId}`), calls `api.rejoinRoom(participantId)`, restores room/stream state from the response, and clears storage on leave/reset.
- `VideoPanel` persists volume in `localStorage['corvoicer-volume']`.
- Timestamps are strings (RFC 3339) in the wire contract; the client uses them for display only.

## Error Propagation

- Server errors use `{"error":{"code","message"}}`; `web/src/services/api.ts` throws `ApiError` (an `Error` subclass) whose text is `<Action> failed: <message>` and which carries the HTTP `status` and the envelope `code`, so callers branch on stable codes (terminal rejoin answers, the removal-notice probe) instead of parsing the message.
- `web/src/hooks/useSessionActions.ts` (create/join) and `web/src/hooks/useStreamActions.ts` (stream) catch API errors, log via `logger`, and reset the corresponding store state (`NOT_CONNECTED`, `FAILED`, etc.). Create/join failures also store the thrown message in `sessionError`, rendered by `web/src/components/LandingScreen.tsx` inside a `role="alert"` element (e.g. `Join room failed: Room is full`); the server error code (`ROOM_FULL`, `INVALID_TOKEN`, `INVALID_DISPLAY_NAME`, `ROOM_UNAVAILABLE`) is not shown in the UI.
- `useChat` logs history/persist failures; persistence failure leaves the message with `not_persisted: true`.
- TypeScript is the compile-time check for the contract: `npx tsc --noEmit` (and `npm run build`) must pass.

## Breaking Change Checklist

- Change a Go JSON tag or response field -> update `web/src/types/index.ts`, `web/src/services/api.ts`, the consuming components, and `specs/contracts/http-api.md`. `TestWireTypesMatchTS` fails until Go and TS agree.
- Add a new endpoint -> add the method to `web/src/services/api.ts` and its types to `web/src/types/index.ts`.
- Change the embedded assets path (`server/cmd/server/dist`) -> update `go:embed`, `fs.Sub` name, and the build/copy step in `README.md`/`DEPLOY.md`/`run.sh`.
- Change `localStorage` key or `StoredSession` shape -> keep backward compatibility or clear old data in `loadSessionFromStorage`.
- Change dev proxy env vars or paths -> update `web/vite.config.ts` and `run.sh` exports.
- Change the LiveKit URL derivation rule -> update `useLiveKitRoom.getLiveKitUrl` and `web/vite.config.ts`/nginx proxy config.
- Rename `web/src/stores/*` exports or `web/src/services/api.ts` method names -> update all callers in `web/src/App.tsx`, hooks and components.
