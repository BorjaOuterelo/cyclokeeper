# Cyclokeeper

[![CI](https://github.com/BorjaOuterelo/cyclokeeper/actions/workflows/ci.yml/badge.svg)](https://github.com/BorjaOuterelo/cyclokeeper/actions/workflows/ci.yml)

**Tell your AI assistant "I waxed the chain" and it tells you what your bike needs next.**

Strava counts the km on your bikes and lets you replace parts. It doesn't remind you of the jobs that come round again: waxing the chain, checking its wear, topping up sealant, servicing the fork. Cyclokeeper does.

```
You:  Waxed the road bike today, chain is at 0.3%.
AI:   Logged at 4,310 km. Next wax at 4,610 km.

You:  What needs doing before the weekend?
AI:   Road bike: tyre check is due (1,040 of 1,000 km).
      MTB: sealant is due in 6 days.
```

There is no app to open. Cyclokeeper is a small server you host yourself, and your AI assistant is the interface. It speaks [MCP](https://modelcontextprotocol.io), the protocol assistants use to call outside tools.

## How it works

```
You ── chat ──► AI assistant ──► Strava's official connector   (current km)
                     │
                     └─────────► Cyclokeeper ──► SQLite file    (jobs, intervals, history)
```

Your assistant reads the km and passes them to Cyclokeeper, whose code works out what is due. Each job can count **km**, **riding hours**, **days**, or a mix, in which case whichever runs out first makes it due.

**Cyclokeeper never connects to Strava.** Strava's [API policy](https://www.strava.com/legal/api_policy) doesn't allow third-party MCP servers over its data; its own connector is the permitted route. Current readings are used for the answer and not stored. Only the odometer value you log with a service is kept. With an assistant that has no Strava connector, type the km yourself.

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
2. Add a custom connector with the address `https://your-domain.example/mcp`. Choose request headers for authentication, with the header `x-api-key` and your key as the value. If it can't connect, `docker logs cyclokeeper` shows whether a key arrived and in which header.

For Claude Code:

```sh
claude mcp add --transport http cyclokeeper https://your-domain.example/mcp --header "X-Api-Key: YOUR_KEY"
```

### First conversation

> Add my bikes from Strava to Cyclokeeper. On the road bike: wax the chain every 300 km, check chain wear every 1,000 km. On the MTB: sealant every 90 days, fork service every 50 hours. Then ask me when I last did each one.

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
