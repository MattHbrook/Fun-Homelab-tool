// creatures.js — procedural drawings of every Tidepool species.
//
// Every draw function paints a creature centred on (0,0), facing right, in a
// unit where `u` pixels ≈ half a normal fish body length. The caller handles
// position, facing (scale(-1,1)) and tilt.

const TAU = Math.PI * 2;

/** Body palette for a creature given its hue and condition. */
export function palette(hue, cond, night) {
  let s = 72, l = 56, a = 1;
  let h = hue;
  switch (cond) {
    case 'sick': h = mixHue(hue, 85, 0.65); s = 38; l = 46; break;
    case 'sleeping': s = 22; l = 52; break;
    case 'ghost': h = 200; s = 35; l = 88; a = 0.42; break;
    case 'frozen': h = 195; s = 55; l = 80; break;
    case 'frantic': h = mixHue(hue, 2, 0.45); s = 85; l = 55; break;
  }
  if (night && cond !== 'ghost') l = Math.max(30, l - 8);
  return {
    main: `hsla(${h},${s}%,${l}%,${a})`,
    light: `hsla(${h},${s}%,${Math.min(92, l + 22)}%,${a})`,
    dark: `hsla(${h},${s}%,${Math.max(14, l - 22)}%,${a})`,
    fin: `hsla(${(h + 18) % 360},${s}%,${Math.min(90, l + 10)}%,${a * 0.85})`,
    accent: `hsla(${(h + 180) % 360},${Math.min(90, s + 10)}%,${Math.min(85, l + 12)}%,${a})`,
    stripe: `hsla(${h},${s}%,${Math.max(10, l - 30)}%,${a * 0.55})`,
    alpha: a,
    h, s, l,
  };
}

function mixHue(a, b, t) {
  let d = ((b - a + 540) % 360) - 180;
  return (a + d * t + 360) % 360;
}

function bodyGradient(ctx, p, r) {
  const g = ctx.createLinearGradient(0, -r, 0, r);
  g.addColorStop(0, p.dark);
  g.addColorStop(0.45, p.main);
  g.addColorStop(1, p.light);
  return g;
}

/** Eyes: open, closed (sleeping), X (ghost) or droopy (sick). */
function eye(ctx, x, y, r, cond, t) {
  ctx.save();
  if (cond === 'sleeping') {
    ctx.strokeStyle = 'rgba(20,30,40,.8)';
    ctx.lineWidth = Math.max(1, r * 0.35);
    ctx.beginPath();
    ctx.arc(x, y - r * 0.2, r * 0.8, 0.15 * Math.PI, 0.85 * Math.PI);
    ctx.stroke();
  } else if (cond === 'ghost') {
    ctx.strokeStyle = 'rgba(40,60,80,.7)';
    ctx.lineWidth = Math.max(1, r * 0.35);
    const k = r * 0.7;
    ctx.beginPath();
    ctx.moveTo(x - k, y - k); ctx.lineTo(x + k, y + k);
    ctx.moveTo(x + k, y - k); ctx.lineTo(x - k, y + k);
    ctx.stroke();
  } else {
    ctx.fillStyle = '#fff';
    ctx.beginPath(); ctx.arc(x, y, r, 0, TAU); ctx.fill();
    ctx.fillStyle = '#0b1420';
    const look = cond === 'sick' ? r * 0.3 : r * 0.15;
    ctx.beginPath(); ctx.arc(x + r * 0.2, y + look, r * 0.58, 0, TAU); ctx.fill();
    ctx.fillStyle = 'rgba(255,255,255,.9)';
    ctx.beginPath(); ctx.arc(x + r * 0.42, y - r * 0.25 + look * 0.5, r * 0.2, 0, TAU); ctx.fill();
    if (cond === 'sick') { // droopy lid
      ctx.fillStyle = 'rgba(70,110,60,.85)';
      ctx.beginPath(); ctx.arc(x, y, r * 1.02, Math.PI * 1.05, Math.PI * 1.95); ctx.fill();
    }
  }
  ctx.restore();
}

