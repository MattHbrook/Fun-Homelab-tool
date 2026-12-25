// app.js — Tidepool UI controller: data, panels, the creature card, toasts.
import { Tank, fmtBytes } from './tank.js';
import { drawCreature, speciesBadge } from './creatures.js';
import { seasonFor, SEASONS, SEASON_TEXT } from './seasons.js';
import { Ambience } from './sound.js';
import { Doctor } from './doctor.js';

const $ = sel => document.querySelector(sel);
const $$ = sel => [...document.querySelectorAll(sel)];
const el = (tag, attrs = {}, ...kids) => {
  const n = document.createElement(tag);
  for (const [k, v] of Object.entries(attrs)) {
    if (k === 'class') n.className = v;
    else if (k === 'text') n.textContent = v;
    else if (k.startsWith('on')) n.addEventListener(k.slice(2), v);
    else if (v !== undefined && v !== null && v !== false) n.setAttribute(k, v);
  }
  for (const k of kids.flat()) if (k != null) n.append(k.nodeType ? k : document.createTextNode(String(k)));
  return n;
};

/** replaceChildren that skips null/false children. */
const put = (node, ...kids) => node.replaceChildren(...kids.flat().filter(k => k != null && k !== false));

const ROLE = {
  fish: 'App', angelfish: 'Media', crab: 'Database', jellyfish: 'Network', octopus: 'Home automation',
  puffer: 'Monitoring', seahorse: 'AI / ML', turtle: 'Backup & sync',
};
const SPECIES_BLURB = {
  fish: 'General-purpose apps', angelfish: 'Media servers and the *arr family', crab: 'Databases and caches live on the sand',
  jellyfish: 'Proxies, tunnels, VPNs, DNS', octopus: 'Home automation: an arm in everything', puffer: 'Monitoring: always watching',
  seahorse: 'AI and machine learning', turtle: 'Backups and sync: slow and steady',
};
// Body shapes within a role, and what picks each (mirrors internal/tank/variants.go).
const VARIANTS = {
  angelfish: [['angelfish', 'players'], ['butterflyfish', '*arr apps'], ['barracuda', 'downloaders'], ['clownfish', 'requests & stats'], ['discus', 'libraries']],
  puffer: [['puffer', 'dashboards & uptime'], ['boxfish', 'logs & managers']],
  fish: [['fish', 'apps'], ['tang', 'apps'], ['guppy', 'apps']],
  crab: [['crab', 'databases'], ['shrimp', 'caches & search']],
  octopus: [['octopus', 'hubs'], ['squid', 'bridges']],
};
const COND_TEXT = {
  thriving: 'Swimming happily.',
  busy: 'Working hard: CPU is high, so it zooms around with speed lines.',
  hatching: 'Just started: its healthcheck is still warming up.',
  sick: 'Healthcheck failing: it turns green, tilts and sinks.',
  frantic: 'Stuck in a restart loop: spinning in a panic.',
  frozen: 'Paused: frozen in a block of ice.',
  sleeping: 'Stopped cleanly: napping on the sand.',
  ghost: 'Crashed or killed: floating belly-up near the surface.',
};
// Short names for Dr. Tidepool's diagnosis codes (internal/keeper).
const DIAG_TEXT = {
  oom: 'out of memory', tight: 'tight on memory', leak: 'memory leak', crashloop: 'crash loop',
  molt: 'broke after update', unhealthy: 'failing healthcheck', norestart: 'no restart policy',
  ritual: 'daily ritual', overtime: 'working overtime', nap: 'long nap',
};
const COND_ORDER = ['frantic', 'sick', 'ghost', 'busy', 'hatching', 'frozen', 'thriving', 'sleeping'];

const store = {
  get(k, d) { try { const v = localStorage.getItem('tidepool.' + k); return v == null ? d : JSON.parse(v); } catch { return d; } },
  set(k, v) { try { localStorage.setItem('tidepool.' + k, JSON.stringify(v)); } catch { /* private mode */ } },
};

const state = {
  snap: null,
  byKey: new Map(),
  journal: [],
  journalSev: '',
  journalDone: false,
  tab: null,
  selected: null,
  detail: null,
  unseenBad: 0,
  labels: store.get('labels', window.innerWidth > 720),
  theme: store.get('theme', 'auto'),
  kiosk: new URLSearchParams(location.search).has('kiosk'),
  badgeCache: new Map(),
};

// ---------- formatting ----------
function ago(iso) {
  if (!iso) return '—';
  const s = (Date.now() - new Date(iso).getTime()) / 1000;
  if (s < 0) return 'just now';
  if (s < 45) return 'just now';
  if (s < 90) return '1 min ago';
  if (s < 3600) return `${Math.round(s / 60)} min ago`;
  if (s < 5400) return '1 hour ago';
  if (s < 86400) return `${Math.round(s / 3600)} hours ago`;
  if (s < 172800) return 'yesterday';
  return `${Math.round(s / 86400)} days ago`;
}
function span(iso) {
  if (!iso) return '—';
  let s = Math.max(0, (Date.now() - new Date(iso).getTime()) / 1000);
  const d = Math.floor(s / 86400); s -= d * 86400;
  const h = Math.floor(s / 3600); s -= h * 3600;
  const m = Math.floor(s / 60);
  if (d) return `${d}d ${h}h`;
  if (h) return `${h}h ${m}m`;
  return `${m}m`;
}
const clock = iso => new Date(iso).toLocaleTimeString([], { hour: '2-digit', minute: '2-digit' });
const rate = b => `${fmtBytes(b)}/s`;
const pct = v => `${v < 10 ? v.toFixed(1) : Math.round(v)}%`;

function badge(f, size) {
  const key = `${f.variant || f.species}|${f.hue}|${f.tone || 0}|${size || 44}`;
  let c = state.badgeCache.get(key);
  if (!c) {
    c = speciesBadge(f.variant || f.species, f.hue, f.tone || 0);
    state.badgeCache.set(key, c);
  }
  const copy = c.cloneNode();
  copy.getContext('2d').drawImage(c, 0, 0);
  if (size) { copy.style.width = copy.style.height = size + 'px'; }
  return copy;
}

// ---------- tank ----------
const tank = new Tank($('#tank'), {
  kiosk: state.kiosk,
  onSelect: key => openCard(key),
  onHover: () => {},
  onFeed: () => sound.plop(),
  onDoctor: () => { if (state.tab !== 'clinic') openTab('clinic'); },
  onDecor: d => toast({ title: d.name, detail: `${d.state} · ${d.entity}`, severity: d.active ? 'good' : 'info', kind: 'decor' }),
});
tank.setLabels(state.labels);
tank.setTheme(state.theme);
tank.start();
if (new URLSearchParams(location.search).has('debug')) window.tidepool = { tank, state };

// ---------- now playing (Home Assistant media players) ----------
function renderNowPlaying(m) {
  const box = $('#now-playing');
  box.hidden = !m;
  document.body.classList.toggle('has-music', !!m);
  if (!m) return;
  $('#np-title').textContent = m.title;
  $('#np-artist').textContent = m.artist ? ' · ' + m.artist : '';
  $('#np-player').textContent = m.player || '';
  box.title = `${m.title}${m.artist ? ' by ' + m.artist : ''}${m.album ? ' (' + m.album + ')' : ''} on ${m.player}`;
  box.style.setProperty('--beat', (60 / (m.bpm || 100)).toFixed(3) + 's');
}

// ---------- settings and seasons ----------
let aboutPromise = null;
const loadAbout = () => (aboutPromise ||= fetch('api/about').then(r => r.json()).catch(() => ({})));

