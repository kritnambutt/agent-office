import test from 'node:test';
import assert from 'node:assert/strict';
import fs from 'node:fs';
import path from 'node:path';
import { guideLink, guidePages, GUIDE_ON_GITHUB } from '../src/client/harness/guide-pages.js';

const DIR = 'docs/knowledge';
const files = Object.fromEntries(fs.readdirSync(DIR).filter((f) => f.endsWith('.md')).map((f) => [`../../../${DIR}/${f}`, fs.readFileSync(path.join(DIR, f), 'utf8')]));

test('the guide opens on its contents page, then the pages in order, each with a title', () => {
  const pages = guidePages(files);
  assert.equal(pages[0].id, 'README.md');
  assert.deepEqual(pages.slice(1).map((p) => p.id), [...pages.slice(1).map((p) => p.id)].sort());
  for (const p of pages) assert.ok(p.title.trim() && !p.title.startsWith('#'), `${p.id} has no "# " heading`);
});

test('links between guide pages stay in the guide, and every other link goes somewhere real', () => {
  const ids = new Set(guidePages(files).map((p) => p.id));
  for (const [key, src] of Object.entries(files)) {
    for (const [, href] of src.matchAll(/\]\(([^)\s]+)\)/g)) {
      if (href.startsWith('#')) continue;
      const to = guideLink(href, ids);
      if ('page' in to) continue;
      if (!to.url.startsWith(GUIDE_ON_GITHUB.replace(/docs\/knowledge\/$/, ''))) continue; // another site
      const repoPath = decodeURIComponent(new URL(to.url).pathname.split('/blob/main/')[1] ?? '');
      assert.ok(repoPath && fs.existsSync(repoPath.split('#')[0]), `${path.basename(key)} links to ${href}, which isn't in the repo`);
    }
  }
});

test('a guide link opens a page, its section, or the file on GitHub', () => {
  const ids = new Set(['README.md', '01-what-it-is.md']);
  assert.deepEqual(guideLink('01-what-it-is.md#views', ids), { page: '01-what-it-is.md', hash: 'views' });
  assert.deepEqual(guideLink('./01-what-it-is.md', ids), { page: '01-what-it-is.md', hash: '' });
  assert.deepEqual(guideLink('../workflows.md', ids), { url: 'https://github.com/kritnambutt/agent-office/blob/main/docs/workflows.md' });
  assert.deepEqual(guideLink('https://example.com/x', ids), { url: 'https://example.com/x' });
});
