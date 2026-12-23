# Design

## Why

Strava tracks distance per bike. Recurring jobs, where nothing is replaced, have no home there: chain waxing, wear checks, sealant, suspension service. Riders forget them or work them out by hand.

Strava does have a parts list, but its connector doesn't expose it, so an assistant can't use it. Riders who rotate chains also end up entering a "new" chain at every wax, which loses each chain's total km.

## Goals

- Log a job in one sentence, from any device.
- Say what is due, by km, riding hours or calendar days.
- Know which parts are on each bike and how far each has gone, including parts that come off and go back on.
- Record what was done, by whom, at what cost and with what readings.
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
- **A part's km can fall back on the log, what is due cannot.** Without a current odometer, `list_parts` gives the km by the last ones logged, with their dates and in a field of its own. An old reading would hide a job that is due, so `list_due` asks for a current one.
- **Only rides with something to remember are stored**: whether the bike got wet, in the rider's words, with the weather as the source gave it. The rider's answer decides, because the weather misses wet roads and mud. The assistant passes all of it in.
- **Wet km count extra towards a job, never as distance.** The factor belongs to the job, since rain matters for wax and not for sealant. Real km, statistics and replacement distances stay true.
- **Work done on the day of a ride counts as done after it.** Only dates are known, and cleaning up after a wet ride is the usual order.
- **Wax is tracked by filling, not by pot.** Fresh wax starts a new count, and past fillings stay to compare. It is not a part: it's on no bike and serves them all.
- **A pot's km are those its chains had ridden since their last waxing**, because that is the dirt they bring. It needs no current odometer.
- **Once a job uses tracked wax, a waxing must say which.** Leaving it out is an error, since a missed waxing would hide a pot due for a change.
- **The wax sets how far a waxing lasts, and the waxing remembers it.** Each one keeps the factor of its wax on that day, so a chip added later or fresh wax never moves the due date of a chain waxed before. The assistant doesn't have to know.
- **A part is a list of uses.** Each use is a stretch on one bike, closed with its distance. Total km is the sum, so rotation and moving between bikes need no special cases, and history can be imported with distances alone.
- **One part of each type per bike**, with Strava's type names. Fitting one takes off the other, so there is no separate step to forget.
- **A job can follow a part type.** It then counts the km of the part now fitted, against that part's own last service.
- **Parts are shared by type.** A share says that one bike's chain, pedals or other types are also used on another bike. The part gets a second open use there, so both distances add up without recording each swap, and a new part of that type is shared without asking. An indoor trainer is just a bike that borrows a drivetrain. A real swap, such as wheels, is a set instead: its parts come off and go on together.
- **Overlapping parts are a warning when recorded and an error when merged.** Imported lists often have them, and refusing the whole list would help nobody. A merged part with overlapping stretches would count km twice for good.
- **A part's number identifies it**, not its name, brand or model, which repeat.
- **A service is a visit with one or more pieces of work.** Each is a recurring job or one-off work with a title. Costs, who did it and advice belong to the visit; products and measurements to the work.
- **A top-up postpones a job and never restarts it.** The limit is twice the interval, so quick fixes can't replace the real job for ever.
- **Everything can be undone.** Database triggers note how to put back each row a change touches, so a new feature is covered without code of its own, provided its table is listed in `undoable`.
- **Answers may gain fields, questions may not.** Clients cache output schemas, so those allow unknown fields. Input stays strict, because an ignored misspelt field would hide a mistake.
- **MCP is a thin layer** (`internal/server`) over the rules and storage, so another interface can replace or join it.
- **Guidance has three layers.** What must be right is in the code. What every conversation needs is in the server instructions, kept under 4,096 characters because some clients cut them there. The rest is in guides, read with a tool, because every client supports tools. The same guides are served as an MCP skill, for the few assistants that load skills by themselves.
- **Names must match.** A misspelt bike is an error, never a silent skip that hides a due job.
- **SQLite in one file**, with a pure Go driver, so the image is a single static binary with no shell.
- **One shared key.** It suits a single user, and Claude supports it for custom connectors. Assistants that require OAuth are not supported yet.
