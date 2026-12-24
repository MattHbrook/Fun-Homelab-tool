// decor.js — Home Assistant entities as reef scenery on the sand.
//
//   anemone  a light: glows in the light's colour when on, curls up when off
//   clam     a door, window, cover or lock: open or shut
//   hermit   a person: a hermit crab when home, an empty shell when away
//   water    a temperature sensor: a tube coral, and a faint tint to the water
//   glass    anything else: sea glass that glows when "on"

const TAU = Math.PI * 2;

function hash(s) {
  let h = 2166136261;
  for (let i = 0; i < s.length; i++) { h ^= s.charCodeAt(i); h = Math.imul(h, 16777619); }
  return h >>> 0;
}

export class Decor {
  constructor(tank) {
    this.tank = tank;
    this.items = [];
    this.hovered = null;
    this.layoutKey = '';
  }

  set(list) {
    const prev = new Map(this.items.map(i => [i.entity, i]));
    this.items = (list || []).map(d => {
      const p = prev.get(d.entity);
      return { ...d, open: p ? p.open : (d.active ? 1 : 0), x: p?.x, y: p?.y };
    });
    this.layoutKey = '';
  }

  // Spread items along the floor at stable, hash-based spots.
  layout() {
    const { W, floorY } = this.tank;
    const key = `${W}|${floorY}|${this.items.map(i => i.entity).join(',')}`;
    if (key === this.layoutKey) return;
    this.layoutKey = key;
    const sorted = [...this.items].sort((a, b) => hash(a.entity) % 1000 - hash(b.entity) % 1000);
    const n = sorted.length;
    sorted.forEach((it, i) => {
      const h = hash(it.entity);
      const slot = (i + 0.5) / n;
      const jitter = ((h % 100) / 100 - 0.5) * (0.6 / Math.max(n, 1));
      it.x = W * (0.05 + 0.9 * Math.min(0.999, Math.max(0, slot + jitter)));
      it.y = floorY + 4 + (h >> 8) % 3 * 5;
    });
  }

  update(dt) {
    for (const it of this.items) {
      const target = it.active ? 1 : 0;
      it.open += (target - it.open) * Math.min(1, dt * 2.5);
    }
  }

  size() { return (this.tank.U || 18) * 0.9; }

  hit(x, y) {
    const s = this.size();
    let best = null, bestD = Infinity;
    for (const it of this.items) {
      if (it.x == null) continue;
      const d = Math.hypot(it.x - x, it.y - s * 0.8 - y);
      if (d < s * 1.6 && d < bestD) { best = it; bestD = d; }
    }
    return best;
  }

  // A faint warm or cool tint from the first temperature sensor.
  drawTint(ctx) {
    const w = this.items.find(i => i.kind === 'water' && i.active);
    if (!w) return;
    const t = w.value;
    const a = Math.min(0.1, Math.abs(t - 22) / 50);
    if (a < 0.01) return;
    ctx.fillStyle = t < 22 ? `rgba(90,150,255,${a})` : `rgba(255,140,60,${a})`;
    ctx.fillRect(0, 0, this.tank.W, this.tank.H);
  }

  draw(ctx) {
    if (!this.items.length) return;
    this.layout();
    const s = this.size();
    const t = this.tank.t;
    const calm = this.tank.reduced ? 0.3 : 1;
    for (const it of this.items) {
      ctx.save();
      ctx.translate(it.x, it.y);
      switch (it.kind) {
        case 'anemone': drawAnemone(ctx, s, it, t, calm); break;
        case 'clam': drawClam(ctx, s, it); break;
        case 'hermit': drawHermit(ctx, s, it, t, calm); break;
        case 'water': drawTube(ctx, s, it, t, calm); break;
        default: drawGlass(ctx, s, it, t); break;
      }
      ctx.restore();
    }
  }

  drawLabel(ctx) {
    const it = this.items.find(i => i.entity === this.hovered);
    if (!it) return;
    const s = this.size();
    const text = `${it.name} · ${it.state}`;
    ctx.font = '600 12px system-ui, sans-serif';
    const w = ctx.measureText(text).width + 14;
    const x = Math.max(4, Math.min(this.tank.W - w - 4, it.x - w / 2));
    const y = it.y - s * 2.6;
    ctx.fillStyle = 'rgba(5,20,35,0.78)';
    ctx.beginPath(); ctx.roundRect(x, y - 15, w, 21, 8); ctx.fill();
    ctx.fillStyle = '#e6f4f1';
    ctx.fillText(text, x + 7, y);
  }
}

