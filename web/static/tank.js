// tank.js — the living aquarium scene.
import { drawCreature, RADIUS, palette } from './creatures.js';
import { Seasonal } from './seasons.js';
import { Decor } from './decor.js';
import { Doctor, drawDiagBadge, drawDoctorLabel } from './doctor.js';

const TAU = Math.PI * 2;
const rand = (a, b) => a + Math.random() * (b - a);
const clamp = (v, a, b) => Math.max(a, Math.min(b, v));
const lerp = (a, b, t) => a + (b - a) * t;

// Swim speed in "units per second" for each species at speed multiplier 1.
const BASE_SPEED = {
  fish: 3.2, angelfish: 2.4, puffer: 2.0, crab: 1.6, jellyfish: 0.9,
  octopus: 1.8, seahorse: 0.9, turtle: 1.3,
};
// Body shapes within a species that swim faster or slower than it.
const VARIANT_SPEED = { barracuda: 1.6, guppy: 1.15, discus: 0.8, boxfish: 0.75, shrimp: 1.2 };
// The body shape to draw: a creature's variant, or its species.
const shapeOf = f => f.variant || f.species;

function hashStr(s) {
  let h = 2166136261;
  for (let i = 0; i < s.length; i++) { h ^= s.charCodeAt(i); h = Math.imul(h, 16777619); }
  return (h >>> 0) / 4294967295;
}

function mixColor(a, b, t) {
  return [0, 1, 2].map(i => Math.round(lerp(a[i], b[i], t)));
}
const rgb = (c, a = 1) => `rgba(${c[0]},${c[1]},${c[2]},${a})`;

export class Tank {
  constructor(canvas, opts = {}) {
    this.canvas = canvas;
    this.ctx = canvas.getContext('2d');
    this.onSelect = opts.onSelect || (() => {});
    this.onHover = opts.onHover || (() => {});
    this.onFeed = opts.onFeed || (() => {});
    this.onDecor = opts.onDecor || (() => {});
    this.onDoctor = opts.onDoctor || (() => {});
    this.entities = new Map();
    this.bubbles = [];
    this.motes = [];
    this.food = [];
    this.effects = [];
    this.plants = [];
    this.selected = null;
    this.hovered = null;
    this.doctorHovered = false;
    this.pointer = null; // last pointer position over the canvas, for the moving doctor
    this.highlight = null; // Set of keys or null
    this.labels = true;
    this.mood = { score: 100 };
    this.netRate = 0;
    this.theme = 'auto';
    this.reduced = window.matchMedia('(prefers-reduced-motion: reduce)').matches;
    this.t = 0;
    this.last = performance.now();
    this.bg = document.createElement('canvas');
    this.bgKey = '';
    this.running = false;
    this.seasonal = new Seasonal(this);
    this.decor = new Decor(this);
    this.doctor = new Doctor(this);
    this.zones = []; // [{host, label, up, mood}] when watching several Docker hosts
    this.music = null;      // {title, artist, player, bpm} while something plays
    this.musicLevel = 0;    // eases 0..1 so the dance fades in and out
    this.bpm = 100;
    // Frame budget. A wall tablet doesn't need 60 frames a second of fish:
    // 30 looks smooth and halves the work. `?fps=` overrides, `?eco` goes
    // further (20 fps, 1x resolution, no light rays or night glow).
    const q = new URLSearchParams(location.search);
    this.eco = q.has('eco');
    const touch = window.matchMedia('(pointer: coarse)').matches;
    const fps = Number(q.get('fps'));
    this.fps = fps > 0 ? clamp(fps, 5, 120) : this.eco ? 20 : (opts.kiosk || touch) ? 30 : 60;
    const dpr = Number(q.get('dpr'));
    this.maxDpr = dpr > 0 ? clamp(dpr, 0.5, 3) : this.eco ? 1 : 2;
    this.glowCache = new Map();
    this.lastDraw = 0;
    this.frameMs = 0; // smoothed cost of update + draw, for ?debug

    this.resize();
    window.addEventListener('resize', () => this.resize());
    canvas.addEventListener('pointermove', e => this.pointerMove(e));
    canvas.addEventListener('pointerleave', () => { this.hovered = null; this.doctorHovered = false; this.pointer = null; this.onHover(null); });
    canvas.addEventListener('pointerdown', e => this.pointerDown(e));
    document.addEventListener('visibilitychange', () => {
      if (!document.hidden) this.last = performance.now();
    });
  }

  // ---------- layout ----------
  resize() {
    const r = this.canvas.getBoundingClientRect();
    const W = Math.max(320, r.width), H = Math.max(320, r.height);
    // Cap the backing store at ~2.4 megapixels: a 2560x1600 tablet at 2x
    // would otherwise fill 16 MP per frame for little visible gain.
    let dpr = Math.min(this.maxDpr, window.devicePixelRatio || 1);
    dpr = Math.max(0.5, Math.min(dpr, Math.sqrt(2.4e6 / (W * H))));
    const oldW = this.W, oldH = this.H;
    this.W = W;
    this.H = H;
    this.dpr = dpr;
    this.canvas.width = Math.round(this.W * dpr);
    this.canvas.height = Math.round(this.H * dpr);
    this.floorY = this.H * 0.86;
    this.bgKey = '';
    this.vignette = null;
    this.unit();
    // Keep the scenery where it was (phones resize whenever the URL bar
    // slides); only lay it out afresh the first time.
    if (!this.plants.length) this.makePlants();
    else if (oldW !== W || oldH !== H) {
      const kx = W / oldW, ky = H / oldH;
      for (const p of this.plants) { p.x *= kx; p.h *= ky; }
      for (const st of this.stones) st.x *= kx;
    }
    while (this.motes.length < 70) {
      this.motes.push({ x: rand(0, this.W), y: rand(0, this.H), r: rand(0.5, 1.8), s: rand(2, 8), p: rand(0, TAU) });
    }
    for (const e of this.entities.values()) {
      e.x = clamp(e.x, 0, this.W);
      e.y = clamp(e.y, 0, this.floorY);
      e.tx = clamp(e.tx, 0, this.W);
    }
  }

  unit() {
    const n = Math.max(1, this.entities.size);
    let U = clamp(Math.min(this.W, this.H) / 30, 11, 26);
    const crowd = clamp(Math.sqrt(28 / n), 0.68, 1.1);
    this.U = U * crowd;
  }

