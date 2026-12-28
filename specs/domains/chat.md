# Chat

## Purpose

Provides room text chat: real-time delivery between connected participants via LiveKit text streams, historical persistence in SQLite through the Control API, and retention limits.

## Key Files

- `web/src/components/Composer.tsx` — multiline input and session phrases
- `web/src/components/ChatRow.tsx` — text, spoilers, read-once and separate retry controls
- `web/src/components/EmojiPalette.tsx` — native keyboard controls over local emoji data
- `web/src/utils/chatText.ts` — shared fragment and speech rules
- `web/src/services/speech.ts` — listener settings, queue, browser synthesis and cancellation
- `web/src/components/SpeechControls.tsx` — voice choices, test, speaker and skip controls

- `web/src/hooks/useChat.ts` — send via LiveKit, receive v2 streams and legacy text, load history, page older history (`loadOlder`)
- `web/src/stores/chatStore.ts` — message list, dedupe, `not_persisted` reconciliation, prepend of older pages, `hasMoreHistory`
- `web/src/components/ChatPanel.tsx` — chat UI (emoji picker, autoscroll, near-top history paging, scroll anchor)
- `web/src/hooks/useChatActions.ts` — `sendChat` (send + persist)
- `web/src/services/api.ts` — `sendChatMessage`, `chat` and `getChatHistory` (JSON body with session, `limit` and optional `before`)
- `server/internal/service/message.go` — `SendWithReferences`, `MatchRetry` orchestration and `Chat`
- `server/internal/api/handlers/messages.go` — message handlers
- `server/internal/domain/message.go` — `ChatMessage` entity
- `server/internal/repository/sqlite/messages.go` — message SQL, dedupe, retention
- `web/src/utils/sounds.ts` — notification sounds (join, leave, new chat message)
- `server/internal/repository/sqlite/cleanup.go` — periodic retention cleanup

- `server/internal/domain/chat.go` — wire projections and commands
- `server/internal/repository/sqlite/chat.go` — scoped snapshots and changes
- `web/src/hooks/useChatSync.ts` — typing, synchronization and speech cancellation
- `web/src/components/ChatTools.tsx` — actions, search and context

## Core Types

- `domain.ChatMessage` — `server/internal/domain/message.go`.
- `ChatMessage` (wire type) — `web/src/types/index.ts`; pinned to `domain.ChatItem` by `TestWireTypesMatchTS` (handlers suite).

## Flow

1. `Composer` keeps the draft and phrase edits in memory until leaving. Send or Enter sends plain text. With speech or Ctrl/Command+Enter requests playback for other participants. Shift+Enter inserts a newline. Composition completion never sends. Count Unicode code points. Text over 160 characters or without speakable content can only be sent as text.
2. `useChatActions.sendChat` generates one UUID v4. `useChat.sendMessage` appends an optimistic row synchronously. LiveKit `sendText` and HTTP POST proceed independently. Each has a pending, successful or failed state and its own retry with the original ID. A successful live send confirms submission to LiveKit only.
3. Receive the [LiveKit text stream](../contracts/livekit.md) and resolve its participant. Allow up to five seconds for a racing participant update, at most 32 pending lookups. Skip unknown, self and ingress sources. Deduplicate live events by author and UUID separately from merging stored rows. Announce new text without spoilers. A speech request accepted for playback suppresses the chat cue.
4. Fetch the newest page on connection and reconnect. Reconcile server IDs and timestamps on confirmation or history, preserving live flags and unmatched messages. History is silent even when it arrives after the live event. A matching history row arriving first allows one subsequent live event. Page backward by the oldest persisted server ID.
5. By default, each listener hears all marked live messages from other participants. The listener can turn automatic playback off or limit it to selected public identities. Manual reading is a one-off local action. Only a matching `localService` voice is eligible. Strip addresses, markup, long runs and `||spoilers||` before speech, including in an optional name. Render only validated HTTP(S) anchors, without previews. Never send synthesized audio to LiveKit or save requests, speech or listener settings in history.
6. Recheck membership, moderation, personal gain, deafen and listener settings at enqueue and playback. Keep one active and at most three waiting, replacing an author's waiting item and evicting the oldest on overflow. Minimum interval between starts per author is two seconds. Skip waits over five seconds in Stream or fifteen in Cinema, timed locally. Local or owner mute and removal cancel that person's speech. A temporary disconnect clears playback but preserves the listener’s choice. Exit or reload restores All marked messages. Duck only broadcast audio.

7. Use `@` to select one public recipient among numbered namesakes. The separate mention cue follows the current mode profile. A reply references the stable message ID. Display spoiler-safe excerpts, open context in a dialog and keep the main scroll position. Open history search or shortcut help from the composer toolbar without replacing the message draft. The return arrow marks the plain text button. The pushpin toggles local visibility without changing the room pin.
8. Render only explicit HTTP(S) links in a new tab with `noopener noreferrer`. Hide even unclosed spoilers from speech, announcements, search, overlays and quoted text. Never load a preview.
9. LiveKit signals typing and invalidates cached data. Fetch changes periodically and on reconnect. Merge by version without replaying speech. Deletion leaves a tombstone, clears matching playback and queued speech, and invalidates quotes, results and pins. Each emoji is a per-actor toggle. Cinema screen reactions are independent.

