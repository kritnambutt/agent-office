// A GIF of a stretch of a worker's replay, made in the browser: frames drawn on a canvas (frame.ts)
// are mapped onto a fixed palette and written as an animated GIF89a, each frame only the part that
// changed since the last one. No library: the format is small, and LZW is the only hard part.
// Pure, with no DOM, so the tests can read back what it writes.

/** The most frames a GIF gets, however long the stretch. */
export const MAX_FRAMES = 200;

/** A frame: palette indices for the rectangle at left, top of the image, shown for delayMs. */
export interface GifFrame {
  left: number;
  top: number;
  width: number;
  height: number;
  indices: Uint8Array;
  delayMs: number;
}

/**
 * Maps colors onto a palette (0xRRGGBB each), nearest first, keeping each answer: a canvas has few
 * distinct colors, its text's edges aside, so looking each up once is quick.
 */
export class Quantizer {
  private cache = new Map<number, number>();
  constructor(readonly palette: readonly number[]) {
    if (!palette.length || palette.length > 256) throw new Error('A GIF palette has 1 to 256 colors');
  }

  index(r: number, g: number, b: number): number {
    const key = (r << 16) | (g << 8) | b;
    let i = this.cache.get(key);
    if (i !== undefined) return i;
    let best = Infinity;
    i = 0;
    for (let j = 0; j < this.palette.length; j++) {
      const c = this.palette[j];
      const dr = r - (c >> 16);
      const dg = g - ((c >> 8) & 255);
      const db = b - (c & 255);
      // Weighted by how much each channel shows to the eye.
      const d = 3 * dr * dr + 4 * dg * dg + 2 * db * db;
      if (d < best) {
        best = d;
        i = j;
      }
    }
    if (this.cache.size < 1 << 18) this.cache.set(key, i);
    return i;
  }

  /** A canvas's RGBA pixels as palette indices. */
  map(rgba: Uint8ClampedArray | Uint8Array): Uint8Array {
    const out = new Uint8Array(rgba.length / 4);
    for (let p = 0, i = 0; i < out.length; i++, p += 4) out[i] = this.index(rgba[p], rgba[p + 1], rgba[p + 2]);
    return out;
  }
}

/** The rectangle of cur that differs from prev (both width wide), or null when none does. */
export function changed(prev: Uint8Array | null, cur: Uint8Array, width: number, height: number): { left: number; top: number; width: number; height: number } | null {
  if (!prev) return { left: 0, top: 0, width, height };
  let top = height;
  let bottom = -1;
  let left = width;
  let right = -1;
  for (let y = 0; y < height; y++) {
    const row = y * width;
    for (let x = 0; x < width; x++) {
      if (prev[row + x] !== cur[row + x]) {
        if (y < top) top = y;
        bottom = y;
        if (x < left) left = x;
        if (x > right) right = x;
      }
    }
  }
  if (bottom < 0) return null;
  return { left, top, width: right - left + 1, height: bottom - top + 1 };
}

/** The part of a whole image (width wide) in rect, as its own run of indices. */
export function crop(all: Uint8Array, width: number, rect: { left: number; top: number; width: number; height: number }): Uint8Array {
  const out = new Uint8Array(rect.width * rect.height);
  for (let y = 0; y < rect.height; y++) out.set(all.subarray((rect.top + y) * width + rect.left, (rect.top + y) * width + rect.left + rect.width), y * rect.width);
  return out;
}

/** Which of the events from..to (inclusive) get a frame: all of them, or at most max spread evenly, both ends kept. */
export function pickFrames(from: number, to: number, max = MAX_FRAMES): number[] {
  const n = to - from + 1;
  if (n <= 0) return [];
  if (n <= max) return Array.from({ length: n }, (_, i) => from + i);
  if (max === 1) return [to];
  const out: number[] = [];
  for (let i = 0; i < max; i++) {
    const at = from + Math.round((i * (n - 1)) / (max - 1));
    if (out.at(-1) !== at) out.push(at);
  }
  return out;
}

/** How long a frame shows, from the time to the next event: compressed, and never too short or long. */
export function frameDelay(gapMs: number, speed: number): number {
  return Math.max(120, Math.min(2000, gapMs / Math.max(1, speed)));
}