  makePlants() {
    this.plants = [];
    const n = Math.round(this.W / 70);
    for (let i = 0; i < n; i++) {
      const front = Math.random() < 0.25;
      this.plants.push({
        x: rand(0, this.W),
        h: rand(this.H * 0.12, this.H * (front ? 0.22 : 0.42)),
        w: rand(5, 11),
        hue: rand(95, 165),
        phase: rand(0, TAU),
        blades: 1 + Math.floor(rand(1, 4)),
        front,
        kelp: Math.random() < 0.5,
      });
    }
    this.plants.sort((a, b) => a.h - b.h);
    this.stones = [];
    for (let i = 0; i < Math.max(2, Math.round(this.W / 600)); i++) {
      this.stones.push({ x: rand(this.W * 0.08, this.W * 0.92) });
    }
  }

  // ---------- data ----------
  setFish(list) {
    const keep = new Set();
    for (const f of list) {
      keep.add(f.key);
      let e = this.entities.get(f.key);
      if (!e) {
        e = this.spawn(f);
        this.entities.set(f.key, e);
      }
      const prev = e.data;
      e.data = f;
      e.leaving = false;
      if (prev && prev.condition !== f.condition) {
        e.restX = null;
        e.retarget = 0;
        if (f.condition === 'hatching') e.born = this.t;
      }
    }
    for (const [k, e] of this.entities) {
      if (!keep.has(k) && !e.leaving) {
        e.leaving = true;
        e.tx = e.x < this.W / 2 ? -200 : this.W + 200;
        e.ty = e.y;
      }
    }
    this.unit();
  }

  spawn(f) {
    const h = hashStr(f.key);
    const top = this.H * 0.12, bottom = this.floorY - this.U * 2;
    let y = lerp(top, bottom, (h * 7.13) % 1);
    if (f.condition === 'ghost') y = rand(this.H * 0.07, this.H * 0.22);
    if (f.condition === 'sleeping') y = this.floorY - this.U;
    const [z0, z1] = this.zoneRange(f.host);
    return {
      key: f.key, data: null,
      x: rand(z0 + (z1 - z0) * 0.1, z1 - (z1 - z0) * 0.1),
      y,
      vx: 0, vy: 0, dir: Math.random() < 0.5 ? -1 : 1,
      tx: rand(0, this.W), ty: lerp(top, bottom, h),
      retarget: 0, phase: h * 100, born: this.t, alpha: 1,
      u: this.U, spin: 0, wiggle: 0, puff: 0, restX: null, nextBubble: rand(1, 6),
      nextZ: rand(0, 2), jet: 0,
    };
  }

  // The background's cache key already includes the murk, so it only
  // repaints when the score actually moves.
  setMood(m) { this.mood = m || { score: 100 }; }
  setNet(rate) { this.netRate = rate || 0; }
  setLabels(on) { this.labels = on; }
  setTheme(t) { this.theme = t; this.bgKey = ''; }
  setSeason(name) { this.seasonal.set(name); }
  setDecor(list) { this.decor.set(list); }
  setZones(z) {
    const next = z && z.length > 1 ? z : [];
    const changed = next.map(x => x.host).join('|') !== this.zones.map(x => x.host).join('|');
    this.zones = next;
    if (changed) for (const e of this.entities.values()) e.retarget = 0;
  }
  // Horizontal band [x0, x1] a creature on this host lives in.
  zoneRange(host) {
    const n = this.zones.length;
    if (n < 2) return [0, this.W];
    let i = this.zones.findIndex(z => z.host === (host || ''));
    if (i < 0) i = 0;
    const w = this.W / n;
    return [i * w, (i + 1) * w];
  }
  setMusic(m) {
    this.music = m && m.bpm ? m : null;
    if (this.music) this.bpm = this.music.bpm;
  }
  // Beats elapsed and a kick that peaks on each beat and decays.
  beat() {
    const beats = this.t * this.bpm / 60;
    const frac = beats - Math.floor(beats);
    return { beats, pulse: Math.exp(-frac * 5) };
  }
  setHighlight(keys) { this.highlight = keys && keys.size ? keys : null; }
  select(key) { this.selected = key; }

  /** Play a little effect for a journal event. */
  react(key, kind) {
    const e = this.entities.get(key);
    if (!e) return;
    const color = {
      hatched: '#fde68a', molted: '#f0abfc', reborn: '#a5f3fc', returned: '#bbf7d0', woke: '#fef08a',
      recovered: '#86efac', restarted: '#fbbf24', sick: '#a3e635', died: '#e2e8f0', overate: '#fca5a5',
      frantic: '#f87171', diagnosed: '#7dd3fc', cured: '#86efac', birthday: '#f9a8d4',
    }[kind];
    if (kind === 'restarted' || kind === 'frantic') e.spin = 1;
    if (kind === 'molted' || kind === 'hatched' || kind === 'returned') e.born = this.t;
    if (color) this.burst(e.x, e.y, color, kind === 'molted' ? 26 : 14);
  }

  burst(x, y, color, n) {
    for (let i = 0; i < n; i++) {
      const a = rand(0, TAU), s = rand(20, 90);
      this.effects.push({ kind: 'spark', x, y, vx: Math.cos(a) * s, vy: Math.sin(a) * s, life: 1, color, r: rand(1.5, 3.5) });
    }
  }

  dropFood(x, y) {
    for (let i = 0; i < 5; i++) {
      this.food.push({ x: x + rand(-14, 14), y: y + rand(-6, 6), vy: rand(12, 22), age: 0, wob: rand(0, TAU) });
    }
    if (this.food.length > 60) this.food.splice(0, this.food.length - 60);
  }

  // ---------- input ----------
  pos(ev) {
    const r = this.canvas.getBoundingClientRect();
    return { x: ev.clientX - r.left, y: ev.clientY - r.top };
  }

  hit(x, y) {
    let best = null, bestD = Infinity;
    for (const e of this.entities.values()) {
      if (!e.data || e.leaving) continue;
      const r = (RADIUS[shapeOf(e.data)] || 1) * e.u * 1.25 + 8;
      const d = Math.hypot(e.x - x, e.y - y);
      if (d < r && d < bestD) { best = e; bestD = d; }
    }
    return best;
  }

  pointerMove(ev) {
    const p = this.pos(ev);
    if (ev.pointerType === 'mouse') this.pointer = p;
    // The doctor swims on top of everyone, so it wins the hover.
    this.doctorHovered = this.doctor.hit(p.x, p.y);
    const e = this.doctorHovered ? null : this.hit(p.x, p.y);
    const k = e ? e.key : null;
    const d = e || this.doctorHovered ? null : this.decor.hit(p.x, p.y);
    this.decor.hovered = d ? d.entity : null;
    this.canvas.style.cursor = k || d || this.doctorHovered ? 'pointer' : 'crosshair';
    if (k !== this.hovered) {
      this.hovered = k;
      this.onHover(k);
    }
  }