// `?season=winter` previews a season; `?season=none` turns them off.
const seasonParam = new URLSearchParams(location.search).get('season');
function currentSeason(settings) {
  if (seasonParam) return SEASONS.includes(seasonParam) ? seasonParam : null;
  if (settings && settings.seasons === false) return null;
  return seasonFor(new Date());
}
async function applySeason() {
  const a = await loadAbout();
  tank.setSeason(currentSeason(a.settings));
}
applySeason();
setInterval(applySeason, 10 * 60 * 1000);

// ---------- data flow ----------
function applySnapshot(snap) {
  state.snap = snap;
  state.byKey = new Map(snap.fish.map(f => [f.key, f]));
  tank.setFish(snap.fish);
  tank.setMood(snap.mood);
  tank.setMusic(snap.music || null);
  tank.setDecor(snap.decor || []);
  tank.setZones(snap.zones || []);
  renderNowPlaying(snap.music);
  tank.setNet(snap.fish.reduce((a, f) => a + (f.netRx || 0) + (f.netTx || 0), 0));

  document.title = `${snap.mood.label} · ${snap.tankName}`;
  $('#tank-name').textContent = snap.tankName;
  const h = snap.host || {};
  $('#host-line').textContent = h.name
    ? `${h.name} · ${snap.counts.total} creatures · ${h.ncpu || '?'} CPU · ${fmtBytes(h.memTotal)}`
    : `${snap.counts.total} creatures`;
  $('#mood-label').textContent = snap.mood.label;
  $('#mood-score').textContent = snap.fish.length ? snap.mood.score : '';
  $('#mood-dot').style.background = snap.mood.color;
  $('#mood').style.setProperty('--mood', snap.mood.color);
  $('#mood').title = `Water clarity ${snap.mood.score}/100 — ${snap.mood.reasons.join(', ')}`;
  document.querySelector('meta[name=theme-color]').content = '#06263d';

  renderCensus();
  renderBanner();
  const diagSig = snap.fish.filter(f => f.diag).map(f => `${f.key}:${f.diag}`).join(',');
  const patients = snap.fish.filter(f => f.diag);
  const cb = $('#clinic-badge');
  cb.hidden = !patients.length;
  cb.textContent = patients.length > 9 ? '9+' : patients.length;
  cb.className = 'badge ' + (patients.some(f => f.diagSev === 'bad') ? '' : 'warn');
  if (diagSig !== state.diagSig) {
    state.diagSig = diagSig;
    if (state.tab === 'clinic') renderClinic();
    if (state.selected) loadDetail(state.selected);
  }
  if (state.tab === 'creatures') renderCreatures();
  if (state.tab === 'records') renderRecords();
  if (state.selected) updateCard();
}

function renderBanner() {
  const b = $('#banner');
  const s = state.snap;
  if (!state.online) {
    b.hidden = false; b.className = 'banner';
    b.textContent = 'Lost connection to Tidepool. Reconnecting…';
  } else if (s && !s.connected) {
    b.hidden = false; b.className = 'banner';
    b.textContent = `Can't reach Docker: ${s.error || 'unknown error'}. Is the socket proxy running?`;
  } else if (s && s.demo) {
    b.hidden = false; b.className = 'banner demo';
    b.textContent = window.innerWidth <= 720 ? 'Demo mode: pretend creatures' : 'Demo mode: pretend creatures. Set TIDEPOOL_DEMO=false to meet your real containers.';
  } else {
    b.hidden = true;
  }
}

function renderCensus() {
  const s = state.snap;
  const c = s.counts;
  const mk = (n, label, color, filter) => n ? el('button', { onclick: () => { openTab('creatures'); $('#search').value = filter; renderCreatures(); } },
    el('span', { class: 'dot', style: `background:${color}` }), el('b', { text: n }), ' ', label) : null;
  const cpu = s.cpuTotal || 0;
  const ncpu = (s.host && s.host.ncpu) || 1;
  put($('#census'), ...[
    mk(c.running, 'swimming', '#4ade80', 'is:running'),
    mk(c.sick, 'sick', '#a3e635', 'is:sick'),
    mk(c.ghosts, c.ghosts === 1 ? 'ghost' : 'ghosts', '#e2e8f0', 'is:ghost'),
    mk(c.sleeping, 'napping', '#94a3b8', 'is:sleeping'),
    el('span', { class: 'muted', title: 'Total CPU across creatures (100% = one core) and total working-set memory' },
      `CPU ${pct(cpu / ncpu)} · ${fmtBytes(s.memTotal)}`),
  ].filter(Boolean));
}

// ---------- SSE ----------
// EventSource reconnects by itself most of the time, but not always (a server
// restart at the wrong moment, a tablet waking from sleep). A watchdog
// replaces the connection whenever nothing has arrived for a while; the
// server sends a ping event every 20 s.
let es, lastMsg = Date.now(), backoff = 1000, retryTimer;
function connect() {
  clearTimeout(retryTimer);
  if (es) es.close();
  es = new EventSource('api/stream');
  lastMsg = Date.now();
  const alive = () => { lastMsg = Date.now(); backoff = 1000; if (!state.online) { state.online = true; renderBanner(); } };
  es.addEventListener('open', alive);
  es.addEventListener('ping', alive);
  es.addEventListener('tank', ev => { alive(); applySnapshot(JSON.parse(ev.data)); });
  es.addEventListener('journal', ev => { alive(); onEntries(JSON.parse(ev.data)); });
  es.addEventListener('error', () => {
    state.online = false;
    renderBanner();
    if (es.readyState === EventSource.CLOSED) {
      retryTimer = setTimeout(connect, backoff);
      backoff = Math.min(backoff * 2, 30000);
    }
  });
}
setInterval(() => { if (Date.now() - lastMsg > 50000) connect(); }, 10000);
document.addEventListener('visibilitychange', () => {
  if (!document.hidden && Date.now() - lastMsg > 25000) connect();
});

function onEntries(entries) {
  for (const e of entries) {
    if (e.key) tank.react(e.key, e.kind);
    sound.event(e.kind);
    if (!state.journalSev || state.journalSev === e.severity) state.journal.unshift(e);
    toast(e);
    if (e.severity === 'bad' && state.tab !== 'journal') state.unseenBad++;
  }
  updateJournalBadge();
  if (state.tab === 'journal') renderJournal();
  if (state.selected && entries.some(e => e.key === state.selected)) loadDetail(state.selected);
}

function updateJournalBadge() {
  const b = $('#journal-badge');
  b.hidden = !state.unseenBad;
  b.textContent = state.unseenBad > 9 ? '9+' : state.unseenBad;
}

// ---------- toasts ----------
function toast(e) {
  if (e.kind === 'filled' && state.journal.length > 1) return;
  const box = $('#toasts');
  const t = el('div', { class: 'toast', role: 'status', onclick: () => { if (e.key) openCard(e.key); dismiss(t); } },
    el('i', { class: `sev ${e.severity}` }), el('b', { text: e.title }), el('span', { text: e.detail }));
  box.prepend(t);
  while (box.children.length > 4) box.lastChild.remove();
  setTimeout(() => dismiss(t), e.severity === 'bad' ? 12000 : 6500);
}
function dismiss(t) {
  if (!t.isConnected || t.classList.contains('out')) return;
  t.classList.add('out');
  setTimeout(() => t.remove(), 360);
}

