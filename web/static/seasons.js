// Seasonal scenery: a few days a year the reef dresses up.
//
//   winter     Dec 1–30    snowfall, a snow-dusted floor and a little lit tree
//   newyear    Dec 31–Jan 1 fireworks bursting near the surface
//   halloween  Oct 24–31   a glowing pumpkin on the sand
//   valentine  Feb 12–14   heart-shaped bubbles
//
// Dates follow the viewer's clock. `?season=<name>` (or `none`) previews one.

const TAU = Math.PI * 2;
const rand = (a, b) => a + Math.random() * (b - a);

export const SEASONS = ['winter', 'newyear', 'halloween', 'valentine'];

export function seasonFor(d = new Date()) {
  const m = d.getMonth() + 1, day = d.getDate();
  if ((m === 12 && day === 31) || (m === 1 && day === 1)) return 'newyear';
  if (m === 12) return 'winter';
  if (m === 10 && day >= 24) return 'halloween';
  if (m === 2 && day >= 12 && day <= 14) return 'valentine';
  return null;
}

export const SEASON_TEXT = {
  winter: 'Winter: it is snowing in the reef.',
  newyear: 'Happy New Year from the reef.',
  halloween: 'Something is glowing on the sand.',
  valentine: 'The bubbles are feeling sentimental.',
};

export class Seasonal {
  constructor(tank) {
    this.tank = tank;
    this.name = null;
    this.flakes = [];
    this.sparks = [];
    this.hearts = [];
    this.nextBurst = 1;
    this.nextHeart = 0.5;
  }

  set(name) {
    if (name === this.name) return;
    this.name = SEASONS.includes(name) ? name : null;
    this.flakes = []; this.sparks = []; this.hearts = [];
  }

  update(dt) {
    const { W, H, floorY, reduced } = this.tank;
    if (!this.name || !W) return;
    if (this.name === 'winter') {
      const want = reduced ? 30 : Math.round(W / 14);
      while (this.flakes.length < want) {
        this.flakes.push({ x: rand(0, W), y: this.flakes.length < want / 2 ? rand(0, floorY) : rand(-40, 0), r: rand(1, 2.8), s: rand(10, 26), p: rand(0, TAU) });
      }
      for (const f of this.flakes) {
        f.y += f.s * dt * (reduced ? 0.4 : 1);
        f.x += Math.sin(this.tank.t * 0.8 + f.p) * 10 * dt;
        if (f.y > floorY + 4) { f.y = rand(-30, 0); f.x = rand(0, W); }
      }
    }
    if (this.name === 'newyear' && !reduced) {
      this.nextBurst -= dt;
      if (this.nextBurst <= 0) {
        this.nextBurst = rand(1.2, 3.2);
        const x = rand(W * 0.1, W * 0.9), y = rand(H * 0.08, H * 0.32);
        const hue = rand(0, 360);
        const n = 36;
        for (let i = 0; i < n; i++) {
          const a = (i / n) * TAU + rand(-0.05, 0.05), v = rand(40, 95);
          this.sparks.push({ x, y, vx: Math.cos(a) * v, vy: Math.sin(a) * v, life: rand(1.2, 1.9), max: 1.9, hue: hue + rand(-25, 25) });
        }
      }
      for (const s of this.sparks) {
        s.life -= dt;
        s.vx *= 1 - 1.6 * dt; s.vy = s.vy * (1 - 1.6 * dt) + 22 * dt; // water drag, slow sink
        s.x += s.vx * dt; s.y += s.vy * dt;
      }
      this.sparks = this.sparks.filter(s => s.life > 0);
    }
    if (this.name === 'valentine') {
      this.nextHeart -= dt;
      if (this.nextHeart <= 0) {
        this.nextHeart = rand(0.6, 1.8);
        this.hearts.push({ x: rand(W * 0.05, W * 0.95), y: floorY, r: rand(4, 9), p: rand(0, TAU) });
      }
      for (const h of this.hearts) {
        h.y -= (18 + h.r * 3) * dt;
        h.x += Math.sin(this.tank.t * 1.5 + h.p) * 12 * dt;
      }
      this.hearts = this.hearts.filter(h => h.y > -20);
    }
  }