  pointerDown(ev) {
    const p = this.pos(ev);
    if (this.doctor.hit(p.x, p.y)) { this.onDoctor(); return; }
    const e = this.hit(p.x, p.y);
    if (e) {
      e.wiggle = 1;
      this.onSelect(e.key);
    } else if (this.decor.hit(p.x, p.y)) {
      const d = this.decor.hit(p.x, p.y);
      this.decor.hovered = d.entity;
      this.onDecor(d);
    } else if (p.y < this.floorY) {
      this.dropFood(p.x, p.y);
      this.onFeed(p.x, p.y);
    }
  }

  // ---------- simulation ----------
  start() {
    if (this.running) return;
    this.running = true;
    const frame = now => {
      if (!this.running) return;
      requestAnimationFrame(frame);
      if (document.hidden) { this.last = now; return; }
      // Skip display refreshes until a frame is due (with a little slack so
      // a 60 Hz screen at 30 fps draws every other refresh, not every third).
      if (now - this.last < 1000 / this.fps - 4) return;
      let dt = (now - this.last) / 1000;
      this.last = now;
      dt = clamp(dt, 0, 0.1) * (this.reduced ? 0.5 : 1);
      const t0 = performance.now();
      this.t += dt;
      this.update(dt);
      this.draw();
      this.frameMs = this.frameMs * 0.95 + (performance.now() - t0) * 0.05;
    };
    requestAnimationFrame(frame);
  }

  stop() { this.running = false; }