// ---------- drawer ----------
function openTab(tab) {
  if (state.kiosk) return;
  if (state.tab === tab) { closeDrawer(); return; }
  state.tab = tab;
  $('#drawer').classList.add('open');
  $('#drawer').setAttribute('aria-hidden', 'false');
  $$('.tabs [data-tab]').forEach(b => b.setAttribute('aria-selected', b.dataset.tab === tab));
  $$('.actions [data-tab]').forEach(b => b.classList.toggle('active', b.dataset.tab === tab));
  $$('.pane').forEach(p => p.classList.toggle('active', p.dataset.pane === tab));
  if (tab === 'journal') { state.unseenBad = 0; updateJournalBadge(); renderJournal(); }
  if (tab === 'creatures') { renderCreatures(); if (window.innerWidth > 720) setTimeout(() => $('#search').focus(), 50); }
  if (tab === 'records') renderRecords();
  if (tab === 'clinic') renderClinic();
  if (tab === 'ask') { renderAskChips(); tank.setHighlight(state.askFish || null); if (window.innerWidth > 720) setTimeout(() => $('#ask-q').focus(), 50); }
  if (tab === 'guide') renderGuide();
  if (window.innerWidth <= 720) closeCard();
}
function closeDrawer() {
  state.tab = null;
  $('#drawer').classList.remove('open');
  $('#drawer').setAttribute('aria-hidden', 'true');
  $$('.actions [data-tab]').forEach(b => b.classList.remove('active'));
  tank.setHighlight(null);
}
$$('[data-tab]').forEach(b => b.addEventListener('click', () => {
  const inTabs = b.closest('.tabs');
  if (inTabs && state.tab === b.dataset.tab) return;
  openTab(b.dataset.tab);
}));
$('#drawer-close').addEventListener('click', closeDrawer);
$('#mood').addEventListener('click', () => openTab('guide'));

// ---------- journal ----------
async function loadJournal(more) {
  const params = new URLSearchParams({ limit: 60 });
  if (state.journalSev) params.set('severity', state.journalSev);
  if (more && state.journal.length) params.set('before', state.journal[state.journal.length - 1].id);
  const res = await fetch('api/journal?' + params);
  if (!res.ok) return;
  const rows = await res.json();
  state.journal = more ? state.journal.concat(rows) : rows;
  state.journalDone = rows.length < 60;
  renderJournal();
}

function dayLabel(iso) {
  const d = new Date(iso);
  const today = new Date(); today.setHours(0, 0, 0, 0);
  const diff = Math.round((today - new Date(d.getFullYear(), d.getMonth(), d.getDate())) / 86400000);
  if (diff === 0) return 'Today';
  if (diff === 1) return 'Yesterday';
  return d.toLocaleDateString([], { weekday: 'long', month: 'short', day: 'numeric' });
}

function journalItems(entries, compact) {
  const out = [];
  let day = '';
  for (const e of entries) {
    if (!compact) {
      const dl = dayLabel(e.time);
      if (dl !== day) { day = dl; out.push(el('li', { class: 'day', text: dl })); }
    }
    out.push(el('li', {
      class: 'entry', title: new Date(e.time).toLocaleString(),
      onclick: () => e.key && state.byKey.has(e.key) && openCard(e.key),
    },
    el('i', { class: `sev ${e.severity}` }),
    el('span', { class: 'title', text: e.title }),
    el('time', { datetime: e.time, text: compact ? ago(e.time) : clock(e.time) }),
    el('span', { class: 'detail', text: e.detail })));
  }
  if (!out.length) out.push(el('li', { class: 'empty', text: compact ? 'Nothing has happened yet. A quiet life.' : 'The journal is empty. All quiet in the tank.' }));
  return out;
}

function renderJournal() {
  put($('#journal'), ...journalItems(state.journal));
  $('#journal-more').hidden = state.journalDone;
}
$('#journal-more').addEventListener('click', () => loadJournal(true));
$$('#journal-filters button').forEach(b => b.addEventListener('click', () => {
  $$('#journal-filters button').forEach(x => x.classList.toggle('on', x === b));
  state.journalSev = b.dataset.sev;
  loadJournal(false);
}));

// ---------- ask the tank ----------
const ASK_EXAMPLES = ['What happened last night?', 'Who restarted the most this week?', "Who's using the most memory?", 'Is anything wrong?', 'What updated this week?', "Who's been here longest?"];
function renderAskChips(suggest) {
  const recent = store.get('askRecent', []);
  const chip = q => el('button', { type: 'button', text: q, onclick: () => askTank(q) });
  const kids = [];
  if (recent.length) kids.push(el('h3', { text: 'You asked' }), ...recent.map(chip));
  kids.push(el('h3', { text: 'Try asking' }), ...(suggest && suggest.length ? suggest : ASK_EXAMPLES).filter(q => !recent.some(r => r.toLowerCase() === q.toLowerCase())).map(chip));
  put($('#ask-chips'), ...kids);
}
async function askTank(q) {
  q = q.trim();
  if (!q) return;
  $('#ask-q').value = q;
  const box = $('#ask-answer');
  put(box, el('p', { class: 'ask-reply thinking', text: 'Thinking it over…' }));
  let a;
  try {
    const res = await fetch('api/ask?q=' + encodeURIComponent(q));
    a = await res.json();
    if (!res.ok) throw new Error(a.error || res.statusText);
  } catch (e) {
    put(box, el('p', { class: 'ask-reply', text: `I couldn't answer that: ${e.message}` }));
    return;
  }
  if (a.intent !== 'unknown' && a.intent !== 'help') {
    store.set('askRecent', [q, ...store.get('askRecent', []).filter(x => x.toLowerCase() !== q.toLowerCase())].slice(0, 4));
  }
  const lines = (a.lines || []).map(l => el('li', {
    class: 'entry', title: l.time ? new Date(l.time).toLocaleString() : '',
    onclick: () => l.key && state.byKey.has(l.key) && openCard(l.key),
  },
  el('i', { class: `sev ${l.severity || 'info'}` }),
  el('span', { class: 'title', text: l.text }),
  l.time ? el('time', { datetime: l.time, text: ago(l.time) }) : el('time'),
  l.detail ? el('span', { class: 'detail', text: l.detail }) : null));
  put(box,
    el('p', { class: 'ask-said', text: `“${a.question}”` }),
    el('p', { class: 'ask-reply', text: a.text }),
    lines.length ? el('ol', { class: 'journal compact' }, lines) : null);
  state.askFish = a.fish && a.fish.length ? new Set(a.fish) : null;
  tank.setHighlight(state.askFish);
  renderAskChips(a.suggest);
}
$('#ask-form').addEventListener('submit', ev => { ev.preventDefault(); askTank($('#ask-q').value); });

// ---------- creatures list ----------
function matches(f, q) {
  if (!q) return true;
  return q.split(/\s+/).every(term => {
    if (term.startsWith('is:')) {
      const c = term.slice(3);
      if (c === 'running') return f.state === 'running';
      if (c === 'patient' || c === 'diagnosed') return !!f.diag;
      if (c === 'birthday') return !!f.birthday;
      return f.condition === c;
    }
    if (term.startsWith('species:')) return f.species === term.slice(8) || f.variant === term.slice(8);
    if (term.startsWith('project:')) return (f.project || '') === term.slice(8);
    if (term.startsWith('host:')) return (f.host || '') === term.slice(5) || (!f.host && term.slice(5) === 'main');
    const hay = `${f.name} ${f.nickname} ${f.image} ${f.project || ''} ${f.species} ${f.variant || ''} ${ROLE[f.species]} ${f.condition}`.toLowerCase();
    return hay.includes(term);
  });
}