  // Behind the creatures: things that sit on the sand.
  drawBack(ctx) {
    if (!this.name) return;
    const { W, floorY } = this.tank;
    if (this.name === 'winter') {
      this.drawSnowFloor(ctx);
      this.drawTree(ctx, W * 0.82, floorY + 4);
    }
    if (this.name === 'halloween') this.drawPumpkin(ctx, W * 0.8, floorY + 4);
  }

  // In front of the creatures: things in the water.
  drawFront(ctx) {
    if (!this.name) return;
    if (this.name === 'winter') {
      ctx.fillStyle = 'rgba(255,255,255,0.8)';
      for (const f of this.flakes) { ctx.beginPath(); ctx.arc(f.x, f.y, f.r, 0, TAU); ctx.fill(); }
    }
    if (this.name === 'newyear') {
      ctx.save();
      ctx.globalCompositeOperation = 'lighter';
      for (const s of this.sparks) {
        const a = Math.max(0, s.life / s.max);
        ctx.fillStyle = `hsla(${s.hue},95%,65%,${a})`;
        ctx.beginPath(); ctx.arc(s.x, s.y, 1.4 + a * 1.4, 0, TAU); ctx.fill();
      }
      ctx.restore();
    }
    if (this.name === 'valentine') {
      for (const h of this.hearts) drawHeart(ctx, h.x, h.y, h.r, 'rgba(255,120,160,0.55)', 'rgba(255,220,230,0.7)');
    }
  }

  drawSnowFloor(ctx) {
    const { W, floorY } = this.tank;
    ctx.fillStyle = 'rgba(245,250,255,0.55)';
    ctx.beginPath();
    ctx.moveTo(0, floorY + 12);
    for (let x = 0; x <= W + 10; x += 10) {
      ctx.lineTo(x, floorY - 2 + Math.sin(x * 0.01) * 5 + Math.sin(x * 0.033 + 1) * 3 + Math.sin(x * 0.11) * 1.5);
    }
    ctx.lineTo(W, floorY + 12);
    ctx.closePath();
    ctx.fill();
  }

  drawTree(ctx, x, y) {
    const u = this.tank.U || 18;
    const h = u * 5.2, w = u * 3;
    ctx.fillStyle = '#5b3a22';
    ctx.fillRect(x - u * 0.25, y - u * 0.7, u * 0.5, u * 0.7);
    for (let i = 0; i < 3; i++) {
      const by = y - u * 0.5 - i * h * 0.26, ww = w * (1 - i * 0.24);
      ctx.fillStyle = i % 2 ? '#1f7a4a' : '#22894f';
      ctx.beginPath();
      ctx.moveTo(x - ww / 2, by); ctx.lineTo(x + ww / 2, by); ctx.lineTo(x, by - h * 0.42);
      ctx.closePath(); ctx.fill();
      ctx.fillStyle = 'rgba(255,255,255,0.75)'; // snow on each tier
      ctx.beginPath();
      ctx.moveTo(x - ww * 0.18, by - h * 0.3); ctx.lineTo(x, by - h * 0.42); ctx.lineTo(x + ww * 0.18, by - h * 0.3);
      ctx.quadraticCurveTo(x, by - h * 0.26, x - ww * 0.18, by - h * 0.3);
      ctx.fill();
    }
    const colors = ['#ff5a5a', '#ffd84a', '#5ad1ff', '#b98cff'];
    for (let i = 0; i < 11; i++) {
      const k = (i * 0.618) % 1, tier = i % 3;
      const by = y - u * 0.5 - tier * h * 0.26 - h * 0.08 * k;
      const ww = w * (1 - tier * 0.24) * (0.75 - k * 0.5);
      const lx = x + (i % 2 ? 1 : -1) * ww * 0.35 * k + (k - 0.5) * ww * 0.3;
      const on = this.tank.reduced || Math.sin(this.tank.t * 2.2 + i * 1.7) > -0.3;
      ctx.fillStyle = on ? colors[i % colors.length] : 'rgba(80,80,80,0.6)';
      ctx.beginPath(); ctx.arc(lx, by, u * 0.13, 0, TAU); ctx.fill();
    }
    // star
    ctx.fillStyle = '#ffe066';
    star(ctx, x, y - u * 0.5 - h * 0.52 - u * 0.3, u * 0.45);
  }

