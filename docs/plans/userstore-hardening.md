# Plan: harden `homelab/cqrs` for userstore

Date: 2026-12-25. Target repository: this one. Status: draft, to be approved.

## Why
Userstore needs a library that never accepts conflicting writes, never replays out of order, never keeps unsaved state and never silently loses a read model update. The defects below were found by reading `main`; none is reproduced yet, so each iteration starts with the failing test.

## Decisions (2026-12-25)
- PostgreSQL only; read and write models stay separate
- Read models are asynchronous; stale reads are accepted
- No change may limit how the library scales: no global event order, no serialised writes
- The library has no users yet: breaking changes are fine, and there is one right way rather than options
- So the outbox publisher is removed, the aggregate cache is kept and fixed (owner, 2026-12-25), and the migrations restart from a clean set
- The module path stays `github.com/davidterranova/cqrs` for now; userstore points to Gitea with a `replace` directive
- Steps 1 to 6 are built in Claude sessions as a first prototype, then the AI harness takes over
- Personal data encryption stays in userstore

## Contract
Names are indicative; signatures are fixed in each iteration's PR.

| Item | Contract |
|---|---|
| Version conflict | Unique `(aggregate_type, aggregate_id, aggregate_version)`; `Save` returns `ErrVersionConflict` and writes nothing |
| Order | Events of one aggregate are always returned and delivered by ascending version |
| Consumer | A named read model for one aggregate type, registered in the write database |
| Delivery | One row per consumer and event, written in the event transaction; deleted after the handler succeeds |
| Handler | `Handle(ctx, event) error`; delivery is at least once, so it records the last applied version with its update and ignores older ones |
| Claim | Workers take only the oldest pending event of an aggregate, with `FOR UPDATE SKIP LOCKED` |
| Failure | Retry with backoff; after the limit the delivery is marked failed, blocks that aggregate only, and is logged and counted |
| Unique value | An event may claim or release `(scope, value)`; a taken value makes `Save` return `ErrUniqueValueTaken` |
| Strong read | Explicit call by id that reads the event store, cache included since it is always brought up to date |

Delivery is the only way to feed read models, in memory and on PostgreSQL. The event store and the delivery queue are separate interfaces.

## Acceptance criteria
- [x] Two concurrent commands on the same version: one succeeds, one gets `ErrVersionConflict` (integration test)
- [x] Events saved out of order are loaded and published by version (integration test)
- [x] After a failed save, the next load shows only stored events (unit test)
- [x] No outbox publisher or former migration set is left
- [x] A handler that fails then recovers receives every event, in order (integration test)
- [x] A permanently failing event blocks its aggregate and no other (integration test)
- [x] A worker killed between its update and the acknowledgement causes no double effect (integration test)
- [x] Two workers never process one aggregate at the same time (integration test)
- [x] A consumer registered during writes misses no event (integration test)
- [x] A rebuilt read model equals the live one (integration test)
- [x] Two concurrent claims of one value: one succeeds (integration test)
- [x] An empty database is set up by one migration set (`make test`)
- [x] README and `examples/` cover the new API

## Iterations
Each is one PR: failing test and change together, lint and `make test` green. A breaking change is called out in the PR, and the first one updates the repository's `CLAUDE.md` rule against them.

**WP1, ordering.** `pg_event_repository.go`: order `Get`. The publisher's ordering and batch size defects are fixed too, until WP4a removes it.
Test: save version 2 before version 1, expect 1 then 2.

**WP2, version conflict.** Unique constraint in a clean initial migration (the former `pg/migrations` set and its adoption code are deleted), `ErrVersionConflict`, same rule in the in-memory repository.

**WP3, cache.** The cache holds only events read from the event store, never an aggregate; every load asks for newer ones, so it is right after a failed save and with several writers.

**WP4a, delivery.** Consumer and delivery tables, registration, delivery rows in `Save`, worker with claim, retry and failure state. Replaces the outbox, the publisher and the in-memory event stream; the in-memory read model and the admin republish move to it.
Registration must not race with writes: `Save` locks the consumer table in `SHARE` mode (writers do not block each other), registration inserts and so waits for writes in flight.

**WP4b, operations.** Backfill and rebuild (queue the stored events as deliveries, in batches, with the consumer paused), retry of failed deliveries, pending and failed counts, oldest pending age. Also removal of a consumer, whose deliveries otherwise pile up. Until failed deliveries can be seen and retried here, the read model of `cqrs.New` retries for ever by default.

**WP5, unique values.** Optional interface on events, claim and release inside `Save`.

**WP6, strong read.** Expose a load by id from the event store; `ErrAggregateNotFound` when there are no events.

## Status
| WP | What | Depends on | Branch | Status | PR |
|---|---|---|---|---|---|
| 1 | Ordering | | `fix/event-order` | done | #48 |
| 2 | Version conflict | | `fix/version-conflict` | done | #49 |
| 3 | Cache fix | | `fix/cache-state` | done | #51 |
| 4a | Delivery | 1, 2, 3 | `feat/userstore-hardening-wp4a-delivery`, `-wiring` | done | #52, #53 |
| 4b | Operations | 4a | `feat/userstore-hardening-wp4b-operations` | done | #54 |
| 5 | Unique values | 4a | `feat/userstore-hardening-wp5-unique-values` | done | #55 |
| 6 | Strong read | 3 | `feat/userstore-hardening-wp6-strong-read` | done | #56 |
| 7 | Acceptance check | 1 to 6 | `feat/userstore-hardening-wp7-acceptance` | in review | |

## Branch rules
- WP1 to WP3 are fixes: one branch each from `main`, PR into `main`
- WP4a to WP6: feature branch `feat/userstore-hardening`, this plan as its first commit, draft PR into `main`
- One branch per iteration, `feat/userstore-hardening-wp<n>-<topic>`; `main` is merged into the feature branch after each fix
- Set the status row to `in progress` in the iteration's first commit
- Merges are the owner's decision

## Scaling notes
- Delivery adds one row per consumer for every event; the table can be partitioned by consumer
- A large backfill creates many rows, hence the batches
- One slow or failing aggregate does not delay the others