## Invariants

- Render local time and local date boundaries. Count each incoming live message once. History pages and outgoing messages do not increase unread counts. Clear the count only at the visible end of the log in a visible document. Preserve the viewport while reading earlier messages.
- Playing shows recent messages and the composer's quick phrases. Fullscreen can show up to three live messages for five seconds, filter by `mention_id`, show just the unread count or hide notifications. Speaker labels are independently optional. Cinema starts with just the counter. Hidden fragments stay hidden outside the log.

- Real-time delivery uses a LiveKit text stream; persistence uses the Control API.
- Each outgoing message carries a `client_message_id` (UUID) that is unique per room — `TestChatMessageUniquePerRoom` (sqlite suite).
- Message text must be nonblank and contain at most 2000 Unicode code points — `TestSendMessageCountsCharactersNotBytes` (service suite). Out-of-range text fails with `domain.ErrMessageEmpty` or `domain.ErrMessageTooLong` and maps to `400 INVALID_MESSAGE` — `TestSendMessageRejectsOversizeTextWith400` (handlers suite).
- A message can only be persisted by an existing, active participant of that room — `TestSendMessageRejectsParticipantFromOtherRoom`, `TestSendMessageRejectsInactiveParticipant`, `TestSendMessageAllowsActiveParticipantOfRoom` (service suite).
- History is returned newest-first by the server (max 100 per page) and rendered oldest-first by the client.
- Read history via authenticated `POST .../chat`. Read, search, react, edit, delete and pin require an active session of this room. Author, mention and LiveKit use the same public identity. Editing and deletion require original authorship, pinning requires ownership.
- The history cursor is the `message_id` of the oldest rendered persisted message; optimistic (`not_persisted`) messages carry a client id and are never used as a cursor.
- The store merges pages by author and client ID, or by author and confirmed server ID. Preserve newer revisions and pending delivery flags during reconciliation. See `web/src/stores/chatStore.ts`.
- The server indicates additional pages with `more`. Keep the oldest persisted cursor for pagination and a separate revision for changes. Sort confirmed rows by their immutable `sequence`. Pending messages stay at the tail until synchronized.
- `loadOlder` is re-entrancy-safe: a second call while a page is in flight is a no-op — `useChat.test.tsx` (`web` suite).
- Prepending an older page preserves the vertical scroll position: the viewport is anchored by the `scrollHeight` delta, so the previously visible message stays on screen — `ChatPanel.test.tsx` (`web` suite).
- Autoscroll to the newest message happens only when the reader is at (or near) the bottom edge; a reader scrolled up is never pulled down by an incoming message — `ChatPanel.test.tsx` (`web` suite).
- The server returns the original receipt only when room, author, client ID, unedited text and references match. A conflicting reuse returns `409 MESSAGE_ID_CONFLICT` without the existing row.
- A storage failure leaves the live message visible. Retrying storage never publishes another live message.
- After a successful insert the service checks the room count and prunes the oldest rows above 5000. A failed count or prune does not invalidate the receipt.
- Messages older than 30 days are deleted by the cleanup job (every 5 minutes).
- History responses include `display_name` resolved from `participant_sessions`.

## Configuration

| Parameter | Source | Default | Notes |
| --- | --- | --- | --- |
| `ChatMaxPerRoom` | constant in `config.Load` | `5000` | Enforced after each insert |
| `ChatRetentionDays` | constant in `config.Load` | `30` | Deleted by cleanup job |
| history page limit | `MessageService.Chat` / handler | `100` (max 100) | JSON field `limit` |
| client history page size | `HISTORY_PAGE_LIMIT` in `web/src/hooks/useChat.ts` | 100 | Prefer the response’s `more` flag. Fall back to the full-page check only when omitted. |
| message max length | `MessageService.SendWithReferences` | `2000` | Validation |
| cleanup interval | `server/cmd/server/main.go` | `5m` | `CleanupRunner.Start` |

The two `config.Load` constants are enforced by `TestConfigConstants` (config suite); the text-length limit by `TestSendMessageCountsCharactersNotBytes` (service suite).

## Extension Points

- Extend durable message data with a migration, the chat projection, the HTTP contract and TypeScript wire types. Keep live-only fields out of SQLite.
- Extend search in `MessageRepo.Chat` and `MessageService.Chat` while preserving room scope, spoiler filtering and sequence cursors.
- Adjust retention limits by changing the `config.Load` constants (expose as env vars if operational tuning is needed).
- Add UI features in `ChatPanel` without changing transport: all sends still go through `useChatActions.sendChat` (wired as `onSend` in `App.tsx`).

## Related Specs

- [HTTP API](../contracts/http-api.md) — message endpoints
- [Persistence](../contracts/persistence.md) — `chat_messages` schema and retention
- [Data Flow](../architecture/data-flow.md) — chat flow overview
- [ADR-003](../decisions/003-sqlite-single-node.md) — SQLite persistence