  drawPumpkin(ctx, x, y) {
    const u = this.tank.U || 18;
    const r = u * 1.4;
    const flicker = this.tank.reduced ? 0.8 : 0.7 + Math.sin(this.tank.t * 9) * 0.08 + Math.sin(this.tank.t * 23) * 0.06;
    const glow = ctx.createRadialGradient(x, y - r * 0.8, 0, x, y - r * 0.8, r * 3.2);
    glow.addColorStop(0, `rgba(255,150,40,${0.28 * flicker})`);
    glow.addColorStop(1, 'rgba(255,150,40,0)');
    ctx.fillStyle = glow;
    ctx.fillRect(x - r * 3.2, y - r * 4, r * 6.4, r * 6.4);
    for (const [dx, w, c] of [[-0.55, 0.6, '#d9661a'], [0.55, 0.6, '#d9661a'], [0, 0.7, '#ef7d22']]) {
      ctx.fillStyle = c;
      ctx.beginPath(); ctx.ellipse(x + dx * r, y - r * 0.8, r * w, r * 0.8, 0, 0, TAU); ctx.fill();
    }
    ctx.fillStyle = '#4d6b2a';
    ctx.fillRect(x - r * 0.08, y - r * 1.85, r * 0.16, r * 0.35);
    ctx.fillStyle = `rgba(255,220,90,${flicker})`;
    tri(ctx, x - r * 0.38, y - r * 1.0, r * 0.18);
    tri(ctx, x + r * 0.38, y - r * 1.0, r * 0.18);
    ctx.beginPath();
    ctx.moveTo(x - r * 0.55, y - r * 0.55);
    for (let i = 0; i <= 6; i++) ctx.lineTo(x - r * 0.55 + i * r * 0.183, y - r * (i % 2 ? 0.42 : 0.55));
    ctx.quadraticCurveTo(x, y - r * 0.1, x - r * 0.55, y - r * 0.55);
    ctx.fill();
  }
}

function drawHeart(ctx, x, y, r, fill, stroke) {
  ctx.beginPath();
  ctx.moveTo(x, y + r * 0.9);
  ctx.bezierCurveTo(x - r * 1.6, y - r * 0.2, x - r * 0.7, y - r * 1.4, x, y - r * 0.5);
  ctx.bezierCurveTo(x + r * 0.7, y - r * 1.4, x + r * 1.6, y - r * 0.2, x, y + r * 0.9);
  ctx.fillStyle = fill; ctx.fill();
  ctx.strokeStyle = stroke; ctx.lineWidth = 1; ctx.stroke();
}

function star(ctx, x, y, r) {
  ctx.beginPath();
  for (let i = 0; i < 10; i++) {
    const a = -Math.PI / 2 + (i * Math.PI) / 5, rr = i % 2 ? r * 0.45 : r;
    ctx.lineTo(x + Math.cos(a) * rr, y + Math.sin(a) * rr);
  }
  ctx.closePath(); ctx.fill();
}

function tri(ctx, x, y, s) {
  ctx.beginPath(); ctx.moveTo(x - s, y + s * 0.6); ctx.lineTo(x + s, y + s * 0.6); ctx.lineTo(x, y - s * 0.7); ctx.closePath(); ctx.fill();
}
