# Specifications Index

Navigation entry point for the Corvoicer specification system. Start here to find the right document for a task. Formats and rules are defined in [META.md](META.md).

## Task -> Spec Map

| Task | Read these specs |
| --- | --- |
| Understand the product and what is out of scope | [product-scope.md](architecture/product-scope.md) |
| Understand layering and import rules | [layers.md](architecture/layers.md) |
| Trace a request or media path end to end | [data-flow.md](architecture/data-flow.md) |
| Review auth, tokens, trust boundaries, accepted risks | [security-model.md](architecture/security-model.md) |
| Change ports, STUN/ICE, ingress/LiveKit or deployment topology | [network-topology.md](architecture/network-topology.md) |
| Add/change a REST endpoint or response field | [http-api.md](contracts/http-api.md), [layers.md](architecture/layers.md), [web-server.md](contracts/web-server.md) |
| Change rate limits, limiter scope or the middleware chain | [http-api.md](contracts/http-api.md), [security-model.md](architecture/security-model.md), [network-topology.md](architecture/network-topology.md) |
| Change room creation, joining, rejoining, leaving or closing | [domains/rooms/README.md](domains/rooms/README.md), [http-api.md](contracts/http-api.md), [persistence.md](contracts/persistence.md) |
| Change invite token format or expiry | [domains/rooms/invite-tokens.md](domains/rooms/invite-tokens.md), [security-model.md](architecture/security-model.md), [ADR-004](decisions/004-hmac-invite-tokens.md) |
| Change participant fields, roles or presence | [domains/participants/README.md](domains/participants/README.md), [persistence.md](contracts/persistence.md), [http-api.md](contracts/http-api.md) |
| Change owner mute / moderation | [domains/participants/moderation.md](domains/participants/moderation.md), [domains/voice.md](domains/voice.md), [livekit.md](contracts/livekit.md), [http-api.md](contracts/http-api.md) |
| Start/stop a stream, ingress, stream slot | [domains/streaming/README.md](domains/streaming/README.md), [domains/streaming/stream-states.md](domains/streaming/stream-states.md), [livekit.md](contracts/livekit.md), [http-api.md](contracts/http-api.md) |
| Change client stream states / LiveKit events | [domains/streaming/stream-states.md](domains/streaming/stream-states.md), [livekit.md](contracts/livekit.md) |
| Change voice chat, audio processing or devices | [domains/voice.md](domains/voice.md), [livekit.md](contracts/livekit.md) |
| Change chat behavior, history, limits or retention | [domains/chat.md](domains/chat.md), [http-api.md](contracts/http-api.md), [persistence.md](contracts/persistence.md) |
| Add/change a DB table, column or migration | [persistence.md](contracts/persistence.md), [ADR-003](decisions/003-sqlite-single-node.md) |
| Keep Go JSON tags and TS types in sync | [web-server.md](contracts/web-server.md), [http-api.md](contracts/http-api.md) |
| Change SPA embedding, build copy step or dev proxy | [web-server.md](contracts/web-server.md), [network-topology.md](architecture/network-topology.md), [ADR-001](decisions/001-go-control-api-embedded-spa.md) |
| Understand why LiveKit + WHIP only | [ADR-002](decisions/002-livekit-whip-ingress.md), [ADR-005](decisions/005-external-obs-whip-capture.md), [domains/streaming/README.md](domains/streaming/README.md) |
| Add a new spec or ADR | [META.md](META.md) |

## Dependency Graph

```
                        ┌───────────────────────────┐
                        │  product-scope.md         │  what the product is / is not
                        └─────────────┬─────────────┘
                                      │
                    ┌─────────────────▼─────────────────┐
                    │  architecture/                    │
                    │  layers  data-flow  security      │
                    │  network-topology  product-scope  │
                    └───────┬─────────────────┬─────────┘
                            │                 │
        ┌───────────────────▼────┐   ┌────────▼──────────────┐
        │  domains/               │   │  contracts/            │
        │  rooms, participants,   │◄─►│  http-api, livekit,    │
        │  streaming, voice, chat │   │  persistence, web-srv  │
        └───────────────────┬────┘   └────────┬──────────────┘
                            │                 │
                    ┌───────▼─────────────────▼──────┐
                    │  decisions/ (ADRs)             │  rationale for fixed choices
                    └────────────────────────────────┘

Runtime view:
  SPA (web) ──HTTP /api/v1──► Control API (Go) ──SQL──► SQLite
     │                              │
     └──── WS / WHIP ──► LiveKit ◄──┘ (SDK: tokens, ingress, room service, webhook)
```

## Directory Listing

### Root

- [META.md](META.md) — spec formats, templates, naming, update protocol
- [INDEX.md](INDEX.md) — this navigation file

### Architecture

- [layers.md](architecture/layers.md) — server and web layering, import rules, anti-patterns
- [data-flow.md](architecture/data-flow.md) — request lifecycle, room/stream/chat flows, media paths
- [security-model.md](architecture/security-model.md) — trust boundaries, auth, tokens, accepted risks
- [product-scope.md](architecture/product-scope.md) — purpose, fixed decisions, exclusions, quality guidance
- [network-topology.md](architecture/network-topology.md) — ports, dev/prod configs, NAT/STUN, deployment

### Domains

- [domains/rooms/README.md](domains/rooms/README.md) — room lifecycle (create/join/rejoin/leave/close)
- [domains/rooms/invite-tokens.md](domains/rooms/invite-tokens.md) — signed invite token format
- [domains/participants/README.md](domains/participants/README.md) — participant sessions and roles
- [domains/participants/moderation.md](domains/participants/moderation.md) — owner mute and kick controls
- [domains/streaming/README.md](domains/streaming/README.md) — stream slot and ingress lifecycle
- [domains/streaming/stream-states.md](domains/streaming/stream-states.md) — client/server stream state machines
- [domains/voice.md](domains/voice.md) — voice chat, audio processing, devices
- [domains/chat.md](domains/chat.md) — chat transport, persistence, history, retention

### Contracts

- [contracts/http-api.md](contracts/http-api.md) — REST API: endpoints, payloads, error codes
- [contracts/livekit.md](contracts/livekit.md) — LiveKit tokens, ingress, room service, webhook, client events
- [contracts/persistence.md](contracts/persistence.md) — repository interfaces, schema, migrations, cleanup
- [contracts/web-server.md](contracts/web-server.md) — SPA embed, dev proxy, Go↔TS type sync, session storage

### Decisions (ADRs)

- [decisions/_template.md](decisions/_template.md) — ADR template
- [decisions/001-go-control-api-embedded-spa.md](decisions/001-go-control-api-embedded-spa.md) — Go control API serving embedded SPA
- [decisions/002-livekit-whip-ingress.md](decisions/002-livekit-whip-ingress.md) — self-hosted LiveKit + WHIP-only ingress
- [decisions/003-sqlite-single-node.md](decisions/003-sqlite-single-node.md) — SQLite single-node persistence
- [decisions/004-hmac-invite-tokens.md](decisions/004-hmac-invite-tokens.md) — stateless HMAC invite tokens
- [decisions/005-external-obs-whip-capture.md](decisions/005-external-obs-whip-capture.md) — external OBS + WHIP credentials
