// sound.js — opt-in ambience, made with WebAudio (no audio files).
//
// Water is brown noise through a slowly breathing low-pass filter. Journal
// events add small sounds: a rising bubble when something hatches or comes
// back, a double bubble for a restart, a low tone when something dies.
// Browsers only allow audio after a user gesture, so nothing plays until the
// page has been clicked or tapped at least once.

const UP = new Set(['hatched', 'reborn', 'returned', 'woke', 'recovered', 'thawed', 'filled', 'cured', 'birthday']);
const DOWN = new Set(['died', 'overate', 'vanished']);

export class Ambience {
  constructor() {
    this.ctx = null;
    this.on = false;
    this.master = null;
  }

  get supported() { return !!(window.AudioContext || window.webkitAudioContext); }

  // Call from a user gesture (or after one) to start; safe to call repeatedly.
  enable() {
    if (!this.supported) return false;
    this.on = true;
    if (!this.ctx) this.build();
    if (this.ctx.state === 'suspended') this.ctx.resume().catch(() => {});
    const t = this.ctx.currentTime;
    this.master.gain.cancelScheduledValues(t);
    this.master.gain.setTargetAtTime(0.5, t, 0.6);
    return true;
  }

  disable() {
    this.on = false;
    if (!this.ctx) return;
    const t = this.ctx.currentTime;
    this.master.gain.cancelScheduledValues(t);
    this.master.gain.setTargetAtTime(0, t, 0.15);
    setTimeout(() => { if (!this.on && this.ctx) this.ctx.suspend().catch(() => {}); }, 800);
  }

  build() {
    const AC = window.AudioContext || window.webkitAudioContext;
    const ctx = this.ctx = new AC();
    this.master = ctx.createGain();
    this.master.gain.value = 0;
    this.master.connect(ctx.destination);

    // two seconds of brown noise, looped
    const len = ctx.sampleRate * 2;
    const buf = ctx.createBuffer(1, len, ctx.sampleRate);
    const d = buf.getChannelData(0);
    let last = 0;
    for (let i = 0; i < len; i++) {
      last = (last + 0.02 * (Math.random() * 2 - 1)) / 1.02;
      d[i] = last * 3.5;
    }
    const src = ctx.createBufferSource();
    src.buffer = buf; src.loop = true;
    const lp = ctx.createBiquadFilter();
    lp.type = 'lowpass'; lp.frequency.value = 420; lp.Q.value = 0.4;
    const water = ctx.createGain();
    water.gain.value = 0.35;
    // the water "breathes": a slow LFO on the filter cutoff
    const lfo = ctx.createOscillator();
    lfo.frequency.value = 0.08;
    const depth = ctx.createGain();
    depth.gain.value = 180;
    lfo.connect(depth).connect(lp.frequency);
    src.connect(lp).connect(water).connect(this.master);
    src.start(); lfo.start();
  }

  blip(delay = 0, from = 320, to = 980) {
    const ctx = this.ctx, t = ctx.currentTime + delay;
    const o = ctx.createOscillator(), g = ctx.createGain();
    o.type = 'sine';
    o.frequency.setValueAtTime(from, t);
    o.frequency.exponentialRampToValueAtTime(to, t + 0.09);
    g.gain.setValueAtTime(0.0001, t);
    g.gain.exponentialRampToValueAtTime(0.12, t + 0.01);
    g.gain.exponentialRampToValueAtTime(0.0001, t + 0.14);
    o.connect(g).connect(this.master);
    o.start(t); o.stop(t + 0.16);
  }

  tone(freq = 98, dur = 1.6) {
    const ctx = this.ctx, t = ctx.currentTime;
    const o = ctx.createOscillator(), g = ctx.createGain();
    o.type = 'triangle';
    o.frequency.setValueAtTime(freq, t);
    o.frequency.exponentialRampToValueAtTime(freq * 0.8, t + dur);
    g.gain.setValueAtTime(0.0001, t);
    g.gain.exponentialRampToValueAtTime(0.16, t + 0.05);
    g.gain.exponentialRampToValueAtTime(0.0001, t + dur);
    o.connect(g).connect(this.master);
    o.start(t); o.stop(t + dur + 0.05);
  }

  // Sound for a journal entry kind; silent when off or for quiet kinds.
  event(kind) {
    if (!this.on || !this.ctx || this.ctx.state !== 'running') return;
    if (UP.has(kind)) { this.blip(0); this.blip(0.12, 420, 1300); }
    else if (kind === 'restarted') { this.blip(0, 500, 700); this.blip(0.18, 500, 700); }
    else if (DOWN.has(kind)) this.tone();
  }

  // Food dropped into the water.
  plop() {
    if (!this.on || !this.ctx || this.ctx.state !== 'running') return;
    this.blip(0, 900, 260);
  }
}