function patternClip(ctx, p, pattern, w, h, t) {
  ctx.save();
  ctx.clip();
  if (pattern === 0) { // stripes
    ctx.fillStyle = p.stripe;
    for (let i = -1; i <= 1; i++) {
      ctx.beginPath();
      ctx.ellipse(i * w * 0.42, 0, w * 0.09, h * 1.2, 0, 0, TAU);
      ctx.fill();
    }
  } else if (pattern === 1) { // spots
    ctx.fillStyle = p.light;
    const spots = [[-0.35, -0.3, 0.12], [0.05, -0.45, 0.09], [0.25, 0.1, 0.1], [-0.15, 0.25, 0.08], [-0.55, 0.05, 0.07]];
    for (const [sx, sy, sr] of spots) {
      ctx.beginPath(); ctx.arc(sx * w, sy * h, sr * w, 0, TAU); ctx.fill();
    }
  } else if (pattern === 2) { // shimmering belly band
    ctx.fillStyle = 'rgba(255,255,255,.22)';
    ctx.beginPath();
    ctx.ellipse(0, h * 0.45, w * 1.1, h * 0.38, 0, 0, TAU);
    ctx.fill();
    ctx.fillStyle = `rgba(255,255,255,${0.12 + 0.08 * Math.sin(t * 2)})`;
    ctx.beginPath();
    ctx.ellipse(w * 0.1, -h * 0.35, w * 0.55, h * 0.12, -0.15, 0, TAU);
    ctx.fill();
  } else { // racing stripe
    ctx.fillStyle = p.accent;
    ctx.globalAlpha *= 0.55;
    ctx.fillRect(-w * 1.2, -h * 0.12, w * 2.4, h * 0.2);
  }
  ctx.restore();
}

function drawFish(ctx, u, p, o) {
  const w = u * 1.05, h = u * 0.6;
  const wag = Math.sin(o.t * o.wagSpeed) * 0.35;
  // tail
  ctx.save();
  ctx.translate(-w * 0.9, 0);
  ctx.rotate(wag);
  ctx.fillStyle = p.fin;
  ctx.beginPath();
  ctx.moveTo(0, 0);
  ctx.quadraticCurveTo(-u * 0.5, -u * 0.55, -u * 0.62, -u * 0.5);
  ctx.quadraticCurveTo(-u * 0.42, 0, -u * 0.62, u * 0.5);
  ctx.quadraticCurveTo(-u * 0.5, u * 0.55, 0, 0);
  ctx.fill();
  ctx.restore();
  // dorsal fin
  ctx.fillStyle = p.fin;
  ctx.beginPath();
  ctx.moveTo(-w * 0.35, -h * 0.85);
  ctx.quadraticCurveTo(0, -h * 1.65 - Math.sin(o.t * 3) * u * 0.05, w * 0.3, -h * 0.85);
  ctx.fill();
  // body
  ctx.beginPath();
  ctx.ellipse(0, 0, w, h, 0, 0, TAU);
  ctx.fillStyle = bodyGradient(ctx, p, h);
  ctx.fill();
  ctx.beginPath();
  ctx.ellipse(0, 0, w, h, 0, 0, TAU);
  patternClip(ctx, p, o.pattern, w, h, o.t);
  // pectoral fin
  ctx.save();
  ctx.translate(w * 0.05, h * 0.3);
  ctx.rotate(0.5 + Math.sin(o.t * o.wagSpeed * 0.8) * 0.3);
  ctx.fillStyle = p.fin;
  ctx.beginPath();
  ctx.ellipse(-u * 0.15, 0, u * 0.22, u * 0.09, 0, 0, TAU);
  ctx.fill();
  ctx.restore();
  // gill line + mouth
  ctx.strokeStyle = p.dark;
  ctx.lineWidth = Math.max(1, u * 0.04);
  ctx.beginPath(); ctx.arc(w * 0.38, 0, h * 0.6, -0.9, 0.9); ctx.stroke();
  ctx.beginPath(); ctx.arc(w * 0.93, h * 0.12, u * 0.08, 0.2, 1.4); ctx.stroke();
  eye(ctx, w * 0.6, -h * 0.22, u * 0.14, o.cond, o.t);
}

