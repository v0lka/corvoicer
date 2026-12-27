# ADR-006: Separate public participant identities from session credentials

## Status

Accepted

## Context

A participant session ID authorizes requests on behalf of its holder. Earlier clients could learn other participants’ session IDs from LiveKit, message history and the room summary. Author-only edits, owner moderation and delegated broadcast control depend on knowing which participant actually submitted a command.

## Decision

Issue an independent `public_id` for every participant session. Use it as the LiveKit identity and expose it for authors, mentions and moderation or delegation targets. The caller supplies their private session credential in the JSON body of authenticated API requests. The server resolves membership, role and authority for each operation. A public label alone grants no rights.

Require active membership to read chat through `POST .../chat`. Retire anonymous `GET .../messages` with `410 UPDATE_REQUIRED`. The public room summary exposes a reservation flag without identifying the broadcaster.

On first application of migration `007_chat.sql`, close all existing rooms, backfill public identities and mark every earlier session kicked and departed. Keep the original message-to-session relationships for attribution.

## Consequences

- Clients can identify the same person in the roster and chat without disclosing a credential. Display names can still coincide.
- The upgrade interrupts active rooms. Users reload the SPA, create new rooms and share new invitations. Stored messages remain subject to normal retention.
- SQLite cannot invalidate already issued LiveKit JWTs or retire remote WHIP keys by itself. Drain existing connections and stop sources before the upgrade. See the [persistence contract](../contracts/persistence.md) and [LiveKit contract](../contracts/livekit.md).

## Alternatives Considered

- Keep using session IDs as public identities. Any observer of an ID could act as its holder.
- Backfill public identities and leave existing sessions active. Removing old IDs from future responses would leave previously disclosed credentials usable.
