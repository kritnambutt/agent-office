import * as THREE from 'three';
import type { WorkerAction, WorkerStatus } from '../../../shared/protocol';
import { isAsleep } from '../../../shared/status';
import { BONES, type Body } from './figure-body';
import { MOUTHS, type Mouth } from './figure-head';

// How the low-poly people move. A pose is a handful of numbers (joint angles in radians, a few
// distances in metres); an act is a pose that changes with time (walking, typing, waiting on you); and
// a figure is always some blend of acts, easing from one to the next. Nothing here is keyframed: every
// act is a function of time, so two people never move in step and nothing loops visibly.

/**
 * Every number in a pose. Angles are named for what they do, and are positive the way the name says:
 *  seat   0 on its feet (the hips as high as the legs hold them), 1 sat (the hips at the seat's height)
 *  ahead  the hips forward of where the figure stands, in metres
 *  lean, twist, sway   the hips tipped forward, turned to the left, rolled to the side
 *  bend, turn, tilt    the same for the body above the waist
 *  nod, look, roll     the head down, turned to the left, rolled to the side
 *  arm, out, in, elbow (L and R)   an arm swung forward, lifted out sideways, twisted inward, and its elbow bent
 *  leg, knee, foot (L and R)       a leg swung forward, its knee bent, and its toes up from level
 *  splay  the knees apart
 *  brow, scowl, eyes   the brows raised, their inner ends pulled down (negative: up, worried), the eyes open (1) to shut (0)
 */
export const JOINTS = [
  'seat', 'ahead', 'lean', 'twist', 'sway', 'bend', 'turn', 'tilt', 'nod', 'look', 'roll',
  'armL', 'outL', 'inL', 'elbowL', 'armR', 'outR', 'inR', 'elbowR',
  'legL', 'kneeL', 'footL', 'legR', 'kneeR', 'footR', 'splay',
  'brow', 'scowl', 'eyes',
] as const;
export type Pose = Record<(typeof JOINTS)[number], number>;

export const ACTS = ['stand', 'walk', 'busy', 'hail', 'type', 'read', 'test', 'web', 'despair', 'wait', 'rest', 'sleep'] as const;
export type Act = (typeof ACTS)[number];

/** What a figure is doing: on its way somewhere, on its feet or in a seat, and how its work is going. */
export interface Doing {
  walking: boolean;
  standing: boolean;
  status: WorkerStatus;
  action?: WorkerAction;
}

/** The act for what it's doing. */
export function actFor({ walking, standing, status, action }: Doing): Act {
  if (walking) return 'walk';
  if (isAsleep(status)) return standing ? 'stand' : 'sleep';
  if (status === 'needs_input') return standing ? 'hail' : 'wait';
  if (status !== 'working') return standing ? 'stand' : 'rest';
  if (standing) return 'busy';
  return action === 'read' ? 'read' : action === 'test' ? 'test' : action === 'web' ? 'web' : action === 'failing' ? 'despair' : 'type';
}

/** The mouth each act wears. */
export const MOUTH: Record<Act, Mouth> = { stand: 'smile', walk: 'flat', busy: 'flat', hail: 'open', type: 'flat', read: 'flat', test: 'flat', web: 'flat', despair: 'frown', wait: 'open', rest: 'smile', sleep: 'flat' };

/** Where a hand rests on the desk in front of a sitting figure (metres from the floor under it: to its left, up, ahead), and whether it taps there. */
export interface Spot {
  x: number;
  y: number;
  z: number;
  tap: boolean;
}
const KEY: Spot = { x: 0.13, y: 0.865, z: 0.67, tap: true };
const MOUSE: Spot = { x: -0.34, y: 0.835, z: 0.6, tap: false };
/** The hands an act puts on the desk: the left, then the right. The pose alone places the others. */
export const HANDS: Partial<Record<Act, [Spot | null, Spot | null]>> = {
  type: [KEY, { ...KEY, x: -KEY.x }],
  web: [KEY, MOUSE],
  read: [null, MOUSE],
};

const { sin, cos, max, abs, PI } = Math;
const REST: Pose = Object.fromEntries(JOINTS.map((j) => [j, j === 'eyes' ? 1 : 0])) as Pose;
/** A pose that's `p` where it says and at rest everywhere else. A joint named without its side ("arm") is both sides. */
function pose(p: Partial<Pose> & { arm?: number; out?: number; in?: number; elbow?: number; leg?: number; knee?: number; foot?: number }): Pose {
  const out = { ...REST };
  for (const [k, v] of Object.entries(p)) {
    if (k in out) (out as Record<string, number>)[k] = v as number;
    else for (const s of ['L', 'R']) if (!(`${k}${s}` in p)) (out as Record<string, number>)[`${k}${s}`] = v as number;
  }
  return out;
}