function drawAnemone(ctx, s, it, t, calm) {
  const on = it.open;
  const c = it.color || [255, 200, 120];
  const col = (a, k = 1) => `rgba(${Math.round(c[0] * k)},${Math.round(c[1] * k)},${Math.round(c[2] * k)},${a})`;
  if (on > 0.05) {
    const g = ctx.createRadialGradient(0, -s, 0, 0, -s, s * 3.2);
    g.addColorStop(0, col(0.35 * on));
    g.addColorStop(1, col(0));
    ctx.fillStyle = g;
    ctx.fillRect(-s * 3.2, -s * 4.2, s * 6.4, s * 6.4);
  }
  // stalk
  ctx.fillStyle = on > 0.5 ? col(0.9, 0.55) : 'rgba(110,80,105,0.9)';
  ctx.beginPath(); ctx.ellipse(0, -s * 0.35, s * 0.55, s * 0.45, 0, 0, TAU); ctx.fill();
  // tentacles
  const n = 9, len = s * (0.7 + 1.1 * on);
  ctx.lineCap = 'round';
  ctx.lineWidth = Math.max(2, s * 0.16);
  for (let i = 0; i < n; i++) {
    const a = -Math.PI / 2 + (i - (n - 1) / 2) * 0.28;
    const sway = Math.sin(t * 1.3 + i * 0.7) * 0.25 * calm;
    const ex = Math.cos(a + sway) * len, ey = Math.sin(a + sway) * len - s * 0.6;
    ctx.strokeStyle = on > 0.5 ? col(0.95) : 'rgba(160,120,150,0.85)';
    ctx.beginPath();
    ctx.moveTo(0, -s * 0.6);
    ctx.quadraticCurveTo(ex * 0.4 + sway * s, ey * 0.6, ex, ey);
    ctx.stroke();
    ctx.fillStyle = on > 0.5 ? col(1, 1.0) : 'rgba(200,170,190,0.9)';
    ctx.beginPath(); ctx.arc(ex, ey, ctx.lineWidth * 0.75, 0, TAU); ctx.fill();
  }
}

function drawClam(ctx, s, it) {
  const open = it.open;
  const w = s * 1.25, h = s * 0.6;
  // bottom shell
  ctx.fillStyle = '#b8a3c9';
  ctx.beginPath(); ctx.ellipse(0, 0, w, h, 0, 0, Math.PI); ctx.fill();
  ctx.fillStyle = '#8f7aa3';
  ctx.beginPath(); ctx.ellipse(0, 0, w, h * 0.35, 0, Math.PI, TAU); ctx.fill();
  // pearl
  if (open > 0.2) {
    const pg = ctx.createRadialGradient(-s * 0.1, -s * 0.18, 0, 0, -s * 0.1, s * 0.32);
    pg.addColorStop(0, '#ffffff'); pg.addColorStop(1, '#d9d4e8');
    ctx.fillStyle = pg;
    ctx.globalAlpha = Math.min(1, open * 1.3);
    ctx.beginPath(); ctx.arc(0, -s * 0.15, s * 0.28, 0, TAU); ctx.fill();
    ctx.globalAlpha = 1;
  }
  // top shell, hinged at the back
  ctx.save();
  ctx.translate(w * 0.92, 0);
  ctx.rotate(open * 0.85);
  ctx.translate(-w * 0.92, 0);
  ctx.fillStyle = '#cdb8de';
  ctx.beginPath(); ctx.ellipse(0, 0, w, h * 1.1, 0, Math.PI, TAU); ctx.fill();
  ctx.strokeStyle = 'rgba(110,90,130,0.6)';
  ctx.lineWidth = 1;
  for (let i = -3; i <= 3; i++) {
    ctx.beginPath(); ctx.moveTo(i * w * 0.25, -h * 1.05 * Math.cos((i / 4) * Math.PI / 2)); ctx.lineTo(i * w * 0.08, -1); ctx.stroke();
  }
  ctx.restore();
}