  update(dt) {
    this.seasonal.update(dt);
    this.decor.update(dt);
    this.doctor.update(dt);
    // The doctor keeps swimming under a still mouse, so re-check its hover.
    if (this.pointer) {
      const on = this.doctor.hit(this.pointer.x, this.pointer.y);
      if (on !== this.doctorHovered) {
        this.doctorHovered = on;
        if (!this.hovered && !this.decor.hovered) this.canvas.style.cursor = on ? 'pointer' : 'crosshair';
      }
    }
    this.musicLevel += ((this.music ? 1 : 0) - this.musicLevel) * Math.min(1, dt * 0.8);
    if (this.musicLevel < 0.002) this.musicLevel = 0;
    const { W, H, floorY } = this;
    const ents = [...this.entities.values()];
    const swimmers = ents.filter(e => e.data && !e.leaving);

    for (const e of ents) {
      const f = e.data;
      if (!f) continue;
      const sp = f.species;
      const cond = f.condition;
      const targetU = this.U * (f.size || 1) * (cond === 'hatching' ? 0.8 : 1);
      e.u = lerp(e.u, targetU, Math.min(1, dt * 2));
      e.spin = Math.max(0, e.spin - dt * 0.9);
      e.wiggle = Math.max(0, e.wiggle - dt * 1.5);
      e.puff = lerp(e.puff, cond === 'busy' || cond === 'frantic' ? 1 : 0, dt * 2);
      const u = e.u;
      let speed = (BASE_SPEED[sp] || 2) * (VARIANT_SPEED[f.variant] || 1) * u * Math.max(f.speed || 0, 0.25);
      let minY = H * 0.1, maxY = floorY - u * 1.4;
      const [zx0, zx1] = this.zoneRange(f.host);
      const zl = zx0 + u * 2, zr = Math.max(zl + 1, zx1 - u * 2);
      if (sp === 'octopus') minY = H * 0.55;
      if (sp === 'turtle') minY = H * 0.2;

      if (e.leaving) {
        speed = 4 * u;
        e.alpha = Math.max(0, e.alpha - dt * 0.35);
      } else if (cond === 'sleeping') {
        // Rest on the sand.
        if (e.restX == null || e.restX < zx0 || e.restX > zx1) e.restX = clamp(e.x, zl, zr);
        e.tx = e.restX; e.ty = floorY - u * (sp === 'crab' ? 0.55 : sp === 'jellyfish' ? 0.2 : 0.65);
        speed = Math.max(speed, 1.6 * u);
      } else if (cond === 'ghost') {
        minY = H * 0.06; maxY = H * 0.24; speed = 0.6 * u;
      } else if (cond === 'frozen' || cond === 'hatching') {
        speed = 0;
      } else if (cond === 'sick') {
        speed *= 0.45; minY = H * 0.45;
      } else if (cond === 'frantic') {
        speed = 4.5 * u;
      }

      // Pick a new destination now and then.
      e.retarget -= dt;
      const free = !e.leaving && cond !== 'sleeping';
      if (free && sp === 'crab' && cond !== 'ghost') {
        e.ty = floorY - u * 0.55;
        if (e.retarget <= 0 || Math.abs(e.tx - e.x) < u * 0.4) {
          e.tx = clamp(e.x + rand(-W * 0.3, W * 0.3), zl, zr);
          e.retarget = rand(3, 9);
          e.pause = Math.random() < 0.4 ? rand(1, 4) : 0;
        }
      } else if (free && (e.retarget <= 0 || Math.hypot(e.tx - e.x, e.ty - e.y) < u * 1.2)) {
        e.tx = rand(zl, zr);
        e.ty = rand(minY, Math.max(minY + 10, maxY));
        e.retarget = rand(4, 12) / Math.max(0.5, f.speed || 0.5);
        if (cond === 'frantic') e.retarget = 0.6;
      }

      // Chase food if hungry and close.
      if (free && cond !== 'ghost' && cond !== 'frozen' && cond !== 'hatching' && sp !== 'crab') {
        let best = null, bd = 280;
        for (const p of this.food) {
          if (p.x < zx0 || p.x > zx1) continue; // stay in your own zone
          const d = Math.hypot(p.x - e.x, p.y - e.y);
          if (d < bd) { bd = d; best = p; }
        }
        if (best) {
          e.tx = best.x; e.ty = best.y; speed = Math.max(speed, 3.4 * u);
          if (bd < u * 0.9) { best.eaten = true; e.wiggle = 1; this.effects.push({ kind: 'heart', x: e.x, y: e.y - u, life: 1 }); }
        }
      }
      if (sp === 'crab' && free) {
        for (const p of this.food) {
          if (p.y > floorY - 4 && Math.abs(p.x - e.x) < u * 1.2) { p.eaten = true; e.wiggle = 1; }
        }
      }

      // Steering.
      if (e.pause > 0) { e.pause -= dt; speed = 0; }
      let dx = e.tx - e.x, dy = e.ty - e.y;
      const d = Math.hypot(dx, dy) || 1;
      let desVx = (dx / d) * speed, desVy = (dy / d) * speed;
      if (d < u * 2 && cond === 'sleeping') { desVx *= d / (u * 2); desVy *= d / (u * 2); }

      if (sp === 'jellyfish' && free && cond !== 'ghost' && speed > 0) {
        // Pulse upward, drift down.
        const pulse = Math.max(0, Math.sin(this.t * 2.4 + e.phase));
        desVy = dy < 0 ? -pulse * speed * 2.2 : speed * 0.35;
        desVx *= 0.4;
      }
      if (sp === 'octopus' && free && speed > 0) {
        e.jet -= dt;
        if (e.jet <= 0) { e.jet = rand(1.2, 3); e.vx += (dx / d) * speed * 2.2; e.vy += (dy / d) * speed * 2.2; }
        desVx *= 0.3; desVy *= 0.3;
      }
      if (cond === 'ghost') desVy += Math.sin(this.t * 0.8 + e.phase) * u * 0.4;

      // Gentle separation so creatures don't stack.
      if (!e.leaving && cond !== 'sleeping') {
        for (const o of swimmers) {
          if (o === e) continue;
          const sx = e.x - o.x, sy = e.y - o.y;
          const md = (e.u + o.u) * 1.1;
          const dd = sx * sx + sy * sy;
          if (dd < md * md && dd > 0.01) {
            const k = (1 - Math.sqrt(dd) / md) * u * 2;
            desVx += (sx / Math.sqrt(dd)) * k;
            desVy += (sy / Math.sqrt(dd)) * k;
          }
        }
      }

      const steer = sp === 'octopus' ? 1.2 : 1.8;
      e.vx = lerp(e.vx, desVx, Math.min(1, dt * steer));
      e.vy = lerp(e.vy, desVy, Math.min(1, dt * steer));
      if (cond === 'frozen') { e.vx *= 0.9; e.vy *= 0.9; }
      e.x += e.vx * dt;
      e.y += e.vy * dt;
      if (!e.leaving) {
        e.x = clamp(e.x, u, W - u);
        e.y = clamp(e.y, H * 0.05, floorY - u * 0.4);
      }
      if (cond === 'frantic') {
        e.x += Math.sin(this.t * 40 + e.phase) * 0.8;
        e.y += Math.cos(this.t * 37 + e.phase) * 0.8;
      }
      if (Math.abs(e.vx) > u * 0.15 && sp !== 'crab' && sp !== 'jellyfish') e.dir = e.vx > 0 ? 1 : -1;

      // Bubbles from the creature.
      e.nextBubble -= dt;
      if (e.nextBubble <= 0 && !e.leaving && cond !== 'ghost' && cond !== 'frozen') {
        e.nextBubble = rand(3, 9) / (cond === 'sick' ? 2 : 1);
        this.bubbles.push({ x: e.x + e.dir * u * 0.9, y: e.y - u * 0.2, r: rand(1.2, 2.8), vy: rand(18, 30), wob: rand(0, TAU), sick: cond === 'sick' });
      }
      // Zzz while sleeping.
      if (cond === 'sleeping' && !e.leaving) {
        e.nextZ -= dt;
        if (e.nextZ <= 0) { e.nextZ = rand(1.4, 2.6); this.effects.push({ kind: 'z', x: e.x + u * 0.5, y: e.y - u * 0.8, life: 1 }); }
      }
    }
    for (const [k, e] of this.entities) if (e.leaving && e.alpha <= 0) this.entities.delete(k);

    // Bubbler stones: more network traffic → more bubbles.
    const rate = 1.2 + Math.log10(1 + this.netRate / 1000) * 1.6;
    for (const s of this.stones) {
      if (Math.random() < rate * dt) {
        this.bubbles.push({ x: s.x + rand(-4, 4), y: floorY - 6, r: rand(1.5, 4.5), vy: rand(30, 55), wob: rand(0, TAU) });
      }
    }
    for (const b of this.bubbles) {
      b.y -= b.vy * dt;
      b.x += Math.sin(this.t * 3 + b.wob) * 12 * dt;
      b.vy += dt * 4;
    }
    this.bubbles = this.bubbles.filter(b => b.y > -10);
    if (this.bubbles.length > 300) this.bubbles.splice(0, this.bubbles.length - 300);

    for (const p of this.food) {
      p.age += dt;
      if (p.y < floorY - 3) { p.y += p.vy * dt; p.x += Math.sin(this.t * 2 + p.wob) * 6 * dt; }
    }
    this.food = this.food.filter(p => !p.eaten && p.age < 14);

    for (const m of this.motes) {
      m.y += m.s * dt * 0.4;
      m.x += Math.sin(this.t * 0.3 + m.p) * 3 * dt;
      if (m.y > this.H) { m.y = -2; m.x = rand(0, this.W); }
    }
    for (const fx of this.effects) {
      fx.life -= dt * (fx.kind === 'spark' ? 1.4 : 0.5);
      if (fx.kind === 'spark') { fx.x += fx.vx * dt; fx.y += fx.vy * dt; fx.vx *= 0.94; fx.vy *= 0.94; }
      else { fx.y -= 14 * dt; fx.x += Math.sin(this.t * 2 + fx.y * 0.05) * 6 * dt; }
    }
    this.effects = this.effects.filter(f => f.life > 0);
  }

  // ---------- rendering ----------
  daylight() {
    if (this.theme === 'day') return 1;
    if (this.theme === 'night') return 0;
    const d = new Date();
    const h = d.getHours() + d.getMinutes() / 60;
    return clamp(Math.sin(((h - 6) / 12) * Math.PI) * 1.6, 0, 1);
  }

  sunsetness() {
    if (this.theme !== 'auto') return 0;
    const h = new Date().getHours() + new Date().getMinutes() / 60;
    const m = Math.min(Math.abs(h - 7), Math.abs(h - 19));
    return clamp(1 - m / 1.5, 0, 1);
  }

