# Tidepool security audit (December 2026, v3.0.0)

An attacker-minded look at Tidepool v3.0.0, the release running on the NAS,
done because the image may run on networks and Docker hosts its author
doesn't control. Every finding below was **proven on a local copy** (Docker
Desktop on a Mac, the real Compose stack, hostile test containers). Nothing
was sent to the live NAS beyond ordinary page loads and API reads.

Findings are beads under the epic `tp-k7h`. "Fixed in" names the PR.

## Threat model

### What's worth protecting

| Asset | Why it matters |
|---|---|
| **The Docker socket** | Root on the host. Tidepool must never be able to write to it, and nothing that reaches Tidepool should reach it either. |
| **What the Docker API can read** | Even read-only, `/containers/{id}/json` includes every container's environment (API keys, database passwords, the Home Assistant token on the NAS), and `/archive` and `/export` return files. |
| **Container logs** | Opt-in (`TIDEPOOL_LOGS`). Logs routinely contain tokens, emails and internal URLs. |
| **Container metadata** | Names, images, compose projects, uptime: mildly sensitive (it tells an attacker what software you run). |
| **Webhook URLs** | `TIDEPOOL_NOTIFY_URL`: the path of a Home Assistant webhook, an ntfy topic or a Slack/Discord URL *is* the credential. |
| **Home Assistant token** | `TIDEPOOL_HA_TOKEN`, a long-lived admin-level token. |
| **The SQLite data** | Nicknames, journal, history. Low value; integrity matters more than secrecy. |
| **Availability** | A wall tablet that's always on; Tidepool has a 128 MB memory cap. |

### Who might attack

1. **Someone else on the LAN**: a guest, a compromised IoT device, a
   roommate. Can reach port 8765 and, with extra hosts, port 2375 on each
   extra machine.
2. **A hostile web page in your browser** ("hostile tab"): can make your
   browser send requests to LAN addresses, and with DNS rebinding can read
   the answers.
3. **A malicious container or image**: controls its own name (within
   Docker's rules), labels (`tidepool.nickname`, compose labels: any text, any
   length), log output, healthcheck output and exit codes.
4. **A malicious or compromised webhook target**: controls the HTTP response
   to every notification.
5. **The internet**, only if the UI is published through a tunnel or reverse
   proxy.
6. **The supply chain**: Go modules, base images, GitHub Actions, the GHCR
   publish job.

### Trust boundaries

```
 browser ──HTTP──▶ Tidepool :8765 ──(internal net)──▶ socket proxy ──ro──▶ docker.sock
   ▲   (LAN / tunnel)    │  │                                (GET allowlist)
   │                     │  └──HTTP──▶ webhook (TIDEPOOL_NOTIFY_URL)
 hostile tab             └─────HTTP──▶ Home Assistant (token)
                         └─────TCP───▶ extra hosts' proxies :2375 (LAN, no auth)
 containers ──labels, names, logs, healthcheck output──▶ (through Docker)
```

- **Browser → Tidepool**: untrusted. Optional basic auth is the only gate.
- **Tidepool → socket proxy**: the proxy's allowlist is the real boundary
  that keeps Tidepool (or anything that compromises it) read-only.
- **Docker data → Tidepool → browser, notifications, the Times**: every
  label, name, log line and healthcheck output is attacker-controlled text.
- **Tidepool → webhook / Home Assistant**: outbound only, but the far end
  controls the responses.

## Findings

Severity is for the default setup on a home LAN, with notes where a common
option changes it.

