# Design

## Why

Ride apps track distance per bike. Recurring jobs, where nothing is replaced, seldom have a home there: chain waxing, wear checks, sealant, suspension service. Riders forget them or work them out by hand.

Some have a parts list, but assistants often can't read it. Strava's connector, for example, leaves it out. Riders who rotate chains also end up entering a "new" chain at every wax, which loses each chain's total km.

## Goals

- Log a job in one sentence, from any device.
- Say what is due, by km, riding hours or calendar days.
- Know which parts are on each bike and how far each has gone, including parts that come off and go back on.
- Record what was done, by whom, at what cost and with what readings.
- Make a daily reminder possible that stays silent when nothing is due.

## Not goals

- Connecting to a ride service. Cyclokeeper is a generic log, fed by the rider through an assistant. Some services also forbid it: Strava's API policy rules out third-party MCP servers over its API.
- Several users on one server.

## Approaches considered

| Approach | Verdict |
|---|---|
| **MCP server that keeps a log, fed by the assistant** | Chosen. Little to build, works in any assistant that supports MCP and with any ride source. |
| Web or mobile app on a ride service's API | Much more to build, tied to that service and its terms, and good apps already exist. |
| Spreadsheet edited by the assistant | Nothing to host, but easy to corrupt and tied to one assistant's integrations. |

## Decisions