  buildBackground() {
    const light = this.daylight();
    const sunset = this.sunsetness();
    const murk = clamp((100 - (this.mood.score ?? 100)) / 100, 0, 1);
    const key = [this.W, this.H, light.toFixed(2), sunset.toFixed(2), murk.toFixed(2)].join('|');
    if (key === this.bgKey) return;
    this.bgKey = key;
    this.light = light;
    this.night = light < 0.25;
    const c = this.bg;
    c.width = this.canvas.width; c.height = this.canvas.height;
    const g = c.getContext('2d');
    g.setTransform(this.dpr, 0, 0, this.dpr, 0, 0);
    const { W, H, floorY } = this;

    let top = mixColor([8, 26, 52], [40, 170, 210], light);
    let bot = mixColor([2, 8, 20], [6, 52, 92], light);
    top = mixColor(top, [240, 150, 110], sunset * 0.45);
    // murky water turns olive
    top = mixColor(top, [92, 110, 70], murk * 0.55);
    bot = mixColor(bot, [40, 46, 28], murk * 0.55);
    const grad = g.createLinearGradient(0, 0, 0, H);
    grad.addColorStop(0, rgb(top));
    grad.addColorStop(0.65, rgb(mixColor(top, bot, 0.7)));
    grad.addColorStop(1, rgb(bot));
    g.fillStyle = grad;
    g.fillRect(0, 0, W, H);

    // Surface shimmer line
    g.fillStyle = `rgba(255,255,255,${0.05 + light * 0.08})`;
    g.fillRect(0, 0, W, 3);

    // Distant rock ridges (two parallax layers)
    const ridge = (base, amp, col, seed) => {
      g.fillStyle = col;
      g.beginPath();
      g.moveTo(0, H);
      for (let x = 0; x <= W + 20; x += 20) {
        const y = base - (Math.sin(x * 0.006 + seed) * 0.5 + Math.sin(x * 0.017 + seed * 2) * 0.3 + Math.sin(x * 0.041 + seed * 3) * 0.2) * amp - amp;
        g.lineTo(x, y);
      }
      g.lineTo(W, H);
      g.closePath();
      g.fill();
    };
    const farCol = mixColor(bot, top, 0.25);
    ridge(floorY - H * 0.02, H * 0.12, rgb(farCol, 0.55), 1.3);
    ridge(floorY + H * 0.01, H * 0.07, rgb(mixColor(bot, [0, 0, 0], 0.2), 0.6), 4.1);

    // Sand
    const sand = mixColor([90, 80, 60], [214, 190, 140], light * 0.85 + 0.1);
    const sandMurk = mixColor(sand, [80, 85, 50], murk * 0.4);
    const sg = g.createLinearGradient(0, floorY - 10, 0, H);
    sg.addColorStop(0, rgb(sandMurk));
    sg.addColorStop(1, rgb(mixColor(sandMurk, [20, 15, 10], 0.55)));
    g.fillStyle = sg;
    g.beginPath();
    g.moveTo(0, H);
    for (let x = 0; x <= W + 10; x += 10) {
      g.lineTo(x, floorY + Math.sin(x * 0.01) * 5 + Math.sin(x * 0.033 + 1) * 3);
    }
    g.lineTo(W, H);
    g.closePath();
    g.fill();
    // pebbles
    let seed = 7;
    const rnd = () => ((seed = (seed * 16807) % 2147483647) / 2147483647);
    for (let i = 0; i < W / 9; i++) {
      const x = rnd() * W, y = floorY + 8 + rnd() * (H - floorY - 10);
      g.fillStyle = rgb(mixColor(sandMurk, rnd() < 0.5 ? [40, 30, 20] : [255, 250, 230], 0.3 + rnd() * 0.3), 0.7);
      g.beginPath();
      g.ellipse(x, y, 1 + rnd() * 3.5, 0.8 + rnd() * 2, 0, 0, TAU);
      g.fill();
    }
    // a couple of rocks
    for (let i = 0; i < Math.max(2, W / 450); i++) {
      const x = rnd() * W, w = 30 + rnd() * 60, h = 14 + rnd() * 26;
      const rc = mixColor([60, 64, 72], [120, 125, 130], light);
      const rg = g.createLinearGradient(0, floorY - h, 0, floorY + 6);
      rg.addColorStop(0, rgb(mixColor(rc, [255, 255, 255], 0.15)));
      rg.addColorStop(1, rgb(mixColor(rc, [0, 0, 0], 0.35)));
      g.fillStyle = rg;
      g.beginPath();
      g.ellipse(x, floorY + 4, w, h, 0, Math.PI, 0);
      g.fill();
    }
    // stones that host bubblers
    for (const s of this.stones) {
      g.fillStyle = rgb(mixColor([50, 55, 60], [110, 115, 120], light));
      g.beginPath(); g.ellipse(s.x, floorY + 2, 14, 7, 0, 0, TAU); g.fill();
    }
  }

  // Glass panes between zones, as if several tanks stood side by side.
  drawZoneWalls(ctx) {
    const n = this.zones.length;
    if (n < 2) return;
    for (let i = 1; i < n; i++) {
      const x = (this.W / n) * i;
      const g = ctx.createLinearGradient(x - 6, 0, x + 6, 0);
      g.addColorStop(0, 'rgba(255,255,255,0)');
      g.addColorStop(0.5, `rgba(200,235,255,${0.16 + this.light * 0.1})`);
      g.addColorStop(1, 'rgba(255,255,255,0)');
      ctx.fillStyle = g;
      ctx.fillRect(x - 6, 0, 12, this.H);
      ctx.fillStyle = 'rgba(40,50,60,0.55)';
      ctx.fillRect(x - 4, this.floorY - 2, 8, this.H - this.floorY + 2);
    }
  }

  drawZoneLabels(ctx) {
    const n = this.zones.length;
    if (n < 2) return;
    const w = this.W / n;
    ctx.font = '600 12px system-ui, sans-serif';
    ctx.textAlign = 'center';
    this.zones.forEach((z, i) => {
      const cx = w * i + w / 2, y = this.floorY + 26;
      const mood = z.mood || {};
      const text = z.up ? `${z.label} · ${mood.label || ''} ${mood.score ?? ''}` : `${z.label} · offline`;
      const tw = ctx.measureText(text).width + 26;
      ctx.fillStyle = 'rgba(5,20,35,0.55)';
      ctx.beginPath(); ctx.roundRect(cx - tw / 2, y - 14, tw, 22, 11); ctx.fill();
      ctx.fillStyle = z.up ? (mood.color || '#5eead4') : '#f87171';
      ctx.beginPath(); ctx.arc(cx - tw / 2 + 11, y - 3, 4, 0, TAU); ctx.fill();
      ctx.fillStyle = '#e6f4f1';
      ctx.fillText(text, cx + 6, y + 1);
    });
    ctx.textAlign = 'start';
  }