function drawHermit(ctx, s, it, t, calm) {
  const home = it.open;
  // shell
  ctx.fillStyle = home > 0.5 ? '#e0a96d' : '#a89a8a';
  ctx.beginPath(); ctx.ellipse(s * 0.15, -s * 0.6, s * 0.75, s * 0.65, -0.3, 0, TAU); ctx.fill();
  ctx.strokeStyle = 'rgba(90,60,30,0.55)';
  ctx.lineWidth = Math.max(1.5, s * 0.08);
  ctx.beginPath();
  for (let k = 0; k < 2.6 * Math.PI; k += 0.2) {
    const r = s * 0.55 * (1 - k / (3 * Math.PI));
    const x = s * 0.18 + Math.cos(k) * r, y = -s * 0.62 + Math.sin(k) * r * 0.85;
    k === 0 ? ctx.moveTo(x, y) : ctx.lineTo(x, y);
  }
  ctx.stroke();
  if (home < 0.05) return;
  // crab peeking out the front
  ctx.globalAlpha = home;
  const wig = Math.sin(t * 3) * s * 0.06 * calm;
  ctx.fillStyle = '#ef6f5e';
  ctx.beginPath(); ctx.ellipse(-s * 0.6, -s * 0.3, s * 0.35, s * 0.26, 0, 0, TAU); ctx.fill();
  ctx.strokeStyle = '#d45a4a';
  ctx.lineWidth = Math.max(1.5, s * 0.1);
  for (let i = 0; i < 3; i++) {
    ctx.beginPath(); ctx.moveTo(-s * 0.6, -s * 0.2); ctx.lineTo(-s * (0.9 + i * 0.12), s * 0.02 + wig * (i % 2 ? 1 : -1)); ctx.stroke();
  }
  // claw
  ctx.fillStyle = '#ef6f5e';
  ctx.beginPath(); ctx.arc(-s * 1.0, -s * 0.42 + wig, s * 0.17, 0, TAU); ctx.fill();
  // eyes on stalks
  for (const dx of [-0.68, -0.5]) {
    ctx.beginPath(); ctx.moveTo(s * dx, -s * 0.5); ctx.lineTo(s * dx, -s * 0.85); ctx.stroke();
    ctx.fillStyle = '#111';
    ctx.beginPath(); ctx.arc(s * dx, -s * 0.88, s * 0.08, 0, TAU); ctx.fill();
  }
  ctx.globalAlpha = 1;
}

function drawTube(ctx, s, it, t, calm) {
  const v = it.value ?? 22;
  const k = Math.max(0, Math.min(1, (v - 14) / 16)); // 14 °C blue → 30 °C orange
  const r = Math.round(90 + 165 * k), g = Math.round(160 - 30 * k), b = Math.round(255 - 195 * k);
  for (let i = 0; i < 4; i++) {
    const x = (i - 1.5) * s * 0.38, h = s * (1.1 + (i % 3) * 0.45);
    const sway = Math.sin(t * 0.8 + i) * s * 0.06 * calm;
    ctx.fillStyle = `rgba(${r},${g},${b},0.9)`;
    ctx.beginPath(); ctx.roundRect(x - s * 0.13 + sway, -h, s * 0.26, h, s * 0.12); ctx.fill();
    ctx.fillStyle = `rgba(${Math.round(r * 0.6)},${Math.round(g * 0.6)},${Math.round(b * 0.6)},0.9)`;
    ctx.beginPath(); ctx.ellipse(x + sway, -h, s * 0.13, s * 0.06, 0, 0, TAU); ctx.fill();
  }
}

function drawGlass(ctx, s, it, t) {
  const on = it.open;
  if (on > 0.05) {
    const g = ctx.createRadialGradient(0, -s * 0.3, 0, 0, -s * 0.3, s * 1.8);
    g.addColorStop(0, `rgba(94,234,212,${0.35 * on * (0.8 + 0.2 * Math.sin(t * 2))})`);
    g.addColorStop(1, 'rgba(94,234,212,0)');
    ctx.fillStyle = g;
    ctx.fillRect(-s * 1.8, -s * 2.1, s * 3.6, s * 3.6);
  }
  ctx.fillStyle = on > 0.5 ? 'rgba(120,240,220,0.85)' : 'rgba(110,150,150,0.7)';
  ctx.beginPath();
  ctx.moveTo(-s * 0.5, 0); ctx.lineTo(-s * 0.35, -s * 0.55); ctx.lineTo(s * 0.2, -s * 0.65);
  ctx.lineTo(s * 0.55, -s * 0.2); ctx.lineTo(s * 0.4, 0); ctx.closePath(); ctx.fill();
  ctx.fillStyle = 'rgba(255,255,255,0.35)';
  ctx.beginPath(); ctx.ellipse(-s * 0.1, -s * 0.42, s * 0.16, s * 0.07, -0.4, 0, TAU); ctx.fill();
}
