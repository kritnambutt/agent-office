import * as THREE from 'three';
import { toon } from '../toon';
import { HAIR_RISE, HEAD_SCALE, SKULL, buildHead, type Face } from './figure-head';
import type { Look } from './figure-look';
import { Shape, shade, type Ring } from './figure-shape';

// A low-poly person's body: faceted solids with human proportions (long legs, a body that widens to the
// shoulders, arms to mid-thigh), each moving part its own mesh on a joint, so elbows and knees bend. It's
// built in code from a Look, about 1.76 m tall at height 1, its feet at y = 0 and facing +z. The original
// of this builder is the low-poly people of the Animation Tool (engine/look-lowpoly.js), reshaped from
// plain boxes into tapered, chamfered solids and dressed for an office.

/** The lengths between joints (metres, at height 1), which the poses count on (figure-pose.ts). */
export const BONES = {
  /** The hip joints below the hips' own origin, and the waist above it. */
  hipDrop: 0.04,
  waist: 0.09,
  thigh: 0.4,
  shin: 0.37,
  /** The sole under the ankle, and how far the heel and the toe are behind and ahead of it. */
  sole: 0.09,
  heel: 0.085,
  toe: 0.2,
  /** The shoulders and the neck above the waist. */
  shoulder: 0.36,
  neck: 0.47,
  upperArm: 0.27,
  /** The elbow to the middle of the hand. */
  foreArm: 0.29,
} as const;
/** How high the hips are with both legs straight, and how tall the person is to the top of their hair. */
export const HIP_HEIGHT = BONES.hipDrop + BONES.thigh + BONES.shin + BONES.sole;
export const TALL = HIP_HEIGHT + BONES.waist + BONES.neck + (SKULL + HAIR_RISE) * HEAD_SCALE;

/** A limb's three joints: shoulder, elbow, hand; or hip, knee, ankle. */
export interface Limb {
  root: THREE.Group;
  mid: THREE.Group;
  end: THREE.Group;
}

export interface Body {
  /** At the feet, scaled to the person's height. */
  root: THREE.Group;
  hips: THREE.Group;
  spine: THREE.Group;
  head: THREE.Group;
  /** The left one (+x, as the person faces +z), then the right. */
  arms: [Limb, Limb];
  legs: [Limb, Limb];
  face: Face;
  look: Look;
  triangles: number;
}

const SH = BONES.shoulder;
const DARK = 0x2b2d42;
const PAPER = 0xf4f1ea;
let paints: { paint: THREE.Material; detail: THREE.Material } | undefined;

/** The one material every person is drawn with (their colours are on their faces), and its twin for small details, which the office's outline skips. */
function materials() {
  if (paints) return paints;
  const gradientMap = (toon('#ffffff') as THREE.MeshToonMaterial).gradientMap;
  const paint = new THREE.MeshToonMaterial({ vertexColors: true, gradientMap });
  const detail = new THREE.MeshToonMaterial({ vertexColors: true, gradientMap });
  detail.userData.outlineParameters = { visible: false };
  return (paints = { paint, detail });
}

/** The torso from the waist (y = 0) to the base of the neck, `b` broad and `sh` across the shoulders. */
const torsoRings = (b: number, sh: number): Ring[] => [
  { y: 0, w: 0.31 * b, d: 0.2 * b },
  { y: 0.11, w: 0.325 * b, d: 0.21 * b },
  { y: 0.26, w: 0.38 * sh, d: 0.245 * b, z: 0.005 },
  { y: SH, w: 0.4 * sh, d: 0.22 * b },
  { y: SH + 0.05, w: 0.26 * sh, d: 0.17 },
  { y: SH + 0.07, w: 0.13, d: 0.13 },
];

