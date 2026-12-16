import test from 'node:test';
import assert from 'node:assert/strict';
import * as THREE from 'three';
import { BONES, HIP_HEIGHT, TALL, buildBody } from '../src/client/world/character/figure-body';
import { BEARDS, HAIRS, TOPS, lookOf, type Look } from '../src/client/world/character/figure-look';
import { ACTS, HANDS, actFor, applyPose, blended, easeTo, hipsHeight, reach, type Blend } from '../src/client/world/character/figure-pose';
import { Shape, hexOf } from '../src/client/world/character/figure-shape';

// The low-poly people (world/character/figure-*.ts): who each one is, what they're built of, and how they move.

const seeds = Array.from({ length: 200 }, (_, i) => `worker-${i}`);
const pose = (act: (typeof ACTS)[number], t = 1.3, stride = 0) => blended(new Map([[act, 1]]), t, 0.4, stride).pose;
/** The lowest and highest points of `obj`, as it's posed now. */
const span = (obj: THREE.Object3D) => {
  obj.updateWorldMatrix(true, true);
  const box = new THREE.Box3().setFromObject(obj, true);
  return [box.min.y, box.max.y];
};

test('a look is the same for the same seed and colour, and the seeds spread over every hair, top and beard', () => {
  assert.deepEqual(lookOf('pixel', '#ff6b6b'), lookOf('pixel', '#ff6b6b'));
  const looks = seeds.map((s) => lookOf(s));
  for (const [name, all] of [['hair', HAIRS], ['top', TOPS], ['beard', BEARDS]] as const) {
    assert.deepEqual([...new Set(looks.map((l) => l[name]))].sort(), [...all].sort(), `every ${name} turns up`);
  }
  assert.ok(new Set(looks.map((l) => JSON.stringify(l))).size > 190, 'hardly any two are alike');
});

test("everyone wears the worker's colour somewhere", () => {
  const mine = hexOf('#9b5de5');
  for (const s of seeds.slice(0, 60)) {
    const look = lookOf(s, '#9b5de5');
    assert.equal(look.accent, mine);
    const plain = look.top === 'sweater' || look.top === 'hoodie' || look.top === 'tee';
    assert.ok(plain ? look.topColor === mine : look.top === 'suit' || look.top === 'tie' || look.top === 'vest' || look.lanyard, `${s} (${look.top}) shows it`);
  }
});

test('a shape is flat faces that all look outward', () => {
  const g = new Shape().box(1, 2, 3, 0xff0000, 5, 5, 5).loft([{ y: 0, w: 1, d: 1 }, { y: 1, w: 0.5, d: 0.6, z: 0.2 }], [0x00ff00]).geometry();
  const [p, n] = [g.getAttribute('position'), g.getAttribute('normal')];
  assert.equal(p.count % 3, 0);
  assert.equal(g.index, null, 'no shared corners, so no smoothing');
  // The box: every face's normal points away from its middle.
  for (let i = 0; i < 36; i += 3) {
    const mid = new THREE.Vector3().fromBufferAttribute(p, i).add(new THREE.Vector3().fromBufferAttribute(p, i + 1)).add(new THREE.Vector3().fromBufferAttribute(p, i + 2)).divideScalar(3);
    assert.ok(new THREE.Vector3().fromBufferAttribute(n, i).dot(mid.sub(new THREE.Vector3(5, 5, 5))) > 0);
  }
});

test('every hair, top and beard builds a person who stands on the floor at their height, within the budget', () => {
  const base = lookOf('someone');
  const each: Look[] = [...HAIRS.map((hair) => ({ ...base, hair })), ...TOPS.map((top) => ({ ...base, top, lanyard: true, glasses: true })), ...BEARDS.map((beard) => ({ ...base, beard }))];
  for (const look of each) {
    const body = buildBody(look);
    applyPose(body, pose('stand'), 0);
    const [low, high] = span(body.root);
    const what = `${look.hair}, ${look.top}, ${look.beard}`;
    assert.ok(Math.abs(low) < 0.012, `${what}: its soles are on the floor (${low.toFixed(3)})`);
    assert.ok(Math.abs(high - TALL * look.height) < 0.07, `${what}: it's as tall as it says (${high.toFixed(2)} for ${(TALL * look.height).toFixed(2)})`);
    assert.ok(body.triangles > 600 && body.triangles < 2400, `${what}: ${body.triangles} triangles`);
  }
});

