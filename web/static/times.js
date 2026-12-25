// times.js — renders the Tidepool Times from /api/times.
import { drawCreature } from './creatures.js';

const $ = sel => document.querySelector(sel);
const el = (tag, attrs = {}, ...kids) => {
  const n = document.createElement(tag);
  for (const [k, v] of Object.entries(attrs)) {
    if (k === 'class') n.className = v;
    else if (k === 'text') n.textContent = v;
    else if (k.startsWith('on')) n.addEventListener(k.slice(2), v);
    else if (v !== undefined && v !== null && v !== false) n.setAttribute(k, v);
  }
  for (const k of kids.flat()) if (k != null && k !== false) n.append(k.nodeType ? k : document.createTextNode(String(k)));
  return n;
};
const clock = iso => new Date(iso).toLocaleTimeString([], { hour: '2-digit', minute: '2-digit' });
const fishLink = (key, text) => key ? el('a', { href: './#fish=' + encodeURIComponent(key), text }) : text;

function items(list, empty, withTime = true) {
  if (!list.length) return el('p', { class: 'empty', text: empty });
  return el('ul', { class: 'items' }, list.map(i => el('li', { class: i.severity },
    withTime ? el('time', { datetime: i.time, text: clock(i.time) }) : null,
    el('span', { class: 't' }, fishLink(i.key, i.title)),
    i.detail ? el('small', { text: i.detail }) : null)));
}

function clinicItems(list, today) {
  if (!list.length) return el('p', { class: 'empty', text: today ? 'No open notes. Everyone has a clean bill of health.' : 'The doctor wrote nothing that day.' });
  return el('ul', { class: 'items' }, list.map(i => el('li', { class: i.severity },
    el('span', { class: 't' }, fishLink(i.key, today ? `${i.nickname}: ${i.title.toLowerCase()}` : i.title)),
    i.detail ? el('small', { text: i.detail }) : null)));
}

function clarityChart(c) {
  const pts = c.points || [];
  const box = el('div', { class: 'clarity' });
  if (pts.length < 2) {
    box.append(el('p', { class: 'empty', text: 'Not enough readings yet.' }));
    return box;
  }
  const W = 300, H = 90;
  const t0 = new Date(pts[0].t).getTime(), t1 = new Date(pts[pts.length - 1].t).getTime();
  const x = t => 4 + ((new Date(t).getTime() - t0) / Math.max(1, t1 - t0)) * (W - 8);
  const y = s => H - 6 - (s / 100) * (H - 14);
  const d = pts.map((p, i) => `${i ? 'L' : 'M'}${x(p.t).toFixed(1)},${y(p.score).toFixed(1)}`).join(' ');
  const ns = 'http://www.w3.org/2000/svg';
  const svg = document.createElementNS(ns, 'svg');
  svg.setAttribute('viewBox', `0 0 ${W} ${H}`);
  svg.setAttribute('preserveAspectRatio', 'none');
  svg.setAttribute('role', 'img');
  svg.setAttribute('aria-label', `Water clarity through the day, between ${c.min} and ${c.max}`);
  const mk = (tag, attrs) => { const n = document.createElementNS(ns, tag); for (const [k, v] of Object.entries(attrs)) n.setAttribute(k, v); svg.append(n); };
  for (const g of [25, 50, 75]) mk('line', { x1: 0, x2: W, y1: y(g), y2: y(g), stroke: '#cfc5b1', 'stroke-dasharray': '2 3', 'stroke-width': 1 });
  mk('path', { d: `${d} L${x(pts[pts.length - 1].t)},${H} L${x(pts[0].t)},${H} Z`, fill: 'rgba(29,27,23,.08)' });
  mk('path', { d, fill: 'none', stroke: '#1d1b17', 'stroke-width': 1.6, 'vector-effect': 'non-scaling-stroke' });
  box.append(svg, el('p', { text: `Low ${c.min}, high ${c.max}, average ${c.avg} out of 100.` }));
  return box;
}

