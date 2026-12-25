# Contract: Browser Clients <-> Control API (HTTP)

## Boundary Rule

Clients (the SPA via `web/src/services/api.ts`, or any HTTP client) call the Go Control API over same-origin JSON HTTP under `/api/v1`; the Control API never calls out to client code. All request bodies are JSON, decoded with `DisallowUnknownFields`, and all responses are JSON. Errors always use the envelope `{"error":{"code":"<STABLE_CODE>","message":"<text>"}}`.

## Interfaces

| Interface | Package | Consumed By | Purpose |
| --- | --- | --- | --- |
| `POST /api/v1/auth/validate-admin-token` | `handlers.RoomHandler.ValidateAdminToken` | SPA (`validateAdminToken`) | Unlock room creation in the UI |
| `POST /api/v1/rooms` | `handlers.RoomHandler.CreateRoom` | SPA (`createRoom`) | Create a room (admin-token gated) |
| `POST /api/v1/rooms/join` | `handlers.RoomHandler.JoinRoom` | SPA (`joinRoom`) | Join by invite token |
| `POST /api/v1/rooms/rejoin` | `handlers.RoomHandler.RejoinRoom` | SPA (`rejoinRoom`) | Reconnect an existing participant session |
| `GET /api/v1/rooms/{room_id}` | `handlers.RoomHandler.GetRoom` | SPA / public | Room metadata |
| `POST /api/v1/rooms/{room_id}/leave` | `handlers.RoomHandler.LeaveRoom` | SPA (`leaveRoom`) | Leave a room |
| `POST /api/v1/rooms/{room_id}/participants/{participant_session_id}/mute` | `handlers.RoomHandler.MuteParticipant` | SPA (`muteParticipant`) | Owner mute/unmute |
| `POST /api/v1/rooms/{room_id}/stream/start` | `handlers.StreamHandler.StartStream` | SPA (`startStream`) | Reserve slot + create WHIP ingress |
| `POST /api/v1/rooms/{room_id}/stream/stop` | `handlers.StreamHandler.StopStream` | SPA (`stopStream`) | Stop the active stream |
| `POST /api/v1/rooms/{room_id}/messages` | `handlers.MessageHandler.SendMessage` | SPA (`sendChatMessage`) | Persist a chat message |
| `GET /api/v1/rooms/{room_id}/messages` | `handlers.MessageHandler.GetMessages` | SPA (`getChatHistory`) | Load chat history page |
| `POST /api/v1/webhook/livekit` | `main.livekitWebhook` | LiveKit Server | Ingress lifecycle events |
| `GET /health` | anonymous handler | ops / probes | Health check |
| `GET /` | `main.spaHandler` | browsers | Embedded SPA assets (not JSON) |

### Request / Response Details