/** In a seat, whatever the hands are doing: the thighs out ahead, the shins down and the toes resting. */
const SAT = { seat: 1, leg: 1.42, knee: 1.5, foot: -0.32, splay: 0.07 };
const breath = (t: number, o: number) => 0.012 * sin(t * 1.6 + o);

/**
 * Each act's pose at `t` seconds. `o` is the figure's own offset in time, so no two are in step, and
 * `stride` is how far through its stride a walking one is (2π is two steps).
 */
const POSES: Record<Act, (t: number, o: number, stride: number) => Pose> = {
  stand: (t, o) =>
    pose({ bend: 0.02 + breath(t, o), sway: 0.02 * sin(t * 0.5 + o), look: 0.3 * sin(t * 0.37 + o), nod: 0.03 * sin(t * 0.6 + o), arm: 0.04 + 0.03 * sin(t * 0.9 + o), out: 0.07, elbow: 0.2, knee: 0.04, splay: 0.03, brow: 0.2 }),
  walk: (_t, _o, a) => {
    const leg = (a: number) => {
      const [swing, lift] = [sin(a), max(0, cos(a))];
      // The knee folds as the leg comes through, the heel lands toes up, and the toes trail as it pushes off.
      return { leg: 0.05 + 0.5 * swing + 0.16 * lift, knee: 0.1 + 1.05 * lift ** 1.3 + 0.12 * max(0, -swing), foot: 0.5 * max(0, swing - 0.55) - 0.45 * lift - 0.35 * max(0, -swing - 0.6) };
    };
    const [l, r] = [leg(a), leg(a + PI)];
    const s = sin(a);
    return pose({
      bend: 0.07, twist: -0.1 * s, turn: 0.24 * s, look: -0.14 * s, sway: 0.03 * cos(a), nod: 0.02,
      legL: l.leg, kneeL: l.knee, footL: l.foot, legR: r.leg, kneeR: r.knee, footR: r.foot,
      armL: -0.5 * s, armR: 0.5 * s, elbowL: 0.32 + 0.3 * max(0, -s), elbowR: 0.32 + 0.3 * max(0, s), out: 0.08, in: 0.12,
    });
  },
  // On its feet and at work: tapping at something held in front of it, glancing up now and then.
  busy: (t, o) => {
    const up = max(0, sin(t * 0.45 + o) - 0.8) * 5;
    return pose({ bend: 0.06 + breath(t, o), nod: 0.3 - 0.3 * up, look: 0.25 * up * sin(t * 0.2 + o), arm: 0.5, in: 0.55, out: 0.1, elbowL: 1.55 + 0.04 * sin(t * 13 + o), elbowR: 1.5 + 0.05 * sin(t * 11 + o + 2), knee: 0.04, splay: 0.03, sway: 0.015 * sin(t * 0.6 + o), brow: -0.3, scowl: 0.25 });
  },
  // On its feet and waiting on you: an arm up, waving.
  hail: (t, o) =>
    pose({ bend: breath(t, o), tilt: -0.05, look: 0.35 * sin(t * 0.8 + o), nod: -0.12, armL: 0.06, outL: 0.08, elbowL: 0.2, armR: 0.25, outR: 2.55 + 0.2 * sin(t * 7), elbowR: 0.55 + 0.25 * sin(t * 7 + 1), knee: 0.04, splay: 0.03, brow: 0.9 }),
  // The hands are put on the keys after the pose (HANDS): this is where the arms start from.
  type: (t, o) => pose({ ...SAT, ahead: 0.18, bend: 0.24 + breath(t, o), nod: 0.14 + 0.02 * sin(t * 0.7 + o), look: 0.04 * sin(t * 0.3 + o), arm: 0.75, out: 0.1, in: 0.3, elbow: 1.15, brow: -0.4, scowl: 0.3 }),
  // Reading: a hand on the mouse, the chin in the other, the eyes going along the lines.
  read: (t, o) =>
    pose({ ...SAT, ahead: 0.17, bend: 0.3 + breath(t, o), nod: 0.06, look: 0.12 * sin(t * 0.9 + o), roll: 0.05, armL: 1.0, outL: 0.05, inL: 0.6, elbowL: 2.4, armR: 0.7, outR: 0.2, inR: 0.1, elbowR: 1.1, brow: 0.2 }),
  // Watching its tests run: sat back with its arms folded.
  test: (t, o) => pose({ ...SAT, leg: 1.36, knee: 1.25, bend: -0.14 + breath(t, o), nod: 0.04 * sin(t * 1.1 + o), look: 0.06 * sin(t * 0.5 + o), arm: 0.45, out: 0.12, in: 1.15, elbowL: 1.75, elbowR: 1.6, brow: -0.2, scowl: 0.15 }),
  web: (t, o) => pose({ ...SAT, ahead: 0.18, bend: 0.24 + breath(t, o), nod: 0.08, look: 0.16 * sin(t * 0.7 + o), arm: 0.75, out: 0.1, in: 0.3, elbow: 1.15, brow: 0.3 }),
  // Its tests keep failing: its head in its hands.
  despair: (t, o) => pose({ ...SAT, ahead: 0.14, bend: 0.5 + breath(t, o), nod: 0.5, look: 0.07 * sin(t * 2 + o), arm: 1.35, out: 0.16, in: 0.3, elbow: 2.45, brow: -0.2, scowl: -0.9, eyes: 0.45 }),
  // Sat waiting on you: an arm up, waving, and looking round for you.
  wait: (t, o) =>
    pose({ ...SAT, ahead: 0.04, bend: -0.04 + breath(t, o), look: 0.4 * sin(t * 0.8 + o), nod: -0.1, armL: 0.42, outL: 0.08, inL: 0.22, elbowL: 1.0, armR: 0.3, outR: 2.5 + 0.2 * sin(t * 7), elbowR: 0.55 + 0.25 * sin(t * 7 + 1), brow: 0.9 }),
  // Nothing to do, or done: sat back, its hands on its knees, looking about.
  rest: (t, o) => pose({ ...SAT, bend: -0.1 + breath(t, o), look: 0.32 * sin(t * 0.33 + o), nod: 0.03 * sin(t * 0.5 + o), arm: 0.42, out: 0.08, in: 0.22, elbow: 1.0, brow: 0.25 }),
  // Its session has ended: slumped in its seat, asleep.
  sleep: (t, o) => pose({ ...SAT, ahead: 0.05, bend: 0.22 + 0.03 * sin(t * 0.9 + o), nod: 0.62, roll: 0.18, arm: 0.1, out: 0.1, elbow: 0.15, eyes: 0 }),
};