function renderCreatures() {
  if (!state.snap) return;
  const q = $('#search').value.trim().toLowerCase();
  const sort = $('#sort').value;
  let list = state.snap.fish.filter(f => matches(f, q));
  const by = {
    name: (a, b) => a.nickname.localeCompare(b.nickname),
    cpu: (a, b) => b.cpu - a.cpu,
    mem: (a, b) => b.memBytes - a.memBytes,
    cond: (a, b) => COND_ORDER.indexOf(a.condition) - COND_ORDER.indexOf(b.condition) || a.name.localeCompare(b.name),
    species: (a, b) => a.species.localeCompare(b.species) || a.name.localeCompare(b.name),
  }[sort];
  list.sort(by);
  tank.setHighlight(q ? new Set(list.map(f => f.key)) : null);
  // Snapshots arrive every few seconds; only touch the DOM when what the list
  // shows has changed, and keep keyboard focus on the same creature.
  const sig = list.map(f => `${f.key}|${f.nickname}|${f.condition}|${f.variant}|${f.hue}|${f.diag || ''}|${f.state === 'running' ? pct(f.cpu) + fmtBytes(f.memBytes) : f.status}`).join('\n');
  if (sig === state.listSig) return;
  state.listSig = sig;
  const focused = document.activeElement && document.activeElement.dataset && document.activeElement.dataset.key;
  const rows = list.map(f => el('li', { 'data-key': f.key, onclick: () => openCard(f.key), tabindex: 0, onkeydown: e => e.key === 'Enter' && openCard(f.key) },
    badge(f),
    el('div', { class: 'who' }, el('b', { text: f.nickname }), el('span', { text: `${f.name} · ${ROLE[f.species]}` })),
    el('div', { class: 'nums' },
      el('span', { class: `pill ${f.condition}`, text: f.condition }),
      f.diag ? el('span', { class: `pill diag ${f.diagSev}`, text: '+ ' + (DIAG_TEXT[f.diag] || f.diag), title: "Dr. Tidepool's diagnosis" }) : null, el('br'),
      f.state === 'running' ? `${pct(f.cpu)} · ${fmtBytes(f.memBytes)}` : f.status.replace(/ ago$/, ''))));
  if (!rows.length) rows.push(el('li', { class: 'empty muted', text: 'No creatures match.' }));
  put($('#creature-list'), ...rows);
  if (focused) rows.find(r => r.dataset.key === focused)?.focus({ preventScroll: true });
}
$('#search').addEventListener('input', renderCreatures);
$('#sort').addEventListener('change', renderCreatures);

// ---------- Dr. Tidepool ----------
async function copyText(text, btn) {
  try {
    await navigator.clipboard.writeText(text);
  } catch {
    // Plain http on a LAN has no clipboard API: fall back to a selection.
    const ta = el('textarea', { style: 'position:fixed;opacity:0' });
    ta.value = text;
    document.body.append(ta);
    ta.select();
    try { document.execCommand('copy'); } catch { /* nothing more to try */ }
    ta.remove();
  }
  btn.textContent = 'Copied';
  setTimeout(() => { btn.textContent = 'Copy'; }, 1500);
}

/** One diagnosis as a note. withWho adds the patient's name (for the Clinic). */
function noteFor(d, withWho) {
  const fix = d.fix ? el('div', { class: 'fix' },
    el('pre', { class: 'snippet', text: d.fix }),
    el('button', { class: 'copy', type: 'button', onclick: ev => { ev.stopPropagation(); copyText(d.fix, ev.currentTarget); } }, 'Copy'),
    d.fixNote ? el('small', { text: d.fixNote }) : null) : null;
  return el('article', { class: `note ${d.severity}` },
    el('div', { class: 'note-head' },
      el('i', { class: `sev ${d.severity}` }),
      withWho
        ? el('div', { class: 'what' }, el('b', { class: 'who', text: d.nickname, onclick: () => openCard(d.key), title: 'Open its card' }), el('span', { text: d.title }))
        : el('b', { text: d.title }),
      d.since ? el('time', { datetime: d.since, title: new Date(d.since).toLocaleString(), text: ago(d.since) }) : null),
    el('p', { text: d.summary }),
    d.evidence && d.evidence.length ? el('ul', { class: 'evidence' }, d.evidence.map(x => el('li', { text: x }))) : null,
    d.advice ? el('p', { class: 'advice', text: d.advice }) : null,
    fix);
}

let clinicSeq = 0;
async function renderClinic() {
  const seq = ++clinicSeq;
  let data;
  try {
    const res = await fetch('api/clinic');
    if (!res.ok) return;
    data = await res.json();
  } catch { return; }
  if (seq !== clinicSeq) return; // a newer render is on its way
  const pane = $('#clinic');
  if (!data.enabled) {
    put(pane, el('h3', { text: 'Clinic' }),
      el('p', { class: 'muted' }, "Dr. Tidepool is off duty. Remove ", el('code', { text: 'TIDEPOOL_DOCTOR=false' }), ' to bring them back.'));
    return;
  }
  const ds = data.diagnoses || [];
  const doc = el('canvas', { class: 'doc', width: 88, height: 56 });
  drawDoctorPortrait(doc);
  const rounds = data.checkedAt ? `Last rounds ${ago(data.checkedAt)}.`
    : ds.length ? 'Notes kept from before Tidepool restarted; rounds resume in a moment.' : 'First rounds start a few seconds after Tidepool does.';
  const bad = ds.filter(d => d.severity === 'bad').length;
  const verdict = !ds.length ? 'Everyone has a clean bill of health.'
    : `${ds.length} open ${ds.length === 1 ? 'diagnosis' : 'diagnoses'}${bad ? `, ${bad} needing attention` : ''}.`;
  put(pane,
    el('div', { class: 'clinic-head' }, doc, el('p', {}, el('b', { text: verdict }), el('br'), el('span', { class: 'muted', text: rounds }))),
    ds.map(d => noteFor(d, true)),
    el('p', { class: 'muted small' }, 'Dr. Tidepool reads what Tidepool already watches: memory limits, restart policies, healthchecks, ',
      'the journal and a day of samples. The doctor only suggests; nothing is changed for you.'),
    el('p', { class: 'muted small' }, "Want to watch a checkup? Open any creature's card and press the stethoscope to call Dr. Tidepool over. ",
      "In the tank, the doctor is the slim blue cleaner fish with a black stripe and a little head mirror; hover it to see what it's doing."),
  );
}

function drawDoctorPortrait(c) {
  // Reuse the tank's own doctor drawing, at rest, for the Clinic header.
  const g = c.getContext('2d');
  const fake = { t: 0, U: 40, H: 56, floorY: 56, W: 88, entities: new Map(), effects: [], reduced: true, stones: [] };
  const d = new Doctor(fake);
  d.x = 50; d.y = 32; d.dir = 1;
  d.draw(g);
}