function drawAngelfish(ctx, u, p, o) {
  const w = u * 0.8, h = u * 0.85;
  const wag = Math.sin(o.t * o.wagSpeed) * 0.25;
  ctx.fillStyle = p.fin;
  // long trailing fins
  const trail = Math.sin(o.t * 2) * u * 0.12;
  ctx.beginPath();
  ctx.moveTo(-w * 0.1, -h * 0.7);
  ctx.quadraticCurveTo(-w * 0.6, -h * 1.9, -w * 1.25 + trail, -h * 1.75);
  ctx.quadraticCurveTo(-w * 0.8, -h * 0.9, -w * 0.5, -h * 0.25);
  ctx.closePath();
  ctx.fill();
  ctx.beginPath();
  ctx.moveTo(-w * 0.1, h * 0.7);
  ctx.quadraticCurveTo(-w * 0.6, h * 1.9, -w * 1.25 - trail, h * 1.75);
  ctx.quadraticCurveTo(-w * 0.8, h * 0.9, -w * 0.5, h * 0.25);
  ctx.closePath();
  ctx.fill();
  // tail
  ctx.save();
  ctx.translate(-w * 0.75, 0);
  ctx.rotate(wag);
  ctx.beginPath();
  ctx.moveTo(0, 0);
  ctx.lineTo(-u * 0.45, -u * 0.32);
  ctx.quadraticCurveTo(-u * 0.35, 0, -u * 0.45, u * 0.32);
  ctx.closePath();
  ctx.fill();
  ctx.restore();
  // diamond body
  const body = () => {
    ctx.beginPath();
    ctx.moveTo(w, 0);
    ctx.quadraticCurveTo(w * 0.4, -h * 1.05, -w * 0.15, -h * 0.85);
    ctx.quadraticCurveTo(-w * 0.95, -h * 0.25, -w * 0.8, 0);
    ctx.quadraticCurveTo(-w * 0.95, h * 0.25, -w * 0.15, h * 0.85);
    ctx.quadraticCurveTo(w * 0.4, h * 1.05, w, 0);
    ctx.closePath();
  };
  body();
  ctx.fillStyle = bodyGradient(ctx, p, h);
  ctx.fill();
  body();
  patternClip(ctx, p, o.pattern === 3 ? 0 : o.pattern, w, h, o.t);
  eye(ctx, w * 0.5, -h * 0.15, u * 0.13, o.cond, o.t);
  ctx.strokeStyle = p.dark;
  ctx.lineWidth = Math.max(1, u * 0.035);
  ctx.beginPath(); ctx.arc(w * 0.88, h * 0.1, u * 0.06, 0.2, 1.4); ctx.stroke();
}

function drawPuffer(ctx, u, p, o) {
  const puff = o.puff || 0; // 0..1
  const r = u * (0.62 + puff * 0.28);
  const wag = Math.sin(o.t * o.wagSpeed) * 0.4;
  // tail
  ctx.save();
  ctx.translate(-r * 0.95, 0);
  ctx.rotate(wag);
  ctx.fillStyle = p.fin;
  ctx.beginPath();
  ctx.moveTo(0, 0);
  ctx.lineTo(-u * 0.38, -u * 0.25);
  ctx.lineTo(-u * 0.38, u * 0.25);
  ctx.closePath();
  ctx.fill();
  ctx.restore();
  // spikes
  ctx.strokeStyle = p.dark;
  ctx.lineWidth = Math.max(1, u * 0.05);
  const n = 14;
  for (let i = 0; i < n; i++) {
    const a = (i / n) * TAU;
    const len = u * (0.1 + puff * 0.14);
    ctx.beginPath();
    ctx.moveTo(Math.cos(a) * r * 0.95, Math.sin(a) * r * 0.95);
    ctx.lineTo(Math.cos(a) * (r + len), Math.sin(a) * (r + len));
    ctx.stroke();
  }
  ctx.beginPath();
  ctx.arc(0, 0, r, 0, TAU);
  const g = ctx.createRadialGradient(-r * 0.3, -r * 0.4, r * 0.1, 0, 0, r);
  g.addColorStop(0, p.light);
  g.addColorStop(1, p.main);
  ctx.fillStyle = g;
  ctx.fill();
  // belly
  ctx.fillStyle = 'rgba(255,255,240,.35)';
  ctx.beginPath();
  ctx.ellipse(0, r * 0.45, r * 0.75, r * 0.4, 0, 0, Math.PI);
  ctx.fill();
  // spots
  ctx.fillStyle = p.stripe;
  for (const [sx, sy] of [[-0.3, -0.45], [0.1, -0.6], [-0.55, -0.1], [0.25, -0.25]]) {
    ctx.beginPath(); ctx.arc(sx * r, sy * r, r * 0.09, 0, TAU); ctx.fill();
  }
  // fin
  ctx.fillStyle = p.fin;
  ctx.beginPath();
  ctx.ellipse(r * 0.05, r * 0.2, u * 0.16, u * 0.08, 0.6 + Math.sin(o.t * 6) * 0.4, 0, TAU);
  ctx.fill();
  eye(ctx, r * 0.45, -r * 0.25, u * 0.16, o.cond, o.t);
  // little "o" mouth
  ctx.strokeStyle = p.dark;
  ctx.lineWidth = Math.max(1, u * 0.04);
  ctx.beginPath(); ctx.arc(r * 0.92, r * 0.12, u * 0.05, 0, TAU); ctx.stroke();
}

