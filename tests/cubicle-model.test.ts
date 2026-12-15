import test from 'node:test';
import assert from 'node:assert/strict';
import { Box3, Quaternion, Vector3 } from 'three';
import { DESK_SIZE } from '../src/shared/layout';
import { openModel } from './glb';

// cubicle.glb (exported by blender/scripts/build_cubicle.py) against what world/office/cubicles.ts counts
// on: each piece by name, a root of its own standing on the floor at its origin, the materials it
// paints, and sizes that fit round a desk.

const kit = openModel('cubicle');
const { gltf, nodes, byName } = kit;

const PIECES = ['partition', 'divider', 'pedestal', 'copier'];
/** CUBICLE_COLORS in world/office/cubicles.ts. */
const PAINTED = ['Fabric', 'Frame', 'Foot', 'NoteYellow', 'NoteOrange', 'Cabinet', 'Handle', 'CopierBody', 'CopierDark', 'CopierLed', 'Paper'];

function boundsOf(name: string): Box3 {
  const i = byName(name);
  const box = new Box3();
  for (const p of gltf.meshes[nodes[i].mesh ?? -1]?.primitives ?? []) {
    const a = gltf.accessors[p.attributes.POSITION];
    box.union(new Box3(new Vector3().fromArray(a.min!), new Vector3().fromArray(a.max!)).applyMatrix4(kit.worldMatrix(i)));
  }
  return box;
}

test('each piece is a root node of its own, standing on the floor at its origin, unturned', () => {
  assert.deepEqual(nodes.map((n) => n.name ?? '').sort(), [...PIECES].sort(), 'only the pieces, each named once');
  for (const name of PIECES) {
    const i = byName(name);
    assert.equal(kit.parentName(i), undefined, `${name} hangs from nothing`);
    const { at, turn } = kit.placed(i);
    assert.ok(at.length() < 1e-4 && turn.angleTo(new Quaternion()) < 1e-4, `${name} is at the origin, unturned`);
    const box = boundsOf(name);
    assert.ok(Math.abs(box.min.y) < 1e-3, `${name} stands on the floor (${box.min.y.toFixed(4)})`);
  }
});

test('its materials are the ones world/office/cubicles.ts paints, and only those', () => {
  const names = kit.materials();
  for (const m of PAINTED) assert.ok(names.includes(m), `a material called ${m}`);
  for (const m of names) assert.ok(PAINTED.includes(m), `${m} isn't a material the code knows (it would come out magenta)`);
});

test('the pieces fit round a desk', () => {
  const size = (name: string) => boundsOf(name).getSize(new Vector3());
  const partition = size('partition');
  assert.ok(Math.abs(partition.x - DESK_SIZE.width) < 0.01, `the partition is a desk wide (${partition.x.toFixed(3)})`);
  assert.ok(partition.y > DESK_SIZE.height + 0.3 && partition.y < 1.5, `it stands over the desk, under a standing eye (${partition.y.toFixed(3)})`);
  const divider = size('divider');
  assert.ok(divider.z > DESK_SIZE.depth && divider.z < DESK_SIZE.depth + 0.6, `the divider runs the desk's depth and a little past (${divider.z.toFixed(3)})`);
  const pedestal = size('pedestal');
  assert.ok(pedestal.y < DESK_SIZE.height - 0.1 && pedestal.z < DESK_SIZE.depth, `the pedestal goes under a desk (${pedestal.y.toFixed(3)} tall, ${pedestal.z.toFixed(3)} deep)`);
});
