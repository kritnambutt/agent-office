// Runs the contract scenarios against an office and compares, or records, their fixtures.
//
//   node --import tsx tests/contract/run.ts                  compare the Node office with the fixtures
//   CONTRACT_OFFICE=go node --import tsx tests/contract/run.ts   the same for the Go office (make build-go first)
//   node --import tsx tests/contract/run.ts --update         record the fixtures again (from the Node office)
//   ... run.ts presence floors                               only those scenarios
import { mkdirSync, readFileSync, writeFileSync } from 'node:fs';
import path from 'node:path';
import { onNode, startOffice } from './office.js';
import { Session, type Recording } from './recorder.js';
import { SCENARIOS, type Scenario } from './scenarios.js';

export const FIXTURES = path.join(import.meta.dirname, 'fixtures');
export const fixtureFile = (name: string) => path.join(FIXTURES, `${name}.json`);

/** Plays one scenario on a fresh office. */
export async function record(sc: Scenario): Promise<Recording> {
  const office = await startOffice();
  const s = new Session(office);
  let recording: Recording;
  try {
    await sc.run(s);
    recording = s.recording(sc.name);
  } catch (err) {
    throw new Error(`${sc.name}: ${(err as Error).message}\n--- the office said:\n${office.output()}`);
  } finally {
    await s.close();
    await office.stop();
  }
  // Whatever it sent, an office that crashed or raced (a Go build with -race) failed the scenario.
  if (/^panic:|WARNING: DATA RACE/m.test(office.output())) throw new Error(`${sc.name}: the office crashed or raced:\n${office.output()}`);
  return recording;
}

export const serialize = (r: Recording) => `${JSON.stringify(r, null, 1)}\n`;

/** Where a recording differs from its fixture, step by step, in words; empty when they match. */
export function differences(want: Recording, got: Recording): string[] {
  const out: string[] = [];
  const n = Math.max(want.steps.length, got.steps.length);
  for (let i = 0; i < n; i++) {
    const w = want.steps[i];
    const g = got.steps[i];
    if (!w || !g || w.step !== g.step) {
      out.push(`step ${i + 1}: expected "${w?.step}", ran "${g?.step}"`);
      continue;
    }
    for (const part of ['sent', 'http', 'got'] as const) {
      const a = JSON.stringify(w[part], null, 1);
      const b = JSON.stringify(g[part], null, 1);
      if (a !== b) out.push(`step "${w.step}", ${part}:\n${lineDiff(a, b)}`);
    }
  }
  return out;
}

/** The lines that differ, the fixture's with - and the run's with + (a longest-common-subsequence diff). */
function lineDiff(a: string, b: string): string {
  const x = a.split('\n');
  const y = b.split('\n');
  const lcs = Array.from({ length: x.length + 1 }, () => new Array<number>(y.length + 1).fill(0));
  for (let i = x.length - 1; i >= 0; i--) for (let j = y.length - 1; j >= 0; j--) lcs[i][j] = x[i] === y[j] ? lcs[i + 1][j + 1] + 1 : Math.max(lcs[i + 1][j], lcs[i][j + 1]);
  const out: string[] = [];
  let i = 0;
  let j = 0;
  while ((i < x.length || j < y.length) && out.length < 60) {
    if (i < x.length && j < y.length && x[i] === y[j]) {
      i++;
      j++;
    } else if (j < y.length && (i === x.length || lcs[i][j + 1] >= lcs[i + 1][j])) out.push(`  + ${y[j++]}`);
    else out.push(`  - ${x[i++]}`);
  }
  return out.join('\n');
}

if (import.meta.url === `file://${process.argv[1]}`) {
  const update = process.argv.includes('--update');
  const only = process.argv.slice(2).filter((a) => !a.startsWith('--'));
  let failed = false;
  // On the Go office, the scenarios it plays: the ones whose part of the office it has ported.
  const go = !onNode();
  const todo = SCENARIOS.filter((x) => (only.length ? only.includes(x.name) : !go || x.go));
  if (go && !only.length) console.log(`not ported to Go yet: ${SCENARIOS.filter((x) => !x.go).map((x) => x.name).join(', ')}`);
  for (const sc of todo) {
    const got = await record(sc);
    if (update) {
      mkdirSync(FIXTURES, { recursive: true });
      writeFileSync(fixtureFile(sc.name), serialize(got));
      console.log(`recorded ${sc.name}: ${got.steps.length} steps`);
      continue;
    }
    const diff = differences(JSON.parse(readFileSync(fixtureFile(sc.name), 'utf8')) as Recording, got);
    console.log(`${diff.length ? '✗' : '✓'} ${sc.name}`);
    for (const d of diff) console.log(d);
    failed ||= diff.length > 0;
  }
  process.exit(failed ? 1 : 0);
}
