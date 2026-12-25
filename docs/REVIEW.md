# Tidepool review (December 2026, after v2.1.0)

A read of the whole codebase (Go backend, vanilla-JS renderer, Docker and CI
setup), the test suite run 8 times under `-race`, a demo tank in Docker on a
Mac, and a look at it in a browser at desktop and phone sizes. Findings are
filed as beads under the epic `tp-cv9`.

## What's good

- **The security model holds up.** Tidepool never sees the Docker socket. It
  talks to a socket proxy that allows only GET requests, on an internal-only
  network. It runs as non-root on a read-only root filesystem with all
  capabilities dropped. The one write endpoint (rename) requires a JSON content
  type, so cross-site forms can't reach it. Basic auth compares in constant
  time, and the CSP is tight (no inline script).
- **Small and fast on the server.** The image is about 20 MB and the demo tank
  idles at about 9 MB RAM and 2-3% of one core. Docker events trigger a
  debounced refresh, inspect only runs for containers whose state changed, and
  stats requests are concurrency-capped.
- **The journal is the best part.** It persists what every creature last looked
  like, so it can narrate what changed *while Tidepool was down*. Its exit-code
  explanations ("killed (SIGKILL)", "out of memory") are genuinely useful.
- **The tests are solid.** Diffing, classification, the store, the engine (with
  a fake source), the log parser, multi-host routing and HA decor are covered.
  Nothing failed in 8 runs under `-race`.
- **The details are taken care of**: an SSE watchdog for tablets waking from
  sleep, reduced-motion support, kiosk mode, label overlap culling,
  deterministic nicknames and colours.

## What's weak

### Renderer CPU and battery (the big one for a wall tablet)
- The render loop runs at the display's full refresh rate forever, with no
  frame cap, eco mode or idle throttling. Measured on the demo tank: ~3.2 ms of
  script per frame on an M-series Mac at DPR 1, about 1,250 fill/stroke calls
  and 60 gradient allocations per frame. A cheap Android tablet at DPR 2 will be
  roughly 10x slower and will run warm all day. (`tp-cv9.1`)
- Gradients that never change are rebuilt every frame (night glow per creature,
  the full-screen vignette). Every snapshot forces a full background repaint,
  and every resize re-randomizes the scenery, which on phones fires whenever
  the URL bar slides. The card portrait runs a second uncapped loop. (`tp-cv9.2`)

### Engine robustness
- **One unplugged extra host stalls the whole tank.** Its cached containers
  still get stats and inspect calls that each wait up to 15 s, on the engine's
  single loop. The 5-minute info refresh also waits 5 s per dead host on that
  loop. (`tp-cv9.3`)
- SQLite queries run while the engine holds its write lock, so a slow prune
  blocks `/healthz` and every SSE client. (`tp-cv9.4`)
- A container that crashes and is restarted by Docker between two polls, while
  the event stream is reconnecting (the proxy recycles it every 10 minutes), is
  never re-inspected, so the restart is missed. (`tp-cv9.5`)

### Smaller issues
- JS/CSS are cached for an hour with unversioned URLs, so after an upgrade a
  tablet can run a mix of old and new modules. (`tp-cv9.6`)
- The log parser allocates whatever frame size a header claims, up to 4 GiB.
  (`tp-cv9.7`)
- Every SSE client marshals its own copy of each snapshot, and there's no cap
  on streams. (`tp-cv9.8`)
- With default settings the Home Assistant integration downloads the *entire*
  HA state dump twice every 5 seconds. (`tp-cv9.9`)
- `/healthz` (unauthenticated) and some API errors echo internal error text.
  ntfy titles aren't header-safe, notification links aren't escaped, the
  keyword `matter` makes Mattermost a home-automation octopus, and two tests
  are fragile (a nil `resp` dereference and a wall-clock sleep). (`tp-cv9.10`)
- The creature list is rebuilt on every snapshot, which loses keyboard focus.
  (`tp-cv9.11`)

### UX notes from using it
- With 25+ creatures the name tags get crowded on a phone even with overlap
  culling. Turning labels off by default on small screens (already done) is
  the right call.
- The demo banner covers names at the top of the tank.
- The tank is wonderful to look at, but it doesn't yet *tell you* much beyond
  "something is sick". It shows symptoms, not causes or next steps. That
  shapes the v3 direction (see `docs/V3.md`).

## What I'm fixing now (PR "Review fixes")

Everything above except the cosmetic UX notes:

| Bead | Fix |
|---|---|
| tp-cv9.1 | Frame scheduler: 30 fps cap in kiosk (configurable `?fps=`), 60 elsewhere, ~8 fps when idle and nothing interesting is happening, `?dpr=1` for weak tablets, portrait capped |
| tp-cv9.2 | Glow sprites cached per hue, vignette baked into the background, background only rebuilt when its inputs change, plants keep their layout across resizes |
| tp-cv9.3 | Stats and inspect skip hosts that are down; info refresh runs off the main loop, with extra hosts asked in parallel |
| tp-cv9.4 | Recent bad/warn counts computed before taking the lock |
| tp-cv9.5 | Re-inspect when a running container's uptime goes backwards |
| tp-cv9.6 | ETag + `no-cache` for static files |
| tp-cv9.7 | Frame size cap in the log parser |
| tp-cv9.8 | Snapshot marshalled once per update, SSE streams capped |
| tp-cv9.9 | Short-lived shared cache for `/api/states` |
| tp-cv9.10 | Generic errors, RFC 2047 ntfy titles, escaped links, whole-word matching for ambiguous keywords, sturdier tests |
| tp-cv9.11 | Creature list only re-renders when its contents change, and keeps focus |