  drawRays(ctx) {
    const light = this.light;
    const ml = this.reduced ? 0 : this.musicLevel;
    if (this.eco || (light < 0.08 && ml < 0.05)) return;
    const { beats, pulse } = this.beat();
    const disco = ml * (1 - light); // after dark, music lights the water in colour
    ctx.save();
    ctx.globalCompositeOperation = 'lighter';
    const n = 6;
    for (let i = 0; i < n; i++) {
      const sway = this.reduced ? 0 : Math.sin(this.t * 0.15 + i * 1.7) * 40;
      const x = (i + 0.5) * (this.W / n) + sway;
      const w = 40 + (i % 3) * 30;
      const g = ctx.createLinearGradient(0, 0, 0, this.H * 0.85);
      const a = 0.05 * light * (0.6 + 0.4 * Math.sin(this.t * 0.4 + i)) * (1 + pulse * 0.8 * ml)
        + 0.1 * disco * (0.35 + 0.65 * pulse);
      const col = disco > 0.2 ? `hsla(${(beats * 8 + i * 55) % 360},85%,70%,` : 'rgba(255,255,230,';
      g.addColorStop(0, col + a + ')');
      g.addColorStop(1, col + '0)');
      ctx.fillStyle = g;
      ctx.beginPath();
      ctx.moveTo(x - w * 0.3, 0);
      ctx.lineTo(x + w * 0.3, 0);
      ctx.lineTo(x + w * 1.6 + 80, this.H * 0.85);
      ctx.lineTo(x - w * 0.4 + 80, this.H * 0.85);
      ctx.closePath();
      ctx.fill();
    }
    ctx.restore();
  }

  drawPlants(ctx, front) {
    const light = this.light;
    const beatSway = this.reduced || !this.musicLevel ? 0 : this.beat().beats * Math.PI;
    for (const p of this.plants) {
      if (p.front !== front) continue;
      for (let b = 0; b < p.blades; b++) {
        const bx = p.x + b * 7 - p.blades * 3;
        const h = p.h * (1 - b * 0.15);
        const l = 22 + light * 18 + (front ? -6 : 0);
        ctx.strokeStyle = `hsla(${p.hue},${45 + light * 15}%,${l}%,${front ? 0.95 : 0.8})`;
        ctx.lineWidth = p.kelp ? p.w : p.w * 0.6;
        ctx.lineCap = 'round';
        ctx.beginPath();
        ctx.moveTo(bx, this.floorY + 6);
        const segs = 8;
        for (let s = 1; s <= segs; s++) {
          const k = s / segs;
          const sway = Math.sin(this.t * 0.9 + p.phase + b + k * 2.2) * 14 * k * (this.reduced ? 0.3 : 1)
            + (beatSway ? Math.sin(beatSway + p.phase) * 10 * k * this.musicLevel : 0);
          ctx.lineTo(bx + sway, this.floorY + 6 - h * k);
          if (p.kelp) ctx.lineWidth = p.w * (1 - k * 0.6);
        }
        ctx.stroke();
        if (p.kelp && b === 0) {
          ctx.fillStyle = `hsla(${p.hue + 10},50%,${l + 8}%,0.7)`;
          for (let s = 2; s <= 7; s += 2) {
            const k = s / segs;
            const sway = Math.sin(this.t * 0.9 + p.phase + k * 2.2) * 14 * k * (this.reduced ? 0.3 : 1)
              + (beatSway ? Math.sin(beatSway + p.phase) * 10 * k * this.musicLevel : 0);
            ctx.beginPath();
            ctx.ellipse(bx + sway + 6, this.floorY - h * k, 7, 3, 0.5, 0, TAU);
            ctx.fill();
          }
        }
      }
    }
  }

  draw() {
    const ctx = this.ctx;
    this.buildBackground();
    ctx.setTransform(1, 0, 0, 1, 0, 0);
    ctx.drawImage(this.bg, 0, 0);
    ctx.setTransform(this.dpr, 0, 0, this.dpr, 0, 0);

    this.drawRays(ctx);
    this.drawPlants(ctx, false);
    this.seasonal.drawBack(ctx);
    this.decor.draw(ctx);
    this.drawZoneWalls(ctx);

    // marine snow
    const murk = clamp((100 - (this.mood.score ?? 100)) / 100, 0, 1);
    ctx.fillStyle = `rgba(255,255,255,${0.12 + murk * 0.2})`;
    const motes = Math.round(this.motes.length * (0.4 + murk * 0.6));
    for (let i = 0; i < motes; i++) {
      const m = this.motes[i];
      ctx.beginPath(); ctx.arc(m.x, m.y, m.r, 0, TAU); ctx.fill();
    }

    // food
    ctx.fillStyle = '#d9a066';
    for (const p of this.food) {
      ctx.beginPath(); ctx.arc(p.x, p.y, 2.6, 0, TAU); ctx.fill();
    }

    // creatures, small/far first; crabs and sleepers on the floor last
    const ents = [...this.entities.values()].filter(e => e.data);
    ents.sort((a, b) => (a.y + a.u * 3) - (b.y + b.u * 3));
    const hl = this.highlight;
    for (const e of ents) this.drawEntity(ctx, e, hl);
    this.doctor.draw(ctx);
    for (const e of ents) {
      const f = e.data;
      if (!f.diag || e.leaving || (hl && !hl.has(e.key))) continue;
      const r = (RADIUS[shapeOf(f)] || 1) * e.u;
      drawDiagBadge(ctx, e.x + r * 0.75, e.y - r * 0.95, f.diagSev, this.t);
    }
    for (const e of ents) {
      const f = e.data;
      if (!f.birthday || e.leaving || f.condition === 'ghost' || (hl && !hl.has(e.key))) continue;
      this.drawPartyHat(ctx, e);
    }

    this.drawBubbles(ctx);
    this.seasonal.drawFront(ctx);
    this.drawPlants(ctx, true);
    this.drawEffects(ctx);

    // labels on top: important ones first, skip any that would overlap
    this.labelBoxes = [];
    const rank = e => (e.key === this.selected ? 3 : e.key === this.hovered ? 2 : 0) + e.u / 100;
    for (const e of [...ents].sort((a, b) => rank(b) - rank(a))) this.drawLabel(ctx, e, hl);
    this.decor.drawLabel(ctx);
    drawDoctorLabel(ctx, this.doctor, { labels: this.labels && !hl, hovered: this.doctorHovered });
    this.decor.drawTint(ctx);
    this.drawZoneLabels(ctx);

    // murk overlay
    if (murk > 0.05) {
      ctx.fillStyle = `rgba(70,80,40,${murk * 0.18})`;
      ctx.fillRect(0, 0, this.W, this.H);
    }
    // vignette: one gradient, made once per size
    if (!this.vignette) {
      const v = ctx.createRadialGradient(this.W / 2, this.H / 2, Math.min(this.W, this.H) * 0.4, this.W / 2, this.H / 2, Math.max(this.W, this.H) * 0.75);
      v.addColorStop(0, 'rgba(0,0,0,0)');
      v.addColorStop(1, 'rgba(0,0,0,0.35)');
      this.vignette = v;
    }
    ctx.fillStyle = this.vignette;
    ctx.fillRect(0, 0, this.W, this.H);
  }

