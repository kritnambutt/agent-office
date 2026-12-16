import * as THREE from 'three';
import type { Look } from './figure-look';
import { Shape, shade, type Ring } from './figure-shape';

// A low-poly person's head: a faceted skull that narrows to the chin, hair, ears, a nose, and a face
// made of a few small blocks (eyes, brows, a mouth) that the figure moves to blink and to show how its
// work is going. The chin is at y = 0, where the neck holds it, and the face looks along +z.

/** The mouths a face can wear, one at a time. */
export const MOUTHS = ['flat', 'smile', 'frown', 'open'] as const;
export type Mouth = (typeof MOUTHS)[number];

export interface Face {
  /** Both eyes, about the line through them: squashed in y to blink or to smile. */
  eyes: THREE.Mesh;
  /** Each brow about its own middle: the left (+x), then the right. */
  brows: [THREE.Mesh, THREE.Mesh];
  mouths: Record<Mouth, THREE.Mesh>;
}

/** How much bigger than life the head is: a stylised head reads from across the room. */
export const HEAD_SCALE = 1.1;
/** The top of a skull above its chin, before that scale, and what hair adds on top. */
export const SKULL = 0.262;
export const HAIR_RISE = 0.03;

const INK = 0x2a2026;
const SKULL_RINGS: Ring[] = [
  { y: 0, w: 0.09, d: 0.095, z: 0.02, c: 0.18 },
  { y: 0.05, w: 0.158, d: 0.168, z: 0.01, c: 0.18 },
  { y: 0.11, w: 0.186, d: 0.2, c: 0.18 },
  { y: 0.19, w: 0.19, d: 0.208, z: -0.003, c: 0.18 },
  { y: 0.24, w: 0.166, d: 0.186, z: -0.005, c: 0.2 },
  { y: SKULL, w: 0.1, d: 0.12, z: -0.005, c: 0.2 },
];
/** Where the face's blocks sit: just proud of the skull's front. */
const FRONT = 0.103;
const EYE = { x: 0.043, y: 0.137 };
const BROW_Y = 0.17;
const MOUTH_Y = 0.06;

/** The hair over the crown, from the hairline up. */
const crown = (s: Shape, c: number, rise = 0) =>
  s.loft([{ y: 0.212, w: 0.2, d: 0.214, z: -0.006 }, { y: 0.256 + rise, w: 0.19, d: 0.2, z: -0.008 }, { y: 0.292 + rise, w: 0.12, d: 0.13, z: -0.012 }], c);
/** The hair down the back of the head and round behind the ears, to `nape`. */
const back = (s: Shape, c: number, nape = 0.06) =>
  s.loft([{ y: nape, w: 0.15, d: 0.06, z: -0.085 }, { y: 0.13, w: 0.2, d: 0.1, z: -0.066 }, { y: 0.2, w: 0.207, d: 0.16, z: -0.036 }, { y: 0.226, w: 0.2, d: 0.2, z: -0.01 }], c);

const HAIR: Record<Look['hair'], (s: Shape, c: number) => void> = {
  bald: () => {},
  balding: (s, c) => back(s, c),
  buzz: (s, c) => {
    back(s, c, 0.09);
    s.loft([{ y: 0.214, w: 0.196, d: 0.212, z: -0.006 }, { y: 0.25, w: 0.176, d: 0.194, z: -0.006 }, { y: 0.272, w: 0.11, d: 0.128, z: -0.006 }], c);
  },
  short: (s, c) => {
    back(s, c);
    crown(s, c);
    s.box(0.16, 0.032, 0.03, c, 0, 0.226, 0.094);
  },
  side: (s, c) => {
    back(s, c);
    crown(s, c);
    s.at(0.02, 0.228, 0.094, 0, 0, -0.24, () => s.box(0.17, 0.045, 0.034, c));
  },
  quiff: (s, c) => {
    back(s, c);
    crown(s, c);
    s.at(0, 0.262, 0.07, -0.35, 0, 0, () => s.loft([{ y: -0.04, w: 0.16, d: 0.07 }, { y: 0.04, w: 0.13, d: 0.09 }], c));
  },
  bob: (s, c) => {
    back(s, c, 0.0);
    crown(s, c);
    for (const sx of [-1, 1]) s.loft([{ y: 0.0, w: 0.04, d: 0.13, x: sx * 0.1, z: -0.03 }, { y: 0.215, w: 0.035, d: 0.17, x: sx * 0.094, z: -0.01 }], c);
    s.box(0.17, 0.04, 0.03, c, 0, 0.222, 0.094);
  },
  long: (s, c) => {
    crown(s, c);
    s.loft([{ y: -0.17, w: 0.2, d: 0.05, z: -0.09 }, { y: 0.0, w: 0.21, d: 0.08, z: -0.085 }, { y: 0.13, w: 0.2, d: 0.1, z: -0.066 }, { y: 0.2, w: 0.207, d: 0.16, z: -0.036 }, { y: 0.226, w: 0.2, d: 0.2, z: -0.01 }], c);
    for (const sx of [-1, 1]) s.loft([{ y: -0.12, w: 0.035, d: 0.08, x: sx * 0.1, z: -0.03 }, { y: 0.215, w: 0.035, d: 0.17, x: sx * 0.094, z: -0.01 }], c);
    s.at(-0.03, 0.226, 0.094, 0, 0, 0.2, () => s.box(0.12, 0.035, 0.03, c));
  },
  ponytail: (s, c) => {
    back(s, c);
    crown(s, c);
    s.box(0.16, 0.026, 0.03, c, 0, 0.226, 0.094);
    s.at(0, 0.215, -0.115, 0.55, 0, 0, () => s.loft([{ y: -0.24, w: 0.03, d: 0.03 }, { y: -0.1, w: 0.065, d: 0.06 }, { y: 0.01, w: 0.055, d: 0.055 }], c));
  },
  bun: (s, c) => {
    back(s, c);
    crown(s, c);
    s.box(0.16, 0.026, 0.03, c, 0, 0.226, 0.094);
    s.gem(0.058, c, 0, 0.285, -0.075);
  },
  curly: (s, c) => {
    back(s, c, 0.08);
    // Lumps over the crown and round the sides, the same ones every time.
    for (let i = 0; i < 13; i++) {
      const a = i * 2.4;
      const out = i < 4 ? 0.035 : 0.088;
      s.gem(0.056, i % 3 === 1 ? shade(c, 1.12) : c, Math.cos(a) * out, i < 4 ? 0.272 : 0.225 + (i % 2) * 0.03, Math.sin(a) * out - 0.012 - (Math.sin(a) > 0.5 ? 0.02 : 0), 0.9);
    }
  },
};

