// The microphone while you dictate: which one (you can pick), and a waveform of what it hears, so
// you can see it really is hearing you. The levels are the page's own reading of the mic
// (getUserMedia and an AnalyserNode); the words still come from the recognizer (speech.ts).

import { h } from './dom';
import { micWorked } from '../shared/mic-allowed';

const MIC_KEY = 'agent-office.dictation-mic';

/** The microphone picked for dictation: '' is the system's default. */
export function chosenMic(): string {
  try {
    return localStorage.getItem(MIC_KEY) ?? '';
  } catch {
    return '';
  }
}

export function chooseMic(id: string) {
  try {
    if (id) localStorage.setItem(MIC_KEY, id);
    else localStorage.removeItem(MIC_KEY);
  } catch {
    // The choice holds for as long as the page does.
  }
}

export interface Mic {
  id: string;
  label: string;
}

/** The microphones this computer has. Their names show once the page has been allowed the mic. */
export async function mics(): Promise<Mic[]> {
  const md = globalThis.navigator?.mediaDevices;
  if (!md?.enumerateDevices) return [];
  const all = await md.enumerateDevices();
  return all
    .filter((d) => d.kind === 'audioinput' && d.deviceId !== 'default' && d.deviceId !== 'communications')
    .map((d, i) => ({ id: d.deviceId, label: d.label || `Microphone ${i + 1}` }));
}

/** How many bars the waveform has. */
export const BARS = 48;

/**
 * The levels the waveform draws, newest on the right: each sample is the loudness of one moment,
 * from 0 (silence) to 1. Quiet rooms still hum, so anything under the floor draws as silence.
 */
export class Levels {
  readonly bars: number[];
  constructor(n = BARS) {
    this.bars = new Array<number>(n).fill(0);
  }

  /** Adds the loudness of a block of samples (each -1..1). */
  push(samples: ArrayLike<number>) {
    let sum = 0;
    for (let i = 0; i < samples.length; i++) sum += samples[i] * samples[i];
    const rms = samples.length ? Math.sqrt(sum / samples.length) : 0;
    // Speech sits around 0.02–0.3 RMS: a square root spreads that over the bar's height.
    const level = Math.min(1, Math.max(0, (Math.sqrt(rms) - 0.08) / 0.5));
    this.bars.shift();
    this.bars.push(level);
  }
}

/** A waveform of the mic, while it's on. */
export interface Wave {
  el: HTMLElement;
  /**
   * Opens the microphone picked (or the default) and draws what it hears. Hands back its track, for
   * a recognizer that can listen to one; nothing when the page can't have the mic.
   */
  start(): Promise<MediaStreamTrack | undefined>;
  stop(): void;
}

export function wave(): Wave {
  const canvas = h('canvas.mic-wave-bars', { 'aria-hidden': 'true' }) as HTMLCanvasElement;
  const el = h('div.mic-wave', {}, canvas);
  let stream: MediaStream | undefined;
  let ctx: AudioContext | undefined;
  let frame = 0;
  let levels = new Levels();
  let gen = 0;

  const draw = () => {
    const g = canvas.getContext('2d');
    if (!g) return;
    const dpr = globalThis.devicePixelRatio || 1;
    const w = canvas.clientWidth;
    const hgt = canvas.clientHeight;
    if (canvas.width !== Math.round(w * dpr) || canvas.height !== Math.round(hgt * dpr)) {
      canvas.width = Math.round(w * dpr);
      canvas.height = Math.round(hgt * dpr);
    }
    g.setTransform(dpr, 0, 0, dpr, 0, 0);
    g.clearRect(0, 0, w, hgt);
    g.fillStyle = getComputedStyle(canvas).color;
    const step = w / levels.bars.length;
    const bw = Math.max(2, step * 0.55);
    levels.bars.forEach((v, i) => {
      const bh = Math.max(2, v * (hgt - 2));
      const x = i * step + (step - bw) / 2;
      const y = (hgt - bh) / 2;
      g.beginPath();
      g.roundRect?.(x, y, bw, bh, bw / 2) ?? g.rect(x, y, bw, bh);
      g.fill();
    });
  };

  const stop = () => {
    gen++;
    cancelAnimationFrame(frame);
    stream?.getTracks().forEach((t) => t.stop());
    void ctx?.close().catch(() => undefined);
    stream = ctx = undefined;
    el.classList.remove('on');
  };

  return {
    el,
    stop,
    async start() {
      stop();
      const mine = ++gen;
      levels = new Levels();
      el.classList.add('on');
      draw();
      const md = globalThis.navigator?.mediaDevices;
      if (!md?.getUserMedia) return undefined;
      const id = chosenMic();
      let s: MediaStream;
      try {
        s = await md.getUserMedia({ audio: id ? { deviceId: { exact: id } } : true });
      } catch {
        // A mic that's gone since it was picked: the default one, then.
        if (!id) return undefined;
        chooseMic('');
        try {
          s = await md.getUserMedia({ audio: true });
        } catch {
          return undefined;
        }
      }
      micWorked(true);
      if (mine !== gen) {
        s.getTracks().forEach((t) => t.stop());
        return undefined;
      }
      stream = s;
      const AC = globalThis.AudioContext ?? (globalThis as unknown as { webkitAudioContext?: typeof AudioContext }).webkitAudioContext;
      if (AC) {
        ctx = new AC();
        const analyser = ctx.createAnalyser();
        analyser.fftSize = 1024;
        ctx.createMediaStreamSource(s).connect(analyser);
        const buf = new Float32Array(analyser.fftSize);
        let last = 0;
        const tick = (t: number) => {
          if (mine !== gen) return;
          // A bar every 60 ms: about three seconds across.
          if (t - last >= 60) {
            last = t;
            analyser.getFloatTimeDomainData(buf);
            levels.push(buf);
            draw();
          }
          frame = requestAnimationFrame(tick);
        };
        frame = requestAnimationFrame(tick);
      }
      return s.getAudioTracks()[0];
    },
  };
}