| # | Severity | Finding | Status |
|---|---|---|---|
| 1 | **High** (extra hosts) / Medium | Socket proxy allows reading any file from any container | Fixed (PR B, #11) |
| 2 | Medium | Webhook URL logged on failure, readable from the UI | Fixed (PR A) |
| 3 | Medium | DNS rebinding: any web page can read the tank (and logs) | Fixed (PR A) |
| 4 | Medium (if exposed) | Basic auth: ~4,400 password guesses a second, no logging | Fixed (PR A) |
| 5 | Low | Idle connections never closed; memory climbs toward the cap | Fixed (PR A) |
| 6 | Low | One client can take all 64 tank streams | Fixed (PR A) |
| 7 | Low | Notifier follows redirects into the private network | Fixed (PR A) |
| 8 | Low | Labels unbounded and unsanitised (200 KB nickname, bidi spoofing) | Fixed (PR A) |
| 9 | Low | Supply chain: floating tags, unpinned actions, CI on a vulnerable Go | Fixed (PR B) |
| 10 | Info | CSP without `frame-ancestors`/`base-uri`/`form-action`; `/healthz` talks with auth on; log errors echoed | Fixed (PR A) |

### 1. The socket proxy lets anything that reaches it read every container's files

**Severity: High for extra hosts (LAN-exposed, no auth), Medium for the bundled proxy.**

`tecnativa/docker-socket-proxy` allows whole API sections. `CONTAINERS=1`
with `POST=0` still allows every `GET` under `/containers`, which includes
much more than Tidepool needs.

*Proof.* From a container on the proxy's network, against a victim container
that wrote `topsecret` to `/secret.txt`:

```
200  GET /containers/victim/archive?path=/secret.txt   → a tar with the file
200  GET /containers/victim/export                     → the whole filesystem
200  GET /containers/victim/top, /changes
101  GET /containers/x/attach/ws  (WebSocket upgrade)  → passes the proxy
403  POST /containers/x/stop, /create, /exec, DELETE, PUT /archive, /images, /volumes …
```

The bundled proxy is on an `internal` network only Tidepool can reach, so
this is defence in depth there: it decides how bad any future Tidepool bug
would be. But the README's recipe for **extra hosts** publishes the same
proxy on port 2375 of each extra machine with no authentication, so
**anyone on the LAN could download any file from any container on those
machines** (`.env` files, databases, SSH keys mounted into containers).

The WebSocket attach upgrade got a `101` through the proxy, which could let
a client type into the stdin of a container started with `-i`. On Docker
29.1 I couldn't get input delivered even against the raw socket, so this
part is **unproven**; the fix closes it anyway.

*Fix (PR B).* Switch to `wollomatic/socket-proxy`, which allowlists by
**method and path regex**, and only allow exactly what Tidepool calls:

```
GET  ^/(v[0-9.]+/)?(_ping|version|info|events|containers/json|containers/<name>/(json|stats|logs))$
HEAD ^/(v[0-9.]+/)?_ping$
```

plus `-allowfrom=tidepool`, so only the Tidepool container may connect at
all. For extra hosts, `-allowfrom=<Tidepool server's IP>` means nobody else
on the LAN can use the port. Verified with the same probe:
`archive`, `export`, `top`, `changes`, `attach/ws` and every path trick
(`/containers/../images/json`, `%2e%2e`, `//images`) now get **403**, and a
container that isn't `tidepool` gets 403 for everything. Tidepool works
unchanged, logs included.

*What's left:* `/containers/{id}/json` is still readable, and it includes
every container's environment. Tidepool needs inspect (limits, health,
restart policy) and never decodes `Env`, but anything that reaches the
proxy can. No proxy can filter fields out of a response. That's why the
proxy must stay unreachable (internal network, `allowfrom`).

### 2. The webhook URL leaks into the logs, and the UI shows those logs

**Severity: Medium** (Low if `TIDEPOOL_LOGS` is off).

When a notification fails, Go's `*url.Error` repeats the full URL:

```
level=WARN msg="notification failed" err="Post \"http://host.docker.internal:18900/hook/SECRET-WEBHOOK-ID\": dial tcp …: connection refused"
```

That line lands in `docker logs`, and with `TIDEPOOL_LOGS=true` anyone who
can open the UI can read it on **Tidepool's own creature card** (Tidepool is
in its own tank). Proven: `GET /api/fish/tidepool/logs` returned the secret.
A Home Assistant webhook id is enough to trigger the automation.

*Fix (PR A).* Errors name only scheme and host
(`posting to http://homeassistant.local:8123/…: connection refused`).
Regression tests: `TestFailuresNeverLogTheWebhookPath`, `TestRedact`.

Also checked: the HA token is only sent as a header and never logged; HA
errors include the path (`/api/states`) but no token. Neither secret appears
in `/api/about`, `/api/tank` or any page.