// ---------- records ----------
function renderRecords() {
  const s = state.snap;
  if (!s) return;
  const running = s.fish.filter(f => f.state === 'running');
  const top = (arr, fn) => arr.length ? arr.reduce((a, b) => (fn(b) > fn(a) ? b : a)) : null;
  const t = iso => (iso ? new Date(iso).getTime() : NaN);
  const withStart = running.filter(f => f.startedAt);
  const awards = [
    ['Elder', 'Longest uptime', top(withStart, f => -t(f.startedAt)), f => `up ${span(f.startedAt)}`],
    ['Heavyweight', 'Most memory', top(running, f => f.memBytes), f => fmtBytes(f.memBytes)],
    ['Zoomies', 'Busiest right now', top(running, f => f.cpu), f => `${pct(f.cpu)} CPU`],
    ['Chatterbox', 'Most network traffic', top(running, f => f.netRx + f.netTx), f => `${rate(f.netRx + f.netTx)}`],
    ['Phoenix', 'Most crashes & restarts', top(s.fish.filter(f => f.restarts > 0), f => f.restarts), f => `${f.restarts} incidents`],
    ['Fashionista', 'Most image updates', top(s.fish.filter(f => f.molts > 0), f => f.molts), f => `${f.molts} molts`],
    ['Old-timer', 'In the tank longest', top(s.fish.filter(f => f.firstSeen), f => -t(f.firstSeen)), f => `since ${new Date(f.firstSeen).toLocaleDateString()}`],
    ['Hatchling', 'Newest arrival', top(s.fish.filter(f => f.firstSeen), f => t(f.firstSeen)), f => `arrived ${ago(f.firstSeen)}`],
  ];
  const grid = el('div', { class: 'record-grid' }, awards.map(([title, sub, f, val]) => el('div', {
    class: 'record', onclick: () => f && openCard(f.key), title: sub,
  }, el('div', { class: 'award', text: title }),
  f ? el('div', { class: 'who' }, badge(f, 28), el('b', { text: f.nickname })) : el('div', { class: 'who' }, el('b', { class: 'muted', text: 'Nobody yet' })),
  el('div', { class: 'value', text: f ? val(f) : sub }))));

  const counts = {};
  for (const f of s.fish) counts[f.species] = (counts[f.species] || 0) + 1;
  const max = Math.max(1, ...Object.values(counts));
  const bars = el('div', { class: 'census-bars' }, Object.keys(ROLE).filter(k => counts[k]).sort((a, b) => counts[b] - counts[a]).map(k =>
    el('div', { class: 'row' }, badge({ species: k, hue: 185 }), el('span', { text: ROLE[k] }),
      el('div', { class: 'bar' }, el('i', { style: `width:${(counts[k] / max) * 100}%` })), el('b', { text: counts[k] }))));

  const projects = {};
  for (const f of s.fish) if (f.project) projects[f.project] = (projects[f.project] || 0) + 1;
  const schools = Object.entries(projects).sort((a, b) => b[1] - a[1]);
  put($('#records'), 
    el('h3', { text: 'Hall of fame' }), grid,
    el('h3', { text: 'Species census' }), bars,
    schools.length ? el('h3', { text: 'Schools (Compose projects)' }) : null,
    schools.length ? el('div', { class: 'filters' }, schools.map(([p, n]) => el('button', {
      onclick: () => { openTab('creatures'); $('#search').value = `project:${p}`; renderCreatures(); },
    }, `${p} · ${n}`))) : null,
  );
}

// ---------- guide ----------
let about = null;
async function renderGuide() {
  if (!about) about = await loadAbout();
  const s = state.snap;
  const legend = el('div', { class: 'legend' }, Object.keys(ROLE).map((k, i) => el('div', { class: 'sp' },
    badge({ species: k, hue: (i * 47 + 170) % 360 }), el('div', {}, el('b', { text: k }), el('span', { text: SPECIES_BLURB[k] })))));
  const conds = el('div', { class: 'conds' }, Object.entries(COND_TEXT).map(([k, v]) =>
    el('div', {}, el('span', { class: `pill ${k}`, text: k }), el('span', { text: v }))));
  const origin = location.origin + location.pathname.replace(/\/$/, '');
  const ha = `sensor:\n  - platform: rest\n    name: Tidepool\n    resource: ${origin}/api/ha\n    value_template: "{{ value_json.state }}"\n    json_attributes: [mood, rgb, sick, ghosts, sick_names, last_event]\n    scan_interval: 60`;
  const set = (about && about.settings) || {};
  put($('#guide'), 
    el('h3', { text: 'Water clarity' }),
    el('p', {}, s ? `${s.mood.label} (${s.mood.score}/100): ${s.mood.reasons.join(', ')}.` : '…',
      ' Sick, thrashing and crashed creatures cloud the water; so do recent bad events.'),
    el('h3', { text: 'Species' }), legend,
    el('h3', { text: 'Shapes within a role' }),
    el('div', { class: 'variants' }, Object.entries(VARIANTS).map(([sp, vs], i) => el('div', { class: 'vrow' },
      el('b', { text: ROLE[sp] }),
      el('div', { class: 'vlist' }, vs.map(([v, what], j) => el('div', { class: 'v' },
        badge({ species: sp, variant: v, hue: (i * 61 + j * 23 + 170) % 360 }), el('span', { text: v }), el('small', { text: what }))))))),
    el('p', { class: 'muted' }, 'Size follows memory, swim speed follows CPU, colour follows the Compose project, so a stack swims as a school in its own shades. Override with labels: ',
      el('code', { text: 'tidepool.species' }), ', ', el('code', { text: 'tidepool.variant' }), ', ', el('code', { text: 'tidepool.nickname' }), ', ', el('code', { text: 'tidepool.hue' }), ', ', el('code', { text: 'tidepool.hide' }), '.'),
    el('h3', { text: 'What the looks mean' }), conds,
    el('h3', { text: 'Tips' }),
    el('ul', { class: 'tips' },
      el('li', {}, 'Tap open water to drop food. Hungry creatures come to eat.'),
      el('li', {}, 'Tap a creature to see its stats, history, and to rename it.'),
      el('li', {}, 'Keys: ', el('kbd', { text: 'J' }), ' journal, ', el('kbd', { text: 'C' }), ' creatures, ', el('kbd', { text: 'R' }), ' records, ', el('kbd', { text: 'A' }), ' ask, ', el('kbd', { text: 'D' }), ' clinic, ', el('kbd', { text: 'T' }), ' the Times, ',
        el('kbd', { text: 'L' }), ' name tags, ', el('kbd', { text: 'S' }), ' sound, ', el('kbd', { text: 'F' }), ' fullscreen, ', el('kbd', { text: '/' }), ' search, ', el('kbd', { text: 'Esc' }), ' close.'),
      el('li', {}, 'Add ', el('code', { text: '?kiosk' }), ' to the URL for a wall tablet: no buttons, a clock, auto-hiding chrome.'),
      el('li', {}, 'The little striped fish with a head mirror is Dr. Tidepool. It visits anyone with an open diagnosis (the ',
        el('b', { text: '+' }), ' badge). Open the Clinic to read the notes.'),
      el('li', {}, 'Ask the tank (A) in plain words: "what happened last night?", "who restarted the most this week?", "is plex ok?". The answer lights up the creatures it is about.'),
      el('li', {}, 'The ', el('a', { href: 'times' }, 'Tidepool Times'), ' is a daily newspaper of the tank: what happened overnight, the clinic, records and a creature of the day. Back issues by date.'),
      el('li', {}, 'Creatures earn personalities from their history (Night owl, Rock solid, Glutton...), shown on their card. On anniversaries in the tank they wear a party hat.'),
      el('li', {}, 'Search understands ', el('code', { text: 'is:sick' }), ', ', el('code', { text: 'is:patient' }), ', ', el('code', { text: 'species:crab' }), ', ', el('code', { text: 'project:immich' }), ', ', el('code', { text: 'host:mac' }), '.'),
      el('li', {}, 'The reef dresses up in late October, December, New Year and mid-February. Preview with ',
        el('code', { text: '?season=winter' }), ' (or halloween, newyear, valentine, none).',
        tank.seasonal.name ? ' ' + SEASON_TEXT[tank.seasonal.name] : '')),
    el('h3', { text: 'Home Assistant' }),
    el('p', { class: 'muted', text: 'A REST sensor for tank mood (the rgb attribute is handy for a light):' }),
    el('pre', { class: 'snippet', text: ha }),
    el('h3', { text: 'This tank' }),
    el('p', { class: 'muted' },
      `Version ${about.version || '?'} · polls every ${set.pollInterval || '?'} · stats every ${set.statsInterval || '?'} · history kept ${set.historyRetention || '?'}`,
      set.notifications ? ' · notifications on' : ' · notifications off',
      set.hide && set.hide.length ? ` · hiding ${set.hide.join(', ')}` : ''),
  );
}

