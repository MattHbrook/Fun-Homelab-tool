# Tidepool — the idea

> Your homelab, as a living aquarium.

## Brainstorm

| # | Idea | One-liner | Verdict |
|---|------|-----------|---------|
| 1 | **Tidepool** | Every Docker container on the NAS becomes a creature in an animated aquarium. Memory = size, CPU = swim speed, health = how it looks. Restarts, image updates and crashes become a "tank journal". | **Picked** |
| 2 | Quest Board | Household chores as an RPG quest board with XP, loot and HA-triggered quests. | Fun, but Grocy/Donetick/KitchenOwl cover most of it. |
| 3 | Fridge Poetry | Shared magnetic-poetry board for the household, viewable on a wall tablet. | Charming, but a one-week novelty. |
| 4 | Time Capsule | Write letters/photos to your future self or family, delivered by email on a date. | Useful, but little to tinker with. |
| 5 | Pixel Garden | A garden that grows from real-life events (HA sensors, habits, workouts). | Lovely but needs lots of data plumbing before it's fun. |
| 6 | Morning Radio | A generated daily "radio show" mixing weather, calendar and Spotify. | Needs paid TTS/LLM APIs to be good; brittle. |
| 7 | Listening Shelf | A fake vinyl shelf of your Spotify history. | Spotify's API keeps shrinking; mostly exists already. |
| 8 | Leftovers Lab | Pantry/leftover tracker that nags before things spoil. | Useful, not surprising. |

## Why Tidepool

- **Fun.** The NAS runs ~40 containers. Watching them as fish (Plex as a big tropical fish,
  Postgres as a crab scuttling on the sand, cloudflared as a jellyfish) is delightful,
  and it looks great on an idle wall tablet or a spare monitor.
- **Useful, honestly.** It's an at-a-glance health view: a sick fish turns green and sinks,
  a crashed one floats as a ghost, a busy one zooms. The journal answers "what happened
  overnight?" (restarts, OOM kills, image updates) in plain words, and optional webhooks
  ping Home Assistant when a fish gets sick.
- **A fresh angle, not another dashboard.** Uptime Kuma and Dozzle already handle the
  serious side. Tidepool is the ambient, glanceable, playful one.
- **Tinker-friendly.** Nicknames, species overrides via container labels, a HA sensor
  endpoint (pipe "tank mood" into your Govee lights), kiosk mode, demo mode.
- **Safe.** Read-only. It talks to Docker only through a locked-down socket proxy that
  allows GET requests on containers/events/info and nothing else.

## Shape

- Go backend (single static binary), pure-Go SQLite, embedded vanilla-JS + Canvas UI.
- Two containers in one Compose project: `tidepool` (web UI) and `socket-proxy`
  (on an internal-only network). Only the UI port is exposed.
- NAS is `linux/amd64` (checked with `system_info`); the image is built multi-arch
  (amd64 + arm64).
