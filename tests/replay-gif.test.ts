// The replay page's GIF (src/client/replay/gif.ts): read back with a decoder written here from the
// format, so what it writes is a GIF any viewer reads, frame for frame.
import test from 'node:test';
import assert from 'node:assert/strict';
import { changed, crop, encodeGif, frameDelay, MAX_FRAMES, pickFrames, Quantizer } from '../src/client/replay/gif.ts';

/** A GIF's frames, each painted over the last (disposal "leave it"), as palette indices. */
function decode(gif: Uint8Array): { width: number; height: number; palette: number[]; frames: { image: Uint8Array; delayMs: number }[]; loops: boolean } {
  let p = 0;
  const byte = () => gif[p++];
  const word = () => byte() | (byte() << 8);
  assert.equal(String.fromCharCode(...gif.slice(0, 6)), 'GIF89a');
  p = 6;
  const width = word();
  const height = word();
  const flags = byte();
  p += 2;
  const palette: number[] = [];
  assert.ok(flags & 0x80, 'a global color table');
  for (let i = 0; i < 1 << ((flags & 7) + 1); i++) palette.push((byte() << 16) | (byte() << 8) | byte());
  const screen = new Uint8Array(width * height);
  const frames: { image: Uint8Array; delayMs: number }[] = [];
  let delay = 0;
  let loops = false;
  const blocks = () => {
    const out: number[] = [];
    for (let n = byte(); n; n = byte()) for (let i = 0; i < n; i++) out.push(byte());
    return out;
  };
  for (;;) {
    const intro = byte();
    if (intro === 0x3b) break;
    if (intro === 0x21) {
      const label = byte();
      if (label === 0xf9) {
        const data = blocks();
        assert.equal((data[0] >> 2) & 7, 1, 'each frame is left in place');
        delay = (data[1] | (data[2] << 8)) * 10;
      } else {
        const data = blocks();
        if (label === 0xff && String.fromCharCode(...data.slice(0, 11)) === 'NETSCAPE2.0') loops = true;
      }
      continue;
    }
    assert.equal(intro, 0x2c, `an image at ${p - 1}`);
    const [left, top, w, h] = [word(), word(), word(), word()];
    assert.equal(byte() & 0x80, 0, 'no local color table');
    const min = byte();
    const data = blocks();
    // LZW, as the format has it.
    const clear = 1 << min;
    const eoi = clear + 1;
    let size = min + 1;
    let dict: number[][] = [];
    const reset = () => {
      dict = Array.from({ length: eoi + 1 }, (_, i) => [i]);
      size = min + 1;
    };
    reset();
    let bit = 0;
    const read = () => {
      let code = 0;
      for (let i = 0; i < size; i++, bit++) code |= ((data[bit >> 3] >> (bit & 7)) & 1) << i;
      return code;
    };
    const pixels: number[] = [];
    let prev: number[] | null = null;
    for (;;) {
      const code = read();
      if (code === clear) {
        reset();
        prev = null;
        continue;
      }
      if (code === eoi) break;
      let entry: number[];
      if (code < dict.length) entry = dict[code];
      else {
        assert.ok(prev && code === dict.length, `code ${code} of ${dict.length}`);
        entry = [...prev, prev[0]];
      }
      pixels.push(...entry);
      if (prev && dict.length < 4096) dict.push([...prev, entry[0]]);
      if (dict.length === 1 << size && size < 12) size++;
      prev = entry;
    }
    assert.equal(pixels.length, w * h);
    for (let y = 0; y < h; y++) for (let x = 0; x < w; x++) screen[(top + y) * width + left + x] = pixels[y * w + x];
    frames.push({ image: screen.slice(), delayMs: delay });
  }
  return { width, height, palette, frames, loops };
}

let seed = 1;
const rnd = () => (seed = (seed * 1103515245 + 12345) & 0x7fffffff) / 0x7fffffff;

test('frames read back as they were drawn, each only the part that changed', () => {
  const W = 160;
  const H = 120;
  const palette = Array.from({ length: 64 }, (_, i) => (i * 4) << 16 | i);
  // Noise, so the LZW table fills up and starts again more than once.
  const first = Uint8Array.from({ length: W * H }, () => Math.floor(rnd() * 64));
  const second = first.slice();
  for (let y = 30; y < 50; y++) for (let x = 10; x < 70; x++) second[y * W + x] = 3;
  const third = second.slice();
  third[W * H - 1] = 9;
  const images = [first, second, second, third];
  const frames = [];
  let prev: Uint8Array | null = null;
  for (const img of images) {
    const r = changed(prev, img, W, H);
    prev = img;
    if (!r) continue;
    frames.push({ ...r, indices: crop(img, W, r), delayMs: 250 });
  }
  assert.equal(frames.length, 3, 'a frame that changes nothing is left out');
  assert.deepEqual([frames[1].left, frames[1].top, frames[1].width, frames[1].height], [10, 30, 60, 20]);
  assert.deepEqual([frames[2].left, frames[2].top, frames[2].width, frames[2].height], [W - 1, H - 1, 1, 1]);

  const gif = decode(encodeGif(W, H, palette, frames));
  assert.equal(gif.width, W);
  assert.equal(gif.height, H);
  assert.equal(gif.palette.length, 64);
  assert.equal(gif.palette[5], palette[5]);
  assert.ok(gif.loops);
  assert.equal(gif.frames.length, 3);
  assert.deepEqual(gif.frames[0].image, first);
  assert.deepEqual(gif.frames[1].image, second);
  assert.deepEqual(gif.frames[2].image, third);
  assert.equal(gif.frames[0].delayMs, 250);
});

test('a few colors, a palette that is not a power of two, and a single pixel', () => {
  const palette = [0xffffff, 0x000000, 0xff0000];
  const img = Uint8Array.from({ length: 50 * 3 }, (_, i) => i % 3);
  const gif = decode(encodeGif(50, 3, palette, [{ left: 0, top: 0, width: 50, height: 3, indices: img, delayMs: 100 }]));
  assert.equal(gif.palette.length, 4);
  assert.deepEqual(gif.frames[0].image, img);
  const dot = decode(encodeGif(1, 1, [0x123456], [{ left: 0, top: 0, width: 1, height: 1, indices: new Uint8Array([0]), delayMs: 10 }]));
  assert.deepEqual([...dot.frames[0].image], [0]);
});

test('colors go to the nearest in the palette', () => {
  const q = new Quantizer([0xffffff, 0x000000, 0xef476f]);
  assert.equal(q.index(250, 250, 250), 0);
  assert.equal(q.index(10, 0, 20), 1);
  assert.equal(q.index(230, 80, 100), 2);
  assert.deepEqual([...q.map(new Uint8Array([255, 255, 255, 255, 0, 0, 0, 255]))], [0, 1]);
  assert.throws(() => new Quantizer([]));
});

test('a long stretch gets at most 200 frames, its ends kept', () => {
  assert.deepEqual(pickFrames(3, 6), [3, 4, 5, 6]);
  assert.deepEqual(pickFrames(5, 4), []);
  const many = pickFrames(0, 9999);
  assert.equal(many.length, MAX_FRAMES);
  assert.equal(many[0], 0);
  assert.equal(many.at(-1), 9999);
  assert.ok(many.every((x, i) => i === 0 || x > many[i - 1]));
  assert.deepEqual(pickFrames(0, 10, 1), [10]);
  assert.equal(frameDelay(60_000, 4), 2000);
  assert.equal(frameDelay(10, 4), 120);
  assert.equal(frameDelay(2000, 4), 500);
});