function drawCrab(ctx, u, p, o) {
  const w = u * 0.85, h = u * 0.5;
  const walk = o.moving ? o.t * 10 : 0;
  // legs
  ctx.strokeStyle = p.dark;
  ctx.lineWidth = Math.max(1.2, u * 0.08);
  ctx.lineCap = 'round';
  for (let side = -1; side <= 1; side += 2) {
    for (let i = 0; i < 3; i++) {
      const bx = side * w * (0.35 + i * 0.2);
      const lift = Math.sin(walk + i * 1.7 + (side > 0 ? Math.PI : 0)) * u * 0.1;
      ctx.beginPath();
      ctx.moveTo(bx * 0.8, h * 0.2);
      ctx.quadraticCurveTo(bx * 1.25, -h * 0.1 - lift, bx * 1.35, h * 0.9 - Math.max(0, lift));
      ctx.stroke();
    }
  }
  // claws
  const snap = o.cond === 'frantic' ? Math.abs(Math.sin(o.t * 14)) : Math.abs(Math.sin(o.t * 1.5)) * 0.6;
  for (let side = -1; side <= 1; side += 2) {
    ctx.save();
    ctx.translate(side * w * 0.75, -h * 0.55);
    ctx.strokeStyle = p.dark;
    ctx.beginPath(); ctx.moveTo(-side * u * 0.2, h * 0.4); ctx.lineTo(0, 0); ctx.stroke();
    ctx.fillStyle = p.main;
    ctx.beginPath();
    ctx.arc(side * u * 0.12, -u * 0.12, u * 0.22, side > 0 ? -Math.PI * 0.9 + snap * 0.5 : -Math.PI * 0.1 - snap * 0.5,
      side > 0 ? Math.PI * 0.6 : Math.PI * 0.4, side < 0);
    ctx.fill();
    ctx.restore();
  }
  // body
  ctx.beginPath();
  ctx.ellipse(0, 0, w, h, 0, Math.PI, 0);
  ctx.quadraticCurveTo(w * 0.8, h * 0.6, 0, h * 0.55);
  ctx.quadraticCurveTo(-w * 0.8, h * 0.6, -w, 0);
  ctx.fillStyle = bodyGradient(ctx, p, h);
  ctx.fill();
  ctx.fillStyle = 'rgba(255,255,255,.18)';
  ctx.beginPath(); ctx.ellipse(-w * 0.2, -h * 0.55, w * 0.4, h * 0.15, -0.2, 0, TAU); ctx.fill();
  // eye stalks
  ctx.strokeStyle = p.dark;
  ctx.lineWidth = Math.max(1, u * 0.06);
  for (const ex of [-0.25, 0.25]) {
    ctx.beginPath(); ctx.moveTo(ex * w, -h * 0.85); ctx.lineTo(ex * w * 1.2, -h * 1.35); ctx.stroke();
    eye(ctx, ex * w * 1.2, -h * 1.45, u * 0.12, o.cond, o.t);
  }
  // smile
  ctx.strokeStyle = p.dark;
  ctx.beginPath(); ctx.arc(0, -h * 0.25, u * 0.12, 0.2 * Math.PI, 0.8 * Math.PI); ctx.stroke();
}