/** Bytes, grown as they're written. */
class Out {
  private buf = new Uint8Array(1 << 16);
  length = 0;
  byte(b: number): void {
    if (this.length === this.buf.length) {
      const bigger = new Uint8Array(this.buf.length * 2);
      bigger.set(this.buf);
      this.buf = bigger;
    }
    this.buf[this.length++] = b;
  }
  word(w: number): void {
    this.byte(w & 255);
    this.byte((w >> 8) & 255);
  }
  bytes(bs: ArrayLike<number>): void {
    for (let i = 0; i < bs.length; i++) this.byte(bs[i]);
  }
  text(s: string): void {
    for (let i = 0; i < s.length; i++) this.byte(s.charCodeAt(i));
  }
  done(): Uint8Array {
    return this.buf.slice(0, this.length);
  }
}

/** indices LZW-compressed as GIF has it, in sub-blocks of at most 255 bytes, ended by an empty one. */
export function lzw(indices: Uint8Array, minCodeSize: number, out = new Out()): Out {
  const clear = 1 << minCodeSize;
  const eoi = clear + 1;
  let size = minCodeSize + 1;
  let next = eoi + 1;
  let table = new Map<number, number>();

  let block: number[] = [];
  let acc = 0;
  let bits = 0;
  const emit = (code: number) => {
    acc |= code << bits;
    bits += size;
    while (bits >= 8) {
      block.push(acc & 255);
      acc >>>= 8;
      bits -= 8;
      if (block.length === 255) {
        out.byte(255);
        out.bytes(block);
        block = [];
      }
    }
  };

  out.byte(minCodeSize);
  emit(clear);
  if (indices.length) {
    let cur = indices[0];
    for (let i = 1; i < indices.length; i++) {
      const k = indices[i];
      // A string is the code of its prefix and the index after it.
      const key = (cur << 8) | k;
      const found = table.get(key);
      if (found !== undefined) {
        cur = found;
        continue;
      }
      emit(cur);
      if (next === 4096) {
        emit(clear);
        table = new Map();
        size = minCodeSize + 1;
        next = eoi + 1;
      } else {
        if (next >= 1 << size) size++;
        table.set(key, next++);
      }
      cur = k;
    }
    emit(cur);
  }
  emit(eoi);
  if (bits > 0) block.push(acc & 255);
  for (let i = 0; i < block.length; i += 255) {
    const part = block.slice(i, i + 255);
    out.byte(part.length);
    out.bytes(part);
  }
  out.byte(0);
  return out;
}

/** An animated GIF of frames, width by height, on palette (padded to a power of two), played forever. */
export function encodeGif(width: number, height: number, palette: readonly number[], frames: readonly GifFrame[]): Uint8Array {
  let bits = 1;
  while (1 << bits < palette.length) bits++;
  const out = new Out();
  out.text('GIF89a');
  out.word(width);
  out.word(height);
  // A global color table of 2^bits colors.
  out.byte(0x80 | ((bits - 1) << 4) | (bits - 1));
  out.byte(0); // background color
  out.byte(0); // aspect
  for (let i = 0; i < 1 << bits; i++) {
    const c = palette[i] ?? 0;
    out.byte(c >> 16);
    out.byte((c >> 8) & 255);
    out.byte(c & 255);
  }
  // Loop forever (NETSCAPE2.0).
  out.bytes([0x21, 0xff, 11]);
  out.text('NETSCAPE2.0');
  out.bytes([3, 1, 0, 0, 0]);
  for (const f of frames) {
    // Graphic control: leave the frame in place for the next one to draw over; its delay in 1/100 s.
    out.bytes([0x21, 0xf9, 4, 1 << 2, ...[Math.round(f.delayMs / 10) & 255, (Math.round(f.delayMs / 10) >> 8) & 255], 0, 0]);
    out.byte(0x2c);
    out.word(f.left);
    out.word(f.top);
    out.word(f.width);
    out.word(f.height);
    out.byte(0);
    lzw(f.indices, Math.max(2, bits), out);
  }
  out.byte(0x3b);
  return out.done();
}
