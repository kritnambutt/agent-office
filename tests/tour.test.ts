import test from 'node:test';
import assert from 'node:assert/strict';
import { EN } from '../src/client/features/tour/copy.js';
import { TH } from '../src/client/features/tour/copy-th.js';
import { defaultLang } from '../src/client/features/tour/seen.js';
import { shotFor, type Room } from '../src/client/features/tour/shot.js';
import { STEPS, stepsFor, type TourCopy, type WorldTarget } from '../src/client/features/tour/steps.js';
import { spotFor } from '../src/client/features/tour/targets.js';
import { HELP_ROWS } from '../src/client/ui/help.js';
import { BUILTIN_MAPS, OFFICE_PLAN, planMap, type MapPlan } from '../src/shared/maps/index.js';

const LANGS: [string, TourCopy][] = [
  ['en', EN],
  ['th', TH],
];

/** Every bit of text a step shows, in one language. */
function textsOf(copy: TourCopy): string[] {
  return Object.values(copy.steps).flatMap((s) => [s.title, ...(s.body ?? []), ...(s.keys ?? []).flat(), s.foot ?? '', ...Object.values(s.pin ?? {})]);
}

test('every step has its words in every language, laid out the same way', () => {
  for (const [lang, copy] of LANGS) {
    assert.deepEqual(Object.keys(copy.steps).sort(), STEPS.map((s) => s.id).sort(), `${lang}: one entry per step`);
    for (const step of STEPS) {
      const words = copy.steps[step.id];
      assert.ok(words.title.trim(), `${lang}/${step.id} has a title`);
      assert.ok(words.body?.length || words.keys?.length, `${lang}/${step.id} says something`);
      const en = EN.steps[step.id];
      assert.equal(words.body?.length ?? 0, en.body?.length ?? 0, `${lang}/${step.id}: as many paragraphs as in English`);
      assert.equal(words.keys?.length ?? 0, en.keys?.length ?? 0, `${lang}/${step.id}: as many keys as in English`);
      assert.deepEqual(Object.keys(words.pin ?? {}).sort(), Object.keys(en.pin ?? {}).sort(), `${lang}/${step.id}: the same pins as in English`);
    }
    for (const t of textsOf(copy)) assert.equal(t.split('**').length % 2, 1, `${lang}: unbalanced ** in "${t}"`);
    assert.equal(copy.ui.count(3, 12).includes('3') && copy.ui.count(3, 12).includes('12'), true);
  }
});

test('a step that flies somewhere has a pin label for what it can land on', () => {
  // A step about a worker lands on a free desk when nobody's hired yet.
  const lands: Record<WorldTarget, WorldTarget[]> = { desk: ['desk'], worker: ['worker', 'desk'], meeting: ['meeting'], pulls: ['pulls'] };
  for (const [lang, copy] of LANGS) {
    for (const step of STEPS) {
      if (!step.world) continue;
      for (const is of lands[step.world]) assert.ok(copy.steps[step.id].pin?.[is], `${lang}/${step.id} has a pin for ${is}`);
    }
  }
});

test('the keys the tour teaches are the office’s own keys', () => {
  const helpKeys = HELP_ROWS.flatMap(([k]) => k.split(/\s*\/\s*/));
  for (const step of STEPS) {
    for (const [key] of EN.steps[step.id].keys ?? []) {
      if (!/^([A-Z]|Tab)$/.test(key) || key === 'H' || key === 'I') continue;
      assert.ok(helpKeys.includes(key), `${step.id}: ${key} isn't in the controls help`);
    }
  }
});

test('the overview step is only there in an office that has the overview', () => {
  assert.ok(!stepsFor({ overview: false }).some((s) => s.id === 'overview'));
  assert.ok(stepsFor({ overview: true }).some((s) => s.id === 'overview'));
  assert.equal(stepsFor({ overview: true }).length, STEPS.length);
  assert.equal(stepsFor({ overview: false })[0].id, 'welcome');
  assert.equal(stepsFor({ overview: false }).at(-1)?.id, 'start');
});

test('the camera stays inside the room, a little back from what it looks at and above it', () => {
  const room: Room = { bounds: OFFICE_PLAN.bounds, height: OFFICE_PLAN.height };
  const { minX, maxX, minZ, maxZ } = room.bounds;
  const spots = [
    { x: minX, y: 1, z: minZ },
    { x: maxX, y: 2, z: maxZ },
    { x: 0, y: 1, z: 0 },
    { x: OFFICE_PLAN.boards.pulls.x, y: OFFICE_PLAN.boards.pulls.y, z: OFFICE_PLAN.boards.pulls.z },
  ];
  for (const at of spots) {
    for (const shot of [undefined, { back: 8.5, up: 1.2 }, { back: 30, up: 30 }]) {
      const { from, look } = shotFor(at, room, shot);
      assert.ok(from.x > minX && from.x < maxX && from.z > minZ && from.z < maxZ, `inside the walls: ${JSON.stringify(from)}`);
      assert.ok(from.y >= 1.2 && from.y < room.height, `under the ceiling: ${from.y}`);
      assert.ok(look.y < at.y, 'looks a little under it, so it sits above the card');
      assert.ok(Math.hypot(from.x - at.x, from.z - at.z) > 0.5 || from.y > at.y + 1, 'not inside it');
    }
  }
});

test('every map has somewhere for the tour to look, and a step about a worker falls back on a free desk', () => {
  const plans: MapPlan[] = [OFFICE_PLAN, ...BUILTIN_MAPS.map((c) => planMap(c))];
  for (const plan of plans) {
    const desk = spotFor('desk', plan, new Set());
    assert.ok(desk, `${plan.id} has a free desk`);
    assert.equal(spotFor('worker', plan, new Set())?.is, 'desk', `${plan.id}: no workers yet, so a free desk`);
    const first = plan.desks.find((d) => !d.station && !d.room && !d.beanbag)!;
    const busy = spotFor('worker', plan, new Set([first.id]));
    assert.equal(busy?.is, 'worker');
    assert.deepEqual([busy?.at.x, busy?.at.z], [first.x, first.z]);
    assert.notDeepEqual([spotFor('desk', plan, new Set([first.id]))?.at.x, spotFor('desk', plan, new Set([first.id]))?.at.z], [first.x, first.z], `${plan.id}: the free desk isn't the taken one`);
    assert.ok(spotFor('pulls', plan, new Set()), `${plan.id} has a pull requests board`);
  }
  const meeting = spotFor('meeting', OFFICE_PLAN, new Set());
  assert.ok(meeting && meeting.at.x > 10 && meeting.at.z > 8, 'the office’s meeting room, in its south-east corner');
});

test('the tour starts in Thai for a browser set to Thai, else in English', () => {
  assert.equal(defaultLang(['th-TH', 'en-US']), 'th');
  assert.equal(defaultLang(['en-GB', 'th']), 'th');
  assert.equal(defaultLang(['en-US']), 'en');
  assert.equal(defaultLang([]), 'en');
});
