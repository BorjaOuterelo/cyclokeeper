# Cyclokeeper

[![CI](https://github.com/BorjaOuterelo/cyclokeeper/actions/workflows/ci.yml/badge.svg)](https://github.com/BorjaOuterelo/cyclokeeper/actions/workflows/ci.yml)

**Tell your AI assistant "I waxed the chain" and it tells you what your bike needs next.**

Strava counts the km on your bikes. It doesn't remind you of the jobs that come round again: waxing the chain, checking its wear, topping up sealant, servicing the fork. Cyclokeeper does. It also keeps track of the parts on each bike, because Strava doesn't share its parts list with AI assistants.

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
You ── chat ──► AI assistant ──► Strava's official connector   (current km)
                     │
                     └─────────► Cyclokeeper ──► SQLite file    (jobs, intervals, history)
```

Your assistant reads the km and passes them to Cyclokeeper, whose code works out what is due. Each job can count **km**, **riding hours**, **days**, or a mix, in which case whichever runs out first makes it due.

**Cyclokeeper never connects to Strava.** Strava's [API policy](https://www.strava.com/legal/api_policy) doesn't allow third-party MCP servers over its data; its own connector is the permitted route. Current readings are used for the answer and not stored. Only the odometer value you log with a service or a part change is kept. With an assistant that has no Strava connector, type the km yourself.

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

1. Connect [Strava](https://support.strava.com/en-us/articles/15401531-how-do-i-connect-strava-to-an-ai-assistant) under **Customize → Connectors**. This needs a Strava subscription.
2. Add a custom connector with the address `https://your-domain.example/mcp`. Choose **API key** as the sign-in, paste your key, and send it as `x-api-key`. If there is no API key option, choose **No sign-in** and add an `x-api-key` request header with your key as the value. If it can't connect, `docker logs cyclokeeper` shows whether a key arrived and in which header.

For Claude Code:

```sh
claude mcp add --transport http cyclokeeper https://your-domain.example/mcp --header "X-Api-Key: YOUR_KEY"
```

### First conversation

> Add my bikes from Strava to Cyclokeeper. On the road bike: wax the chain every 300 km, check chain wear every 1,000 km. On the MTB: sealant every 90 days, fork service every 50 hours. Then ask me when I last did each one.

### Parts and chains in rotation

Tell your assistant when you fit or remove something, and ask how long the last one lasted. Part types are the ones Strava uses. A part can carry a replacement reminder, such as brake pads after 2,000 km.

A job can follow a part instead of the bike. Set waxing up that way and each chain keeps its own km and wax record, even while it waits on the shelf:

> Make "Wax chain" follow the chain. I rotate two chains.

To bring in a parts list from Strava, open the bike's page there, copy the table and paste it into the chat with "add these parts to Cyclokeeper".

### Indoor trainers

Add the trainer as a bike, with the same name as in Strava, and say which bike you use on it:

> The road bike goes on the Turbo.

The chain, chainrings, derailleurs, pedals and other parts that work indoors then count the km of both. Tyres, brakes and the bike's own cassette count only the road, because the rear wheel is off. The trainer can have its own cassette. This suits direct-drive trainers, where the bike replaces its rear wheel with the trainer.

Distances in virtual rides are an estimate of the wear, not a measurement.

### Daily reminder

In an assistant that can run scheduled tasks with your connectors, schedule this once a day:

> Get the current total km of each bike from Strava and call Cyclokeeper's list_due. If a job needs riding hours, add up the moving time of rides on that bike since the date it gives. If anything is due, email me a short list, due first, then soon. If nothing is due, do nothing.

## Tools

| Tool | What it does |
|---|---|
| `list_due` | Works out what is due from current readings |
| `list_jobs` | Lists bikes, jobs and intervals |
| `log_service` | Records that a job was done |
| `get_history` | Lists past services with km, cost and notes |
| `add_bike` | Adds a bike |
| `save_job` | Creates, changes or pauses a job |
| `delete_service` | Removes an entry logged by mistake |
| `list_parts` | Lists parts with their km and the services done on them |
| `fit_part` | Puts a part on, taking off the one it replaces |
| `remove_part` | Takes a part off |
| `add_past_part` | Records a part's earlier use |
| `update_part` | Changes a part's details or replacement reminder |
| `set_trainer` | Says which bike is used on an indoor trainer |
| `delete_part` | Removes a part entered by mistake |

## Settings

| Variable | Default | |
|---|---|---|
| `CYCLOKEEPER_KEY` | required | Access key, at least 32 characters |
| `CYCLOKEEPER_DB` | `cyclokeeper.db`, or `/data/cyclokeeper.db` in the container | Database file |
| `CYCLOKEEPER_ADDR` | `:8080` | Address to listen on |
| `TZ` | UTC | Time zone that decides what "today" is |

All data is in that one database file. To back it up, copy it while the container is stopped.

## Contributing

See [CONTRIBUTING.md](CONTRIBUTING.md). Released under the [MIT licence](LICENSE). Not affiliated with Strava.