// ---------- creature card ----------
let portraitRAF = 0;
function openCard(key) {
  if (!state.byKey.has(key)) return;
  state.selected = key;
  tank.select(key);
  if (location.hash !== '#fish=' + encodeURIComponent(key)) history.replaceState(null, '', '#fish=' + encodeURIComponent(key));
  $('#rename-form').hidden = true;
  $('#card').classList.add('open');
  $('#card').setAttribute('aria-hidden', 'false');
  if (window.innerWidth <= 720) closeDrawer();
  state.detail = null;
  renderCardNotes();
  renderBio();
  updateCard();
  loadDetail(key);
  startPortrait();
  setupLogs(key);
}

function closeCard() {
  state.selected = null;
  tank.select(null);
  $('#card').classList.remove('open');
  $('#card').setAttribute('aria-hidden', 'true');
  cancelAnimationFrame(portraitRAF);
  stopLogs();
  if (location.hash) history.replaceState(null, '', location.pathname + location.search);
}

// ---------- logs (TIDEPOOL_LOGS=true) ----------
// The stream only runs while the Logs section is expanded on an open card.
const MAX_LOG_LINES = 300;
let logES = null, logKey = null;
function stopLogs() {
  if (logES) { logES.close(); logES = null; }
  logKey = null;
}
async function setupLogs(key) {
  stopLogs();
  const a = await loadAbout();
  const box = $('#card-logs');
  box.hidden = !(a.settings && a.settings.logs);
  if (box.hidden || state.selected !== key) return;
  logKey = key;
  $('#logview').replaceChildren();
  $('#logs-status').textContent = '';
  box.open = store.get('logsOpen', false);
  if (box.open) startLogs(key);
}
function startLogs(key) {
  if (logES) logES.close();
  const view = $('#logview');
  view.replaceChildren();
  $('#logs-status').textContent = 'connecting…';
  const es = logES = new EventSource('api/fish/' + encodeURIComponent(key) + '/logs?tail=80');
  es.addEventListener('line', ev => {
    if (es !== logES) return;
    const l = JSON.parse(ev.data);
    const near = view.scrollHeight - view.scrollTop - view.clientHeight < 40;
    const row = document.createElement('div');
    row.className = l.s === 'stderr' ? 'err' : '';
    if (l.t) {
      const t = document.createElement('time');
      t.textContent = new Date(l.t).toLocaleTimeString([], { hour: '2-digit', minute: '2-digit', second: '2-digit' });
      row.append(t, ' ');
    }
    row.append(l.text);
    view.append(row);
    while (view.childElementCount > MAX_LOG_LINES) view.firstElementChild.remove();
    if (near) view.scrollTop = view.scrollHeight;
    $('#logs-status').textContent = 'live';
  });
  es.addEventListener('end', () => {
    if (es !== logES) return;
    es.close();
    $('#logs-status').textContent = view.childElementCount ? 'stopped' : 'no output';
  });
  es.addEventListener('failed', ev => {
    if (es !== logES) return;
    es.close();
    $('#logs-status').textContent = 'error: ' + (JSON.parse(ev.data).error || 'unknown');
  });
  es.onerror = () => {
    if (es !== logES) return;
    if (es.readyState === EventSource.CLOSED) $('#logs-status').textContent = 'unavailable';
  };
}
$('#card-logs').addEventListener('toggle', () => {
  const open = $('#card-logs').open;
  store.set('logsOpen', open);
  if (open && logKey && state.selected === logKey && !logES) startLogs(logKey);
  else if (!open && logES) { logES.close(); logES = null; $('#logs-status').textContent = ''; }
});
$('#card-close').addEventListener('click', closeCard);

async function loadDetail(key) {
  try {
    const res = await fetch('api/fish/' + encodeURIComponent(key));
    if (!res.ok || state.selected !== key) return;
    state.detail = await res.json();
    renderCardNotes();
    renderBio();
    drawSpark();
    put($('#card-journal'), ...journalItems(state.detail.journal, true));
  } catch { /* offline; try again on next open */ }
}

function renderCardNotes() {
  const box = $('#card-doctor');
  const ds = (state.detail && state.detail.diagnoses) || [];
  box.hidden = !ds.length;
  put(box, ds.length ? el('h3', { text: "Doctor's note" }) : null, ds.map(d => noteFor(d, false)));
}

function updateCard() {
  const f = state.byKey.get(state.selected);
  if (!f) { closeCard(); return; }
  $('#card-nick').textContent = f.nickname;
  $('#card-name').textContent = `${f.name} · ${f.image}`;
  put($('#card-chips'), 
    el('span', { class: `pill ${f.condition}`, text: f.condition }),
    el('span', { class: 'pill', text: `${ROLE[f.species]} · ${f.variant || f.species}` }),
    f.host ? el('span', { class: 'pill', text: `host: ${f.host}` }) : null,
    f.project ? el('span', { class: 'pill', text: `school: ${f.project}` }) : null,
    f.health ? el('span', { class: 'pill', text: `health: ${f.health}` }) : null,
    f.birthday ? el('span', { class: 'pill party', text: `🎉 ${f.birthday} in the tank today` }) : null,
  );
  let cond = COND_TEXT[f.condition] || '';
  if (f.condition === 'ghost') cond += f.oomKilled ? ' Killed for using too much memory.' : ` Exit code ${f.exitCode}.`;
  $('#card-condition').textContent = `${cond} ${f.status ? '(' + f.status + ')' : ''}`;

  const up = f.state === 'running';
  const memPct = up && f.memLimit ? Math.min(100, (f.memBytes / f.memLimit) * 100) : 0;
  const ncpu = (state.snap.host && state.snap.host.ncpu) || 1;
  const stat = (k, v, meter) => el('div', {}, el('dt', { text: k }), el('dd', { text: v }),
    meter != null ? el('div', { class: 'meter' }, el('i', { style: `width:${Math.max(1, meter)}%` })) : null);
  put($('#card-stats'), 
    stat('CPU', up ? `${pct(f.cpu)}` : '—', up ? Math.min(100, f.cpu / ncpu) : null),
    stat('Memory', up ? fmtBytes(f.memBytes) : '—', up ? memPct : null),
    stat('Network in', up ? rate(f.netRx) : '—'),
    stat('Network out', up ? rate(f.netTx) : '—'),
    stat('Uptime', up && f.startedAt ? span(f.startedAt) : '—'),
    stat('Processes', up ? String(f.pids) : '—'),
    stat('In tank since', f.firstSeen ? new Date(f.firstSeen).toLocaleDateString([], { month: 'short', day: 'numeric', year: 'numeric' }) : '—'),
    stat('Incidents · molts', `${f.restarts} · ${f.molts}`),
  );
}

