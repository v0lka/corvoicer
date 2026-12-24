# Invite Tokens

## Role

Issues and verifies the stateless HMAC-signed invite tokens that grant access to a specific room until a deadline.

## Key Files

- `server/internal/service/invite.go` — `InviteService`: `GenerateToken`, `ValidateToken`, `HashToken`
- `server/internal/service/room.go` — `CreateRoom` mints and hashes the token; `JoinRoom` validates it
- `server/internal/domain/errors.go` — `ErrInvalidInviteToken`
- `server/internal/config/config.go` — `INVITE_TOKEN_SECRET` minimum length check
- `specs/decisions/004-hmac-invite-tokens.md` — decision record

## Behavior

The token format, its payload (`roomID:expiresUnix:sig`) and the validation
order live in `server/internal/service/invite.go`. The shape is pinned by the
service-suite tests: a token embeds the room ID and expiry and validates back
to the room ID (`TestInviteTokenRoundTrip`,
`TestInviteTokenEmbedsRoomIDAndExpiry`), and validation needs no database
lookup because the token carries both fields.

The token is minted with the same `expiresAt` as the room, so token expiry and room expiry coincide.

## Error Handling

- Every malformed/expired/wrong-signature case returns `domain.ErrInvalidInviteToken` (expiry wraps it with `fmt.Errorf("%w: token expired", ...)`) — `TestInviteTokenRejectsMalformed`, `TestInviteTokenRejectsExpired`, `TestInviteTokenRejectsTamperedSignature` (service suite).
- The join handler maps `ErrInvalidInviteToken` to `401 INVALID_TOKEN`; all other token failures surface together.
- `INVITE_TOKEN_SECRET` shorter than 32 bytes prevents server startup (`config.Load`) — `TestLoadRejectsShortInviteSecret` (config suite).

## Invariants

- The token embeds the room ID and its expiry; validation requires no database lookup by token — `TestInviteTokenEmbedsRoomIDAndExpiry` (service suite).
- Signature comparison uses `hmac.Equal` (constant time) — `TestInviteTokenRejectsTamperedSignature` (service suite).
- Only the SHA-256 hash of the token is persisted; the raw token is never stored — `TestHashTokenIsSHA256OfToken` (service suite).
- A token whose `expiresUnix` is in the past is always rejected — `TestInviteTokenRejectsExpired` (service suite).
- The signing secret is at least 32 bytes — `TestLoadRejectsShortInviteSecret` (config suite).

## Related Specs

- [Rooms](README.md) — creation and joining use invites
- [HTTP API](../../contracts/http-api.md) — join endpoint
- [Security Model](../../architecture/security-model.md) — secrets and trust boundaries
- [ADR-004](../../decisions/004-hmac-invite-tokens.md) — rationale
