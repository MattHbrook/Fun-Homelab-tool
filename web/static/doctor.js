// doctor.js — Dr. Tidepool, a little cleaner wrasse that does the rounds.
// It swims to each creature with an open diagnosis, fusses around its head
// for a few seconds, then moves on to the next. With nobody to see, it waits
// by the cleaning station (a rock on the left) and tidies it.

const TAU = Math.PI * 2;
const clamp = (v, a, b) => Math.max(a, Math.min(b, v));
const lerp = (a, b, t) => a + (b - a) * t;

const VISIT = 7;      // seconds spent with each patient
const SPEED = 2.6;    // in creature units per second

export class Doctor {
  constructor(tank) {
    this.tank = tank;
    this.x = -40; this.y = 0;
    this.vx = 0; this.vy = 0;
    this.dir = 1;
    this.patient = null;  // key being visited
    this.visit = 0;       // seconds left with the current patient
    this.queue = [];      // keys left on this round
    this.wander = 0;
    this.tx = 0; this.ty = 0;
    this.sparkle = 0;
    this.placed = false;
    this.houseCall = null; // key of a creature someone called the doctor to by hand
  }

  /** Send the doctor to one creature now, sick or not. Returns false if it isn't in the tank. */
  call(key) {
    const e = this.tank.entities.get(key);
    if (!e || !e.data || e.leaving) return false;
    this.houseCall = key;
    this.patient = key;
    this.visit = VISIT;
    return true;
  }

  /** True when (x, y) is on the doctor. */
  hit(x, y) {
    if (!this.placed) return false;
    const u = this.tank.U * 0.72;
    return Math.hypot(this.x - x, this.y - y) < u * 1.6 + 6;
  }

  /** What the doctor is up to, in a few words, for its name tag. */
  status() {
    const p = this.patient && this.tank.entities.get(this.patient);
    if (!p || !p.data) return 'Resting at the cleaning station';
    const who = p.data.nickname || p.data.name;
    const near = Math.hypot(this.tx - this.x, this.ty - this.y) < p.u * 1.2;
    if (this.patient === this.houseCall) return near ? `House call: checking on ${who}` : `House call: on the way to ${who}`;
    return near ? `On rounds: examining ${who}` : `On rounds: heading to ${who}`;
  }

  /** Keys of creatures with an open diagnosis, worst first. */
  patients() {
    const out = [];
    for (const e of this.tank.entities.values()) {
      if (e.data && e.data.diag && !e.leaving) out.push(e);
    }
    out.sort((a, b) => (b.data.diagSev === 'bad') - (a.data.diagSev === 'bad'));
    return out.map(e => e.key);
  }

  station() {
    const t = this.tank;
    const s = t.stones && t.stones[0];
    const x = s ? s.x : t.W * 0.12;
    return { x: clamp(x + t.U * 1.6, t.U * 2, t.W - t.U * 2), y: t.floorY - t.U * 1.4 };
  }

