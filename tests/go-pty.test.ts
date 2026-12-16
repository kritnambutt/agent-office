// The Go server's copy of a terminal screen (internal/pty) is checked against xterm.js, the
// terminal the office's browsers run, through generated files that must be regenerated when
// xterm.js or the recordings change. Go's own tests (make check-go) feed the recordings to the Go
// screen; here its snapshots are replayed in xterm.js, as a browser attaching to a worker would.
import { test } from 'node:test';
import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';
import path from 'node:path';
import headless from '@xterm/headless';
import { SCREENS, goPty, screen, type Case, type Check } from '../scripts/gen-go-pty.js';
import { SCROLLBACK } from '../src/server/ptys.js';

test('internal/pty/vt/xterm_width.go and testdata/screens.json are up to date (node --import tsx scripts/gen-go-pty.ts)', async () => {
  for (const [file, want] of Object.entries(await goPty())) assert.equal(readFileSync(file, 'utf8'), want, path.basename(file));
});

test("xterm.js shows the Go screen's snapshots as it showed the bytes they came from", async () => {
  const cases: Case[] = JSON.parse(readFileSync(SCREENS, 'utf8'));
  const kept: { case: string; check: number; cols: number; rows: number; snap: string }[] = JSON.parse(
    readFileSync(path.join(path.dirname(SCREENS), 'snapshots.json'), 'utf8'),
  );
  assert.ok(kept.length >= cases.length, 'a snapshot for every case');
  for (const k of kept) {
    const c = cases.find((x) => x.name === k.case);
    assert.ok(c, k.case);
    // The case's rows at that check: each check lists only the rows that changed.
    const rows: string[] = [];
    let want: Check | undefined;
    let n = 0;
    for (const s of c.steps) {
      if (!('check' in s)) continue;
      for (const [y, r] of Object.entries(s.check.rows)) rows[Number(y)] = JSON.stringify(r);
      if (++n === k.check) {
        want = s.check;
        break;
      }
    }
    assert.ok(want, `${k.case} check ${k.check}`);
    const t = new headless.Terminal({ cols: k.cols, rows: k.rows, scrollback: SCROLLBACK, allowProposedApi: true });
    await new Promise<void>((r) => t.write(k.snap, r));
    const got = screen(t, want.title, []);
    t.dispose();
    const label = `${k.case}, check ${k.check}`;
    assert.deepEqual(got.rows, rows.slice(0, k.rows), label);
    assert.deepEqual(got.check.cursor, want.cursor, label);
    assert.equal(got.check.alt, want.alt, label);
    assert.deepEqual(got.check.scrollback, want.scrollback, label);
  }
});