function drawJellyfish(ctx, u, p, o) {
  const pulse = 1 + Math.sin(o.t * 2.4) * 0.08;
  const w = u * 0.75 * pulse, h = u * 0.62 / pulse;
  // tentacles
  ctx.strokeStyle = p.fin;
  ctx.lineWidth = Math.max(1, u * 0.05);
  ctx.lineCap = 'round';
  for (let i = 0; i < 7; i++) {
    const x0 = -w * 0.8 + (i / 6) * w * 1.6;
    ctx.beginPath();
    ctx.moveTo(x0, 0);
    const len = u * (1.1 + (i % 3) * 0.25);
    for (let s = 1; s <= 6; s++) {
      const yy = (s / 6) * len;
      const xx = x0 + Math.sin(o.t * 2 + i + s * 0.8) * u * 0.12 * (s / 6);
      ctx.lineTo(xx, yy);
    }
    ctx.stroke();
  }
  // frilly oral arms
  ctx.strokeStyle = p.accent;
  ctx.lineWidth = Math.max(1.5, u * 0.09);
  for (const xo of [-0.15, 0.15]) {
    ctx.beginPath();
    ctx.moveTo(xo * w, 0);
    for (let s = 1; s <= 5; s++) {
      ctx.lineTo(xo * w + Math.sin(o.t * 1.6 + s + xo * 10) * u * 0.1, (s / 5) * u * 0.8);
    }
    ctx.stroke();
  }
  // bell
  ctx.beginPath();
  ctx.ellipse(0, 0, w, h, 0, Math.PI, 0);
  ctx.quadraticCurveTo(w * 0.5, h * 0.25, 0, h * 0.12);
  ctx.quadraticCurveTo(-w * 0.5, h * 0.25, -w, 0);
  const g = ctx.createRadialGradient(0, -h * 0.5, h * 0.1, 0, -h * 0.2, w);
  g.addColorStop(0, p.light);
  g.addColorStop(1, `hsla(${p.h},${p.s}%,${p.l}%,${0.55 * p.alpha})`);
  ctx.fillStyle = g;
  ctx.fill();
  ctx.strokeStyle = `hsla(${p.h},${p.s}%,${Math.min(95, p.l + 30)}%,${0.6 * p.alpha})`;
  ctx.lineWidth = Math.max(1, u * 0.04);
  ctx.stroke();
  eye(ctx, -w * 0.3, -h * 0.4, u * 0.09, o.cond, o.t);
  eye(ctx, w * 0.3, -h * 0.4, u * 0.09, o.cond, o.t);
  if (o.cond !== 'ghost' && o.cond !== 'sleeping') {
    ctx.fillStyle = 'rgba(255,140,170,.45)';
    ctx.beginPath(); ctx.arc(-w * 0.52, -h * 0.18, u * 0.07, 0, TAU); ctx.arc(w * 0.52, -h * 0.18, u * 0.07, 0, TAU); ctx.fill();
  }
}

function drawOctopus(ctx, u, p, o) {
  const r = u * 0.6;
  // tentacles
  ctx.lineCap = 'round';
  for (let i = 0; i < 6; i++) {
    const x0 = -r * 0.75 + (i / 5) * r * 1.5;
    ctx.strokeStyle = i % 2 ? p.main : p.dark;
    ctx.lineWidth = Math.max(2, u * 0.16);
    ctx.beginPath();
    ctx.moveTo(x0, r * 0.3);
    let x = x0, y = r * 0.3;
    for (let s = 1; s <= 6; s++) {
      const curl = Math.sin(o.t * 1.8 + i * 0.9 + s * 0.6) * u * 0.14;
      x = x0 + (x0 / r) * s * u * 0.08 + curl;
      y = r * 0.3 + s * u * 0.14;
      ctx.lineTo(x, y);
    }
    ctx.stroke();
    ctx.lineWidth = Math.max(1, u * 0.08);
    ctx.strokeStyle = p.light;
    ctx.beginPath(); ctx.arc(x, y, u * 0.04, 0, TAU); ctx.stroke();
  }
  // head
  ctx.beginPath();
  ctx.ellipse(0, -r * 0.2, r * 0.95, r * 1.05, 0, 0, TAU);
  const g = ctx.createRadialGradient(-r * 0.3, -r * 0.7, r * 0.1, 0, -r * 0.2, r * 1.1);
  g.addColorStop(0, p.light);
  g.addColorStop(0.6, p.main);
  g.addColorStop(1, p.dark);
  ctx.fillStyle = g;
  ctx.fill();
  ctx.fillStyle = p.stripe;
  for (const [sx, sy, sr] of [[-0.4, -0.8, 0.12], [0.3, -0.95, 0.09], [0.5, -0.45, 0.1], [-0.6, -0.3, 0.08]]) {
    ctx.beginPath(); ctx.arc(sx * r, sy * r, sr * r, 0, TAU); ctx.fill();
  }
  eye(ctx, -r * 0.35, 0, u * 0.15, o.cond, o.t);
  eye(ctx, r * 0.35, 0, u * 0.15, o.cond, o.t);
  ctx.strokeStyle = p.dark;
  ctx.lineWidth = Math.max(1, u * 0.05);
  ctx.beginPath(); ctx.arc(0, r * 0.25, u * 0.1, 0.15 * Math.PI, 0.85 * Math.PI); ctx.stroke();
}