function startPortrait() {
  cancelAnimationFrame(portraitRAF);
  const c = $('#portrait');
  const dpr = Math.min(2, window.devicePixelRatio || 1);
  c.width = c.height = 96 * dpr;
  const ctx = c.getContext('2d');
  const t0 = performance.now();
  let lastPortrait = 0;
  const frame = now => {
    const f = state.byKey.get(state.selected);
    if (!f) return;
    portraitRAF = requestAnimationFrame(frame);
    if (now - lastPortrait < 1000 / 30 - 4) return; // 30 fps is plenty for a portrait
    lastPortrait = now;
    ctx.setTransform(dpr, 0, 0, dpr, 0, 0);
    ctx.clearRect(0, 0, 96, 96);
    const t = (now - t0) / 1000;
    ctx.save();
    const yOff = { jellyfish: -12, octopus: -8, squid: -6, crab: 6, shrimp: 6 }[f.variant || f.species] || 0;
    ctx.translate(48, 50 + yOff + Math.sin(t * 1.5) * 2);
    if (f.condition === 'ghost' && f.species !== 'jellyfish') ctx.rotate(Math.PI);
    if (f.condition === 'sick') ctx.rotate(0.25);
    drawCreature(ctx, f.variant || f.species, (f.variant === 'barracuda' ? 21 : 26), {
      hue: f.hue, pattern: f.pattern, tone: f.tone, cond: f.condition, t, wagSpeed: 4 + f.speed * 5, puff: f.condition === 'busy' ? 1 : 0, moving: f.speed > 0,
    });
    ctx.restore();
  };
  portraitRAF = requestAnimationFrame(frame);
}

function drawSpark() {
  if (state.range === 'month') { drawMonth(); return; }
  const c = $('#spark');
  const pts = (state.detail && state.detail.samples) || [];
  const dpr = Math.min(2, window.devicePixelRatio || 1);
  const W = c.clientWidth || 340, H = 90;
  c.width = W * dpr; c.height = H * dpr;
  const ctx = c.getContext('2d');
  ctx.setTransform(dpr, 0, 0, dpr, 0, 0);
  ctx.clearRect(0, 0, W, H);
  if (pts.length < 2) {
    ctx.fillStyle = 'rgba(156,188,207,.8)';
    ctx.font = '12px ui-sans-serif, system-ui, sans-serif';
    ctx.textAlign = 'center';
    ctx.fillText('History appears after a few minutes of watching.', W / 2, H / 2 + 4);
    return;
  }
  const t0 = new Date(pts[0].t).getTime(), t1 = new Date(pts[pts.length - 1].t).getTime();
  $('#spark-range').title = `last ${span(pts[0].t)}`;
  const x = t => ((new Date(t).getTime() - t0) / Math.max(1, t1 - t0)) * (W - 4) + 2;
  const line = (vals, color, fill) => {
    const max = Math.max(...vals) * 1.15 || 1;
    ctx.beginPath();
    pts.forEach((p, i) => {
      const y = H - 6 - (vals[i] / max) * (H - 14);
      i ? ctx.lineTo(x(p.t), y) : ctx.moveTo(x(p.t), y);
    });
    ctx.strokeStyle = color;
    ctx.lineWidth = 1.8;
    ctx.lineJoin = 'round';
    ctx.stroke();
    ctx.lineTo(x(pts[pts.length - 1].t), H);
    ctx.lineTo(x(pts[0].t), H);
    ctx.closePath();
    ctx.fillStyle = fill;
    ctx.fill();
    return max / 1.15;
  };
  const memMax = line(pts.map(p => p.mem), '#5eead4', 'rgba(94,234,212,.10)');
  const cpuMax = line(pts.map(p => p.cpu), '#fbbf24', 'rgba(251,191,36,.08)');
  ctx.fillStyle = 'rgba(200,225,240,.75)';
  ctx.font = '10.5px ui-sans-serif, system-ui, sans-serif';
  ctx.fillText(`peak ${pct(cpuMax)} · ${fmtBytes(memMax)}`, 4, 11);
}

// The 30-day view: a bar per day for peak memory, a line for average CPU,
// and a red dot on days with incidents.
function drawMonth() {
  const c = $('#spark');
  const days = (state.detail && state.detail.bio && state.detail.bio.days) || [];
  const dpr = Math.min(2, window.devicePixelRatio || 1);
  const W = c.clientWidth || 340, H = 90;
  c.width = W * dpr; c.height = H * dpr;
  const ctx = c.getContext('2d');
  ctx.setTransform(dpr, 0, 0, dpr, 0, 0);
  ctx.clearRect(0, 0, W, H);
  ctx.font = '10.5px ui-sans-serif, system-ui, sans-serif';
  if (!days.length) {
    ctx.fillStyle = 'rgba(156,188,207,.8)';
    ctx.font = '12px ui-sans-serif, system-ui, sans-serif';
    ctx.textAlign = 'center';
    ctx.fillText('Daily history starts building today.', W / 2, H / 2 + 4);
    return;
  }
  // Always 30 slots, newest on the right, so a young creature's bars sit at the end.
  const slots = 30, gap = 2, bw = (W - 4) / slots - gap;
  const today = new Date(); today.setHours(12, 0, 0, 0);
  const idx = d => slots - 1 - Math.round((today - new Date(d.day + 'T12:00:00')) / 86400000);
  const memMax = Math.max(...days.map(d => d.memPeak)) * 1.15 || 1;
  const cpuMax = Math.max(...days.map(d => d.cpuAvg)) * 1.15 || 1;
  const x = i => 2 + i * (bw + gap);
  for (const d of days) {
    const i = idx(d);
    if (i < 0 || i >= slots) continue;
    const h = (d.memPeak / memMax) * (H - 18);
    ctx.fillStyle = 'rgba(94,234,212,.28)';
    ctx.fillRect(x(i), H - 4 - h, bw, h);
    if (d.incidents) {
      ctx.fillStyle = '#f87171';
      ctx.beginPath(); ctx.arc(x(i) + bw / 2, H - 8 - h, 2.6, 0, Math.PI * 2); ctx.fill();
    }
  }
  ctx.beginPath();
  let first = true;
  for (const d of days) {
    const i = idx(d);
    if (i < 0 || i >= slots || !d.upMin) continue;
    const y = H - 4 - (d.cpuAvg / cpuMax) * (H - 18);
    first ? ctx.moveTo(x(i) + bw / 2, y) : ctx.lineTo(x(i) + bw / 2, y);
    first = false;
  }
  ctx.strokeStyle = '#fbbf24'; ctx.lineWidth = 1.8; ctx.lineJoin = 'round'; ctx.stroke();
  ctx.fillStyle = 'rgba(200,225,240,.75)';
  ctx.fillText(`peak ${fmtBytes(memMax / 1.15)} · busiest day ${pct(cpuMax / 1.15)} avg`, 4, 11);
}

function renderBio() {
  const box = $('#card-bio');
  const b = state.detail && state.detail.bio;
  if (!b || (!b.traits.length && !b.lifetime.days)) { box.hidden = true; box.replaceChildren(); return; }
  const l = b.lifetime;
  const life = l.days ? [
    `${l.days} ${l.days === 1 ? 'day' : 'days'} on record`,
    `up ${(l.uptime * 100).toFixed(l.uptime > 0.995 && l.uptime < 1 ? 1 : 0)}%`,
    `avg ${pct(l.avgCpu)} CPU`,
    `peak ${fmtBytes(l.peakMem)}`,
    `${l.incidents} ${l.incidents === 1 ? 'incident' : 'incidents'}`,
  ].join(' · ') : '';
  box.hidden = false;
  put(box,
    b.traits.length ? el('h3', { text: 'Personality' }) : null,
    b.traits.length ? el('ul', { class: 'traits' }, b.traits.map(t => el('li', {}, el('b', { text: t.name }), el('span', { text: t.why })))) : null,
    life ? el('p', { class: 'lifetime', text: life }) : null);
}

state.range = store.get('range', 'day');
function setRange(r) {
  state.range = r;
  store.set('range', r);
  $$('.range-toggle button').forEach(b => b.classList.toggle('on', b.dataset.range === r));
  drawSpark();
}
$$('.range-toggle button').forEach(b => b.addEventListener('click', () => setRange(b.dataset.range)));
setRange(state.range);

