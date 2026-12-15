import test from 'node:test';
import assert from 'node:assert/strict';
import { readFileSync, readdirSync } from 'node:fs';
import { openModel } from './glb';

// The people in models/people/ (low-poly humanoids from Polyfork) against what world/character/figure.ts
// counts on: every file is credited and listed, and each has the clips it plays and the arm bones it moves.

const dir = new URL('../src/client/models/people/', import.meta.url);
const files = readdirSync(dir).filter((f) => f.endsWith('.glb')).map((f) => f.slice(0, -4));
const figure = readFileSync(new URL('../src/client/world/character/figure.ts', import.meta.url), 'utf8');
const models = readFileSync(new URL('../src/client/world/models.ts', import.meta.url), 'utf8');
const credits = readFileSync(new URL('CREDITS.md', dir), 'utf8');

/** The names in a `export const NAME = [...] as const` list in figure.ts. */
const listed = (name: string) => [...(new RegExp(`export const ${name} = \\[([^\\]]*)\\]`).exec(figure)?.[1] ?? '').matchAll(/'([^']+)'/g)].map((m) => m[1]);

test('every person is credited, loaded by name and one of the people a worker can be', () => {
  assert.ok(files.length >= 2, 'there are people');
  const people = listed('PEOPLE');
  for (const f of files) {
    assert.ok(credits.includes(`\`${f}.glb\``) && credits.includes(`https://polyfork.dev/asset/${f}`), `${f} has its credit line`);
    const name = new RegExp(`'(person-[\\w-]+)': \\{ url: (\\w+),`, 'g');
    const entry = [...models.matchAll(name)].find(([, , url]) => models.includes(`import ${url} from '../models/people/${f}.glb?url'`));
    assert.ok(entry, `${f} is in MODELS`);
    assert.ok(people.includes(entry[1]), `${entry[1]} is in PEOPLE`);
  }
  assert.equal(people.length, files.length, 'PEOPLE names no model that is not there');
});

test('each has the clips a figure plays and the arm bones typing moves', () => {
  const clips = listed('CLIPS');
  const arms = listed('ARMS');
  assert.ok(clips.length && arms.length);
  for (const f of files) {
    const { gltf, nodes } = openModel(`people/${f}`);
    const names = new Set(nodes.map((n) => n.name));
    for (const c of clips) assert.ok(gltf.animations?.some((a) => a.name === c), `${f} has the ${c} clip`);
    for (const b of [...arms, 'Hips', 'Head']) assert.ok(names.has(b), `${f} has a ${b} bone`);
    assert.ok(gltf.skins?.length, `${f} is skinned`);
  }
});
