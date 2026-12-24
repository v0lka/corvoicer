# ADR-004: Stateless HMAC invite tokens (no accounts)

## Status

Accepted

## Context

The product is invite-only: a room creator needs to share an invite that lets others join a specific room until the room expires, without registration or persistent accounts. The server already stores a per-room row and knows each room's expiry. It needs a cheap way to (a) let a user prove they were invited to room X, (b) allow room expiry to invalidate the invite, and (c) avoid keeping the raw token in the database.

## Decision

Mint **stateless, signed invite tokens** in the Control API:

- Token payload is `roomID:expiresUnix:hmacSHA256(roomID:expiresUnix)` signed with `INVITE_TOKEN_SECRET` (min 32 bytes) and base64url-encoded (`server/internal/service/invite.go`).
- Validation re-derives the HMAC, compares in constant time, checks the embedded expiry, and returns the `roomID`.
- Only a SHA-256 hash of the token is stored (`rooms.invite_token_hash`), never the raw token.
- Room creation is gated by a separate server-side `ADMIN_TOKEN` (constant-time compare), not by user accounts.

## Consequences

- Joining requires no lookup by token and no token table; the signed token carries the room and expiry.
- Any party holding `INVITE_TOKEN_SECRET` can forge invites, so the secret is a critical deployment secret.
- Invites cannot be individually revoked without changing the room's expiry or deleting the room; rotation of the secret invalidates all outstanding invites.
- Tokens are bearer credentials: anyone who obtains the token can join until the room expires or fills.
- The room's `expires_at` is duplicated inside the token, so the two must be generated from the same TTL value.

## Alternatives Considered

- **Opaque random tokens stored in the database** — rejected: requires a token→room lookup and a revocation table, and still needs expiry handling; the payload is larger and no simpler to validate.
- **JWT library-based tokens** — rejected: the payload is fixed (room, expiry) and needs no asymmetric keys or claims; a small HMAC format avoids a dependency and makes the structure explicit.
- **Full user accounts / login** — rejected by product scope: invite-only rooms, no registration, no persistent identity (see `architecture/product-scope.md`).
- **Room ID alone as the invite** — rejected: an unguessable-but-shareable room ID would be trivially enumerable/leakable and would carry no expiry; signing binds the invite to a room and a deadline.