Payload shapes are the Go request/response structs named below (the compiler
pins the field names). The SPA's TypeScript counterparts in
`web/src/types/index.ts` are pinned to the matching structs field by field by
`TestWireTypesMatchTS` (see [`web-server.md`](web-server.md#wire-shapes)):

| Endpoint | Request struct | Response struct |
| --- | --- | --- |
| `GET /health` | — | `{"status":"ok"}` |
| `POST /api/v1/auth/validate-admin-token` | `validateAdminTokenRequest` | `validateAdminTokenResponse` |
| `POST /api/v1/rooms` | `createRoomRequest` | `createRoomResponse` (`201`) |
| `POST /api/v1/rooms/join` | `joinRoomRequest` | `joinRoomResponse` |
| `POST /api/v1/rooms/rejoin` | `rejoinRoomRequest` | `rejoinRoomResponse` |
| `GET /api/v1/rooms/{room_id}` | — | `service.RoomInfo` |
| `POST /api/v1/rooms/{room_id}/leave` | `leaveRoomRequest` | `leaveRoomResponse` |
| `POST .../participants/{participant_session_id}/mute` | `muteParticipantRequest` | `muteResponse` |
| `POST .../stream/start` | `startStreamRequest` | `service.StartStreamResult` |
| `POST .../stream/stop` | `stopStreamRequest` | `stopStreamResponse` |
| `POST .../messages` | `sendMessageRequest` | `service.SendMessageResult` (`201`) |
| `GET .../messages` | — | `getMessagesResponse` |
| `POST /api/v1/webhook/livekit` | LiveKit webhook payload | `200` (empty body) |
| `GET /` | — | embedded SPA assets |

Validation and error codes per endpoint:

- `POST /api/v1/auth/validate-admin-token`: constant-time compare against `ADMIN_TOKEN`; `400 INVALID_REQUEST`.
- `POST /api/v1/rooms`: `owner_display_name` 1–50 UTF-8 runes (`400 INVALID_DISPLAY_NAME`); constant-time admin token compare (`403 INVALID_ADMIN_TOKEN`); `500 CREATE_ROOM_FAILED`, `500 TOKEN_GENERATION_FAILED`.
- `POST /api/v1/rooms/join`: `display_name` 1–50 UTF-8 runes (`400 INVALID_DISPLAY_NAME`), `400 MISSING_TOKEN`; `401 INVALID_TOKEN`, `410 ROOM_UNAVAILABLE`, `409 ROOM_FULL`, `500 JOIN_FAILED`, `500 TOKEN_GENERATION_FAILED`. `active_stream` is omitted when the room has no active stream; `muted_by_owner` is `false` on a fresh join.
- `POST /api/v1/rooms/rejoin`: `400 MISSING_SESSION_ID`; `404 PARTICIPANT_NOT_FOUND`, `404 ROOM_NOT_FOUND`, `410 ROOM_UNAVAILABLE`, `410 ROOM_EXPIRED`, `409 ROOM_FULL`, `500 REJOIN_FAILED`, `500 TOKEN_GENERATION_FAILED`. `active_stream` is present only when the rejoining participant is the active broadcaster.
- `GET /api/v1/rooms/{room_id}`: no authentication; `400 MISSING_ROOM_ID`, `404 ROOM_NOT_FOUND`, `500 GET_ROOM_FAILED`.
- `POST /api/v1/rooms/{room_id}/leave`: `400 MISSING_SESSION_ID`, `404 PARTICIPANT_NOT_FOUND`, `500 LEAVE_FAILED`. A broadcaster's leave also deletes the ingress, ends the stream and clears the slot.
- `POST .../participants/{participant_session_id}/mute`: `400 MISSING_ROOM_ID`, `400 MISSING_PARTICIPANT_ID`, `400 MISSING_REQUESTER_ID`, `403 NOT_OWNER`, `404 ROOM_NOT_FOUND`, `404 PARTICIPANT_NOT_FOUND`, `500 MUTE_FAILED`.
- `POST .../stream/start`: `400 MISSING_SESSION_ID`, `403 NOT_OWNER`, `409 STREAM_SLOT_OCCUPIED`, `404 ROOM_NOT_FOUND`, `500 START_STREAM_FAILED`.
- `POST .../stream/stop`: `400 MISSING_FIELDS`, `403 NOT_BROADCASTER`, `404 STREAM_NOT_FOUND`, `500 STOP_STREAM_FAILED`.
- `POST .../messages`: `400 MISSING_FIELDS` (`participant_session_id` or `client_message_id` is missing), `400 INVALID_MESSAGE` (text is empty or longer than 2000 characters), `404 PARTICIPANT_NOT_FOUND` (sender is not an existing, active participant of this room), `500 SEND_FAILED` (also duplicate `client_message_id`).
- `GET .../messages`: query `limit` (1–100; absent or out-of-range -> 100) and `before` (message ID cursor); newest-first (`created_at DESC`) with `display_name` joined from `participant_sessions`; `500 GET_MESSAGES_FAILED`.
- `POST /api/v1/webhook/livekit`: signature verified with `LIVEKIT_API_KEY`/`LIVEKIT_API_SECRET`; only `ingress_ended` for a `stream:` identity is processed (ends the stream, clears the slot); the handler performs no outbound LiveKit call (the ingress already ended) and always answers `200`. Not called by the SPA.

### Error Code Catalog

| Code | HTTP | Endpoint(s) |
| --- | --- | --- |
| `INVALID_REQUEST` | 400 | all JSON endpoints |
| `INVALID_DISPLAY_NAME` | 400 | create, join |
| `INVALID_MESSAGE` | 400 | messages |
| `MISSING_TOKEN` | 400 | join |
| `MISSING_SESSION_ID` | 400 | rejoin, leave, stream start |
| `MISSING_FIELDS` | 400 | stream stop, messages |
| `MISSING_ROOM_ID` | 400 | get room, mute |
| `MISSING_PARTICIPANT_ID` | 400 | mute |
| `MISSING_REQUESTER_ID` | 400 | mute |
| `INVALID_ADMIN_TOKEN` | 403 | create |
| `INVALID_TOKEN` | 401 | join |
| `ROOM_UNAVAILABLE` / `ROOM_EXPIRED` | 410 | join, rejoin |
| `ROOM_FULL` | 409 | join, rejoin |
| `NOT_OWNER` | 403 | stream start, mute |
| `NOT_BROADCASTER` | 403 | stream stop |
| `STREAM_SLOT_OCCUPIED` | 409 | stream start |
| `ROOM_NOT_FOUND` | 404 | rejoin, get room, stream start, mute |
| `PARTICIPANT_NOT_FOUND` | 404 | rejoin, leave, mute, messages |
| `STREAM_NOT_FOUND` | 404 | stream stop |
| `CREATE_ROOM_FAILED`, `TOKEN_GENERATION_FAILED`, `JOIN_FAILED`, `REJOIN_FAILED`, `GET_ROOM_FAILED`, `LEAVE_FAILED`, `MUTE_FAILED`, `START_STREAM_FAILED`, `STOP_STREAM_FAILED`, `SEND_FAILED`, `GET_MESSAGES_FAILED` | 500 | respective endpoints |
| `INTERNAL_ERROR` | 500 | recovery middleware (panic) |

## Initialization

- Routes are registered in `server/cmd/server/main.go` using Go 1.22+ `http.ServeMux` patterns; handlers call `Register(mux)`.
- Middleware wraps the mux: `Recovery -> Logger -> CORS -> mux`; CORS answers preflight `OPTIONS` with `204` — enforced by `TestCORSPreflightShortCircuits` (middleware suite).
- `/api/v1/webhook/livekit` receives an `auth.SimpleKeyProvider` built from the LiveKit API key and secret.
- `GET /` serves the embedded `dist` filesystem with SPA fallback to `index.html`.

## Data Flow Across Boundary

- Request: `snake_case` JSON; unknown fields are rejected — enforced by `TestDecodeJSONRejectsUnknownFields` (api suite).
- Response: `snake_case` JSON; times are UTC RFC 3339 — enforced by `TestFormatTimeIsUTCRFC3339` (api suite).
- Success statuses are `200` (most) or `201` (room create, message persist).
- `GET /health` writes `{"status":"ok"}` directly.

## Error Propagation

- Service sentinel errors (`domain.Err*`) are mapped to the catalog codes by the handlers using `errors.Is`.
- Non-sentinel errors are logged (where applicable) and mapped to a generic `500 <ACTION>_FAILED`; internal details are not returned.
- `api.WriteError(w, status, code, message)` produces the uniform envelope — enforced by `TestWriteErrorEnvelope` (api suite).
- The recovery middleware converts panics into `500 INTERNAL_ERROR` and logs the stack — enforced by `TestRecoveryReturnsJSONErrorEnvelope` (middleware suite).

## Breaking Change Checklist

- Change a JSON field name/tag -> update `web/src/types/index.ts`, `web/src/services/api.ts`, the consuming components, and this contract. `TestWireTypesMatchTS` (handlers suite) fails until Go and TS agree.
- Add or change an endpoint path/method -> update `web/src/services/api.ts`, `specs/INDEX.md`-linked specs, and the route registration in `server/cmd/server/main.go`.
- Add a new sentinel error -> map it in the handler and add it to the error code catalog above.
- Change validation limits (display name 1–50 UTF-8 runes, text 1–2000, limit 1–100) -> update the frontend validation/UI and this contract.
- Change the error envelope shape -> update `api.WriteError` and every `web/src/services/api.ts` error parser.
- Change the admin-token transport (currently JSON body field `admin_token`) -> update `web/src/services/api.ts`, `README.md` examples, and the create/validate handlers.
- Change the webhook path or event handling -> update the LiveKit configuration and webhook verification.
