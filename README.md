# 🐠 Tidepool

**Your homelab, as a living aquarium.**

Tidepool turns every Docker container on your server into a creature swimming in an
animated reef. Plex is a big striped angelfish, Postgres a crab scuttling along the
sand, cloudflared a drifting jellyfish, Home Assistant an octopus. They grow with
memory use, swim faster when CPU is high, turn green and sink when a healthcheck
fails, and float belly-up when they crash. A journal tells you, in plain words,
what happened while you were asleep.

It's a glanceable wall-tablet toy that also works as a health view. Since v3 it
is also a **reef keeper**. A doctor fish diagnoses what's wrong and gives you
the fix to copy. Every creature keeps a year-long biography and earns a
personality. Every morning brings a newspaper about the tank. And you can ask
the tank questions in plain words.

![Night reef](docs/screenshots/night-reef.jpg)

### New in v3

| Dr. Tidepool's clinic | Ask the tank |
|---|---|
| ![The clinic: diagnoses with evidence and a fix to copy, while the doctor fish visits its patients](docs/screenshots/clinic.jpg) | ![Asking "who restarted the most this week?" lights up the answer in the tank](docs/screenshots/ask.jpg) |
| **A biography on every card** | **The Tidepool Times** |
| ![Personality traits, lifetime totals and a 30-day chart, with birthday party hats in the tank](docs/screenshots/card-biography.jpg) | ![A daily newspaper of the tank: headline, overnight, the day, and the clinic](docs/screenshots/times.jpg) |

### Since v1

| Real Docker, real drama | Creature card + journal |
|---|---|
| ![Real containers: a CPU burner zooming, OOM and crashed ghosts, a sick fish, a napper](docs/screenshots/real-docker-drama.jpg) | ![Day mode with a creature card and the journal](docs/screenshots/day-card-journal.jpg) |
| **Records & census** | **Phone** |
| ![Hall of fame and species census](docs/screenshots/records.jpg) | <img src="docs/screenshots/mobile-tank.jpg" width="180"> <img src="docs/screenshots/mobile-card.jpg" width="180"> |
| **Field guide: shapes within a role** | |
| ![Field guide showing the body shapes for each role](docs/screenshots/field-guide.jpg) | |

The "real Docker" shot is from the end-to-end test on a Mac: a CPU burner (speed
lines), an OOM-killed and a crashed container (ghosts, belly-up near the surface),
a failing healthcheck (green, tilted) and a cleanly stopped container (napping on
the sand). The water turned murky because the tank's mood dropped.

---

## Contents

