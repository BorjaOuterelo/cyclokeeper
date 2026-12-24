# Cyclokeeper

[![CI](https://github.com/BorjaOuterelo/cyclokeeper/actions/workflows/ci.yml/badge.svg)](https://github.com/BorjaOuterelo/cyclokeeper/actions/workflows/ci.yml)

**Tell your AI assistant "I waxed the chain" and it tells you what your bike needs next.**

Ride apps count the km on your bikes. Few remind you of the jobs that come round again: waxing the chain, checking its wear, topping up sealant, servicing the fork. Cyclokeeper does, and it is your bike's diary: its parts and how far each has gone, the services done, the km and the rides you want to keep.

```
You:  Waxed the road bike today, chain is at 0.3%.
AI:   Logged at 4,310 km. Next wax at 4,610 km.

You:  What needs doing before the weekend?
AI:   Road bike: tyre check is due (1,040 of 1,000 km).
      MTB: sealant is due in 6 days.

You:  I've put chain 2 on the road bike, freshly waxed.
AI:   Done. Chain 1 is on the shelf with 1,240 km on it.
```

There is no app to open. Cyclokeeper is a small server you host yourself, and your AI assistant is the interface. It speaks [MCP](https://modelcontextprotocol.io), the protocol assistants use to call outside tools.

## How it works

```
You ── chat ──► AI assistant ──► your ride source              (km, rides)
                     │
                     └─────────► Cyclokeeper ──► SQLite file    (odometers, parts, jobs, history)
```

Your assistant brings the km and Cyclokeeper keeps them, each with its date. Its code works out what is due. Each job can count **km**, **riding hours**, **days**, or a mix, in which case whichever runs out first makes it due.

**Any ride source works.** Cyclokeeper is a plain log: it connects to no ride service and doesn't care where a number comes from. Your assistant can read it from another MCP server, such as [Strava's](https://support.strava.com/en-us/articles/15401531-how-do-i-connect-strava-to-an-ai-assistant), from a file exported by your bike computer, or from you:

> Get the total km of my bikes from Strava and save them in Cyclokeeper.
>
> The gravel bike is at 3,150 km.

What you may do with the data depends on where it comes from, so check your source's terms before you keep it. Strava's connector, for example, is for personal use of your own data under its [API policy](https://www.strava.com/legal/api_policy), which also limits how long data may be stored. It doesn't say clearly how that applies to a private log.

An answer that rests on an older reading says from which day. A job that was fine two days ago or more needs a new reading, so nothing due stays hidden.

## Install

You need Docker, and an HTTPS address if you want to use it from a web or phone assistant.

```sh
mkdir cyclokeeper && cd cyclokeeper
curl -fsSLO https://raw.githubusercontent.com/BorjaOuterelo/cyclokeeper/main/compose.yaml
printf 'CYCLOKEEPER_KEY=%s\nTZ=UTC\n' "$(openssl rand -hex 32)" > .env
chmod 600 .env
docker compose up -d
```

Then point an HTTPS reverse proxy at `http://127.0.0.1:8090`. For a Synology NAS, see [docs/synology.md](docs/synology.md).

### Connect Claude

1. If your ride service has a connector, such as Strava's, add it under **Customize → Connectors**. Without one, tell the assistant your km.
2. Add a custom connector with the address `https://your-domain.example/mcp`. Choose **API key** as the sign-in, paste your key, and send it as `x-api-key`. If there is no API key option, choose **No sign-in** and add an `x-api-key` request header with your key as the value. If it can't connect, `docker logs cyclokeeper` shows whether a key arrived and in which header.

For Claude Code:

```sh
claude mcp add --transport http cyclokeeper https://your-domain.example/mcp --header "X-Api-Key: YOUR_KEY"
```

### First conversation

> Add my road bike, at 4,120 km, and my MTB, at 1,900 km. On the road bike: wax the chain every 300 km, check chain wear every 1,000 km. On the MTB: sealant every 90 days, fork service every 50 hours. Then ask me when I last did each one.

### Parts and chains in rotation

Tell your assistant when you fit or remove something, and ask how long the last one lasted. A part can carry a replacement reminder, such as brake pads after 2,000 km.

A job can follow a part instead of the bike. Set waxing up that way and each chain keeps its own km and wax record, even while it waits on the shelf:

> Make "Wax chain" follow the chain. I rotate two chains.

To bring in a parts list you keep elsewhere, paste it into the chat with "add these parts to Cyclokeeper".

If you entered a "new" chain there at every waxing, say so. The entries become one chain with its total km and a wax record, and you can ask how far each waxing lasted:

> 2-w1 to 2-w9 are all chain 2, one entry for each wax. How many km do I get out of a wax?

Lists like that often have two chains on the bike in the same week, which counts those km twice. Cyclokeeper points it out.

Ask for one type to see how long they last:

> How many km do I get out of a rear tyre? When did I last change the cassette?

The answer has the average, the shortest and the longest, in km and days. Only parts that came off worn or damaged count.

Every part gets a permanent number, such as #12, so two chains of the same model never get mixed up. Note the price and the seller to remember what you paid and where to order it again. Say why a part came off, and later you can ask how long your tyres last.

Tyres, brakes, pads and cables can move between front and rear. They keep their km, and the history says where they were when:

> I swapped the tyres of the road bike front to rear today, at 9,500 km.

Bought a spare? Say which bike it is for, and it waits on the shelf until you fit it. When the one on the bike is due, the answer names it:

> I bought a new chain for the road bike, 32 euros. Keep it as a spare.

There are types for the usual parts, from bar tape to motor battery. For anything else, such as a bell or a child seat, say what it is.

### Quick top-ups and spares

Wax from a bottle in the middle of a trip helps, but it isn't a full waxing. Say how far it carries you:

> A quick wax on the go is good for 100 km.

Until you say so, a top-up is noted but postpones nothing. After that it postpones the job by that much, never by more than one extra interval, and doesn't restart it. And when a chain is due, Cyclokeeper says whether the one on the shelf is waxed and ready.

### Before a trip

> I'm going to ride 800 km in the Alps with the road bike, back on 20 July. What will be due?

Each job says how it stands today and how it will stand then. For the bikes you say nothing about, Cyclokeeper goes on at their pace of the last weeks, and says so.

### Rain and mud

Wet rides strip wax and wear brake pads sooner. Say how much on the job:

> Count wet km triple for waxing the chain.

When your ride source shows rain, or your ride's title mentions mud, the assistant asks whether the bike got wet. Your answer is saved with the weather, so later checks know about it: after 50 wet and 60 dry km, the wax is at 210 of 300 km. The chain's real distance stays 110 km. A light spray doesn't count as wet. After a real soaking, dry the chain and wax it again soon, whatever the km say.

### The wax in the pot

A pot of wax serves many waxings, and each chain leaves a little dirt in it. Tell the assistant what is in yours:

> I filled the pot with hot wax on 1 March and added an endurance chip. Remind me to change it after 30 waxings or 8,000 km.

An additive can make each waxing last longer:

> With the endurance chip, a waxing lasts 1.5 times as far.

Chains waxed in that pot are then due later, and the interval goes back by itself when you wax with plain wax again.

Each waxing notes which wax it used. With one pot in use, that one is assumed and named in the answer. With two, say which. "What's due" says when the pot needs fresh wax, and you can ask how far a waxing lasts with one wax or another. An additive can have a limit of its own, such as at most six stripping chips in one pot. Any brand works.

The km are what the chains had ridden before each waxing in that pot, since that riding is what brings the dirt.

### Wheels and other sets

Give the parts you swap together a set name, and swap them in one sentence:

> The spare wheels with their tyres and cassette are "Winter". Put them on the road bike.

What they replace goes to the shelf, together with everything else of the set that was on.

### Shared parts and indoor trainers

Some parts serve two bikes: one pair of pedals moved for every ride, or a whole drivetrain when the bike sits on a trainer. Share them instead of recording each swap, and they count the km of both bikes:

> I use the same pedals on the road bike and the gravel bike.
> The road bike goes on the Turbo, without its rear wheel.

Add a trainer as a bike, with the same name as in your ride source. Tyres, brakes and the bike's own cassette then count only the road, and the trainer can have its own cassette. Distances in virtual rides are an estimate of the wear, not a measurement.

### Services and workshop visits

A service can hold several things, recurring or not, with costs, products, measurements and advice:

> The shop serviced the MTB fork and bled the rear brake: 60 labour, 25 parts. They said the bushings need replacing next time.

Advice becomes a to-do.

### To-dos and the diary

Some things are done or bought once and never come back. Give them a day or a distance, or neither:

> Remind me to buy a helmet before December, and to look at the tyres of the road bike at 12,000 km.

To-dos come back with every "what's due" until they are done. When you log work that sounds like one of them, the assistant asks whether that settles it.

What is no service, part or ride goes in the diary too, with its cost and a pointer to the receipt or photo if you like:

> I crashed with the road bike yesterday at 8,400 km, slid on ice.
> I paid 90 for a bike fit. The receipt is in my bikes folder.

A crash also opens to-dos to check the bike and the helmet. And when you sell a bike, or need a claim or a workshop, ask for a summary of it: what it is, its km and parts, and who did which work when. Prices and frame numbers stay out unless you ask for them.

In apps that support [MCP Apps](https://modelcontextprotocol.io/extensions/apps/overview), "show me the gravel bike" opens a small page in the chat with what is due, the parts and the diary. Other apps answer in words.

### Measurements and limits

Note what you measure or set, such as chain wear, tyre pressure, sag or saddle height. You can then ask how it changed, or what it was before the last bike fit:

> The road bike's chain is at 0.4 % wear. What was it in spring?

Give a job a limit, and a measurement past it makes the job due, whatever its interval says:

> Check chain wear every 1,000 km, at most 0.5 %. That is what my shop says.

Cyclokeeper has no limits of its own, since makers differ, and it notes whose figure yours is.

### Money, receipts and warranties

> What did I spend on the bikes this year?

You get services, parts and what else you noted, such as a helmet, each amount once. If the price of a new chain is already on the shop's bill, say so when you save it. Whole bikes and sales are shown apart, so that they don't hide what upkeep costs. Parts without a price are counted out loud, so you know when the total is too low.

> The road bike's frame number is WX1234, and its warranty ends on 1 March 2028.

A warranty that ends within a month comes up with "what's due". Frame, register and serial numbers are only shown when you ask for them.

### Mistakes

> Undo that.

This takes back the latest change, whatever it was, and can be repeated.

Some mistakes are caught as you make them. An odometer that can't be right beside the others in the log is refused, with the record it contradicts. A service logged twice on one day, or a new job with almost the same name as another, is pointed out. If a wrong number got in anyway, no job that depends on it is called fine until it is corrected.

### Km and rides

Cyclokeeper keeps one odometer reading per bike and day, also for past days, so you can ask how far you rode in a month. You can add rides too, from any ride log:

> Add this year's rides from this file to the bike diary.

A ride is kept once, however often you add it.

Suspension service often goes by riding hours. When such a job needs them, the assistant adds up the moving time of your rides and saves it. Next time it only has to look up the hours since then.

### Daily reminder

In an assistant that can run scheduled tasks with your connectors, schedule this once a day:

> Get the current total km of each bike from my ride source and save them with Cyclokeeper's save_odometers, which answers with what is due. If a job needs riding hours, add up the moving time of rides on that bike since the date it gives, and save it with hours and hours_since. If anything is due, email me a short list, due first, then soon. If nothing is due, do nothing.

## Tools

| Tool | What it does |
|---|---|
| `list_due` | Works out what is due from the latest odometers, today or on a later day |
| `get_guide` | Gives the assistant the details on one topic: services, parts, wet rides, wax or the diary |
| `list_jobs` | Lists bikes, jobs and intervals |
| `log_service` | Records work done, from a quick top-up to a workshop visit, and says when it is next |
| `get_history` | Finds past services, one-off work part changes, diary entries and measurements: when it was last done, and how long it usually lasts |
| `update_service` | Corrects a service, or marks its advice as done |
| `show_spending` | Adds up what the bikes cost per year |
| `save_job` | Creates, changes, renames or pauses a job, or removes one made by mistake |
| `delete_service` | Removes a service logged by mistake, after asking you if the app can show a form |
| `show_bike` | Shows one bike: what it is like, its parts, what is due, km and costs per year, and its diary; as a page, if the app can show one |
| `save_bike` | Adds a bike, saves its details, renames it or retires it |
| `list_parts` | Lists parts with their km and days, the services done on them and how long each lasted, all of them or one type. Without an odometer of today, it gives the km by the last one known |
| `fit_part` | Puts a part on, taking off the one it replaces, or moves it between front and rear |
| `fit_set` | Swaps a whole set, such as winter wheels, or puts one together |
| `remove_part` | Takes a part off |
| `import_parts` | Brings in a whole parts list, a new spare for the shelf, or a part's earlier use |
| `update_part` | Changes a part's details, set or replacement reminder |
| `correct_use` | Corrects the dates, km or end (front or rear) of a part on a bike |
| `merge_parts` | Joins entries that are really one part, after asking you in the same way |
| `delete_part` | Removes a part entered by mistake, after asking you in the same way |
| `share_parts` | Shares parts between two bikes, or a bike and a trainer |
| `save_odometers` | Saves the total km of your bikes, today or on past days, and says what is due |
| `list_odometers` | Lists those readings and the km of each month |
| `save_rides` | Saves whether rides were wet or muddy, with their weather and your note, and adds rides from any ride log |
| `list_rides` | Lists the saved rides |
| `save_wax` | Records fresh wax in a pot, its additives and when to change it |
| `list_waxes` | Lists the wax in each pot, how used it is and how far its waxings lasted |
| `save_todo` | Saves something to do or buy once, and marks it as done |
| `save_measurements` | Saves what was measured or set, such as chain wear or sag, and says how jobs with a limit for it stand |
| `save_entry` | Notes a crash, race, trip, purchase, bike fit or anything else in the diary |
| `undo_last` | Takes back the latest change |

### Skill

Cyclokeeper also serves its guides as a skill, `bike-maintenance`, through MCP's [Skills extension](https://modelcontextprotocol.io/extensions/skills/overview). Assistants that support it can load it by themselves, and may ask you first. The others get the same guides from `get_guide`.

## Settings

| Variable | Default | |
|---|---|---|
| `CYCLOKEEPER_KEY` | required | Access key, at least 32 characters |
| `CYCLOKEEPER_DB` | `cyclokeeper.db`, or `/data/cyclokeeper.db` in the container | Database file |
| `CYCLOKEEPER_BACKUPS` | `backups`, beside the database | Folder for backups, or `off` |
| `CYCLOKEEPER_ADDR` | `:8080` | Address to listen on |
| `TZ` | UTC | Time zone that decides what "today" is |

All data is in that one database file. Cyclokeeper copies it once a day and before each upgrade, and keeps two weeks of daily copies. They are on the same disk, so include the folder in your own backups. To restore one, stop the container, put the copy in place of the database file and start it again.

To take everything out in an open format, export it. The file has one list for each table, as JSON:

```sh
docker exec cyclokeeper /cyclokeeper export > cyclokeeper.json
```

## Updates

Change the version in `compose.yaml`, then run `docker compose pull && docker compose up -d`.

Or let [`scripts/update.sh`](scripts/update.sh) do it from a daily scheduled task, such as `/path/to/update.sh /path/to/cyclokeeper`. It needs the database in a `data` folder beside `compose.yaml`. It copies the data first, and goes back to the old version if the new one doesn't start. Tools can change between versions, so reconnect the connector if your assistant doesn't see the new ones.

To install each release as soon as it is out, without a schedule, [`scripts/watch.sh`](scripts/watch.sh) listens for it over an outgoing connection and then runs `update.sh`. Put both scripts and [`compose.updates.yaml`](compose.updates.yaml) in the folder and follow the notes in that file. The announcement comes from the release workflow, which posts to the [ntfy](https://ntfy.sh) topic in the repository secret `UPDATE_FEED`, so this is for your own fork. It can email you the result of each one: set `MAIL_TO` and `MAIL_USER`, then run [`scripts/mail-password.sh`](scripts/mail-password.sh) in that folder.

## Contributing

See [CONTRIBUTING.md](CONTRIBUTING.md). Released under the [MIT licence](LICENSE). Not affiliated with Strava.