  update(dt) {
    const t = this.tank;
    const U = t.U * 0.72;
    if (!this.placed && t.W) {
      const s = this.station();
      this.x = s.x; this.y = s.y; this.placed = true;
    }
    const sick = this.patients();
    if (this.houseCall && !t.entities.has(this.houseCall)) this.houseCall = null;
    if (this.patient && this.patient !== this.houseCall && !sick.includes(this.patient)) { this.patient = null; this.visit = 0; }
    if (this.patient && !t.entities.has(this.patient)) { this.patient = null; this.visit = 0; }
    if (!this.patient && sick.length) {
      this.queue = this.queue.filter(k => sick.includes(k));
      if (!this.queue.length) this.queue = sick.slice();
      this.patient = this.queue.shift();
      this.visit = VISIT;
    }

    let speed = SPEED * U;
    const p = this.patient && t.entities.get(this.patient);
    if (p) {
      // Hover just in front of the patient's face, bobbing in and out.
      const side = p.dir || 1;
      const reach = p.u * 1.25;
      const nib = Math.sin(t.t * 3.1) * p.u * 0.25;
      this.tx = p.x + side * (reach + nib);
      this.ty = p.y - p.u * 0.25 + Math.sin(t.t * 2.3) * p.u * 0.2;
      const d = Math.hypot(this.tx - this.x, this.ty - this.y);
      // Like fish at a real cleaning station, the patient holds still once the
      // doctor is close, so a quick swimmer doesn't turn the checkup into a chase.
      if (d < p.u * 3) p.pause = Math.max(p.pause || 0, 0.4);
      if (d < p.u * 1.2) {
        this.visit -= dt;
        speed = 1.4 * U;
        this.sparkle -= dt;
        if (this.sparkle <= 0 && !t.reduced) {
          this.sparkle = 0.45;
          t.effects.push({ kind: 'spark', x: this.x + this.dir * U * 0.7, y: this.y, vx: (Math.random() - 0.5) * 30, vy: -20 - Math.random() * 20, life: 0.8, color: '#e0f2fe', r: 1.6 });
        }
        if (this.visit <= 0) {
          if (this.patient === this.houseCall) this.houseCall = null;
          this.patient = null;
        }
      } else {
        // Out-swim the patient, however fast it's going.
        speed = Math.max(3.4 * U, Math.hypot(p.vx || 0, p.vy || 0) * 1.3);
      }
    } else {
      // Off duty: potter about the cleaning station.
      const s = this.station();
      this.wander -= dt;
      if (this.wander <= 0) {
        this.wander = 2 + Math.random() * 3;
        this.tx = s.x + (Math.random() - 0.5) * U * 5;
        this.ty = s.y - Math.random() * U * 2.5;
      }
      speed = 1.1 * U;
    }

    const dx = this.tx - this.x, dy = this.ty - this.y;
    const d = Math.hypot(dx, dy) || 1;
    const slow = Math.min(1, d / (U * 2));
    this.vx = lerp(this.vx, (dx / d) * speed * slow, Math.min(1, dt * 2.4));
    this.vy = lerp(this.vy, (dy / d) * speed * slow, Math.min(1, dt * 2.4));
    this.x += this.vx * dt;
    this.y += this.vy * dt;
    this.y = clamp(this.y, t.H * 0.06, t.floorY - U * 0.5);
    if (p && Math.hypot(this.tx - this.x, this.ty - this.y) < p.u * 1.4) this.dir = -(p.dir || 1); // face the patient
    else if (Math.abs(this.vx) > U * 0.1) this.dir = this.vx > 0 ? 1 : -1;
  }

  draw(ctx) {
    const t = this.tank;
    const u = t.U * 0.72;
    ctx.save();
    ctx.translate(this.x, this.y);
    ctx.scale(this.dir, 1);
    const tilt = clamp(Math.atan2(this.vy, Math.abs(this.vx) + 1) * 0.5, -0.4, 0.4);
    ctx.rotate(tilt);
    const wag = Math.sin(t.t * (this.patient ? 14 : 8)) * 0.35;

    // tail
    ctx.fillStyle = '#1e3a8a';
    ctx.save();
    ctx.translate(-u * 1.15, 0);
    ctx.rotate(wag);
    ctx.beginPath();
    ctx.moveTo(0, 0);
    ctx.lineTo(-u * 0.55, -u * 0.32);
    ctx.lineTo(-u * 0.45, 0);
    ctx.lineTo(-u * 0.55, u * 0.32);
    ctx.closePath();
    ctx.fill();
    ctx.restore();

    // long slim body: pale blue above, white below
    ctx.fillStyle = '#7dd3fc';
    ctx.beginPath();
    ctx.ellipse(0, 0, u * 1.25, u * 0.34, 0, 0, TAU);
    ctx.fill();
    ctx.fillStyle = 'rgba(255,255,255,.85)';
    ctx.beginPath();
    ctx.ellipse(u * 0.05, u * 0.14, u * 1.05, u * 0.17, 0, 0, Math.PI);
    ctx.fill();
    // the cleaner's black stripe, nose to tail, widening toward the tail
    ctx.fillStyle = '#0b1120';
    ctx.beginPath();
    ctx.moveTo(u * 1.2, -u * 0.02);
    ctx.quadraticCurveTo(0, -u * 0.06, -u * 1.25, -u * 0.13);
    ctx.lineTo(-u * 1.25, u * 0.11);
    ctx.quadraticCurveTo(0, u * 0.07, u * 1.2, u * 0.04);
    ctx.closePath();
    ctx.fill();
    // dorsal fin
    ctx.fillStyle = 'rgba(30,58,138,.8)';
    ctx.beginPath();
    ctx.moveTo(u * 0.5, -u * 0.3);
    ctx.quadraticCurveTo(-u * 0.2, -u * 0.62, -u * 0.95, -u * 0.24);
    ctx.closePath();
    ctx.fill();
    // eye
    ctx.fillStyle = '#fff';
    ctx.beginPath(); ctx.arc(u * 0.82, -u * 0.08, u * 0.11, 0, TAU); ctx.fill();
    ctx.fillStyle = '#0b1120';
    ctx.beginPath(); ctx.arc(u * 0.85, -u * 0.08, u * 0.06, 0, TAU); ctx.fill();
    // a tiny head mirror, so you can tell it's the doctor
    ctx.fillStyle = '#f8fafc';
    ctx.strokeStyle = '#94a3b8';
    ctx.lineWidth = 1;
    ctx.beginPath(); ctx.arc(u * 0.55, -u * 0.4, u * 0.13, 0, TAU); ctx.fill(); ctx.stroke();
    ctx.fillStyle = 'rgba(125,211,252,.9)';
    ctx.beginPath(); ctx.arc(u * 0.55, -u * 0.4, u * 0.05, 0, TAU); ctx.fill();
    ctx.restore();
  }
}

