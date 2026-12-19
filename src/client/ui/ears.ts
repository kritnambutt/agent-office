// Dictation with Whisper on the office's computer (internal/voice), which tells the language by
// itself: Thai, English, or both in one sentence. The page records the microphone, cuts it into
// phrases where you pause (the way Opensky's app/speech.js does), and sends each one to the office
// as a WAV; the words come back and are typed in, in order. Where the office has no Whisper set up,
// dictation uses the browser's own recognizer instead (speech.ts).

import type { ListenHandlers, Listening } from './speech';

/** What the office says about its ears (voice.Status). */
export interface EarsStatus {
  ready: boolean;
  server: string;
  model: string;
  running: boolean;
  error?: string;
  /** What it listens for, as Whisper's codes ("th", "en"); none means any language. */
  languages?: string[];
  /** The small model that fixes misheard words (internal/voice/tidy.go). */
  tidy?: { ready: boolean; server: string; model: string; running: boolean; error?: string };
}

const TIDY_KEY = 'hive-deck.dictation.tidy';

/** Whether the person turned on fixing misheard words, in this browser. */
export function tidyOn(): boolean {
  try {
    return localStorage.getItem(TIDY_KEY) === '1';
  } catch {
    return false;
  }
}

export function setTidy(on: boolean) {
  try {
    if (on) localStorage.setItem(TIDY_KEY, '1');
    else localStorage.removeItem(TIDY_KEY);
  } catch {
    // It holds for this page only.
  }
}

/** Asks for the fix only where it's on and set up. */
function tidying(): boolean {
  return tidyOn() && known?.tidy?.ready === true;
}

/** "Thai and English", for the codes it listens for; "" for any language. */
export function languageNames(codes: string[] | undefined, locale = navigator.language): string {
  if (!codes?.length) return '';
  let names: string[];
  try {
    const dn = new Intl.DisplayNames([locale, 'en'], { type: 'language' });
    names = codes.map((c) => dn.of(c) ?? c);
  } catch {
    names = codes;
  }
  return names.length === 1 ? names[0] : `${names.slice(0, -1).join(', ')} and ${names[names.length - 1]}`;
}

let known: EarsStatus | undefined;

/** Whether dictation goes to Whisper, as far as the page last heard. */
export function earsReady(): boolean {
  return known?.ready === true;
}

export async function earsStatus(): Promise<EarsStatus | undefined> {
  try {
    const r = await fetch('/api/voice/status', { credentials: 'same-origin' });
    if (!r.ok) return undefined;
    known = (await r.json()) as EarsStatus;
    return known;
  } catch {
    return undefined;
  }
}

/** Starts whisper-server (and the model that fixes words, when that's on) ahead of the first phrase. */
export function warmEars() {
  void fetch(`/api/voice/warm${tidying() ? '?tidy=1' : ''}`, { method: 'POST', credentials: 'same-origin' }).catch(() => undefined);
}

/** The rate Whisper hears at, and the length of one block the pause finder looks at (20 ms). */
export const RATE = 16000;
export const BLOCK = 320;

/** Loud enough to be speech, as RMS of samples in -1..1 (Opensky's 380 of 32768). */
const LOUD = 0.0116;
/** This many loud blocks in a row start a phrase (80 ms). */
const START_BLOCKS = 4;
/** This many quiet blocks end one (700 ms: a pause between sentences, not between words). */
const END_BLOCKS = 35;
/** Kept from before it started, so the first sound isn't cut (300 ms). */
const BEFORE_BLOCKS = 15;
/** A phrase is cut here even if you keep talking (29 s, under Whisper's 30). */
const MAX_BLOCKS = 1450;

function rms(block: Float32Array): number {
  let sum = 0;
  for (const s of block) sum += s * s;
  return Math.sqrt(sum / block.length);
}

/**
 * Finds phrases in the microphone's sound, a 20 ms block at a time: one starts when it's been loud a
 * little while and ends at a pause. A quiet room's hum raises how loud counts as speech.
 */