  // A soft glow disc for a hue, drawn once and reused as an image.
  glowSprite(h) {
    const key = Math.round(h / 6) * 6;
    let c = this.glowCache.get(key);
    if (!c) {
      c = document.createElement('canvas');
      c.width = c.height = 64;
      const g = c.getContext('2d');
      const grad = g.createRadialGradient(32, 32, 0, 32, 32, 32);
      grad.addColorStop(0, `hsla(${key},90%,65%,0.28)`);
      grad.addColorStop(1, `hsla(${key},90%,65%,0)`);
      g.fillStyle = grad;
      g.fillRect(0, 0, 64, 64);
      this.glowCache.set(key, c);
    }
    return c;
  }

  drawEntity(ctx, e, hl) {
    const f = e.data;
    const u = e.u;
    const cond = f.condition;
    ctx.save();
    let bob = 0;
    if (this.musicLevel > 0 && !this.reduced && (cond === 'thriving' || cond === 'busy' || cond === 'hatching')) {
      bob = Math.sin(this.beat().beats * Math.PI + e.phase) * u * 0.22 * this.musicLevel;
    }
    ctx.translate(e.x, e.y + bob);
    let alpha = e.alpha;
    if (hl && !hl.has(e.key)) alpha *= 0.22;
    if (cond === 'ghost') alpha *= 0.75 + 0.25 * Math.sin(this.t * 1.5 + e.phase);
    ctx.globalAlpha = alpha;

    // night glow
    if (this.night && !this.eco && cond !== 'ghost' && cond !== 'sleeping') {
      const p = palette(f.hue, cond, false);
      const r = u * 2.4;
      ctx.drawImage(this.glowSprite(p.h), -r, -r, r * 2, r * 2);
    }
    // selection ring
    if (this.selected === e.key || this.hovered === e.key) {
      const r = (RADIUS[shapeOf(f)] || 1) * u * 1.45;
      ctx.strokeStyle = this.selected === e.key ? 'rgba(255,255,255,.85)' : 'rgba(255,255,255,.4)';
      ctx.lineWidth = 2;
      ctx.setLineDash([6, 5]);
      ctx.lineDashOffset = -this.t * 20;
      ctx.beginPath(); ctx.arc(0, 0, r, 0, TAU); ctx.stroke();
      ctx.setLineDash([]);
    }
    // hatching egg
    if (cond === 'hatching') {
      const wob = Math.sin(this.t * 6 + e.phase) * 0.12;
      ctx.rotate(wob);
      ctx.fillStyle = 'rgba(255,250,235,.28)';
      ctx.strokeStyle = 'rgba(255,255,255,.65)';
      ctx.lineWidth = 2;
      ctx.beginPath(); ctx.ellipse(0, 0, u * 1.35, u * 1.55, 0, 0, TAU); ctx.fill(); ctx.stroke();
      ctx.scale(0.7, 0.7);
    }

    // birth / molt pop
    const age = this.t - e.born;
    let s = 1;
    if (age < 0.8) s = 0.2 + 0.8 * (1 - Math.pow(1 - age / 0.8, 3)) + Math.sin(age * 12) * 0.08 * (1 - age / 0.8);
    s *= 1 + e.wiggle * 0.12 * Math.sin(this.t * 30);

    let tilt = 0;
    if (f.species !== 'crab' && f.species !== 'jellyfish' && f.species !== 'octopus') {
      tilt = clamp(Math.atan2(e.vy, Math.abs(e.vx) + 1) * 0.6, -0.5, 0.5);
    }
    if (cond === 'sick') tilt += 0.25 + Math.sin(this.t * 1.3 + e.phase) * 0.15;
    if (cond === 'sleeping' && f.species !== 'crab') tilt = 0.12;
    if (cond === 'ghost' && f.species !== 'jellyfish') { tilt = Math.PI; }
    if (e.spin > 0) tilt += (1 - e.spin) * TAU * 2;
    if (cond === 'frantic') tilt += this.t * 9;

    const flip = (f.species === 'crab' || f.species === 'jellyfish' || f.species === 'octopus') ? 1 : e.dir;
    ctx.scale(flip * s, s);
    ctx.rotate(tilt * (cond === 'ghost' ? 1 : 1));
    if (cond === 'ghost' && f.species !== 'jellyfish') ctx.scale(1, 1); // belly-up via PI rotation

    const moving = Math.hypot(e.vx, e.vy) > u * 0.2;
    drawCreature(ctx, shapeOf(f), u, {
      hue: f.hue, pattern: f.pattern, tone: f.tone, cond, t: this.t + e.phase,
      wagSpeed: 4 + (f.speed || 0.4) * 5 + (moving ? 2 : 0),
      night: this.night, puff: f.species === 'puffer' ? e.puff : 0, moving,
    });
    ctx.restore();

    // speed lines for busy creatures
    if (cond === 'busy' && moving) {
      ctx.save();
      ctx.globalAlpha = alpha * 0.5;
      ctx.strokeStyle = 'rgba(255,255,255,.6)';
      ctx.lineWidth = 1.5;
      for (let i = -1; i <= 1; i++) {
        const y = e.y + i * u * 0.4;
        const x0 = e.x - e.dir * u * 1.4;
        ctx.beginPath(); ctx.moveTo(x0, y); ctx.lineTo(x0 - e.dir * u * (1 + Math.random()), y); ctx.stroke();
      }
      ctx.restore();
    }
  }