/** How much of each act a figure is in, which eases toward all of one. */
export type Blend = Map<Act, number>;

/** Moves `blend` toward all of `act`, `step` of the way (dt over the seconds a change takes). */
export function easeTo(blend: Blend, act: Act, step: number) {
  if (!blend.size) blend.set(act, 1);
  for (const a of new Set([...blend.keys(), act])) {
    const w = THREE.MathUtils.clamp((blend.get(a) ?? 0) + (a === act ? step : -step), 0, 1);
    if (w > 0) blend.set(a, w);
    else blend.delete(a);
  }
}

/** The pose a blend of acts makes at `t`, and the act there's most of. */
export function blended(blend: Blend, t: number, o: number, stride: number): { pose: Pose; most: Act } {
  const out = Object.fromEntries(JOINTS.map((j) => [j, 0])) as Pose;
  let [sum, most, top] = [0, 'stand' as Act, -1];
  for (const w of blend.values()) sum += w;
  for (const [act, w] of blend) {
    const p = POSES[act](t, o, stride);
    for (const j of JOINTS) out[j] += (p[j] * w) / sum;
    if (w > top) [most, top] = [act, w];
  }
  return { pose: sum ? out : { ...REST }, most };
}

/** How far the lowest point of a foot is below its hip joint, for a leg swung `leg`, bent `knee`, its toes `foot` up. */
function reachDown(leg: number, knee: number, foot: number): number {
  const sole = -BONES.sole * cos(foot);
  return BONES.thigh * cos(leg) + BONES.shin * cos(knee - leg) - Math.min(sole - BONES.heel * sin(foot), sole + BONES.toe * sin(foot));
}