- [What you get](#what-you-get)
- [Deploy](#deploy)
- [Configuration](#configuration)
- [Field guide: how to read the tank](#field-guide-how-to-read-the-tank)
- [Container labels](#container-labels)
- [Home Assistant](#home-assistant)
- [More than one Docker host](#more-than-one-docker-host)
- [API](#api)
- [Footprint](#footprint)
- [Security](#security)
- [Development](#development)
- [Troubleshooting](#troubleshooting)

## What you get

- **A live reef** rendered on a canvas: day/night light that follows your clock,
  god rays, swaying kelp, bubbles that rise faster when there's more network
  traffic, and water that gets murky when the tank is unhappy.
- **8 species by role**: fish (apps), angelfish (media + *arr), crabs (databases),
  jellyfish (proxies/VPN/DNS), octopuses (home automation), pufferfish (monitoring),
  seahorses (AI/ML), turtles (backup & sync). Picked from image and container name,
  overridable with a label.
- **17 body shapes**: within a role, the shape says what kind of app it is. Media
  players are angelfish, the *arr apps butterflyfish, downloaders barracuda,
  requests and stats clownfish, libraries discus; caches are shrimp, device
  bridges squid, log tools boxfish, and plain apps are fish, tangs or guppies.
- **Schools**: every Compose project shares a colour family, so a stack reads as a
  school, and each member gets its own shade. Big stacks are kept apart on the
  colour wheel, so two media stacks don't end up the same purple.
- **Body language**: size = memory, speed = CPU, plus a look for each condition:
  thriving, busy (speed lines, puffed-up puffers), hatching (in an egg), sick
  (green, tilted, sinking), frantic (restart loop: spinning), frozen (paused: ice
  cube), sleeping (exit 0: napping on the sand, *z z z*), ghost (crash or OOM:
  belly-up near the surface).
- **The journal**: a narrated, persistent history. *"Plex molted into shiny new
  scales: image updated"*, *"Immich ML ate too much and burst: killed by the
  kernel: out of memory"*, *"Sonarr did a backflip: container restarted"*. Filter by
  trouble / hiccups / good news. Because Tidepool remembers the last state of every
  creature, it also notices what changed **while it was offline**.
- **Water clarity** (0-100): a mood score from sick, thrashing and crashed
  creatures and recent bad events. Shown in the top bar and exposed to Home
  Assistant with an RGB colour for your lights.
- **Creature cards**: CPU, memory (with limit), network in/out, uptime, processes,
  age in the tank, incident and update counts, a 24-hour CPU/memory sparkline, the
  creature's own history, and a rename button.
- **Dr. Tidepool** (on by default): a little cleaner wrasse that does the rounds
  every two minutes and writes a plain-English note when something's wrong, with
  the evidence and a fix you can copy. It spots creatures that ran out of
  memory, sit near their memory limit, leak slowly, crash-loop, broke right
  after an image update (with a rollback snippet), fail their healthcheck,
  crashed with no restart policy, restart at the same time every night, work
  overtime, or have napped for weeks. Diagnosed creatures wear a **+** badge and
  the doctor swims over to visit them; the **Clinic** panel (`D`) lists every
  open note, and each card gets a *Doctor's note*. Notes open and close in the
  journal (`diagnosed`, `cured`; add them to `TIDEPOOL_NOTIFY_EVENTS` to be
  told). It only reads what Tidepool already reads and never changes anything.
  To spot the doctor, look for the slim blue fish with a black stripe and a
  head mirror, tagged *Dr. Tidepool*: hover it to see what it's doing, and click
  it to open the Clinic. Press the stethoscope on any creature's card to call a
  **house call**, and the doctor swims over for a checkup, sick or not (the
  patient holds still while it's examined).
- **Biographies**: Tidepool rolls each day up into a summary (CPU and memory,
  uptime, incidents) and keeps a year of them, long after the per-minute
  samples have aged out. From that history creatures earn personalities,
  shown on their card with the reason: *Night owl*, *Nine-to-fiver*, *Rock
  solid*, *Escape artist*, *Glutton*, *Featherweight*, *Workhorse*, *Couch
  potato*, *Fashionista*, *Old soul*, *Newcomer*. The card also has lifetime
  totals and a **30 days** view next to the 24-hour chart. On anniversaries in
  the tank (a week, a month, 100 and 200 days, every year) a creature wears a
  party hat, sheds the odd puff of confetti and gets a journal line
  (`birthday`). Age counts from the first time Tidepool saw a container with
  that name, or from when Docker created it if that's earlier, so a container
  recreated under the same name keeps its age. Lifetime uptime counts only the
  time Tidepool was watching.
- **Ask the tank** (the speech-bubble button, or `A`): ask questions in plain
  words. Try "what happened last night?", "who restarted the most this week?",
  "who's using the most memory?", "who worked hardest yesterday?", "is plex ok?",
  "when did sonarr last update?", "is anything wrong?", "who's been here
  longest?", "how is the nas?", "how is immich?" (a whole compose project),
  "what's near its memory limit?" or "which have no memory limit?". The creatures in the answer light up in the tank, and tapping a
  line opens that creature's card. Answers come from a small deterministic
  parser over what Tidepool already records (the snapshot, the last month of
  journal and daily rollups, and the clinic). There's no language model, and
  nothing leaves the box.
- **The Tidepool Times** (`/times`, or the newspaper button, or `T`): a daily
  paper written from the journal. It has a headline, the lead story, what
  happened overnight and during the day, notes from the clinic, comings and
  goings, celebrations, the day's records, water clarity through the day, and a
  creature of the day. Back issues by date (`/times?date=2026-12-24`), and it
  prints nicely. Set `TIDEPOOL_DIGEST=08:00` to have it delivered each morning
  through your notification webhook (before noon it sends yesterday's full
  paper; later, today's so far).
- **Records**: Elder (longest uptime), Heavyweight, Zoomies, Chatterbox, Phoenix
  (most incidents), Fashionista (most image updates), Old-timer, Hatchling, plus a
  species census and a list of schools.
- **Find**: search filters the list and dims every other creature in the tank.
  Understands `is:sick`, `is:ghost`, `is:patient`, `is:birthday`, `species:crab` (or a shape, `species:barracuda`), `project:immich`.
- **Feeding**: tap open water to drop food. Nearby creatures come to eat. (Purely
  for fun. Nothing happens to your containers.)
- **Kiosk mode** for a wall tablet: `http://nas:8765/?kiosk` hides the buttons,
  shows a clock, and fades the chrome after a few seconds.
- **Gentle on tablets**: kiosk mode and touch devices draw 30 frames a second
  (desktops 60), and the canvas resolution is capped. On a weak or
  battery-powered screen add `?eco` (20 fps, 1x resolution, no light rays or
  night glow), or tune it yourself with `?fps=24` and `?dpr=1`.
- **Log tail** (off by default, `TIDEPOOL_LOGS=true`): a Logs section on each
  card that streams the container's recent and new output while it's expanded,
  stderr in red, escape codes stripped.
- **Sound** (off by default, speaker button or `S`): soft underwater ambience
  generated in the browser, a bubble when something hatches or comes back, a low
  tone when something dies, a plop when you feed. Kiosk mode stays silent unless
  the URL has `?sound` (`?kiosk&sound`); browsers start audio after the first tap.
- **Seasons**: snow and a little tree in December, fireworks at New Year, a
  pumpkin in late October, heart bubbles in mid-February. Preview any of them with
  `?season=winter` (or `newyear`, `halloween`, `valentine`, `none`).
- **Notifications** (optional): POST to a Home Assistant webhook, ntfy, or any
  JSON endpoint when a creature gets sick, dies, is OOM-killed or starts thrashing.
  Rate-limited per creature.
- **Works on phones**: panels become bottom sheets; add it to your home screen.
- **Demo mode**: a simulated homelab with its own little dramas, for trying it
  without Docker access.
- **Small and gentle**: an 11 MB Go binary in a ~20 MB distroless image (6 MB
  compressed), about 15–25 MB of RAM, a fraction of a percent of one core, SQLite
  in a volume, and read-only access to Docker through a socket proxy. Each
  creature's history takes a few hundred bytes a day.

## Deploy

Tidepool runs anywhere Docker and Compose run: a NAS (Synology, UGREEN, QNAP,
Unraid, TrueNAS), a mini PC, a Raspberry Pi or a Mac. The image is multi-arch
(`linux/amd64` and `linux/arm64`). The web UI listens on port **8765**; set
`TIDEPOOL_PORT` in `.env` if that's taken.

Below, "the server" is the machine that runs Docker, and `/srv/tidepool` stands
for wherever you keep Compose projects there (e.g. `/volume1/docker/tidepool`
on many NAS boxes).

### Option A: pull the published image (recommended)

CI publishes the image to GitHub's container registry:

| Tag | What it is |
|---|---|
| `ghcr.io/matthbrook/tidepool:latest` | the newest release (`v*` tag) |
| `ghcr.io/matthbrook/tidepool:2.0.0`, `:2.0` | a specific release |
| `ghcr.io/matthbrook/tidepool:edge` | whatever is on `main` |

The server only needs `docker-compose.yml` and `.env`, not the source. Put them
in a folder there, for example from a computer with this repo:

```bash
ssh <you>@<server> mkdir -p /srv/tidepool
```

```bash
scp docker-compose.yml .env.example <you>@<server>:/srv/tidepool/
```

Then on the server:

```bash
cd /srv/tidepool && cp -n .env.example .env
```

```bash
docker compose pull && docker compose up -d
```

Open **http://&lt;server&gt;:8765**. No Docker access? Set `TIDEPOOL_DEMO=true`
in `.env` to try it with a simulated homelab first.

If you publish your own image (a fork), point `TIDEPOOL_IMAGE` at it. If `pull`
can't reach the image, `docker compose up -d` falls back to building from source,
which only works when the source is in the folder (option B).

### Option B: build from source on the server

```bash
cd /srv   # or wherever you keep compose projects
git clone https://github.com/MattHbrook/Tidepool.git tidepool
cd tidepool
cp .env.example .env   # optional: set TIDEPOOL_TANK_NAME, TZ, notifications...
TIDEPOOL_TAG=local docker compose up -d --build
```

Without git on the server, copy a snapshot over SSH instead:

```bash
git archive HEAD | ssh <you>@<server> 'mkdir -p /srv/tidepool && tar -x -C /srv/tidepool'
```

### Option C: a NAS's Docker app

Most NAS Docker apps (UGREEN Projects, Synology Container Manager, Unraid's
Compose plugin, Portainer stacks) accept a Compose file: create a project, point
it at the folder from option A or B, and paste `docker-compose.yml`.

### Updating

With the published image (option A), in the Tidepool folder on the server:

```bash
docker compose pull && docker compose up -d
```

To stay on a version or follow `main`, set `TIDEPOOL_TAG` in `.env` (`2.0.0`,
`edge`, ...). Built from source (option B): `git pull && docker compose up -d --build`.

Your journal, nicknames and history live in the `tidepool-data` volume (Compose
prefixes it with the folder's name) and survive updates. Tidepool will even
journal its own molt.

**Coming from 3.0.1 or earlier:** 3.0.2 swaps the socket proxy for one that
allowlists exact paths (see [Security](#security)), so take the new
`docker-compose.yml` too, not just the image. If you cloned the repo:
`git pull && docker compose pull && docker compose up -d`. Otherwise download
the new `docker-compose.yml` over your old one first (your `.env` is separate
and stays). `docker compose ps` should then show `tidepool-socket-proxy`
running `wollomatic/socket-proxy` and healthy.

### Removing

```bash
docker compose down        # keeps the data volume
docker compose down -v     # also deletes the journal and history
```

## Configuration

Everything is optional. Put settings in `.env` (see [`.env.example`](.env.example));
Compose passes them to the container.

| Variable | Default | What it does |
|---|---|---|
| `TIDEPOOL_PORT` | `8765` | Port published on the Docker host (Compose only). |
| `TIDEPOOL_TAG` | `latest` | Image tag to run: a release like `1.0.0`, `latest`, or `edge` (Compose only). |
| `TIDEPOOL_IMAGE` | `ghcr.io/matthbrook/tidepool` | Image to run, if you publish your own (Compose only). |
| `TZ` | `UTC` | Time zone for logs. The UI uses your browser's clock for day/night. |
| `TIDEPOOL_TANK_NAME` | `Tidepool` | Name in the top bar and browser tab. |
| `TIDEPOOL_HIDE` | *(none)* | Comma-separated name globs to leave out, e.g. `buildx_*,*-tmp`. |
| `TIDEPOOL_SHOW_STOPPED` | `true` | Show stopped containers as nappers and ghosts. |
| `TIDEPOOL_POLL_INTERVAL` | `5s` | How often to list containers. Docker events also trigger an immediate refresh. |
| `TIDEPOOL_STATS_INTERVAL` | `10s` | How often to sample CPU/memory/network (min `2s`). |
| `TIDEPOOL_STATS_CONCURRENCY` | `6` | Parallel stats requests. |
| `TIDEPOOL_HISTORY_RETENTION` | `7d` | Per-minute CPU/memory history to keep. Accepts `d`, `h`, `m`. |
| `TIDEPOOL_JOURNAL_RETENTION` | `90d` | Journal entries to keep. |
| `TIDEPOOL_AUTH_USER` / `TIDEPOOL_AUTH_PASSWORD` | *(off)* | HTTP basic auth for the UI and API (not `/healthz`, which then only says `ok`). Set both. Wrong passwords are slowed down and logged. |
| `TIDEPOOL_ALLOWED_HOSTS` | *(none)* | Without basic auth, Tidepool only answers to IP addresses, `localhost`, single-word names (`nas`) and home-network names (`.local`, `.lan`, `.home`, `.internal`, `.home.arpa`), plus the host in `TIDEPOOL_BASE_URL`. This stops other websites reaching it through DNS rebinding. If you open it by another name (say `tidepool.example.com` through a reverse proxy), list it here, comma separated; `*` turns the check off. |
| `TIDEPOOL_HOSTS` | *(none)* | Extra Docker hosts, `name=tcp://ip:2375` comma separated. Each gets its own zone. See [More than one Docker host](#more-than-one-docker-host). |
| `TIDEPOOL_HA_URL` | *(off)* | Home Assistant base URL, e.g. `http://homeassistant.local:8123`. Turns on the music-reactive tank. |
| `TIDEPOOL_HA_TOKEN` | *(none)* | Long-lived access token. Required with `TIDEPOOL_HA_URL`. Secret: keep it in `.env`. |
| `TIDEPOOL_HA_PLAYERS` | *(all)* | `media_player` ids or globs to follow, comma separated. |
| `TIDEPOOL_HA_DECOR` | *(none)* | Entity ids or globs to show as reef scenery (lights, doors, locks, people, a temperature sensor...). |
| `TIDEPOOL_HA_POLL` | `5s` | How often to read the players (minimum 1s). |
| `TIDEPOOL_NOTIFY_URL` | *(off)* | Webhook to POST notable events to. |
| `TIDEPOOL_NOTIFY_FORMAT` | `json` | `json` (Home Assistant / generic) or `ntfy`. |
| `TIDEPOOL_NOTIFY_EVENTS` | `sick,died,overate,frantic` | Journal kinds to send, or `all`. |
| `TIDEPOOL_NOTIFY_COOLDOWN` | `15m` | Minimum gap between repeats for the same creature and kind. |
| `TIDEPOOL_BASE_URL` | *(none)* | Public URL, used for click-through links in notifications. |
| `TIDEPOOL_LOGS` | `false` | Show a live log tail (last 80 lines, then new ones) on creature cards. Read the security note first. |
| `TIDEPOOL_DOCTOR` | `true` | Dr. Tidepool's diagnoses: the Clinic panel, notes on cards, the doctor fish. Healthcheck output is quoted in notes only when `TIDEPOOL_LOGS=true`. |
| `TIDEPOOL_DIGEST` | *(off)* | A time like `08:00`: every day at that time, send the Tidepool Times headline through `TIDEPOOL_NOTIFY_URL` (needs the webhook). Before noon it sends yesterday's full paper; later, today's so far. The notification links to the paper only if `TIDEPOOL_BASE_URL` is set. |
| `TIDEPOOL_SEASONS` | `true` | Seasonal scenery: snow and a tree in December, fireworks at New Year, a pumpkin in late October, heart bubbles in mid-February. Follows the viewer's clock; preview with `?season=winter`. |
| `TIDEPOOL_DEMO` | `false` | Simulated homelab, no Docker needed. Uses a separate database file. |
| `TIDEPOOL_LOG_LEVEL` | `info` | `debug`, `info`, `warn` or `error`. |
| `TIDEPOOL_LISTEN` | `:8765` | Listen address inside the container. |
| `TIDEPOOL_DATA_DIR` | `/data` | Where `tidepool.db` lives. |
| `DOCKER_HOST` | `tcp://socket-proxy:2375` in Compose | `unix:///path`, `tcp://host:port` or `http(s)://`. |

Invalid values stop startup with a message naming every bad setting.

**Using a socket proxy you already run.** If the server already runs a
socket proxy (often on port 2375), you can delete the `socket-proxy` service
and set `DOCKER_HOST=tcp://<server>:2375`, as long as it answers `GET` for
`/containers/json`, `/containers/{id}/json`, `/stats`, `/logs`, `/events` and
`/info`. The bundled one is recommended: it allows only those paths, only from
Tidepool, on a private network. A section-based proxy (`tecnativa` with
`CONTAINERS=1`) also exposes `/archive` and `/export`, which read files out of
containers.

## Field guide: how to read the tank

| Species | Role | Picked when the name or image mentions... |
|---|---|---|
| Fish | Apps | anything else |
| Angelfish | Media | plex, jellyfin, *arr, qbittorrent, immich, audiobookshelf, tautulli, seerr... |
| Crab | Databases & caches (live on the sand) | postgres, mariadb, redis, valkey, mongo, influx... |
| Jellyfish | Network | cloudflared, traefik, nginx, gluetun, pihole, adguard, proxy, vpn... |
| Octopus | Home automation | home-assistant, mosquitto, zigbee2mqtt, govee, music-assistant... |
| Pufferfish | Monitoring | netdata, grafana, uptime-kuma, dozzle, portainer, watchtower... |
| Seahorse | AI / ML | machine-learning, ollama, whisper, frigate, open-webui... |
| Turtle | Backup & sync | restic, borg, kopia, duplicati, syncthing, rclone... |

Within a role, the body shape tells you more. The role (and the census, the
search `species:` and the colour of the role badge) never changes:

| Role | Shape | Picked when the name or image mentions... |
|---|---|---|
| Media | Angelfish | players: plex, jellyfin, emby, navidrome... (anything not below) |
| Media | Butterflyfish | the *arr family, jackett, flaresolverr, maintainerr, recyclarr... |
| Media | Barracuda | downloaders and transcoders: qbittorrent, sabnzbd, transmission, unpackerr, tdarr... |
| Media | Clownfish | requests and stats: seerr, overseerr, ombi, tautulli, wizarr... |
| Media | Discus | libraries: immich, photoprism, audiobookshelf, kavita, komga, calibre... |
| Monitoring | Boxfish | logs and container managers: dozzle, loki, exporters, cadvisor, portainer, watchtower... |
| Databases | Shrimp | caches and search: redis, valkey, memcached, meilisearch, elasticsearch... |
| Home automation | Squid | bridges: mosquitto, mqtt, zigbee2mqtt, z-wave, govee, esphome... |
| Apps | Fish, tang, guppy | chosen by name, so plain apps aren't all one shape |

| Look | Docker state | Meaning |
|---|---|---|
| Swimming normally | running | Thriving |
| Speed lines, puffed up | running, CPU ≥ 85% of a core | Busy |
| Inside a wobbling egg | created, or `health: starting` | Hatching |
| Green, tilted, sinking, green bubbles | running, `unhealthy` | Sick |
| Spinning in a panic | restarting | Frantic |
| Ice cube | paused | Frozen |
| Grey, on the sand, *z z z* | exited 0 or 143 (SIGTERM) | Napping |
| Translucent, belly-up near the surface, ✕ eyes | exited non-zero, OOM-killed, dead | Ghost |

**Size** is logarithmic in working-set memory (32 MB ≈ normal, ~2 GB+ = max).
**Speed** follows CPU on a saturating curve. **Colour** comes from the Compose
project (stable per stack) or the name.

**Journal entries**: hatched (new container), molted (recreated with a new image:
an update), reborn (recreated, same image), woke up, napping, went belly-up (with
the exit code explained: 137 = SIGKILL, 139 = segfault...), ate too much (OOM), did
a backflip (restart), thrashing (restart loop), green around the gills (unhealthy),
perked up (healthy again), froze / thawed (pause), swam away (removed), swam back.

## Container labels

Add these to any container (in its own compose file) to customise it:

```yaml
labels:
  tidepool.species: octopus      # fish | angelfish | crab | jellyfish | octopus | puffer | seahorse | turtle
  tidepool.variant: squid        # a body shape of that species (see the shapes table above)
  tidepool.nickname: "Sir Plexalot"
  tidepool.hue: "200"            # 0-359
  tidepool.hide: "true"          # leave it out of the tank
```

You can also rename any creature from its card in the UI (stored in Tidepool's database;
an empty name restores the automatic one).

## Home Assistant

**The tank dances to your music.** Give Tidepool a Home Assistant URL and a
long-lived access token and it watches your media players (Music Assistant, Sonos,
Spotify Connect, Google speakers...). While one is playing music, creatures bob
and plants sway to the beat, the light rays pulse (in colour after dark), and a
small shell in the corner shows the track, artist and speaker.

1. In Home Assistant: your profile → **Security** → **Long-lived access tokens** →
   *Create token*. Give it a name like `tidepool`.
2. In `.env` on the server (never in git):

   ```bash
   TIDEPOOL_HA_URL=http://homeassistant.local:8123
   TIDEPOOL_HA_TOKEN=<the token>
   # optional: only these players (ids or globs); default is every media player
   TIDEPOOL_HA_PLAYERS=media_player.living_room,media_player.*_speaker
   ```

3. `docker compose up -d`.

Or, from a Mac or Linux computer with SSH access to the server, run
`scripts/set-ha-token.sh <ssh-host> <folder>` (it asks for whatever you leave
out). It uses the Home Assistant address already in `.env` or asks for one, asks
for the token with typing hidden, sends it over SSH (never on a command line),
makes `.env` readable only by you and restarts Tidepool. Stray characters from
the paste, such as a line break or an arrow key, are removed. It needs `zsh`,
which macOS has by default.

Notes:

- Tidepool only reads states (`GET /api/states`). The token stays on the server;
  the browser only sees the title, artist, album and player name.
- Video (films, TV episodes, apps) is ignored, so a TV doesn't start a dance party.
  With several players going, the one that started most recently wins.
- Home Assistant doesn't report a song's tempo, so the beat is a steady guess from
  the title: the same song always moves the same way.
- With `TIDEPOOL_HA_PLAYERS` naming exact ids, each poll reads only those entities;
  with globs or no list, it reads all states once per poll (`TIDEPOOL_HA_POLL`).
- Demo mode plays pretend tracks so you can see it without Home Assistant.

**Your home as reef scenery.** With the same URL and token, list entities in
`TIDEPOOL_HA_DECOR` and they appear on the sand, updating within a poll:

| Entity | On the reef |
|---|---|
| `light.*` | an anemone that glows in the light's colour when on and curls up when off |
| door / window / garage `binary_sensor`, `cover.*`, `lock.*` | a clam, open or shut (with a pearl) |
| `person.*`, `device_tracker.*` | a hermit crab when home, an empty shell when away |
| a temperature `sensor` | a tube coral coloured by temperature; the water tints cool or warm |
| anything else | a piece of sea glass that glows when on |

```bash
TIDEPOOL_HA_DECOR=person.*,light.kitchen,light.office_strip,binary_sensor.front_door,lock.back_door,sensor.living_room_temperature
```

Hover or tap a piece to see its name and state. Order follows your list; at most 24
pieces, so the floor stays readable. Demo mode shows a few pretend ones.

**Tank mood as a sensor**: `GET /api/ha` returns a flat object designed for a REST
sensor:

```json
{"state":"Murky","mood":53,"color":"#fbbf24","rgb":[251,191,36],"fish":10,"running":7,
 "sick":1,"ghosts":2,"sleeping":1,"sick_names":["tp-e2e-sick"],"ghost_names":["tp-e2e-crash","tp-e2e-oom"],
 "reasons":["1 sick creature","2 ghosts","3 bad events in the last hour"],
 "last_event":"...","connected":true}
```

```yaml
# configuration.yaml
sensor:
  - platform: rest
    name: Tidepool
    resource: http://<nas-ip>:8765/api/ha
    value_template: "{{ value_json.state }}"
    json_attributes: [mood, rgb, sick, ghosts, sick_names, ghost_names, reasons, last_event]
    scan_interval: 60
```

**Light the room in the tank's colour** (Govee via govee2mqtt works):

```yaml
automation:
  - alias: Tidepool mood light
    triggers:
      - trigger: state
        entity_id: sensor.tidepool
    actions:
      - action: light.turn_on
        target:
          entity_id: light.office_lamp
        data:
          rgb_color: "{{ state_attr('sensor.tidepool', 'rgb') }}"
          brightness_pct: 40
```

**Push notifications**: create an automation with a webhook trigger (e.g.
`tidepool-alerts`), then set
`TIDEPOOL_NOTIFY_URL=http://<ha-ip>:8123/api/webhook/tidepool-alerts`. The payload:

```json
{"source":"tidepool","kind":"overate","severity":"bad","title":"Sir Plex ate too much and burst",
 "message":"Killed by the kernel: out of memory","fish":"plex","nickname":"Sir Plex",
 "species":"angelfish","time":"2026-12-24T05:01:43Z","url":"http://nas:8765/#fish=plex"}
```

```yaml
automation:
  - alias: Tidepool alerts
    triggers:
      - trigger: webhook
        webhook_id: tidepool-alerts
        local_only: true
    actions:
      - action: notify.mobile_app_your_phone
        data:
          title: "🐠 {{ trigger.json.title }}"
          message: "{{ trigger.json.message }}"
          data:
            url: "{{ trigger.json.url }}"
```

For **ntfy**, set `TIDEPOOL_NOTIFY_FORMAT=ntfy` and point the URL at your topic.

## More than one Docker host

Tidepool can watch other machines too (a Mac, a Pi, a second server). Each host
gets its own zone of the tank, side by side behind a glass pane, with its own
water-clarity score; creatures stay in their own zone.

**1. On each extra machine**, run a read-only socket proxy so Tidepool can reach
its Docker API over the LAN:

```yaml
# docker-compose.yml on the extra machine
services:
  socket-proxy:
    image: wollomatic/socket-proxy:1.14.0
    restart: unless-stopped
    user: "0:0"
    read_only: true
    cap_drop: [ALL]
    security_opt: [no-new-privileges:true]
    command:
      - -listenip=0.0.0.0
      - -allowfrom=192.168.1.10    # the server that runs Tidepool, and nothing else
      - -allowGET=^/(v[0-9.]+/)?(_ping|version|info|events|containers/json|containers/[a-zA-Z0-9][a-zA-Z0-9_.-]*/(json|stats|logs))$$
      - -allowHEAD=^/(v[0-9.]+/)?_ping$$
    volumes: [/var/run/docker.sock:/var/run/docker.sock:ro]
    ports: ["192.168.1.50:2375:2375"]   # this machine's LAN address
```

This port has **no password**, so lock it down twice: `-allowfrom` refuses
every address except the Tidepool server's, and the allowlist only answers
the read-only calls Tidepool makes (list, inspect, stats, logs, events,
info). Never forward it to the internet. Avoid section-based proxies here
(`tecnativa/docker-socket-proxy` with `CONTAINERS=1`): they also answer
`/containers/{id}/archive` and `/export`, so anyone on your LAN could
download any file from any container on that machine. Even with this
allowlist, inspect shows each container's environment variables to whoever
may connect, which is why `-allowfrom` matters.

**2. On the server running Tidepool**, add the hosts to `.env` and recreate it:

```bash
TIDEPOOL_HOSTS=mac=tcp://192.168.1.50:2375,pi=tcp://192.168.1.60:2375
```

- Your existing containers keep their names, nicknames and history: nothing is
  migrated. Containers on extra hosts are named `host:container`
  (`mac:plex`), so two `plex` containers can't be confused. The journal says
  *"Plex the Wise (mac) restarted"*.
- If an extra host drops off the network, its zone is marked *offline* and its
  creatures freeze where they were instead of being journaled as gone. Only the
  main host being unreachable shows the *Can't reach Docker* banner.
- `TIDEPOOL_HIDE=plex` hides plex on every host; `mac:*` hides a whole host.
- Search understands `host:mac` (and `host:main`).
- Demo mode can fake one: `TIDEPOOL_HOSTS=pi=demo`.

## API

All JSON. Paths are relative, so it also works behind a reverse proxy sub-path.

| Method & path | Returns |
|---|---|
| `GET /healthz` | `{"ok":true,"docker":true,"fish":35}`. 503 if the database is unusable. Never behind auth. |
| `GET /api/tank` | Full snapshot: host, mood, counts, every creature with its stats. |
| `GET /api/stream` | Server-Sent Events: `tank` (snapshot), `journal` (new entries), `ping` (every 20 s). |
| `GET /api/journal?key=&severity=&before=&limit=` | Journal, newest first; `before` is an entry id for paging. |
| `GET /api/fish/{name}?hours=24` | One creature plus up to 160 history points, its last 30 journal entries, its open `diagnoses` and its `bio` (traits, the last 30 daily summaries, lifetime totals, today's anniversary). |
| `GET /api/clinic` | `{"enabled", "checkedAt", "diagnoses": [...]}`: every open diagnosis, worst first. Each has `key`, `code`, `severity`, `title`, `summary`, `evidence`, `advice`, `fix`, `fixNote`, `since`. |
| `GET /api/fish/{name}/logs?tail=50` | Server-Sent Events: `line` (`{t, s, text}`), then `end` or `failed`. Only with `TIDEPOOL_LOGS=true`; at most 8 open at once. |
| `PUT /api/fish/{name}/nickname` | Body `{"nickname":"..."}` (`application/json`, max 40 chars; empty resets). |
| `GET /api/ask?q=…` | Answer a plain-English question (up to 200 characters): `text`, `lines`, `fish` (keys to highlight), `intent` and `suggest`. |
| `GET /api/times?date=YYYY-MM-DD` | One day's edition of the Tidepool Times (default today): `headline`, `dek`, `lead`, `overnight`, `daytime`, `clinic`, `changes`, `birthdays`, `records`, `featured`, `clarity`. |
| `GET /times` | The newspaper page. |
| `GET /api/ha` | Home Assistant summary (above). |
| `GET /api/about` | Version, non-secret settings, species list. |

## Footprint

These are measured on a Mac (arm64) with the 25-creature demo tank, v2.1.0
against v3.0.0, with both running the same way. Each line was measured
with the same method for both versions.

| | v2.1.0 | v3.0.0 |
|---|---|---|
| Server RSS (native binary, steady) | ~22 MB | ~27 MB |
| Container memory (`docker stats`, data in tmpfs so the database counts too) | ~14 MiB | ~22.5 MiB |
| Server CPU, 5-minute average | ~0.05% of a core | ~0.1% of a core |
| Database after start (demo; v3 backfills 36 h and 30 days of history) | 0.8 MB | 4.8 MB |
| Renderer script time per drawn frame (median, 1280×800) | 4.1 ms | 4.2 ms |
| Frame rate in kiosk mode | 60 fps, never idles | 30 fps, ~8 fps when idle |

What the extra memory buys: the doctor's rules run every 2 minutes over data
already in memory, the daily rollup runs once an hour, and water clarity is one
row every 5 minutes. The new art (the doctor fish, badges and party hats) costs
about nothing per frame. The frame cap and idle throttling, added with the v3 review fixes, mean a wall
tablet does less work than it did on v2.1.0.

## Security

- Tidepool **never mounts the Docker socket**. The bundled socket proxy
  (`wollomatic/socket-proxy`) does, read-only, and allowlists by method and
  path: only `GET` for `/containers/json`, `/containers/{id}/json`, `/stats`,
  `/logs`, `/events`, `/info`, `/version` and `/_ping` (plus `HEAD /_ping`),
  and only from the `tidepool` container. Verified in testing: `/archive`,
  `/export`, `/top`, `/changes`, `attach`, `/images`, `/volumes`, `/networks`,
  `/secrets`, any `POST`, `PUT` or `DELETE`, path tricks like
  `/containers/../images/json`, and any other container on the network all
  get **403**.
- Inspect still includes every container's environment variables. Tidepool
  never reads them, but that's why the proxy must stay unreachable: it sits
  on a private network and answers only Tidepool.
- **Logs are off by default.** Container output often contains tokens, emails or
  internal URLs, so `TIDEPOOL_LOGS=true` shows it to anyone who can open the UI.
  Turn on basic auth or Cloudflare Access first if the UI is reachable from
  outside your LAN. Hidden containers (`TIDEPOOL_HIDE`) can't be read.
- The proxy sits on an `internal: true` network: no route in from the LAN and no
  route out to the internet. Only the UI port is published.
- The Tidepool container runs as uid 65532 on a distroless image with a read-only
  root filesystem, all capabilities dropped, `no-new-privileges`, and a 128 MB
  memory cap.
- Tidepool is read-only towards Docker by design. It can't start, stop or change
  anything. The only thing you can write is a nickname.
- The v3 features (the doctor, biographies, the Times and Ask) need **no new
  access**. They read only what Tidepool already records. Two of them follow
  existing switches. Dr. Tidepool quotes a failing healthcheck's output only
  when `TIDEPOOL_LOGS=true`. The morning digest goes only to the
  `TIDEPOOL_NOTIFY_URL` you set, and only if you set `TIDEPOOL_DIGEST`. Ask is
  a local parser, so your questions never leave the box. `TIDEPOOL_DOCTOR=false`
  turns the doctor off.
- Optional basic auth. If you publish Tidepool through Cloudflare, put it behind
  Cloudflare Access or set `TIDEPOOL_AUTH_*`: container names and images are
  mildly sensitive. Wrong passwords wait before they're refused, and only a
  few can wait at once, so guessing is limited to a few tries a second. The
  price: while someone is hammering wrong passwords, every login (yours
  too) gets *429 too many wrong passwords* until they stop, because answering
  the right one would tell the guesser it was right.
- Without basic auth, the UI refuses host names that aren't yours (see
  `TIDEPOOL_ALLOWED_HOSTS`), so a web page you visit can't read your tank
  through DNS rebinding.
- Webhook URLs are secrets: they're never logged (errors name only the host),
  and Tidepool doesn't follow a webhook's redirects. If your webhook answers
  with a redirect (say http to https), the log says so: put the final URL in
  `TIDEPOOL_NOTIFY_URL`.
- One address can hold at most 16 live tank streams (browser tabs), and
  Tidepool serves at most 512 connections at once. Behind a reverse proxy,
  every browser shares the proxy's address, so 16 tabs is the limit for the
  whole house there.
- Labels are untrusted input. Nicknames from `tidepool.nickname` are cut to 40
  characters with control and right-to-left override characters removed, and
  everything from Docker is drawn as text, never as HTML.
- Strict Content-Security-Policy, no external assets, no telemetry. Connections
  are capped and idle ones closed, so a flood of them can't push Tidepool into
  its memory limit. The full audit is in [docs/SECURITY-AUDIT.md](docs/SECURITY-AUDIT.md).

## Development

Requires Go 1.26+. No CGO (pure-Go SQLite), no Node: the UI is plain ES modules
served from the binary.

```bash
go test ./...
```

```bash
TIDEPOOL_DEMO=1 TIDEPOOL_DATA_DIR=./data go run ./cmd/tidepool
```

Then open http://localhost:8765. Against your local Docker instead:

```bash
TIDEPOOL_DATA_DIR=./data DOCKER_HOST=unix:///var/run/docker.sock go run ./cmd/tidepool
```

Multi-arch image (no emulation needed for the compile step):

```bash
docker buildx build --platform linux/amd64,linux/arm64 -t tidepool:dev .
```

Run the tests inside the build: `docker build --target test .`

### Layout

```
cmd/tidepool/          entrypoint: serve | healthcheck | version
internal/docker/       tiny read-only Docker Engine API client (list, inspect, one-shot stats, events, info)
internal/tank/         the core logic: species, sizing, conditions, journal narration (Diff), mood
internal/engine/       polling + event loop, stats sampling, persistence, pub/sub of snapshots
internal/store/        SQLite: creatures' memory, journal, per-minute samples, retention
internal/server/       HTTP API, SSE stream, Home Assistant summary, basic auth, static files
internal/notify/       webhook / ntfy notifications with per-creature cooldown
internal/demo/         a simulated homelab with scripted drama
web/static/            the UI: tank.js (scene), creatures.js (procedural drawings), app.js (panels)
```

### How it works

1. The engine lists containers every few seconds and listens to Docker's event
   stream, so changes show up within about half a second.
2. Only containers whose state or health changed are re-inspected (exit code, OOM
   flag, start time, restart count).
3. `tank.Diff` compares what Tidepool **remembers** (persisted in SQLite) with what
   Docker reports now and narrates the differences. Restarts are caught even
   between polls because the container's start time moves.
4. One-shot stats samples give CPU% (from deltas between samples, like
   `docker stats`), working-set memory (usage minus inactive file cache) and network
   rates. A per-minute sample is stored for sparklines.
5. Snapshots fan out to browsers over SSE. The browser animates everything
   locally; the server only sends state.

## Troubleshooting

| Symptom | Fix |
|---|---|
| Banner: *Can't reach Docker* | Check the `socket-proxy` container is running: `docker compose ps`, `docker compose logs socket-proxy`. |
| `open database ... permission denied` | You used a bind mount instead of the named volume. Run `chown -R 65532:65532 <dir>` on it. |
| Every creature "molted" after a server update | They really were recreated with new images, e.g. by a Watchtower run. That's the journal doing its job. |
| CPU shows 0% right after start | CPU needs two samples; wait one stats interval. |
| Too many fish | Hide noise with `TIDEPOOL_HIDE` or the `tidepool.hide` label. Creatures also shrink a little in crowded tanks. |

---

Built with care (and many fish puns) as a Christmas-eve project. See
[docs/IDEA.md](docs/IDEA.md) for why Tidepool beat the other ideas.

## License

[MIT](LICENSE) © 2026 MattHbrook. Use it, change it, share it; keep the notice.
