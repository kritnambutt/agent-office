import * as THREE from 'three';
import { DESKS, DESK_SIZE, FLOOR } from '../../../shared/layout';
import { palette, piece } from '../models';
import type { Fixture } from './fixture';

// The desk pods' cubicle kit, modelled in Blender (blender/scripts/build_cubicle.py), each a piece of
// cubicle.glb (see piece()): a fabric partition down the middle of each pod, between the desks that
// stand back to back, a divider between neighbours and at each end, a drawer pedestal under every
// desk, and the copier by the south wall. The colors are the ones the script previews them in.
const CUBICLE_COLORS = {
  Fabric: '#2f5d62',
  Frame: '#e9dfc6',
  Foot: '#5c6470',
  NoteYellow: '#ffd166',
  NoteOrange: '#f4a261',
  Cabinet: '#cfd4da',
  Handle: '#5c6470',
  CopierBody: '#e6e8eb',
  CopierDark: '#3a3f4b',
  CopierLed: '#52d273',
  Paper: '#fffaf3',
};
const paintCubicle = palette(CUBICLE_COLORS);

/** Where the copier stands: against the south wall in the west corner, facing the room. */
export const COPIER = { x: -15.2, z: FLOOR.maxZ - 0.5, width: 1.0, depth: 0.7, height: 0.93 } as const;
/** How far a divider's middle is out from the middle of its desk, toward the chair: it starts at the partition. */
const DIVIDER_OUT = 0.75 - DESK_SIZE.depth / 2;

/** The cubicles round the room's desks (the back office's and the bean bags stay open), and the copier. */
export const cubicles: Fixture = () => {
  const group = new THREE.Group();
  const put = (part: string, x: number, z: number, rotY: number) => {
    const p = piece('cubicle', part, paintCubicle);
    p.position.set(x, 0, z);
    p.rotation.y = rotY;
    group.add(p);
  };
  const dividers = new Set<string>();
  for (const d of DESKS) {
    // Out from the desk toward its chair, and along the desk to the worker's right.
    const out = { x: Math.sin(d.rotY), z: Math.cos(d.rotY) };
    const along = { x: Math.cos(d.rotY), z: -Math.sin(d.rotY) };
    // One partition per pair back to back: the far row's desk has it, along its back edge.
    if (Math.cos(d.rotY) < 0) put('partition', d.x - out.x * (DESK_SIZE.depth / 2), d.z - out.z * (DESK_SIZE.depth / 2), d.rotY);
    // A divider at each end of the desk, shared with the neighbour's.
    for (const side of [-1, 1]) {
      const x = d.x + along.x * side * (DESK_SIZE.width / 2) + out.x * DIVIDER_OUT;
      const z = d.z + along.z * side * (DESK_SIZE.width / 2) + out.z * DIVIDER_OUT;
      const key = `${x.toFixed(2)},${z.toFixed(2)}`;
      if (dividers.has(key)) continue;
      dividers.add(key);
      put('divider', x, z, d.rotY);
    }
    // Its drawers, under the desk to the worker's left, their fronts to the chair.
    put('pedestal', d.x - along.x * 0.78, d.z - along.z * 0.78, d.rotY);
  }
  put('copier', COPIER.x, COPIER.z, Math.PI);
  // shortcut: only the copier is in the way; a divider's 0.45 m past the desk's edge can be walked through. Give them colliders if that reads wrong.
  const hw = COPIER.width / 2;
  const hd = COPIER.depth / 2;
  return { group, colliders: [{ minX: COPIER.x - hw, maxX: COPIER.x + hw, minZ: COPIER.z - hd, maxZ: COPIER.z + hd, top: COPIER.height }] };
};
