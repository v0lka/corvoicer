# Chat

## Purpose

Provides room text chat: real-time delivery between connected participants via LiveKit's chat API, historical persistence in SQLite through the Control API, and retention limits.

## Key Files

- `web/src/hooks/useChat.ts` — send via LiveKit, receive `RoomEvent.ChatMessage`, load history, page older history (`loadOlder`)
- `web/src/stores/chatStore.ts` — message list, dedupe, `not_persisted` reconciliation, prepend of older pages, `hasMoreHistory`
- `web/src/components/ChatPanel.tsx` — chat UI (emoji picker, autoscroll, near-top history paging, scroll anchor)
- `web/src/hooks/useChatActions.ts` — `handleSendChat` (send + persist)
- `web/src/services/api.ts` — `sendChatMessage`, `getChatHistory` (`?limit`, `?before`)
- `server/internal/service/message.go` — `MessageService.SendMessage`, `GetHistory`
- `server/internal/api/handlers/messages.go` — message handlers
- `server/internal/domain/message.go` — `ChatMessage` entity
- `server/internal/repository/sqlite/messages.go` — message SQL, dedupe, retention
- `web/src/utils/sounds.ts` — notification sounds (join, leave, new chat message)
- `server/internal/repository/sqlite/cleanup.go` — periodic retention cleanup

## Core Types

- `domain.ChatMessage` — `server/internal/domain/message.go`.
- `ChatMessage` (wire type) — `web/src/types/index.ts`; pinned to `messageItem` by `TestWireTypesMatchTS` (handlers suite).

## Flow

```
Send:
  ChatPanel -> onSend -> useChatActions.handleSendChat
    1. useChat.sendMessage(text)
         clientMessageId = crypto.randomUUID()
         add optimistic local message { not_persisted: true }
         room.localParticipant.sendChatMessage(text)  -> other participants (RoomEvent.ChatMessage)
    2. POST /api/v1/rooms/{room_id}/messages
         {participant_session_id, client_message_id, text}
         -> MessageService.SendMessage:
              validate text 1..2000 characters (UTF-8 runes); violations return
              domain.ErrMessageEmpty / domain.ErrMessageTooLong -> 400 INVALID_MESSAGE
              require the participant exists, belongs to this room, and is active (left_at IS NULL)
              INSERT chat_messages (UNIQUE(room_id, client_message_id))
              if count > 5000: delete oldest keeping newest 5000
              return {message_id, persisted_at}
    3. chatStore.markPersisted(clientMessageId)  // clears not_persisted

Receive (real-time):
  RoomEvent.ChatMessage -> skip own identity -> addMessage (dedupe by client_message_id) -> playChatSound()

History:
  On CONNECTED -> useChat.loadHistory
     GET /api/v1/rooms/{room_id}/messages?limit=100
     server returns ORDER BY created_at DESC, joined with participant display_name
     chatStore.loadMessages reverses to chronological order
     hasMoreHistory = (page length === HISTORY_PAGE_LIMIT)
  Scrolling to the top edge -> ChatPanel.onScroll -> useChat.loadOlder
     no-op when !historyLoaded, hasMoreHistory=false, or another page is in flight
     cursor = message_id of the oldest rendered persisted message
     GET /api/v1/rooms/{room_id}/messages?limit=100&before=<cursor>   (same server contract)
     chatStore.prependMessages reverses the page, dedupes by message_id/client_message_id,
     puts it in front of the rendered messages, and records hasMoreHistory
     ChatPanel restores the viewport anchor by the scrollHeight delta
```

## Invariants