function drawSeahorse(ctx, u, p, o) {
  const bob = Math.sin(o.t * 1.6) * u * 0.05;
  ctx.save();
  ctx.translate(0, bob);
  ctx.lineCap = 'round';
  ctx.lineJoin = 'round';
  // curled tail
  ctx.strokeStyle = p.dark;
  ctx.lineWidth = u * 0.2;
  ctx.beginPath();
  ctx.moveTo(-u * 0.05, u * 0.35);
  ctx.quadraticCurveTo(-u * 0.25, u * 0.95, u * 0.05, u * 1.05);
  ctx.quadraticCurveTo(u * 0.3, u * 1.05, u * 0.22, u * 0.85);
  ctx.quadraticCurveTo(u * 0.12, u * 0.72, u * 0.02, u * 0.85);
  ctx.stroke();
  // belly / body
  ctx.fillStyle = bodyGradient(ctx, p, u * 0.5);
  ctx.beginPath();
  ctx.moveTo(-u * 0.12, -u * 0.55);
  ctx.quadraticCurveTo(u * 0.45, -u * 0.35, u * 0.28, u * 0.15);
  ctx.quadraticCurveTo(u * 0.15, u * 0.5, -u * 0.12, u * 0.42);
  ctx.quadraticCurveTo(-u * 0.25, 0, -u * 0.12, -u * 0.55);
  ctx.fill();
  // belly ridges
  ctx.strokeStyle = p.light;
  ctx.lineWidth = Math.max(1, u * 0.035);
  for (let i = 0; i < 5; i++) {
    const yy = -u * 0.25 + i * u * 0.13;
    ctx.beginPath(); ctx.moveTo(u * 0.02, yy); ctx.lineTo(u * 0.28 - i * u * 0.02, yy + u * 0.03); ctx.stroke();
  }
  // dorsal fin flutter
  ctx.fillStyle = p.fin;
  ctx.beginPath();
  const fl = Math.sin(o.t * 12) * u * 0.06;
  ctx.moveTo(-u * 0.15, -u * 0.15);
  ctx.quadraticCurveTo(-u * 0.45 + fl, -u * 0.05, -u * 0.18, u * 0.2);
  ctx.fill();
  // head + snout
  ctx.fillStyle = p.main;
  ctx.beginPath(); ctx.ellipse(u * 0.02, -u * 0.62, u * 0.2, u * 0.17, 0.3, 0, TAU); ctx.fill();
  ctx.strokeStyle = p.main;
  ctx.lineWidth = u * 0.1;
  ctx.beginPath(); ctx.moveTo(u * 0.15, -u * 0.58); ctx.lineTo(u * 0.48, -u * 0.5); ctx.stroke();
  // crown
  ctx.fillStyle = p.accent;
  ctx.beginPath(); ctx.moveTo(-u * 0.1, -u * 0.75); ctx.lineTo(-u * 0.02, -u * 0.95); ctx.lineTo(u * 0.06, -u * 0.76); ctx.fill();
  eye(ctx, u * 0.06, -u * 0.66, u * 0.08, o.cond, o.t);
  ctx.restore();
}