/** The doctor's name tag: always with name tags on, bigger with its status when hovered. */
export function drawDoctorLabel(ctx, doc, { labels, hovered }) {
  if (!doc.placed || !(labels || hovered)) return;
  const t = doc.tank;
  const u = t.U * 0.72;
  const text = 'Dr. Tidepool';
  ctx.save();
  ctx.font = `${hovered ? 600 : 500} ${hovered ? 13 : 11}px ui-sans-serif, system-ui, -apple-system, Segoe UI, sans-serif`;
  ctx.textAlign = 'center';
  ctx.textBaseline = 'top';
  const y = Math.min(doc.y + u * 0.7 + 4, t.H - 30);
  const w = ctx.measureText(text).width + 12;
  const cx = clamp(doc.x, w / 2 + 4, t.W - w / 2 - 4);
  ctx.globalAlpha = hovered ? 0.95 : 0.75;
  ctx.fillStyle = 'rgba(8,47,73,.7)';
  ctx.beginPath();
  ctx.roundRect ? ctx.roundRect(cx - w / 2, y, w, hovered ? 19 : 16, 8) : ctx.rect(cx - w / 2, y, w, hovered ? 19 : 16);
  ctx.fill();
  ctx.fillStyle = '#e0f2fe';
  ctx.fillText(text, cx, y + (hovered ? 3 : 2));
  if (hovered) {
    const sub = `${doc.status()} · click for the Clinic`;
    ctx.font = '500 10.5px ui-sans-serif, system-ui, sans-serif';
    const w2 = ctx.measureText(sub).width + 12;
    const cx2 = clamp(doc.x, w2 / 2 + 4, t.W - w2 / 2 - 4);
    ctx.fillStyle = 'rgba(8,47,73,.7)';
    ctx.beginPath();
    ctx.roundRect ? ctx.roundRect(cx2 - w2 / 2, y + 21, w2, 16, 8) : ctx.rect(cx2 - w2 / 2, y + 21, w2, 16);
    ctx.fill();
    ctx.fillStyle = '#bae6fd';
    ctx.fillText(sub, cx2, y + 23.5);
  }
  ctx.restore();
}

/** A small medical badge over a creature with an open diagnosis. */
export function drawDiagBadge(ctx, x, y, sev, t) {
  const r = 6.5;
  const pulse = sev === 'bad' ? 1 + Math.sin(t * 3) * 0.08 : 1;
  ctx.save();
  ctx.translate(x, y);
  ctx.scale(pulse, pulse);
  ctx.fillStyle = sev === 'bad' ? '#ef4444' : sev === 'warn' ? '#f59e0b' : '#38bdf8';
  ctx.strokeStyle = 'rgba(255,255,255,.9)';
  ctx.lineWidth = 1.5;
  ctx.beginPath(); ctx.arc(0, 0, r, 0, TAU); ctx.fill(); ctx.stroke();
  ctx.fillStyle = '#fff';
  ctx.fillRect(-1.3, -3.8, 2.6, 7.6);
  ctx.fillRect(-3.8, -1.3, 7.6, 2.6);
  ctx.restore();
}