test('what a figure does follows what its worker is doing', () => {
  const at = (standing: boolean, status: Parameters<typeof actFor>[0]['status'], action?: Parameters<typeof actFor>[0]['action'], walking = false) => actFor({ walking, standing, status, action });
  assert.equal(at(false, 'working'), 'type');
  assert.equal(at(false, 'working', 'edit'), 'type');
  assert.equal(at(false, 'working', 'read'), 'read');
  assert.equal(at(false, 'working', 'test'), 'test');
  assert.equal(at(false, 'working', 'web'), 'web');
  assert.equal(at(false, 'working', 'failing'), 'despair');
  assert.equal(at(false, 'needs_input'), 'wait');
  assert.equal(at(false, 'done'), 'rest');
  assert.equal(at(false, 'idle'), 'rest');
  assert.equal(at(false, 'exited'), 'sleep');
  assert.equal(at(true, 'working'), 'busy');
  assert.equal(at(true, 'needs_input'), 'hail');
  assert.equal(at(true, 'done'), 'stand');
  assert.equal(at(false, 'working', 'read', true), 'walk', 'on its way somewhere, it walks whatever else');
});

test('one act eases into the next, and the blend is always a whole pose', () => {
  const blend: Blend = new Map();
  easeTo(blend, 'rest', 0.1);
  assert.deepEqual([...blend], [['rest', 1]], 'the first act is all there at once');
  easeTo(blend, 'type', 0.25);
  assert.deepEqual([...blend], [['rest', 0.75], ['type', 0.25]]);
  const mid = blended(blend, 2, 0, 0);
  assert.equal(mid.most, 'rest');
  assert.ok(mid.pose.seat > 0.999, 'between two sat acts it stays sat');
  for (let i = 0; i < 4; i++) easeTo(blend, 'type', 0.25);
  assert.deepEqual([...blend], [['type', 1]]);
  assert.deepEqual(blended(blend, 2, 0, 0).pose, blended(new Map([['type', 1]]), 2, 0, 0).pose);
});

test('walking, a foot is always on the floor and neither goes under it', () => {
  const body = buildBody(lookOf('walker'));
  let [lowest, highest] = [Infinity, -Infinity];
  for (let i = 0; i < 48; i++) {
    const p = pose('walk', 0, (i / 48) * Math.PI * 2);
    applyPose(body, p, 0);
    const [low] = span(body.root);
    assert.ok(Math.abs(low) < 0.02, `a foot is down at step ${i} (${low.toFixed(3)})`);
    lowest = Math.min(lowest, hipsHeight(p));
    highest = Math.max(highest, hipsHeight(p));
  }
  assert.ok(highest <= HIP_HEIGHT + 1e-9 && lowest > HIP_HEIGHT - 0.08, `the hips bob a little as it goes (${lowest.toFixed(3)} to ${highest.toFixed(3)})`);
});

test('sat, its hips are on the seat, its head is up and its knees are ahead of it', () => {
  const body = buildBody({ ...lookOf('sitter'), height: 1 });
  const seat = 0.55 + 0.085 + BONES.hipDrop;
  for (const act of ACTS.filter((a) => pose(a).seat === 1)) {
    applyPose(body, pose(act), seat);
    body.root.updateWorldMatrix(true, true);
    assert.ok(Math.abs(body.hips.position.y - seat) < 1e-9, `${act}: hips on the seat`);
    const knee = body.legs[0].mid.getWorldPosition(new THREE.Vector3());
    assert.ok(knee.z > body.hips.position.z + 0.3 && knee.y < 0.7, `${act}: knees out in front, under the desk`);
    assert.ok(span(body.root)[0] > -0.02, `${act}: nothing goes through the floor`);
    const head = body.head.getWorldPosition(new THREE.Vector3()).y;
    assert.ok(head > 1.0 && head < 1.3, `${act}: sat up, its chin ${head.toFixed(2)} m off the floor`);
  }
});

test('typing, both hands come down on the keys', () => {
  const body = buildBody({ ...lookOf('typist'), height: 1 });
  applyPose(body, pose('type'), 0.55 + 0.085 + BONES.hipDrop);
  body.root.updateWorldMatrix(true, true);
  HANDS.type!.forEach((spot, i) => {
    const to = new THREE.Vector3(spot!.x, spot!.y, spot!.z);
    reach(body.arms[i], to.clone());
    const hand = body.arms[i].end.getWorldPosition(new THREE.Vector3());
    assert.ok(hand.distanceTo(to) < 0.03, `hand ${i} is ${hand.distanceTo(to).toFixed(3)} m from its keys`);
  });
});