function featured(f) {
  if (!f) return el('p', { class: 'empty', text: 'The tank is empty today.' });
  const c = el('canvas', { width: 240, height: 240, 'aria-hidden': 'true' });
  const g = c.getContext('2d');
  g.scale(2, 2);
  g.translate(60, 62);
  drawCreature(g, f.variant || f.species, 36, { hue: f.hue, pattern: f.pattern, tone: f.tone, cond: 'thriving', t: 1.2, wagSpeed: 0, moving: false });
  return el('div', { class: 'featured' }, c,
    el('h3', {}, fishLink(f.key, f.nickname)),
    el('p', { class: 'role', text: `${f.role || f.species} · ${f.name}` }),
    f.traits && f.traits.length ? el('div', { class: 'traits' }, f.traits.map(t => el('span', { title: t.why, text: t.name }))) : null,
    el('p', { class: 'blurb', text: f.blurb }));
}

function records(rs) {
  if (!rs.length) return el('p', { class: 'empty', text: 'No records: the day\'s summary isn\'t in yet.' });
  return el('table', { class: 'records' }, el('tbody', {}, rs.map(r => el('tr', {},
    el('th', { text: r.award }), el('td', {}, fishLink(r.key, r.nickname), el('small', { text: r.value }))))));
}

function render(ed) {
  document.title = `${ed.headline} · ${ed.masthead}`;
  const issue = ed.issue ? `No. ${ed.issue}` : '';
  const paper = $('#paper');
  paper.replaceChildren(
    el('header', { class: 'masthead' }, el('h1', { text: ed.masthead }),
      el('p', { class: 'motto', text: 'All the news that fits in a fishbowl' })),
    el('div', { class: 'dateline' },
      el('span', { text: ed.dateline }),
      ed.today ? el('span', { class: 'live', text: 'Late edition · still being written' }) : el('span', { text: 'Final edition' }),
      el('span', { text: issue })),
    el('article', { class: 'lead-story' },
      el('h2', { class: 'headline', text: ed.headline }),
      el('p', { class: 'dek', text: ed.dek }),
      el('p', { class: 'lead', text: ed.lead })),
    el('div', { class: 'cols' },
      el('div', { class: 'col' }, el('section', {}, el('h2', { text: 'Overnight' }), items(ed.overnight, 'A peaceful night.'))),
      el('div', { class: 'col' }, el('section', {}, el('h2', { text: ed.today ? 'Today' : 'During the day' }), items(ed.daytime, 'Nothing to report.'))),
      el('div', { class: 'col' },
        el('section', {}, el('h2', { text: 'From the clinic' }), clinicItems(ed.clinic, ed.today)),
        ed.birthdays.length ? el('section', {}, el('h2', { text: 'Celebrations' }), items(ed.birthdays, '', false)) : null)),
    el('div', { class: 'cols' },
      el('div', { class: 'col' },
        el('section', {}, el('h2', { text: 'Comings, goings, new scales' }), items(ed.changes, 'No arrivals, departures or updates.')),
        el('section', {}, el('h2', { text: 'Water clarity' }), clarityChart(ed.clarity))),
      el('div', { class: 'col' }, el('section', {}, el('h2', { text: 'Records of the day' }), records(ed.records))),
      el('div', { class: 'col' }, el('section', {}, el('h2', { text: 'Creature of the day' }), featured(ed.featured)))),
    el('footer', { class: 'colophon', text: `Written by Tidepool at ${clock(ed.written)} from its own journal. No reporters were harmed.` }),
  );
  const nav = (a, date) => {
    a.hidden = !date;
    if (date) a.href = `times?date=${date}`;
  };
  nav($('#prev'), ed.prev);
  nav($('#next'), ed.next);
  $('#pick').value = ed.date;
  $('#pick').max = new Date().toLocaleDateString('sv'); // YYYY-MM-DD in local time
}

async function load() {
  const date = new URLSearchParams(location.search).get('date') || '';
  try {
    const res = await fetch('api/times' + (date ? `?date=${encodeURIComponent(date)}` : ''));
    const body = await res.json();
    if (!res.ok) throw new Error(body.error || res.statusText);
    render(body);
  } catch (e) {
    $('#paper').replaceChildren(el('p', { class: 'loading', text: `The presses jammed: ${e.message}` }));
  }
}

$('#pick').addEventListener('change', ev => { if (ev.target.value) location.search = `?date=${ev.target.value}`; });
$('#print').addEventListener('click', () => window.print());
load();
// Today's edition is still being written: refresh it every five minutes.
setInterval(() => { if (!new URLSearchParams(location.search).get('date')) load(); }, 5 * 60 * 1000);