- **The code decides what is due, not the model.** The assistant only fetches readings and passes them in. The rules are in `internal/maintenance`, free of I/O and fully tested.
- **Odometer readings are kept, one per bike and day, with their date and source.** Any chat can then answer, and the km of a month can be worked out. They are outside undo: a daily reading would push out the changes a rider wants to take back, and saving the day again corrects it.
- **An old reading may say that a job is due, never that it is fine.** Km only go up, so what was due still is. "Fine" stands for one day, which suits a nightly reminder, and then needs a new reading. A part's km by an older reading are in a field of their own, with the dates.
- **All odometers must agree.** Services, fittings and the start of a job bring one in too. One that goes down over time, or up faster than anyone rides, is refused with the name of the record it contradicts. Only a new number is refused, so an old mistake never stands in the way of other changes. Two cases warn instead. A saved reading is refused only beside other readings, because often nobody watches as it is saved. Imported parts bring km that are rarely exact.
- **The latest odometer is the latest by date, not the highest.** Otherwise one number with a digit too many would hide all the right ones after it. If it is lower than an earlier one, one of the two is wrong, and no job that depends on it is called fine.
- **One request, one answer.** Every extra call is one the assistant may forget. So saving odometers answers with what is due, logging a service with when it is next, and asking for "sealant" with how long it usually lasts. `list_due` stays for looking ahead.
- **A look ahead is kept apart from today.** It has a field of its own, says which km it assumes, and follows the same rule: it may say that a job will be due, never that it will be fine if something is missing. A bike's pace comes from its odometers of the last 90 days, and needs two at least two weeks apart.
- **Riding hours are saved in stretches**, each after one day and up to another. Ride sources seldom have a total of hours, so the assistant adds up the new rides, and stretches that follow each other are added here. The same rule holds as for old odometers. The hours of saved rides only count as "at least", because not every ride is saved.
- **Each amount counts once.** A part whose price is on the bill of a service points to that service. A part fitted on the day of a bill with no such link is asked about. A part counts in the year it was bought or, if unknown, first fitted. One that came with the bike is not a missing price. Whole bikes and sales stay out of the total.
- **Frame and serial numbers are shown only on request.** They prove who owns a bike, so they should not turn up in every chat about it. An answer only says that one is saved.
- **How long parts last counts only those that wore out.** One that was sold or upgraded says nothing about it.
- **Rides are optional.** They are a diary, and nothing depends on having them all: km come from odometers. For a ride, the log keeps whether the bike got wet, in the rider's words, with the weather as the source gave it. The rider's answer decides, because the weather misses wet roads and mud. The assistant passes all of it in.
- **A bike's page is worked out, not written.** `show_bike` puts it together from the services, parts, rides and odometers already kept, so it can't disagree with them. Km per year come with the days of the odometers behind them, because readings seldom fall on 1 January.
- **The page in the chat only shows.** It draws the answer of `show_bike`, adds no data and changes nothing: work is logged by saying so. It loads nothing from outside and puts what is in the log on the page as text, never as HTML, because a note may come from a bill or a web page. An app without pages gets the same answer to read.
- **Wet km count extra towards a job, never as distance.** The factor belongs to the job, since rain matters for wax and not for sealant. Real km, statistics and replacement distances stay true.
- **What is open is a to-do, wherever it comes from.** Advice from a workshop, checks after a crash and things to buy are one list, so nothing is overlooked. A service keeps the words of its advice, as the record of what was said; whether it is open depends only on its to-do. What comes back is a job instead.
- **Logged work never closes a to-do by itself.** Words that match may mean something else, so the answer names the to-dos that may be settled and the assistant asks. Work can also name the to-dos it closes.
- **A crash opens checks, and never a verdict.** Damage to a frame, fork or helmet may not show, so no answer calls a bike safe.
- **Diary entries hold what has no record of its own.** A receipt is a pointer, as Cyclokeeper stores no files.
- **Work done on the day of a ride counts as done after it.** Only dates are known, and cleaning up after a wet ride is the usual order.
- **Wax is tracked by filling, not by pot.** Fresh wax starts a new count, and past fillings stay to compare. It is not a part: it's on no bike and serves them all.
- **A pot's km are those its chains had ridden since their last waxing**, because that is the dirt they bring. It needs no current odometer.
- **The only wax in use is assumed, and named in the answer.** With two pots a waxing must say which: a guess would hide a pot due for a change. A job counts as a waxing if its name says so, or if it was logged with tracked wax before. The wax must have been in the pot on that day.
- **The wax sets how far a waxing lasts, and the waxing remembers it.** Each one keeps the factor of its wax on that day, so a chip added later or fresh wax never moves the due date of a chain waxed before. The assistant doesn't have to know.
- **A part is a list of uses.** Each use is a stretch on one bike, closed with its distance. Total km is the sum, so rotation and moving between bikes need no special cases, and history can be imported with distances alone.
- **One part of each type per bike**, from a fixed list of types. Fitting one takes off the other, so there is no separate step to forget. What is not on the list is `Other`, whose name says what it is: a bike has one of each name. Jobs and sharing go by type, so they don't take `Other`.
- **A new spare has no uses.** It waits on the shelf with the bike it was bought for, instead of a made-up stretch of 0 km. A new chain is not called ready, as it was never waxed.
- **A job can follow a part type.** It then counts the km of the part now fitted, against that part's own last service.
- **Parts are shared by type.** A share says that one bike's chain, pedals or other types are also used on another bike. The part gets a second open use there, so both distances add up without recording each swap, and a new part of that type is shared without asking. An indoor trainer is just a bike that borrows a drivetrain. A real swap, such as wheels, is a set instead: its parts come off and go on together.
- **Overlapping parts are a warning when recorded and an error when merged.** Imported lists often have them, and refusing the whole list would help nobody. A merged part with overlapping stretches would count km twice for good.
- **A part's number identifies it**, not its name, brand or model, which repeat.
- **Front and rear are part of the type, and each use has its own.** "Front Tire" is what riders and imported lists say, so it stays one name. A part that fits at both ends can change type when it moves, and each of its uses says what it was then. Jobs and shared parts follow the place. Wheels and derailleurs have an end for good.
- **A service is a visit with one or more pieces of work.** Each is a recurring job or one-off work with a title. Costs, who did it and advice belong to the visit; products and measurements to the work.
- **A limit comes on top of an interval, never instead of it.** The latest measurement past a limit makes the job due. How long a good one stands is a matter of when to measure again, which is what the interval says. If the job was done after a bad measurement, nobody knows whether that solved it, so a new one is asked for.
- **Limits are the rider's, and say whose figure they are.** Makers measure differently and change their minds, so none is built in. A measurement in another unit than the limit is not compared.
- **A measurement taken in a service has no day, bike or part of its own.** It takes them from the service, so correcting one corrects the other. Wear measured on its own goes to the part that its name says, such as "chain wear", so it leaves the bike with that part. A pressure or another setting stays with the bike.
- **A top-up postpones a job and never restarts it.** The limit is twice the interval, so quick fixes can't replace the real job for ever. Until somebody says how far one carries, a top-up is kept in the diary and postpones nothing.
- **Everything can be undone.** Database triggers note how to put back each row a change touches, so a new feature is covered without code of its own, provided its table is listed in `undoable`. The notes name columns, so a migration that drops or renames one has to empty them. The changes from before can then no longer be undone, but the backup made before an upgrade has them, unless backups are off.
- **Answers may gain fields, questions may not.** Clients cache output schemas, so those allow unknown fields. Input stays strict, because an ignored misspelt field would hide a mistake.
- **Text in the log is data.** Notes and titles can come from a bill or a web page, so the instructions tell the assistant never to follow them. Tools that overwrite or delete are marked as destructive, so that assistants ask first.
- **Only the rider can confirm a deletion.** Before `delete_part`, `delete_service` and `merge_parts` lose history, the app shows the rider a form, if it can. A parameter such as `confirmed` would protect nothing, because the model fills it in. Without an answer nothing happens. An app that has no forms gets no question, as it couldn't be answered.
- **A merged tool keeps its old name for a while.** An assistant that is connected holds on to its list of tools, so the old names still work, but they are not listed. Fewer tools make it easier to choose the right one.
- **A new bike has to be asked for.** `save_bike` adds and changes, and without `new` an unknown name is an error, or a typo would become a second bike.
- **MCP is a thin layer** (`internal/server`) over the rules and storage, so another interface can replace or join it.
- **Guidance has three layers.** What must be right is in the code. What every conversation needs is in the server instructions, kept under 4,096 characters because some clients cut them there. The rest is in guides, read with a tool, because every client supports tools. The same guides are served as an MCP skill, for the few assistants that load skills by themselves.
- **Names must match.** A misspelt bike or job is an error that lists the known ones, never a silent skip that hides a due job. Looking something up is more generous, since a wrong match there does no harm: "truing the wheel" finds "True rear wheel", and "tyres" both types. A new job with almost the same name as another is saved, and the answer points it out.
- **A job that follows a part has one name on all bikes.** A part takes its record along by that name, so renaming the job on one bike renames it on the others.
- **Deleting a part keeps the bills.** A service with a cost, a note or advice stays, with the work on the part as text.
- **The rider can leave with everything.** `cyclokeeper export` writes every table as JSON. It takes its tables from the same list as undo, so a new one is included, and a test checks it.
- **SQLite in one file**, with a pure Go driver, so the image is a single static binary with no shell.
- **One shared key.** It suits a single user, and Claude supports it for custom connectors. Assistants that require OAuth are not supported yet.