export class Phrases {
  private before: Float32Array[] = [];
  private phrase: Float32Array[] = [];
  private loud = 0;
  private quiet = 0;
  private speaking = false;
  /** How loud the room is when nobody's talking. */
  private floor = LOUD / 3;

  get inPhrase() {
    return this.speaking;
  }

  /** Takes one block; hands back a phrase when this block ended one. */
  push(block: Float32Array): Float32Array | undefined {
    const level = rms(block);
    const loudEnough = level > Math.max(LOUD, this.floor * 2.5);
    if (!this.speaking) {
      if (!loudEnough) this.floor = this.floor * 0.98 + level * 0.02;
      this.before.push(block);
      if (this.before.length > BEFORE_BLOCKS + START_BLOCKS) this.before.shift();
      this.loud = loudEnough ? this.loud + 1 : 0;
      if (this.loud >= START_BLOCKS) {
        this.speaking = true;
        this.phrase = this.before;
        this.before = [];
        this.quiet = 0;
      }
      return undefined;
    }
    this.phrase.push(block);
    this.quiet = loudEnough ? 0 : this.quiet + 1;
    if (this.quiet >= END_BLOCKS || this.phrase.length >= MAX_BLOCKS) return this.end();
    return undefined;
  }

  /** The phrase it's in the middle of, if any, as you stop. */
  flush(): Float32Array | undefined {
    return this.speaking ? this.end() : undefined;
  }

  private end(): Float32Array {
    // The pause at its end carries nothing.
    const keep = this.phrase.length - Math.max(0, this.quiet - 10);
    const out = new Float32Array(keep * BLOCK);
    for (let i = 0; i < keep; i++) out.set(this.phrase[i], i * BLOCK);
    this.phrase = [];
    this.speaking = false;
    this.loud = this.quiet = 0;
    return out;
  }
}

/** A 16 kHz mono 16-bit WAV of samples in -1..1. */
export function wav(samples: Float32Array, rate = RATE): Uint8Array {
  const out = new Uint8Array(44 + samples.length * 2);
  const v = new DataView(out.buffer);
  const text = (at: number, s: string) => [...s].forEach((c, i) => v.setUint8(at + i, c.charCodeAt(0)));
  text(0, 'RIFF');
  v.setUint32(4, 36 + samples.length * 2, true);
  text(8, 'WAVE');
  text(12, 'fmt ');
  v.setUint32(16, 16, true);
  v.setUint16(20, 1, true); // PCM
  v.setUint16(22, 1, true); // mono
  v.setUint32(24, rate, true);
  v.setUint32(28, rate * 2, true);
  v.setUint16(32, 2, true);
  v.setUint16(34, 16, true);
  text(36, 'data');
  v.setUint32(40, samples.length * 2, true);
  samples.forEach((s, i) => v.setInt16(44 + i * 2, Math.max(-1, Math.min(1, s)) * 0x7fff, true));
  return out;
}

/** Turns sound at `from` Hz into 16 kHz, averaging what falls in each new sample. */
export function resample(input: Float32Array, from: number): Float32Array {
  if (from === RATE) return input;
  const n = Math.floor((input.length * RATE) / from);
  const out = new Float32Array(n);
  const step = from / RATE;
  for (let i = 0; i < n; i++) {
    const a = Math.floor(i * step);
    const b = Math.min(input.length, Math.max(a + 1, Math.floor((i + 1) * step)));
    let sum = 0;
    for (let j = a; j < b; j++) sum += input[j];
    out[i] = sum / (b - a);
  }
  return out;
}

/**
 * Sends a phrase to the office's Whisper, with what was said just ahead of it (Whisper hears a
 * short phrase better knowing that): its words, or why not.
 */
export type Hear = (clip: Uint8Array, before: string) => Promise<{ text: string } | { error: string }>;

/** How much of what came before goes with a phrase. */
const BEFORE = 200;

