# Design

## Why

Strava tracks distance per bike. Recurring jobs, where nothing is replaced, have no home there: chain waxing, wear checks, sealant, suspension service. Riders forget them or work them out by hand.

Strava does have a parts list, but its connector doesn't expose it, so an assistant can't use it. Riders who rotate chains also end up entering a "new" chain at every wax, which loses each chain's total km.

## Goals

- Log a job in one sentence, from any device.
- Say what is due, by km, riding hours or calendar days.
- Know which parts are on each bike and how far each has gone, including parts that come off and go back on.
- Make a daily reminder possible that stays silent when nothing is due.

## Not goals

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
- **A part is a list of uses.** Each use is a stretch on one bike, closed with its distance. Total km is the sum, so rotation and moving between bikes need no special cases, and history can be imported with distances alone.
- **One part of each type per bike**, with Strava's type names. Fitting one takes off the other, so there is no separate step to forget.
- **A job can follow a part type.** It then counts the km of the part now fitted, against that part's own last service.
- **A trainer borrows parts.** It is a bike of its own, as in Strava, linked to the bike used on it. Parts that work indoors get a second open use on the trainer, so both distances add up without copying rides or moving parts back and forth. Which types wear indoors is a fixed list for direct-drive trainers.
- **MCP is a thin layer** (`internal/server`) over the rules and storage, so another interface can replace or join it.
- **Names must match.** A misspelt bike is an error, never a silent skip that hides a due job.
- **SQLite in one file**, with a pure Go driver, so the image is a single static binary with no shell.
- **One shared key.** It suits a single user, and Claude supports it for custom connectors. Assistants that require OAuth are not supported yet.