/** The head `look` has, on `paint`, and its face on `detail` (the same paint, without the office's outline round each small block). */
export function buildHead(look: Look, paint: THREE.Material, detail: THREE.Material): { group: THREE.Group; face: Face; triangles: number } {
  const { skin, hairColor: hc } = look;
  const group = new THREE.Group();
  const skull = new THREE.Group();
  skull.scale.setScalar(HEAD_SCALE);
  group.add(skull);

  const s = new Shape().loft(SKULL_RINGS, skin);
  for (const sx of [-1, 1]) s.box(0.022, 0.05, 0.032, shade(skin, 0.94), sx * 0.096, 0.126, -0.004);
  s.loft([{ y: 0.094, w: 0.032, d: 0.03, z: FRONT - 0.002, c: 0.2 }, { y: 0.146, w: 0.018, d: 0.008, z: FRONT - 0.008, c: 0.2 }], shade(skin, 0.9));
  HAIR[look.hair](s, hc);
  const bearded = look.beard === 'full';
  if (bearded) s.loft([{ y: -0.014, w: 0.1, d: 0.1, z: 0.024 }, { y: 0.05, w: 0.17, d: 0.178, z: 0.012 }, { y: 0.086, w: 0.194, d: 0.19, z: 0.004 }, { y: 0.115, w: 0.198, d: 0.1, z: -0.03 }], hc);
  if (look.beard === 'goatee') s.loft([{ y: -0.012, w: 0.06, d: 0.03, z: 0.07 }, { y: 0.045, w: 0.08, d: 0.03, z: 0.086 }], hc);
  if (look.beard !== 'none') s.box(0.08, 0.016, 0.014, hc, 0, 0.08, FRONT - 0.001);
  if (look.glasses) {
    const z = FRONT + 0.008;
    for (const sx of [-1, 1]) {
      for (const sy of [-1, 1]) s.box(0.054, 0.007, 0.008, INK, sx * EYE.x, EYE.y + sy * 0.022, z);
      for (const side of [-1, 1]) s.box(0.007, 0.05, 0.008, INK, sx * EYE.x + side * 0.027, EYE.y, z);
      s.box(0.006, 0.008, 0.1, INK, sx * 0.099, EYE.y + 0.006, z - 0.052);
    }
    s.box(0.034, 0.007, 0.008, INK, 0, EYE.y + 0.008, z);
  }
  skull.add(new THREE.Mesh(s.geometry(), paint));
  let triangles = s.triangles;

  const part = (shape: Shape, x: number, y: number, z: number) => {
    const m = new THREE.Mesh(shape.geometry(), detail);
    m.position.set(x, y, z);
    skull.add(m);
    triangles += shape.triangles;
    return m;
  };
  const eyes = part(new Shape().box(0.026, 0.03, 0.006, INK, -EYE.x).box(0.026, 0.03, 0.006, INK, EYE.x), 0, EYE.y, FRONT);
  const brow = shade(hc, hc > 0x808080 ? 0.6 : 0.75);
  const brows = [1, -1].map((sx) => part(new Shape().box(0.05, 0.012, 0.008, look.hair === 'bald' && look.beard === 'none' ? shade(skin, 0.5) : brow), sx * EYE.x, BROW_Y, FRONT + 0.001)) as [THREE.Mesh, THREE.Mesh];
  // Where each rests, for what raises and lowers it (see applyFace).
  for (const b of brows) b.userData.y = BROW_Y;
  // A beard comes further forward than the skin does, and the mouth sits on it.
  const lip = shade(skin, 0.52);
  const mz = FRONT - 0.006 + (bearded ? 0.008 : 0);
  const corners = (dy: number) => new Shape().box(0.036, 0.01, 0.006, lip).box(0.012, 0.01, 0.006, lip, -0.024, dy).box(0.012, 0.01, 0.006, lip, 0.024, dy);
  const mouths = {
    flat: part(new Shape().box(0.046, 0.01, 0.006, lip), 0, MOUTH_Y, mz),
    smile: part(corners(0.008), 0, MOUTH_Y - 0.002, mz),
    frown: part(corners(-0.008), 0, MOUTH_Y + 0.002, mz),
    open: part(new Shape().box(0.034, 0.026, 0.006, 0x5a1f24).box(0.02, 0.008, 0.007, 0xe8697a, 0, -0.008), 0, MOUTH_Y - 0.002, mz),
  };
  for (const name of MOUTHS) mouths[name].visible = name === 'flat';
  return { group, face: { eyes, brows, mouths }, triangles };
}