- Real-time delivery uses LiveKit's built-in chat API; persistence uses the Control API.
- Each outgoing message carries a `client_message_id` (UUID) that is unique per room — `TestChatMessageUniquePerRoom` (sqlite suite).
- Message text is 1–2000 characters counted as UTF-8 runes — `TestSendMessageCountsCharactersNotBytes` (service suite). Out-of-range text fails with `domain.ErrMessageEmpty` or `domain.ErrMessageTooLong` and maps to `400 INVALID_MESSAGE` — `TestSendMessageRejectsOversizeTextWith400` (handlers suite).
- A message can only be persisted by an existing, active participant of that room — `TestSendMessageRejectsParticipantFromOtherRoom`, `TestSendMessageRejectsInactiveParticipant`, `TestSendMessageAllowsActiveParticipantOfRoom` (service suite).
- History is returned newest-first by the server (max 100 per page) and rendered oldest-first by the client.
- Client-side history paging stays within the existing server contract: only `?limit` and `?before=<message_id>` are sent; no endpoint or response field changes.
- The history cursor is the `message_id` of the oldest rendered persisted message; optimistic (`not_persisted`) messages carry a client id and are never used as a cursor.
- An older page is prepended newest-first from the server and reversed before insertion; messages already in the store (matched by `message_id` or `client_message_id`) and duplicates inside the page are dropped, so paging never creates duplicates — `chatStore.test.ts`, `useChat.test.tsx` (`web` suite).
- `hasMoreHistory` is derived from the page size: a page shorter than `HISTORY_PAGE_LIMIT` ends paging, and `loadOlder` then returns without a request — `useChat.test.tsx`, `ChatPanel.test.tsx` (`web` suite).
- `loadOlder` is re-entrancy-safe: a second call while a page is in flight is a no-op — `useChat.test.tsx` (`web` suite).
- Prepending an older page preserves the vertical scroll position: the viewport is anchored by the `scrollHeight` delta, so the previously visible message stays on screen — `ChatPanel.test.tsx` (`web` suite).
- Autoscroll to the newest message happens only when the reader is at (or near) the bottom edge; a reader scrolled up is never pulled down by an incoming message — `ChatPanel.test.tsx` (`web` suite).
- The client deduplicates messages by `client_message_id` and `message_id`, and clears `not_persisted` only after the persist API succeeds.
- If persistence fails, the message remains delivered in real time and is marked `not_persisted` in the UI (`*`).
- Per-room message count is capped at 5000 by deleting the oldest messages after insert.
- Messages older than 30 days are deleted by the cleanup job (every 5 minutes).
- History responses include `display_name` resolved from `participant_sessions`.

## Configuration

| Parameter | Source | Default | Notes |
| --- | --- | --- | --- |
| `ChatMaxPerRoom` | constant in `config.Load` | `5000` | Enforced after each insert |
| `ChatRetentionDays` | constant in `config.Load` | `30` | Deleted by cleanup job |
| history page limit | `MessageService.GetHistory` / handler | `100` (max 100) | Query param `limit` |
| client history page size | `HISTORY_PAGE_LIMIT` in `web/src/hooks/useChat.ts` | `100` | Requested `?limit`; a short page ends paging |
| message max length | `MessageService.SendMessage` | `2000` | Validation |
| cleanup interval | `server/cmd/server/main.go` | `5m` | `CleanupRunner.Start` |

The two `config.Load` constants are enforced by `TestConfigConstants` (config suite); the text-length limit by `TestSendMessageCountsCharactersNotBytes` (service suite).

## Extension Points

- Add message fields (e.g. reactions) via a migration on `chat_messages` and matching structs on both sides.
- Add server-side search by extending `MessageRepository` and `MessageService`.
- Adjust retention limits by changing the `config.Load` constants (expose as env vars if operational tuning is needed).
- Add UI features in `ChatPanel` without changing transport: all sends still go through `useChatActions.handleSendChat` (wired as `onSend` in `App.tsx`).

## Related Specs

- [HTTP API](../contracts/http-api.md) — message endpoints
- [Persistence](../contracts/persistence.md) — `chat_messages` schema and retention
- [Data Flow](../architecture/data-flow.md) — chat flow overview
- [ADR-003](../decisions/003-sqlite-single-node.md) — SQLite persistence