/** How high `p` holds the hips of a figure on its feet: as high as puts its lower foot on the floor. */
export const hipsHeight = (p: Pose) => BONES.hipDrop + max(reachDown(p.legL, p.kneeL, p.footL), reachDown(p.legR, p.kneeR, p.footR));

/** Puts `body` in pose `p`. `seat` is how high its hips are when it's sat (in its own metres, see Figure). */
export function applyPose(body: Body, p: Pose, seat: number) {
  body.hips.position.set(0, THREE.MathUtils.lerp(hipsHeight(p), seat, p.seat), p.ahead);
  body.hips.rotation.set(p.lean, p.twist, p.sway);
  body.spine.rotation.set(p.bend, p.turn, p.tilt);
  body.head.rotation.set(p.nod, p.look, p.roll);
  for (const [i, s, side] of [[0, 1, 'L'], [1, -1, 'R']] as const) {
    const arm = body.arms[i];
    arm.root.rotation.set(-p[`arm${side}`], -s * p[`in${side}`], s * p[`out${side}`]);
    arm.mid.rotation.x = -p[`elbow${side}`];
    const leg = body.legs[i];
    leg.root.rotation.set(-p[`leg${side}`], 0, s * p.splay);
    leg.mid.rotation.x = p[`knee${side}`];
    // The foot's own tilt, whatever the leg above it is doing.
    leg.end.rotation.x = -p[`foot${side}`] + p[`leg${side}`] - p[`knee${side}`];
  }
}

/** Puts `p`'s expression and `mouth` on `body`'s face, its eyes `blink` of the way shut on top. */
export function applyFace(body: Body, p: Pose, mouth: Mouth, blink: number) {
  const { eyes, brows, mouths } = body.face;
  eyes.scale.y = max(0.1, p.eyes * (1 - blink));
  brows.forEach((b, i) => {
    b.position.y = (b.userData.y as number) + p.brow * 0.012 - abs(p.scowl) * 0.004;
    b.rotation.z = (i ? -1 : 1) * p.scowl * 0.5;
  });
  for (const name of MOUTHS) mouths[name].visible = name === mouth;
}

const [a, b, c, ab, ac, at, axis] = Array.from({ length: 7 }, () => new THREE.Vector3());
const [turnBy, world] = [new THREE.Quaternion(), new THREE.Quaternion()];
const angle = (u: THREE.Vector3, v: THREE.Vector3) => Math.acos(THREE.MathUtils.clamp(u.dot(v) / (u.length() * v.length() || 1), -1, 1));

/** Turns `bone` by `by` radians about `about`, an axis in the world. */
function swing(bone: THREE.Object3D, about: THREE.Vector3, by: number) {
  bone.getWorldQuaternion(world).invert();
  bone.quaternion.multiply(turnBy.setFromAxisAngle(axis.copy(about).applyQuaternion(world).normalize(), by));
  bone.updateWorldMatrix(false, true);
}

/**
 * Puts a hand on `to` (in the world), or as near as the arm reaches, `much` of the way from where the
 * pose has it: the elbow bends the way it's already bent until the hand is as far from the shoulder as
 * `to` is, then the whole arm swings round the shoulder to point at it. An arm that's dead straight has
 * no way to bend, and is left.
 */
export function reach({ root: upper, mid: fore, end: hand }: Body['arms'][number], to: THREE.Vector3, much = 1) {
  upper.getWorldPosition(a);
  fore.getWorldPosition(b);
  hand.getWorldPosition(c);
  if (much < 1) to.lerpVectors(c, to, much);
  const lab = a.distanceTo(b);
  const lbc = b.distanceTo(c);
  const lat = THREE.MathUtils.clamp(a.distanceTo(to), 0.05, (lab + lbc) * 0.98);
  const fold = ab.subVectors(b, a).cross(ac.subVectors(c, b));
  if (fold.lengthSq() < 1e-8) return;
  fold.normalize();
  // The elbow's angle now, and the one that puts the hand `lat` from the shoulder.
  const elbow = angle(ac.subVectors(a, b), at.subVectors(c, b));
  swing(fore, fold, elbow - Math.acos(THREE.MathUtils.clamp((lab * lab + lbc * lbc - lat * lat) / (2 * lab * lbc), -1, 1)));
  hand.getWorldPosition(c);
  ac.subVectors(c, a);
  at.subVectors(to, a);
  const off = angle(ac, at);
  if (off > 1e-4) swing(upper, ab.crossVectors(ac, at).normalize(), off);
}
