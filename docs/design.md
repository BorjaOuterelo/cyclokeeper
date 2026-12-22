# Design

## Why

Strava tracks distance per bike and lets riders replace parts. Recurring jobs, where nothing is replaced, have no home there: chain waxing, wear checks, sealant, suspension service. Riders forget them or work them out by hand.

## Goals

- Log a job in one sentence, from any device.
- Say what is due, by km, riding hours or calendar days.
- Make a daily reminder possible that stays silent when nothing is due.

## Not goals

- Tracking parts and replacements. Strava already does it.
- Connecting to Strava. Its API policy forbids third-party MCP servers over its data.
- Several users on one server.

## Approaches considered

| Approach | Verdict |
|---|---|
| **MCP server beside Strava's connector** | Chosen. Little to build, works in any assistant that supports MCP, respects Strava's rules. |
| Web or mobile app on the Strava API | Much more to build, no AI use of the data allowed, and good apps already exist. |
| Spreadsheet edited by the assistant | Nothing to host, but easy to corrupt and tied to one assistant's integrations. |

## Decisions

- **The code decides what is due, not the model.** The assistant only fetches readings and passes them in. The rules are in `internal/maintenance`, free of I/O and fully tested.
- **Readings are not stored.** Only the odometer logged with a service is kept, because the next due point can't be computed without it.
- **MCP is a thin layer** (`internal/server`) over the rules and storage, so another interface can replace or join it.
- **Names must match.** A misspelt bike is an error, never a silent skip that hides a due job.
- **SQLite in one file**, with a pure Go driver, so the image is a single static binary with no shell.
- **One shared key.** It suits a single user, and Claude supports it for custom connectors. Assistants that require OAuth are not supported yet.