  // A striped party hat for a creature's anniversary in the tank, and the
  // odd puff of confetti.
  drawPartyHat(ctx, e) {
    const f = e.data, u = e.u;
    const r = (RADIUS[shapeOf(f)] || 1) * u;
    const hx = e.x + e.dir * r * 0.25, hy = e.y - r * 0.72;
    const h = Math.max(10, u * 0.9), w = h * 0.62;
    ctx.save();
    ctx.translate(hx, hy);
    ctx.rotate(e.dir * 0.22 + Math.sin(this.t * 2 + e.phase) * 0.06);
    ctx.beginPath();
    ctx.moveTo(-w / 2, 0); ctx.lineTo(0, -h); ctx.lineTo(w / 2, 0); ctx.closePath();
    ctx.fillStyle = '#f472b6';
    ctx.fill();
    ctx.save();
    ctx.clip();
    ctx.strokeStyle = '#fde68a';
    ctx.lineWidth = Math.max(1.5, h * 0.12);
    for (let i = 1; i <= 3; i++) {
      const y = -h * i / 4;
      ctx.beginPath(); ctx.moveTo(-w, y + w * 0.3); ctx.lineTo(w, y - w * 0.3); ctx.stroke();
    }
    ctx.restore();
    ctx.fillStyle = '#fef08a';
    ctx.beginPath(); ctx.arc(0, -h, Math.max(2, h * 0.14), 0, TAU); ctx.fill();
    ctx.restore();
    e.confetti = (e.confetti ?? Math.random() * 4) - 1 / this.fps;
    if (e.confetti <= 0 && !this.reduced) {
      e.confetti = 3 + Math.random() * 4;
      const colors = ['#f472b6', '#fde68a', '#93c5fd', '#86efac', '#c4b5fd'];
      for (let i = 0; i < 10; i++) {
        const a = -Math.PI / 2 + (Math.random() - 0.5) * 1.6, sp = 30 + Math.random() * 50;
        this.effects.push({ kind: 'spark', x: hx, y: hy - h, vx: Math.cos(a) * sp, vy: Math.sin(a) * sp, life: 1, color: colors[i % colors.length], r: 1.6 + Math.random() * 1.4 });
      }
    }
  }

  drawLabel(ctx, e, hl) {
    const f = e.data;
    const show = this.labels || this.hovered === e.key || this.selected === e.key || (hl && hl.has(e.key));
    if (!show || e.leaving) return;
    if (hl && !hl.has(e.key)) return;
    const u = e.u;
    const big = this.selected === e.key || this.hovered === e.key;
    const text = f.nickname || f.name;
    ctx.save();
    ctx.font = `${big ? 600 : 500} ${big ? 13 : 11}px ui-sans-serif, system-ui, -apple-system, Segoe UI, sans-serif`;
    ctx.textAlign = 'center';
    ctx.textBaseline = 'top';
    let y = e.y + (RADIUS[shapeOf(f)] || 1) * u * (f.species === 'jellyfish' ? 1.6 : f.variant === 'squid' ? 1.45 : 0.95) + 4;
    if (f.condition === 'ghost') y = e.y + u * 1.4;
    y = Math.min(y, this.H - 30);
    const w = ctx.measureText(text).width + 12;
    // Keep tags on screen: shift them in from the edges.
    const cx = clamp(e.x, w / 2 + 4, this.W - w / 2 - 4);
    const box = { x: cx - w / 2, y, w, h: big ? 40 : 16 };
    if (!big && this.labelBoxes.some(b => box.x < b.x + b.w && b.x < box.x + box.w && box.y < b.y + b.h && b.y < box.y + box.h)) {
      ctx.restore();
      return;
    }
    this.labelBoxes.push(box);
    ctx.globalAlpha = big ? 0.95 : 0.7;
    ctx.fillStyle = 'rgba(4,16,28,.55)';
    ctx.beginPath();
    ctx.roundRect ? ctx.roundRect(cx - w / 2, y, w, big ? 19 : 16, 8) : ctx.rect(cx - w / 2, y, w, 16);
    ctx.fill();
    ctx.fillStyle = '#e8f6ff';
    ctx.fillText(text, cx, y + (big ? 3 : 2));
    if (big) {
      const sub = `${f.name} · ${f.condition}${f.state === 'running' ? ` · ${f.cpu.toFixed(1)}% · ${fmtBytes(f.memBytes)}` : ''}`;
      ctx.font = '500 10.5px ui-sans-serif, system-ui, sans-serif';
      const w2 = ctx.measureText(sub).width + 12;
      const cx2 = clamp(e.x, w2 / 2 + 4, this.W - w2 / 2 - 4);
      ctx.fillStyle = 'rgba(4,16,28,.55)';
      ctx.beginPath();
      ctx.roundRect ? ctx.roundRect(cx2 - w2 / 2, y + 21, w2, 16, 8) : ctx.rect(cx2 - w2 / 2, y + 21, w2, 16);
      ctx.fill();
      ctx.fillStyle = '#b8d8ea';
      ctx.fillText(sub, cx2, y + 23.5);
    }
    ctx.restore();
  }

  drawBubbles(ctx) {
    ctx.save();
    ctx.lineWidth = 1;
    for (const b of this.bubbles) {
      ctx.strokeStyle = b.sick ? 'rgba(180,230,120,.55)' : 'rgba(220,245,255,.5)';
      ctx.fillStyle = b.sick ? 'rgba(180,230,120,.1)' : 'rgba(220,245,255,.08)';
      ctx.beginPath(); ctx.arc(b.x, b.y, b.r, 0, TAU); ctx.fill(); ctx.stroke();
      ctx.fillStyle = 'rgba(255,255,255,.6)';
      ctx.beginPath(); ctx.arc(b.x - b.r * 0.35, b.y - b.r * 0.35, b.r * 0.25, 0, TAU); ctx.fill();
    }
    ctx.restore();
  }

  drawEffects(ctx) {
    ctx.save();
    for (const fx of this.effects) {
      ctx.globalAlpha = clamp(fx.life, 0, 1);
      if (fx.kind === 'spark') {
        ctx.fillStyle = fx.color;
        ctx.beginPath(); ctx.arc(fx.x, fx.y, fx.r, 0, TAU); ctx.fill();
      } else if (fx.kind === 'z') {
        ctx.fillStyle = '#e2f3ff';
        ctx.font = `600 ${12 + (1 - fx.life) * 6}px ui-sans-serif, system-ui, sans-serif`;
        ctx.fillText('z', fx.x, fx.y);
      } else if (fx.kind === 'heart') {
        ctx.fillStyle = '#fda4af';
        ctx.font = '14px ui-sans-serif, system-ui, sans-serif';
        ctx.fillText('♥', fx.x, fx.y);
      }
    }
    ctx.restore();
  }
}

export function fmtBytes(b) {
  if (!b) return '0 B';
  const u = ['B', 'KB', 'MB', 'GB', 'TB'];
  let i = 0;
  while (b >= 1024 && i < u.length - 1) { b /= 1024; i++; }
  return `${b < 10 && i > 0 ? b.toFixed(1) : Math.round(b)} ${u[i]}`;
}