const hearFromOffice: Hear = async (clip, before) => {
  try {
    const q = new URLSearchParams();
    if (before) q.set('before', before.slice(-BEFORE));
    if (tidying()) q.set('tidy', '1');
    const r = await fetch(`/api/voice/hear${q.size ? `?${q}` : ''}`, { method: 'POST', credentials: 'same-origin', headers: { 'Content-Type': 'audio/wav' }, body: clip as BodyInit });
    const body = (await r.json()) as { text?: string; error?: string };
    return r.ok ? { text: body.text ?? '' } : { error: body.error ?? `The office answered ${r.status}` };
  } catch (err) {
    return { error: (err as Error).message };
  }
};

/**
 * Hands the phrases over in the order they were said, and says when the last one is in. Each goes
 * to Whisper once the one before it is written down, with what was said so far.
 */
export class Hearing {
  private chain: Promise<void> = Promise.resolve();
  private pending = 0;
  private dropped = false;
  private sofar = '';

  constructor(
    private on: Pick<ListenHandlers, 'said' | 'interim'>,
    private hear: Hear,
    private failed: (problem: string) => void,
  ) {}

  get busy() {
    return this.pending > 0;
  }

  add(clip: Uint8Array) {
    this.pending++;
    this.on.interim('Writing it down…');
    this.chain = this.chain.then(async () => {
      const r = this.dropped ? { text: '' } : await this.hear(clip, this.sofar);
      this.pending--;
      if (this.dropped) return;
      if ('error' in r) this.failed(r.error);
      else if (r.text) {
        this.sofar = `${this.sofar} ${r.text}`.trim().slice(-BEFORE);
        this.on.said(r.text);
      }
      if (!this.pending) this.on.interim('');
    });
  }

  /** Resolves once every phrase is in. */
  done(): Promise<void> {
    return this.chain;
  }

  drop() {
    this.dropped = true;
  }
}

/** Listens to a microphone track and hands each phrase to the office's Whisper. */
export function hearWithWhisper(on: ListenHandlers, track: MediaStreamTrack, opts: { hear?: Hear } = {}): Listening {
  const AC = globalThis.AudioContext ?? (globalThis as unknown as { webkitAudioContext?: typeof AudioContext }).webkitAudioContext;
  if (!AC) {
    on.end('This browser can’t record sound for Whisper.');
    return { stop() {}, abort() {} };
  }
  let over = false;
  let problem: string | undefined;
  const hearing = new Hearing(on, opts.hear ?? hearFromOffice, (p) => {
    problem ??= `Whisper couldn’t write that down: ${p}`;
  });
  const phrases = new Phrases();
  let ctx: AudioContext;
  try {
    ctx = new AC({ sampleRate: RATE });
  } catch {
    ctx = new AC();
  }
  const source = ctx.createMediaStreamSource(new MediaStream([track]));
  // A ScriptProcessor still works everywhere, where an AudioWorklet needs a module of its own.
  const proc = ctx.createScriptProcessor(4096, 1, 1);
  let carry = new Float32Array(0);
  proc.onaudioprocess = (e) => {
    if (over) return;
    const input = resample(e.inputBuffer.getChannelData(0), ctx.sampleRate);
    const all = new Float32Array(carry.length + input.length);
    all.set(carry);
    all.set(input, carry.length);
    let at = 0;
    for (; at + BLOCK <= all.length; at += BLOCK) {
      const phrase = phrases.push(all.slice(at, at + BLOCK));
      if (phrase) hearing.add(wav(phrase));
    }
    carry = all.slice(at);
    if (phrases.inPhrase && !hearing.busy) on.interim('');
  };
  source.connect(proc);
  // A ScriptProcessor only runs while it's connected to the speakers; it writes silence to them.
  proc.connect(ctx.destination);

  const close = () => {
    proc.onaudioprocess = null;
    try {
      source.disconnect();
      proc.disconnect();
    } catch {
      // already
    }
    void ctx.close().catch(() => undefined);
  };
  const finish = () => {
    if (over) return;
    over = true;
    close();
    on.end(problem);
  };
  let stopping = false;
  return {
    stop() {
      if (over || stopping) return;
      stopping = true;
      const last = phrases.flush();
      if (last) hearing.add(wav(last));
      proc.onaudioprocess = null;
      void hearing.done().then(finish);
    },
    abort() {
      hearing.drop();
      finish();
    },
  };
}
