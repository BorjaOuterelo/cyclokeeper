# Cyclokeeper

Self-hosted MCP server for bike maintenance and parts. Go, SQLite, one user, one access key. Read `docs/design.md` before changing behaviour.

## Commands

```sh
go test -race ./...
go test ./internal/store -run TestRotatingTwoChains   # one test
golangci-lint run
CYCLOKEEPER_KEY=$(openssl rand -hex 32) go run ./cmd/cyclokeeper
```

## Layout

- `internal/maintenance`: the rules for what is due and how km add up. No I/O. Put logic here first.
- `internal/store`: SQLite. Enforces what may be saved.
- `internal/server`: MCP tools and the key check. Thin. The `instructions` text in `tools.go`, the guides in `guides/` and the `jsonschema` tags are what the assistant reads, so treat them as part of the interface. Instructions must stay short: details go in a guide. `page/bike.html` is what an app shows for `show_bike`.
- `cmd/cyclokeeper`: settings and startup.

## Rules

- **Never connect to Strava or any ride API.** Cyclokeeper is a generic log and the assistant brings the data in. Name a service only as an example.
- **An old odometer reading may say that a job is due, never that it is fine.** Say from which day the km are.
- **The code decides what is due**, not the model. Return a status, not raw numbers to interpret.
- **Fail loudly on unknown names.** A silent skip hides a due job.
- **Never edit a released migration.** Append one to `migrations` in `internal/store/store.go`, with an upgrade test.
- **A new table with the rider's data goes in `undoable`** in `internal/store/undo.go`, and needs an integer `id`. Only `odometers` stays out: readings are routine.
- **Register tools with `addTool`**, not `mcp.AddTool`, so that answers can gain fields later.
- **Never log the access key** or accept it in a URL.
- No cgo: the image is a static binary with no shell.
- Tests, docs and examples use made-up bikes, distances and hosts.

## Changes

- Add a test with each behaviour change. Tool behaviour is tested through real MCP calls in `internal/server`.
- A new or changed tool also needs the README table.
- Work on a branch. PR titles follow Conventional Commits and become the squash commit.
- Don't edit `CHANGELOG.md` or version numbers. release-please does.