### 3. DNS rebinding: any web page can read the tank

**Severity: Medium** (with basic auth off, which is the default; higher
with `TIDEPOOL_LOGS=true`).

Tidepool answered any `Host` header:

```
curl -H 'Host: evil.attacker.example' http://127.0.0.1:18765/api/tank   → 200 and the whole tank
```

A page on `evil.attacker.example` can serve some JavaScript, then switch its
DNS to `192.168.1.120`. The browser now treats Tidepool as the same origin
as the attacker's page, so the page can read `/api/tank`, the journal, the
Times, container logs (if on) and rename creatures. CORS doesn't help: there
is no cross-origin request. (I proved the server-side precondition. A full
browser demo needs a public rebinding DNS service, which I didn't use.)

*Fix (PR A).* Without basic auth, Tidepool answers only to IP addresses,
`localhost`, single-label names (`nas`), home-network suffixes (`.local`,
`.lan`, `.home`, `.internal`, `.home.arpa`, `.localdomain`), the host of
`TIDEPOOL_BASE_URL`, and anything in the new `TIDEPOOL_ALLOWED_HOSTS` (`*`
turns it off). Anything else gets `421` with a message saying how to allow
it. With basic auth on, the check is skipped: a rebinding page doesn't have
your password. `/healthz` is exempt. After the fix:
`Host: evil.attacker.example` → 421. Tests: `TestHostPolicy`,
`TestRebindingHostRefusedWithoutAuth`.

### 4. Basic auth can be guessed at thousands of passwords a second

**Severity: Medium if the UI is reachable from outside the LAN** (the README
recommends basic auth for exactly that case), Low otherwise.

16 threads against a local instance: **3,000 wrong guesses in 0.7 s (~4,400
a second)**, no delay, nothing logged. The comparison also returned early on
a length mismatch and checked the user name first (`||`), leaking timing
(theoretical over a network; I didn't measure it).

*Fix (PR A).* Both credentials are hashed and compared in constant time,
without short-circuiting. A wrong password waits 750 ms before its 401, at
most 4 wrong attempts wait at once, and while they're all waiting **every**
attempt gets 429 without being checked, the right password included.
Otherwise a guesser could tell a hit (200) from a miss (429) at full speed;
this was a bug in my first version of the fix, caught in the re-test.
Failures are logged at most once a minute with a count and the client IP.
Re-test: 300 parallel guesses with the right password in the middle gave
296×429 and 4×401, about **5 guesses a second**, and the correct guess was
not confirmed. Test: `TestAuthFailuresAreSlowedAndCapped`.

The trade-off: during an active guessing attack, your own browser may see
some 429s. That's better than the password falling.

### 5. Idle connections are never closed; memory climbs toward the cap

**Severity: Low** (LAN attacker; no auth needed, because `/healthz` is open).

The server had `ReadHeaderTimeout` but no `IdleTimeout` and no connection
limit, so a keep-alive connection that made one request stayed open forever,
at about 11 KB each. 8,000 idle connections took an unlimited test instance
from 22 MB to **109 MB**, and ~2,000 took the real stack (128 MB cap) to
**103 MB of 128 MB**. Not much more would get it OOM-killed.

*Fix (PR A).* `IdleTimeout: 90s`, `MaxHeaderBytes: 64 KB`, and at most 512
open connections (the rest wait for a free slot). The cap trades memory
for availability: 512 connections kept busy can still lock others out, but
can't crash Tidepool; a LAN attacker can always flood a home server's port
anyway. Re-test: 3,000
attempted connections held Tidepool at 48–53 MB, falling back once the idle
timeout expired; the UI stayed up. Test: `TestLimitListener`.

### 6. One client can take every tank stream

**Severity: Low.** `/api/stream` was capped at 64 globally. Opening 64 from
one machine made every other browser (the wall tablet) get `503 too many
open tank streams`. Proven with 64 `curl -N`.

*Fix (PR A).* A per-client cap of 16 streams, under the global 64. Test:
`TestStreamCapPerClient`. Behind a reverse proxy every browser shares one
address, so 16 tabs is the limit there, which is plenty for a home.

### 7. The notifier follows redirects into the private network

**Severity: Low.** A webhook target that answers `302 Location:
http://socket-proxy:2375/images/json` made Tidepool send that `GET`: the
proxy logged it as coming from Tidepool. Go turns the `POST` into a `GET`,
so it's a blind, read-only request into the Docker backend network. With
the old proxy it could reach `/archive` and `/export`, though the body is
never returned to the attacker.

*Fix (PR A).* The webhook client never follows redirects; a redirect is
reported as an error asking for the final URL. Test:
`TestRedirectsAreNotFollowed`.

Home Assistant and extra-host URLs come from your own config, not an
attacker. Go already drops the `Authorization` header when a redirect leaves
the host, so the HA token can't be redirected elsewhere.

### 8. Labels are unbounded and unsanitised

**Severity: Low.** A container with a 200,000-character `tidepool.nickname`
made every `/api/tank` response and SSE update **207 KB** instead of 9 KB,
sent to every open browser on every change, and the Times page 205,000
characters long. A nickname with U+202E (right-to-left override) and CR/LF
showed up as `Plex‮gnp.exe` and carried raw newlines into the API, journal and
notifications.

*Fix (PR A).* `tank.CleanLabel`: control characters become spaces, bidi
overrides and invisible marks are dropped, whitespace collapses, and it's cut
to 40 characters (64 for compose project and service). Nicknames set from the
UI go through the same cleaner. Tests: `TestCleanLabel`,
`TestDeriveCapsLabelNickname`, `TestNicknameStripsControlAndBidi`.

### 9. Supply chain

**Severity: Low.**

- `govulncheck ./...` on the source with the CI toolchain (Go **1.26.0**,
  because `go.mod` says `go 1.26.0` and `setup-go` reads it) reports **32
  reachable standard-library vulnerabilities** (net/http, crypto/x509,
  crypto/tls…). The *published* image is built by `golang:1.26-alpine`, which
  is currently 1.26.12, and `govulncheck -mode=binary` on the binary in
  `ghcr.io/matthbrook/tidepool:latest` finds **none**. So the shipped image is
  clean, but by luck of a floating tag, and CI tests a different compiler
  than it ships.
- Trivy on a fresh build of the image: **0 vulnerabilities** (distroless
  static, 5 Debian packages, one Go binary). `tecnativa/docker-socket-proxy:3.4`
  had 3 HIGH (busybox CVE-2026-124747); `wollomatic/socket-proxy:1.14.0` has
  5 HIGH in its Go standard library (built with 1.27.4, fixed in 1.27.5).
  The new proxy only listens on the internal network, to the Tidepool
  container, so those aren't reachable from the LAN. Re-check when 1.14.1 ships.
- Go modules: one direct dependency (`modernc.org/sqlite`) and its pure-Go
  tree; no known vulnerabilities called.
- GitHub Actions are pinned by tag (`@v4`), not commit; base images by tag;
  no Dependabot. The workflows' permissions are already minimal (`contents:
  read` at the top; `packages: write` only on the image job; the Claude
  workflows get `pull-requests: write`/`id-token: write` and run only for
  people with write access, and `pull_request` (not `pull_request_target`)
  keeps secrets away from forks). The publish job only pushes on `push` to
  `main` or a `v*` tag.

*Fix (PR B).* `toolchain go1.26.12` in `go.mod` so CI and local builds use
the same patched Go as the image; a `govulncheck` CI job; actions pinned
by commit SHA; base images and the proxy pinned by digest; Dependabot for
Go modules, Actions and Docker.

### 10. Smaller hardening

- CSP gained `frame-ancestors 'self'; base-uri 'none'; form-action 'self';
  object-src 'none'` (X-Frame-Options was already set). Test:
  `TestSecurityHeaders`.
- With basic auth on, `/healthz` (which has to stay open for Docker's
  healthcheck) answers only `{"ok":true}` instead of the creature count.
  Test: `TestHealthzQuietWithAuth`.
- The log stream echoed internal Docker errors to the browser; now generic,
  with the detail in the server log. Test: `TestLogsStream`.

## Tested and found safe

- **XSS / HTML injection.** Hostile containers with
  `<img src=x onerror=alert(1)><script>alert(2)</script>"'><svg/onload=alert(3)>`
  as the nickname, compose project and service labels, in log lines, in
  healthcheck output (quoted by the doctor) and in crash-loop output. Checked
  the tank, every drawer tab, the creature card, the Clinic, the Times
  (including the page `<title>`), the log viewer and Ask. **No element was
  injected and no script ran**: the UI builds every node with
  `textContent`/`createElement`, the tank draws names with canvas
  `fillText`, and the strict CSP (`script-src 'self'`, no inline) would have
  blocked an inline handler anyway. JSON escapes `<`/`>`.
- **Notifications.** JSON payloads escape everything; ntfy titles are RFC 2047
  encoded, so CR/LF can't inject headers; links are path-escaped.
- **Path tricks on the API.** `/api/fish/{key}/logs` only accepts keys of
  creatures in the tank and maps them to container IDs, so
  `..%2F..%2Fimages%2Fjson` and `x%2Farchive%3Fpath=…` get `404 no such
  creature`; nothing user-supplied reaches a Docker URL unescaped.
- **Auth coverage.** With basic auth on, every route answered 401: `/`,
  static files, `/times`, `/api/*` including `/api/stream` and the log stream,
  `PUT` nickname and `OPTIONS`. Path variants (`//api/tank`, `/./api/tank`,
  `/%2e/api/tank`, `/HEALTHZ`, `/healthz/`, `/healthz/../api/tank`) also 401.
  Only `/healthz` is open.
- **CSRF and CORS.** The only write (`PUT /api/fish/{key}/nickname`) needs
  `Content-Type: application/json`, which forces a CORS preflight that
  Tidepool never approves (no `Access-Control-*` headers on any response).
  Forms can't send it.
- **Clickjacking.** `X-Frame-Options: SAMEORIGIN` (now also
  `frame-ancestors`).
- **Event storms.** 120 containers created and destroyed in 6 seconds (12 in
  parallel): CPU stayed near zero, `/api/tank` answered in 4 ms, and the
  journal grew sensibly (debouncing collapses short-lived containers).
- **Slow SSE clients.** The engine drops updates for a full subscriber
  channel rather than blocking, so one stuck browser can't freeze the tank.
- **Big or malformed input.** Ask caps questions at 200 characters, nickname
  bodies at 4 KB, `?hours` and `?tail` are clamped, `?date` must parse. The log
  parser caps frames (fixed in the last review).
- **Secrets at rest and in the UI.** `/api/about` lists only non-secret
  settings. No token, password or webhook URL is in the API, the page, the
  SQLite file or the image. Tidepool never decodes container `Env`.
- **The container.** Non-root (65532), read-only root filesystem, all
  capabilities dropped, `no-new-privileges`, distroless, 128 MB cap, only
  port 8765 published. All unchanged.

## Couldn't verify

- The WebSocket attach path (finding 1) delivering stdin: the proxy let the
  upgrade through, but Docker 29.1 didn't deliver input even on the raw
  socket. Closed by the new allowlist either way.
- Timing leaks in the old basic-auth comparison over a real network: not
  measured; fixed regardless.
- A full browser DNS-rebinding exploit: needs a public rebinding DNS
  service, which would have sent your LAN address to a third party.
- Anything on the NAS itself: by design, no attack traffic went there.

## Advice for running it on someone else's homelab

1. Use the bundled Compose file as it is: the proxy on an `internal` network,
   Tidepool read-only and non-root, only port 8765 published.
2. Don't publish 8765 to the internet. If you need remote access, use a VPN
   (Tailscale/WireGuard) or Cloudflare Access in front of it. If you put it
   behind a reverse proxy anyway, turn on `TIDEPOOL_AUTH_*` with a long random
   password, and list the proxy's host name in `TIDEPOOL_ALLOWED_HOSTS`.
3. Leave `TIDEPOOL_LOGS` off unless the UI has a password or the LAN is
   trusted: logs are where secrets live.
4. For extra hosts, use the README's new proxy recipe with
   `-allowfrom=<Tidepool server IP>`, and bind the port to the LAN address.
5. Pin a version (`TIDEPOOL_TAG=3.0.1`) rather than `latest` if you want
   updates to happen only when you choose.