// house call: send the doctor to this creature now, sick or not
$('#card-call-doctor').addEventListener('click', () => {
  const f = state.byKey.get(state.selected);
  if (!f) return;
  const ok = tank.doctor.call(f.key);
  toast(ok
    ? { title: 'House call', detail: `Dr. Tidepool is on the way to ${f.nickname}.`, severity: 'info', kind: 'doctor' }
    : { title: 'No house call', detail: `${f.nickname} isn't in the tank right now.`, severity: 'warn', kind: 'doctor' });
  if (ok && window.innerWidth <= 720) closeCard(); // the sheet covers the tank on phones
});

// rename
$('#card-rename').addEventListener('click', () => {
  const f = state.byKey.get(state.selected);
  const form = $('#rename-form');
  form.hidden = !form.hidden;
  if (!form.hidden) { $('#rename-input').value = f ? f.nickname : ''; $('#rename-input').select(); $('#rename-input').focus(); }
});
$('#rename-form').addEventListener('submit', async ev => {
  ev.preventDefault();
  const key = state.selected;
  const res = await fetch('api/fish/' + encodeURIComponent(key) + '/nickname', {
    method: 'PUT', headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify({ nickname: $('#rename-input').value }),
  });
  if (res.ok) {
    const f = await res.json();
    state.byKey.set(key, f);
    $('#rename-form').hidden = true;
    updateCard();
  } else {
    const e = await res.json().catch(() => ({}));
    toast({ severity: 'warn', title: 'Could not rename', detail: e.error || res.statusText });
  }
});

// ---------- controls ----------
function setLabels(on) {
  state.labels = on;
  store.set('labels', on);
  tank.setLabels(on);
  $('#btn-labels').setAttribute('aria-pressed', on);
}
$('#btn-labels').addEventListener('click', () => setLabels(!state.labels));
setLabels(state.labels);

const THEMES = ['auto', 'day', 'night'];
function setTheme(t) {
  state.theme = t;
  store.set('theme', t);
  tank.setTheme(t);
  const b = $('#btn-theme');
  b.title = `Light: ${t} (click to change)`;
  b.innerHTML = t === 'day'
    ? '<svg viewBox="0 0 24 24"><circle cx="12" cy="12" r="4"/><path d="M12 2v2M12 20v2M4.9 4.9l1.4 1.4M17.7 17.7l1.4 1.4M2 12h2M20 12h2M4.9 19.1l1.4-1.4M17.7 6.3l1.4-1.4"/></svg>'
    : t === 'night'
      ? '<svg viewBox="0 0 24 24"><path d="M21 13A9 9 0 1 1 11 3a7 7 0 0 0 10 10z"/></svg>'
      : '<svg viewBox="0 0 24 24"><circle cx="12" cy="12" r="9"/><path d="M12 3a9 9 0 0 1 0 18z" fill="currentColor"/></svg>';
}
$('#btn-theme').addEventListener('click', () => setTheme(THEMES[(THEMES.indexOf(state.theme) + 1) % THEMES.length]));
setTheme(state.theme);

// Sound is off by default and remembered per browser. Kiosk mode stays silent
// unless the URL has ?sound. Browsers need a click or tap before audio starts,
// so a saved "on" waits for the first gesture.
const sound = new Ambience();
const SOUND_ON = '<svg viewBox="0 0 24 24"><path d="M4 9v6h4l5 4V5L8 9z"/><path d="M16.5 8.5a5 5 0 0 1 0 7M19 6a8.5 8.5 0 0 1 0 12"/></svg>';
const SOUND_OFF = '<svg viewBox="0 0 24 24"><path d="M4 9v6h4l5 4V5L8 9z"/><path d="M17 9l4 6M21 9l-4 6"/></svg>';
state.sound = state.kiosk ? new URLSearchParams(location.search).has('sound') : store.get('sound', false);
function setSound(on, initial = false) {
  state.sound = on;
  if (!state.kiosk) store.set('sound', on);
  const b = $('#btn-sound');
  b.setAttribute('aria-pressed', on);
  b.title = `Sound: ${on ? 'on' : 'off'} (S)`;
  b.innerHTML = on ? SOUND_ON : SOUND_OFF;
  if (initial) return; // wait for a gesture before touching audio
  if (on) sound.enable(); else sound.disable();
}
if (!sound.supported) $('#btn-sound').hidden = true;
$('#btn-sound').addEventListener('click', () => setSound(!state.sound));
setSound(state.sound, true);
const wakeAudio = () => { if (state.sound) sound.enable(); };
document.addEventListener('pointerdown', wakeAudio, { once: true, capture: true });
document.addEventListener('keydown', wakeAudio, { once: true, capture: true });

function toggleFull() {
  if (document.fullscreenElement) document.exitFullscreen();
  else document.documentElement.requestFullscreen?.().catch(() => {});
}
$('#btn-full').addEventListener('click', toggleFull);

document.addEventListener('keydown', ev => {
  if (ev.target.matches('input, select, textarea')) {
    if (ev.key === 'Escape') ev.target.blur();
    return;
  }
  if (ev.metaKey || ev.ctrlKey || ev.altKey) return;
  const k = ev.key.toLowerCase();
  if (k === 'escape') { if (state.selected) closeCard(); else closeDrawer(); }
  else if (k === 'j') openTab('journal');
  else if (k === 'a') { ev.preventDefault(); if (state.tab !== 'ask') openTab('ask'); $('#ask-q').focus(); }
  else if (k === 'c') openTab('creatures');
  else if (k === 'r') openTab('records');
  else if (k === 'd') openTab('clinic');
  else if (k === 't' && !state.kiosk) location.href = 'times';
  else if (k === 'g' || k === '?') openTab('guide');
  else if (k === 'l') setLabels(!state.labels);
  else if (k === 's') setSound(!state.sound);
  else if (k === 'f') toggleFull();
  else if (k === '/') { ev.preventDefault(); if (state.tab !== 'creatures') openTab('creatures'); $('#search').focus(); }
});

// kiosk: no buttons, a clock, chrome hides when idle
if (state.kiosk) {
  document.body.classList.add('kiosk');
  setLabels(store.get('labels', false) && state.labels);
  const tick = () => { $('#kiosk-clock').textContent = new Date().toLocaleTimeString([], { hour: '2-digit', minute: '2-digit' }); };
  tick(); setInterval(tick, 10000);
}
let idleTimer;
function wake() {
  document.body.classList.remove('idle');
  clearTimeout(idleTimer);
  if (state.kiosk) idleTimer = setTimeout(() => { if (!state.selected) document.body.classList.add('idle'); }, 6000);
}
['pointermove', 'pointerdown', 'keydown'].forEach(e => document.addEventListener(e, wake, { passive: true }));
wake();

// deep links (#fish=plex) from notifications
function fromHash() {
  const m = location.hash.match(/^#fish=(.+)$/);
  if (m) openCard(decodeURIComponent(m[1]));
}
window.addEventListener('hashchange', fromHash);

// keep relative times fresh
setInterval(() => {
  if (state.tab === 'journal') renderJournal();
  if (state.selected) { updateCard(); }
}, 30000);
setInterval(() => { if (state.selected) loadDetail(state.selected); }, 60000);
window.addEventListener('resize', () => { if (state.selected) drawSpark(); });

// ---------- boot ----------
(async function boot() {
  try {
    const res = await fetch('api/tank');
    if (res.ok) { state.online = true; applySnapshot(await res.json()); }
  } catch { state.online = false; renderBanner(); }
  loadJournal(false);
  connect();
  fromHash();
})();