/** The person `look` describes, standing straight. Pose it with figure-pose.ts. */
export function buildBody(look: Look): Body {
  const { paint, detail } = materials();
  const { skin, top, topColor, shirt, accent, pants, shoes, build: b } = look;
  const sh = look.shoulders * b;
  const thick = Math.sqrt(b);
  let triangles = 0;
  const part = (shape: Shape, parent: THREE.Object3D, mat = paint) => {
    const m = new THREE.Mesh(shape.geometry(), mat);
    m.castShadow = true;
    parent.add(m);
    triangles += shape.triangles;
    return m;
  };
  const joint = (parent: THREE.Object3D, x: number, y: number, z = 0) => {
    const g = new THREE.Group();
    g.position.set(x, y, z);
    // Swung forward first, then out to the side, then twisted about its own length (see figure-pose.ts).
    g.rotation.order = 'XZY';
    parent.add(g);
    return g;
  };

  const root = new THREE.Group();
  root.scale.setScalar(look.height);
  const hips = joint(root, 0, HIP_HEIGHT);
  const belt = shade(shoes === 0xe9e6df ? 0x4a3426 : shoes, 0.9);
  const knit = top === 'sweater' || top === 'hoodie';
  const pelvis = new Shape().loft([{ y: -0.105, w: 0.21 * b, d: 0.16 * b }, { y: -0.03, w: 0.34 * b, d: 0.21 * b }, { y: 0.05, w: 0.32 * b, d: 0.205 * b }, { y: BONES.waist, w: 0.31 * b, d: 0.2 * b }], [pants, pants, belt]);
  // A buckle, where the top is tucked in and the belt shows.
  if (!knit && top !== 'suit') pelvis.box(0.035, 0.03, 0.01, 0xc9b26b, 0, 0.07, 0.102 * b);
  part(pelvis, hips);

  // The torso, the neck, and what's on the front of the top.
  const spine = joint(hips, 0, BONES.waist);
  const rings = torsoRings(b, sh);
  const front = (y: number) => {
    const i = Math.max(1, rings.findIndex((r) => r.y >= y));
    const [lo, hi] = [rings[i - 1], rings[i]];
    const k = THREE.MathUtils.clamp((y - lo.y) / (hi.y - lo.y), 0, 1);
    return THREE.MathUtils.lerp((lo.z ?? 0) + lo.d / 2, (hi.z ?? 0) + hi.d / 2, k);
  };
  const t = new Shape();
  /** A flat strip down the front from y0 up to y1, lying on the torso, bent where the torso bends. */
  const strip = (x: number, y0: number, y1: number, w: number, color: number, lift = 0.004) => {
    const stops = [y0, ...rings.map((r) => r.y).filter((y) => y > y0 && y < y1), y1];
    for (let i = 0; i + 1 < stops.length; i++) {
      const [a, c] = [stops[i], stops[i + 1]];
      const [za, zc] = [front(a), front(c)];
      t.at(x, (a + c) / 2, (za + zc) / 2 + lift, Math.atan2(zc - za, c - a), 0, 0, () => t.box(w, Math.hypot(c - a, zc - za) + 0.002, 0.008, color));
    }
  };
  const hem = top === 'suit' ? [{ y: -0.08, w: 0.345 * b, d: 0.225 * b }] : knit ? [{ y: -0.05, w: 0.335 * b, d: 0.22 * b }] : [];
  t.loft([...hem, ...rings], hem.length && knit ? [shade(topColor, 0.84), topColor] : topColor);
  t.loft([{ y: SH + 0.045, w: 0.11, d: 0.115, z: -0.005 }, { y: SH + 0.135, w: 0.1, d: 0.105, z: -0.004 }], skin);
  const collar = (color: number, w = 0.16) => t.loft([{ y: SH + 0.049, w, d: w, z: -0.002 }, { y: SH + 0.093, w: w - 0.03, d: w - 0.022, z: -0.004 }], color);
  const tie = (color: number, from: number) => {
    strip(0, from, SH + 0.027, 0.036, color, 0.009);
    t.box(0.042, 0.03, 0.02, shade(color, 0.85), 0, SH + 0.041, front(SH + 0.041) + 0.006);
  };
  if (top === 'shirt' || top === 'tie') {
    collar(shade(topColor, 1.06));
    strip(0, 0.0, SH + 0.05, 0.024, shade(topColor, 0.9));
    if (top === 'tie') tie(accent, 0.12);
    else t.box(0.06, 0.05, 0.008, shade(topColor, 0.92), 0.09 * sh, 0.29, front(0.29) - 0.012);
  } else if (top === 'suit') {
    collar(shade(shirt, 1.04));
    strip(0, 0.21, SH + 0.05, 0.08, shirt, 0.003);
    for (const sx of [-1, 1]) strip(sx * 0.058, 0.18, SH + 0.05, 0.038, shade(topColor, 0.76), 0.008);
    tie(accent, 0.22);
    t.box(0.02, 0.02, 0.008, shade(topColor, 0.6), 0, 0.11, front(0.11) + 0.004);
  } else if (top === 'vest') {
    collar(shade(shirt, 1.04));
    strip(0, 0.28, SH + 0.05, 0.076, shirt, 0.003);
    tie(DARK, 0.29);
  } else if (top === 'sweater') {
    collar(shade(topColor, 0.84), 0.17);
  } else if (top === 'hoodie') {
    collar(shade(topColor, 0.88), 0.18);
    t.loft([{ y: SH - 0.035, w: 0.2, d: 0.05, z: -0.125 }, { y: SH + 0.075, w: 0.24, d: 0.1, z: -0.105 }, { y: SH + 0.115, w: 0.16, d: 0.06, z: -0.095 }], shade(topColor, 0.9));
    strip(0, 0.02, 0.11, 0.18 * b, shade(topColor, 0.86));
    for (const sx of [-1, 1]) strip(sx * 0.028, SH - 0.065, SH + 0.04, 0.009, PAPER, 0.006);
  } else {
    collar(shade(topColor, 0.86), 0.155);
  }
  if (look.lanyard) {
    const strap = topColor === accent ? DARK : accent;
    for (const sx of [-1, 1]) strip(sx * 0.042, 0.215, SH + 0.053, 0.012, strap, 0.012);
    strip(0, 0.14, 0.215, 0.058, PAPER, 0.013);
    strip(0, 0.195, 0.215, 0.058, strap, 0.015);
  }
  part(t, spine);

  const { group: head, face, triangles: headTriangles } = buildHead(look, paint, detail);
  head.position.y = BONES.neck;
  head.rotation.order = 'YXZ';
  spine.add(head);
  triangles += headTriangles;

  // Arms. A vest's sleeves are the shirt under it; a tee's stop above the elbow, and a rolled shirt's at it.
  const sleeve = top === 'vest' ? shirt : topColor;
  const bare = top === 'tee' || (look.rolled && (top === 'shirt' || top === 'tie' || top === 'vest'));
  const cuff = top === 'suit' ? shirt : knit ? shade(sleeve, 0.84) : shade(sleeve, 0.92);
  const arm = (sx: number): Limb => {
    const shoulder = joint(spine, sx * (0.2 * sh + 0.016), SH - 0.008);
    part(
      new Shape().loft(
        [{ y: 0.036, w: 0.07, d: 0.1 }, { y: -0.01, w: 0.116 * thick, d: 0.128 * thick }, { y: -0.13, w: 0.108 * thick, d: 0.116 * thick }, { y: -BONES.upperArm, w: 0.092 * thick, d: 0.1 * thick }],
        [sleeve, sleeve, top === 'tee' ? skin : sleeve],
      ),
      shoulder,
    );
    const elbow = joint(shoulder, 0, -BONES.upperArm);
    const lower = bare ? skin : sleeve;
    const f = new Shape().loft(
      [{ y: 0.02, w: 0.094 * thick, d: 0.102 * thick }, { y: -0.1, w: 0.09 * thick, d: 0.098 * thick }, { y: -0.2, w: 0.074 * thick, d: 0.082 * thick }, { y: -0.236, w: 0.07 * thick, d: 0.078 * thick }],
      [lower, lower, bare ? skin : cuff],
    );
    if (bare && top !== 'tee') f.loft([{ y: -0.005, w: 0.106 * thick, d: 0.114 * thick }, { y: 0.03, w: 0.104 * thick, d: 0.112 * thick }], shade(sleeve, 0.9));
    // A mitten of a hand, its palm to the thigh, and a thumb in front.
    f.loft([{ y: -0.35, w: 0.042, d: 0.08 }, { y: -0.29, w: 0.056, d: 0.102 }, { y: -0.236, w: 0.052, d: 0.074 }], skin);
    f.box(0.03, 0.055, 0.034, shade(skin, 0.97), -sx * 0.014, -0.288, 0.058);
    part(f, elbow);
    return { root: shoulder, mid: elbow, end: joint(elbow, 0, -BONES.foreArm) };
  };

  const sole = shoes === 0xe9e6df ? 0xcfcac0 : shade(shoes, 0.6);
  const leg = (sx: number): Limb => {
    const hip = joint(hips, sx * 0.088 * b, -BONES.hipDrop);
    part(new Shape().loft([{ y: 0.03, w: 0.165 * thick, d: 0.19 * thick }, { y: -0.15, w: 0.155 * thick, d: 0.176 * thick }, { y: -BONES.thigh, w: 0.126 * thick, d: 0.142 * thick }], pants), hip);
    const knee = joint(hip, 0, -BONES.thigh);
    part(new Shape().loft([{ y: 0.02, w: 0.126 * thick, d: 0.142 * thick }, { y: -0.16, w: 0.12 * thick, d: 0.138 * thick }, { y: -BONES.shin + 0.012, w: 0.112 * thick, d: 0.128 * thick }], pants), knee);
    const ankle = joint(knee, 0, -BONES.shin);
    part(
      new Shape().loft(
        [{ y: -BONES.sole, w: 0.112, d: BONES.heel + BONES.toe, z: (BONES.toe - BONES.heel) / 2, c: 0.2 }, { y: -0.066, w: 0.118, d: 0.29, z: 0.058 }, { y: -0.028, w: 0.112, d: 0.21, z: 0.022 }, { y: 0.012, w: 0.098, d: 0.128, z: -0.004 }],
        [sole, shoes, shoes],
      ),
      ankle,
    );
    return { root: hip, mid: knee, end: ankle };
  };

  return { root, hips, spine, head, arms: [arm(1), arm(-1)], legs: [leg(1), leg(-1)], face, look, triangles };
}
