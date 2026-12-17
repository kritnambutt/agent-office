// Regenerate the checked-in icons on macOS. Ordinary builds need neither Chrome nor iconutil.
import { execFileSync } from 'node:child_process';
import { mkdirSync, mkdtempSync, readFileSync, rmSync, writeFileSync } from 'node:fs';
import { tmpdir } from 'node:os';
import { join } from 'node:path';
import { chromium } from 'playwright-core';

const logo = readFileSync('src/client/hive-deck.svg', 'utf8');
const mark = logo.match(/<path id="mark" [^>]+\/>/)[0];
const tile = `<svg xmlns="http://www.w3.org/2000/svg" viewBox="82 244 401 401" fill-rule="evenodd">
  <rect x="82" y="244" width="401" height="401" rx="88" fill="white"/>
  ${mark}
</svg>`;
writeFileSync('src/client/public/favicon.svg', tile + '\n');

// ICO directory followed by one PNG per size. A zero dimension means 256 pixels.
function ico(images) {
  const header = Buffer.alloc(6 + 16 * images.size);
  header.writeUInt16LE(1, 2);
  header.writeUInt16LE(images.size, 4);
  let pos = 6, offset = header.length;
  for (const [size, png] of images) {
    header[pos] = header[pos + 1] = size % 256;
    header.writeUInt16LE(1, pos + 4);
    header.writeUInt16LE(32, pos + 6);
    header.writeUInt32LE(png.length, pos + 8);
    header.writeUInt32LE(offset, pos + 12);
    offset += png.length;
    pos += 16;
  }
  return Buffer.concat([header, ...images.values()]);
}

const browser = await chromium.launch({ channel: 'chrome' });
const temp = mkdtempSync(join(tmpdir(), 'hive-deck-'));
const dir = join(temp, 'HiveDeck.iconset');
try {
  mkdirSync(dir);
  const page = await browser.newPage();
  async function render(size, mac = false) {
    const url = await page.evaluate(async ({ tile, size, mac }) => {
      const image = new Image();
      image.src = 'data:image/svg+xml;charset=utf-8,' + encodeURIComponent(tile);
      await image.decode();
      const canvas = document.createElement('canvas');
      canvas.width = canvas.height = size;
      const inset = mac ? Math.round(size * 0.1) : 0;
      canvas.getContext('2d').drawImage(image, inset, inset, size - 2 * inset, size - 2 * inset);
      return canvas.toDataURL();
    }, { tile, size, mac });
    return Buffer.from(url.split(',')[1], 'base64');
  }
  for (const size of [180, 192, 512]) {
    const png = await render(size);
    writeFileSync(`src/client/public/icon-${size}.png`, png);
    if (size === 512) writeFileSync('desktop/icons/HiveDeck.png', png);
  }
  const images = new Map();
  for (const size of [16, 24, 32, 48, 64, 128, 256]) images.set(size, await render(size));
  writeFileSync('desktop/icons/HiveDeck.ico', ico(images));

  for (const size of [16, 32, 128, 256, 512]) {
    const name = join(dir, `icon_${size}x${size}`);
    writeFileSync(name + '.png', await render(size, true));
    writeFileSync(name + '@2x.png', await render(size * 2, true));
  }
  execFileSync('iconutil', ['-c', 'icns', '-o', 'desktop/icons/HiveDeck.icns', dir]);
} finally {
  await browser.close();
  rmSync(temp, { recursive: true, force: true });
}
