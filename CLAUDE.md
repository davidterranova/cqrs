# CLAUDE.md

Conventions for this repository. Usage and examples: [README.md](README.md); diagram: `doc/`.

## What this is

`github.com/davidterranova/cqrs`: a generic Go library (Go 1.21, generics) for CQRS and event sourcing.

- Public API = every exported identifier in `cqrs` (root), `eventsourcing`, `readmodel`, `pg`, `xhttp`, `xlogs`,
  `xstrings` and `admin` (the README examples must keep compiling against it).
  The README code blocks are the files of `examples/group`; keep them identical.
  Nothing is `internal/`, so treat exported names, signatures, event JSON shape and the
  `pg/migrations` schema as API.
- Breaking changes: avoid them. If unavoidable, call it out in the PR description. Never edit an
  existing migration; add a new numbered `.up.sql`/`.down.sql` pair.

## Layout and import direction

- `eventsourcing/`: core (aggregates, events, commands, event store, registry, cache, publisher).
  - `eventrepository/`: in-memory and Postgres (gorm) repositories.
  - `eventstream/`: in-memory event stream.
- `readmodel/`: generic in-memory read model and event handler.
- `cqrs` (root package, `cqrs.go`, `config.go`): `cqrs.New(ctx, cqrs.Config[T])` wires one aggregate type
  (registry, store, command handler, publisher, optional in-memory read model). Its unit test is `cqrs_test.go`.
- `pg/`: Postgres connection (`DBConfig`, `Open`), setup in code (`pg.Setup`, `CreateSchema`, `Migrations`:
  schema creation, then the library migration set in a configurable schema, each set with its own history
  table `schema_migrations_<key>`), docker bootstrap (`pg/bootstrap/`, copied into the `db` image).
  - `pg/library/`: the schema-independent library migration files, exported as `pg.EventSourcingFS`.
    Idempotent, so a database made by the former set adopts them (`libraryBaseline` looks at the tables).
  - `pg/migrations/`: the former files, hard-coded to `eventstore`, frozen (never edit). Kept only because
    the `migrate` service of `docker-compose.yml` applies them; `make test` thus also covers the upgrade.
- `admin/`: admin app: `usecase/` plus an HTTP adapter (`adapters/http`, OpenAPI in `openapi/`).
- `examples/`: the README programs (`package main`). They may import any package of this
  module; nothing imports them.
  - `examples/group`: the in-memory program of "Write model", "Read model" and "Wiring". Its unit test runs it.
  - `examples/service`: the program of "Integrating into an existing service" (Postgres in a custom schema, two
    aggregate types over one repository, two admin APIs under distinct prefixes). Its integration test runs it
    against the Postgres of `docker-compose.yml`.
- `xhttp/`: HTTP server, JSON, query and CORS helpers. `xlogs/`: logger setup. `xstrings/`: string helpers.
- Imports go one way: `admin` -> `cqrs`/`eventsourcing`/`xhttp`;
  `cqrs` -> `eventsourcing`/`eventsourcing/eventstream`/`readmodel`; `readmodel` -> `eventsourcing`;
  `eventsourcing/*` subpackages -> `eventsourcing`; `eventsourcing/eventrepository` -> `pg` (schema name
  check); `pg` -> `xstrings`. `eventsourcing` imports no
  other package of this module; the `x*` packages import none. No cycles, no upward imports.

## Logging

- `github.com/rs/zerolog` global logger (`github.com/rs/zerolog/log`); the library never configures it.
  Applications call `xlogs.Setup(...)` once, with options `xlogs.WithLevel`, `WithFormatter`
  (`text`/`json`), `WithHostname`. `xlogs.LoggerConfig` is the envconfig struct for them.
- Use `log.Debug()`/`Info()`/`Error()` with structured fields (`.Str`, `.Err(err)`) and `.Msg`.
  Default level is error, so per-event tracing belongs at debug.
- Never log secrets: connection strings, passwords, tokens. Config secrets use
  `xstrings.SecretString`; keep that type for new secret fields.

## Errors

- Sentinels are package-level `errors.New` vars in `errors.go` (`eventsourcing.ErrAggregateNotFound`,
  `readmodel.ErrNotFound`, ...). The `gochecknoglobals` linter allows this only for errors.
- Wrap with `fmt.Errorf("context: %w", err)`; add a sentinel with `fmt.Errorf("%w: detail", ErrX)`.
- Compare with `errors.Is`/`errors.As`, never `==` or string matching (`errorlint` enforces it).

## Tests

- `testify` (`assert`, `require`); table-driven where there are several cases;
  names `TestXxx` after the type or function under test.
- Every test file starts with a build tag, and `go test` without tags runs nothing:
  - `//go:build unit`: no external dependency; file `*_test.go`
    (`readmodel/inmemory_readmodel_test.go`, `eventsourcing/eventrepository/inmemory_event_repository_test.go`).
  - `//go:build integration`: needs Postgres; file `*_integration_test.go`, external test package
    (`pg_event_repository_integration_test.go`).
- Postgres comes from `docker-compose.yml` (`db`, `migrate`, `cqrs-test` services). Their images are
  built (`Dockerfile.db`, `Dockerfile.migrate`, `Dockerfile.test`) with the files they need copied in:
  no bind mounts, because the Gitea job's Docker daemon cannot see the checkout. `.env.docker` is
  the in-network config (host `db:5432`) used by compose and the Makefile. `.env` points at
  `127.0.0.1:5435`: uncomment the `ports` mapping of `db` in `docker-compose.yml`, then
  `docker compose up --build -d db && docker compose run --build migrate`, and run integration tests with the
  `.env` variables exported (the test falls back to that same URL if they are unset).

## Checks

- `make test-unit`: `go test ./... --cover -count=1 --tags=unit`; no Docker. Run by `.github/workflows/unit-test.yml`.
- `make test`: starts Postgres, migrates, runs unit and integration tests in Docker, tears down.
  Needs Docker. Run by `integration-test.yml`, in `.gitea/workflows/` and `.github/workflows/`.
  Override with `TEST_TAGS=unit` or `TEST_VERBOSE=-v`.
- Lint: `golangci-lint run --timeout 3m --build-tags=unit` with `.golangci.yml` (v2 format; enables `cyclop`, `dupl`,
  `errorlint`, `funlen`, `gochecknoglobals`, `goconst`, `gocritic`, `gocyclo`, `gosec`). No Makefile
  target; run by `.github/workflows/lint.yml`. Format with `gofmt`.
- Gitea ignores `.github/workflows/` while `.gitea/workflows/` exists, so a job meant to run on Gitea
  goes in `.gitea/workflows/`. It holds the ai-harness sync, a JSON syntax check (`*.json`, `*.json.tpl`)
  and the integration tests.

## Docs

- `README.md` is the user guide (write model, read model); update it when public API changes.
- `doc/` holds the architecture diagram (`eventsourcing.png`, source `eventsourcing.drawio`);
  regenerate the PNG when editing the drawio.
- Admin HTTP API is specified in `admin/adapters/http/openapi/events.v1.oas.yaml`; keep it in sync
  with the handlers.