function drawTurtle(ctx, u, p, o) {
  const w = u * 0.85, h = u * 0.55;
  const paddle = Math.sin(o.t * o.wagSpeed * 0.6);
  // flippers
  ctx.fillStyle = `hsla(${(p.h + 40) % 360},40%,${Math.max(30, p.l - 10)}%,${p.alpha})`;
  for (const [fx, fy, base] of [[0.45, -0.75, -0.6], [0.45, 0.75, 0.6], [-0.55, -0.55, -2.4], [-0.55, 0.55, 2.4]]) {
    ctx.save();
    ctx.translate(fx * w, fy * h);
    ctx.rotate(base + paddle * 0.45 * Math.sign(fy));
    ctx.beginPath(); ctx.ellipse(u * 0.25, 0, u * 0.3, u * 0.11, 0, 0, TAU); ctx.fill();
    ctx.restore();
  }
  // head
  ctx.beginPath(); ctx.ellipse(w * 1.05, 0, u * 0.25, u * 0.2, 0, 0, TAU); ctx.fill();
  eye(ctx, w * 1.12, -u * 0.06, u * 0.07, o.cond, o.t);
  // shell
  ctx.beginPath();
  ctx.ellipse(0, 0, w, h, 0, 0, TAU);
  ctx.fillStyle = bodyGradient(ctx, p, h);
  ctx.fill();
  ctx.strokeStyle = p.dark;
  ctx.lineWidth = Math.max(1, u * 0.05);
  ctx.stroke();
  // scutes
  ctx.strokeStyle = p.stripe;
  ctx.lineWidth = Math.max(1, u * 0.04);
  const hex = (cx, cy, r) => {
    ctx.beginPath();
    for (let i = 0; i < 6; i++) {
      const a = (i / 6) * TAU + Math.PI / 6;
      const x = cx + Math.cos(a) * r, y = cy + Math.sin(a) * r * 0.75;
      i ? ctx.lineTo(x, y) : ctx.moveTo(x, y);
    }
    ctx.closePath();
    ctx.stroke();
  };
  hex(0, 0, w * 0.32);
  hex(-w * 0.58, 0, w * 0.22);
  hex(w * 0.58, 0, w * 0.22);
}

const DRAW = {
  fish: drawFish, angelfish: drawAngelfish, puffer: drawPuffer, crab: drawCrab,
  jellyfish: drawJellyfish, octopus: drawOctopus, seahorse: drawSeahorse, turtle: drawTurtle,
};

/** Rough body radius in units, for hit-testing and labels. */
export const RADIUS = {
  fish: 1.1, angelfish: 1.2, puffer: 0.85, crab: 1.0, jellyfish: 1.0,
  octopus: 0.9, seahorse: 0.9, turtle: 1.2,
};

/**
 * Draw a creature.
 * @param {CanvasRenderingContext2D} ctx
 * @param {string} species
 * @param {number} u unit in pixels
 * @param {{hue:number, pattern:number, cond:string, t:number, wagSpeed:number, night?:boolean, puff?:number, moving?:boolean}} o
 */
export function drawCreature(ctx, species, u, o) {
  const p = palette(o.hue, o.cond, o.night);
  const fn = DRAW[species] || drawFish;
  ctx.save();
  if (o.cond === 'ghost') ctx.globalAlpha *= 0.85;
  fn(ctx, u, p, o);
  if (o.cond === 'frozen') { // ice cube
    ctx.strokeStyle = 'rgba(220,245,255,.8)';
    ctx.fillStyle = 'rgba(200,235,255,.18)';
    ctx.lineWidth = Math.max(1, u * 0.05);
    const s = u * 1.5;
    roundRect(ctx, -s, -s * 0.8, s * 2, s * 1.6, u * 0.2);
    ctx.fill();
    ctx.stroke();
    ctx.strokeStyle = 'rgba(255,255,255,.7)';
    ctx.beginPath(); ctx.moveTo(-s * 0.8, -s * 0.6); ctx.lineTo(-s * 0.4, -s * 0.6); ctx.stroke();
  }
  ctx.restore();
}

export function roundRect(ctx, x, y, w, h, r) {
  ctx.beginPath();
  ctx.moveTo(x + r, y);
  ctx.arcTo(x + w, y, x + w, y + h, r);
  ctx.arcTo(x + w, y + h, x, y + h, r);
  ctx.arcTo(x, y + h, x, y, r);
  ctx.arcTo(x, y, x + w, y, r);
  ctx.closePath();
}

/** Small emoji-free glyph per species for lists and legends (inline SVG). */
export function speciesBadge(species, hue = 190) {
  const c = document.createElement('canvas');
  const s = 44;
  const dpr = Math.min(2, window.devicePixelRatio || 1);
  c.width = c.height = s * dpr;
  c.style.width = c.style.height = s + 'px';
  const ctx = c.getContext('2d');
  ctx.scale(dpr, dpr);
  ctx.translate(s / 2, s / 2 + (species === 'jellyfish' ? -6 : species === 'octopus' ? -4 : 0));
  drawCreature(ctx, species, 13, { hue, pattern: 2, cond: 'thriving', t: 1, wagSpeed: 6 });
  return c;
}
