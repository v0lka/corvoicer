# Cinema

## Purpose

Coordinate a group watching a film in a fixed `cinema` room. The owner or the accepted delegate operates the source manually. Playback, OBS and stream-slot events have no authority over the film phase.

## Key Files

- `server/internal/domain/cinema.go` — private session, seats and ballots
- `server/internal/service/cinema.go` — membership, version checks, transitions and clock
- `server/internal/service/cinema_poll.go` — poll rules and caller-specific projection
- `server/internal/repository/sqlite/cinema.go` — transactional state and roster
- `server/cmd/server/migrations/006_cinema.sql` — snapshot and host exit marker
- `server/internal/api/handlers/cinema.go` — validated POST and errors
- `web/src/hooks/useCinema.ts` — polling, recovery and monotonic timer
- `web/src/components/Cinema.tsx` — film controls inside the fullscreen root
- `web/src/components/FilmPoll.tsx` — creation, voting and ties
- `web/src/components/FilmReactions.tsx` — transient LiveKit reactions

## Core Types

`CinemaSession` is private. Seat and vote keys are bearer-equivalent session IDs. `CinemaView` contains phase, version, context version, server UTC time, optional absolute deadline, title, reason, active people and current poll. Namesakes get local numbering. Each person exposes name, self/host flags and status. Only the sender and owner see the sender's issue and break request. The poll includes the caller's choice. Counts and winner become available on close.

## Flow

1. On entry, reconnect and tab return, request `sync`. Poll at intervals starting at two seconds, adjusted for roster size, jitter and failures. Sort namesakes by public identity as in Team. The server reads an active roster in the same transaction as the snapshot. An owner exit marker survives a rapid rejoin. Resolve overdue transitions on access. Publish the resulting version and server time. Only newer versions or fresher samples of the same version replace a snapshot.
2. The owner can set the title or start a fresh check from `lobby` or `ended`. `collect` starts `checking` and marks the owner ready. Guests can set `ready`, `minute` or `silent`. A late join during checking adds a waiting seat. Departure removes the seat. All-ready is a notification.
3. `countdown` starts from `checking` or `waiting`. Require `confirm` if anyone has yet to answer ready or returned. `cancel` restores the previous phase. At ten seconds, the phase becomes `watching`. No seek, media start or OBS command occurs. An opt-in theater preference controls the local layout.
4. During viewing, set `watching`, `away` or `silent`. Request or withdraw a break. The owner can mark pending requests `later`. A break clears requests, records an optional reason and resets return statuses. During `break` and `waiting` participants can mark `returned`, `away` or `silent`. Extend from the existing deadline or from now in `waiting`. On expiry or early `return`, wait for a fresh owner countdown.
5. Only the owner can `finish`. The same transaction cancels delegation and marks any occupied slot for retirement, including the owner's own source. The server stops that source and blocks replacement while retirement is pending. The controller of OBS sees manual playback prompts. A delegating owner sees coordination prompts. Owner exit ends coordination. Losing the delegate ends their broadcast but leaves phase control with the owner. Chat and voice remain available.
6. In any phase the owner can start one poll with a question and 2–6 distinct options. One-based choices replace the same session's previous ballot. A reconnect keeps the vote. After closing, a sole leader wins. A tie, including zero votes, requires an owner decision among leaders before starting another poll.

## Invariants

- The control API checks open, unexpired Cinema membership on every read and change. Only the owner controls phases, resolves requests and manages polls. No session credentials occur in the response shape.
- Mutations require the current positive version. A sync omits the version or sends zero. Roster changes and elapsed deadlines can invalidate a pending command. `context_version` changes on a phase change or poll opening or closure. After `CINEMA_VERSION` the client may retry a single personal change if the context and caller’s seat fields, or their vote in a still-open poll, are unchanged. The owner reviews conflicting control actions.
- Only room membership counts toward readiness. Ingress has no participant session. Transport reconnects preserve a seat until explicit leave, kick, room closure or expiration.
- An issue is one of `audio`, `video` or `stutter`, or empty for resolved. Repetitions coalesce. Reactions bypass storage, chat and speech entirely.

## Configuration

No additional environment settings. The countdown is 10 seconds. Breaks and extensions are 5, 10 or 15 minutes. Film titles and poll options accept up to 80 Unicode characters, reasons 100 and questions 120. Reactions are limited at both clients to one per sender per 2 seconds and grouped for 3 seconds from the first reaction.

## Extension Points

Add phases and commands to the service, wire types and both localized views together. Keep the public view separate from persisted state. Changing packet semantics requires a new LiveKit topic version.

## Related Specs

- [HTTP API](../contracts/http-api.md) — request and error codes
- [Storage](../contracts/persistence.md) — migration and cleanup
- [LiveKit](../contracts/livekit.md) — transient reactions
- [Stream states](streaming/stream-states.md) — independent broadcast state
