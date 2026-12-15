import * as THREE from 'three';
import { loadModel, type ModelName } from '../models';
import { toon } from '../toon';
import type { Worker } from './worker';

// A worker as a person: a low-poly humanoid (models/people/, from Polyfork) worn over the little
// Worker, whose own bean of a body is put away. The Worker still does everything it did (its name,
// its card, where it is, whether it's walking); the figure only follows: sitting at a desk, standing
// by a board, walking in or out, its hands on the keys while it works.

/** The humanoids there are to be, each with the clips below. */
export const PEOPLE = ['person-graduate', 'person-office-worker', 'person-light-suit', 'person-professor', 'person-salaryman', 'person-seated-worker', 'person-on-a-call', 'person-visitor'] as const satisfies readonly ModelName[];
/** The clips every one of them comes with (tests/people-model.test.ts checks), and each arm's bones, shoulder to hand, which typing moves. */
export const CLIPS = ['Sitting', 'Idle', 'Walk'] as const;
export const ARMS = ['LeftArm', 'LeftForeArm', 'LeftHand', 'RightArm', 'RightForeArm', 'RightHand'] as const;

type Clip = (typeof CLIPS)[number];

/** How tall the models are on their feet and in a seat (metres, as modelled), and how far back the Sitting clip sits them. */
const TALL = { Idle: 1.73, Walk: 1.73, Sitting: 1.28 };
const SIT_BACK = 0.29;
/** Where the Worker keeps the name over its own head, and how far over a figure's head it goes. */
const NAME_Y = 1.55;
const OVERHEAD = 0.12;
/** How far in toward the desk a sitting figure is pulled, off the back of its chair. */
const SIT_IN = 0.1;
/** Where its hands go while it types, from the floor under the figure's own origin (metres): out to each side, up at the desk's top, and ahead (the desk's edge is about at its origin). */
const KEYS = { side: 0.13, up: 0.84, ahead: 0.1 };
/** Seconds to ease from one clip to the next. */
const FADE = 0.3;

/** The models paint themselves: their colors are on their vertices. */
let paint: THREE.MeshToonMaterial | undefined;

const figures = new Map<Worker, Figure>();
const scale = new THREE.Vector3();

/** The same person for the same `seed` every time (a worker's name), spread over the ones there are. */
function pick(seed: string): ModelName {
  let h = 0;
  for (let i = 0; i < seed.length; i++) h = (h * 31 + seed.charCodeAt(i)) >>> 0;
  return PEOPLE[h % PEOPLE.length];
}

export class Figure {
  readonly root = new THREE.Group();
  /** On its feet when it isn't walking (a board agent, a subagent), rather than in a seat. */
  standing = false;
  /** How big it is: 1 is life size, whatever size the Worker it's on is drawn at. */
  size = 1;
  /** The name and the card over the Worker's head, and how high this last put each (see lift). */
  private drawn = 0;
  private lifted = new Map<THREE.Object3D, number>();
  private mixer: THREE.AnimationMixer | null = null;
  private actions = new Map<string, THREE.AnimationAction>();
  private playing: Clip | null = null;
  private arms: THREE.Object3D[] = [];
  private phase = Math.random() * Math.PI * 2;

  constructor(
    private worker: Worker,
    seed: string,
  ) {
    worker.root.add(this.root);
    void loadModel(pick(seed)).then(
      ({ scene, clips }) => {
        if (figures.get(worker) !== this) return; // gone while it loaded
        paint ??= new THREE.MeshToonMaterial({ vertexColors: true, gradientMap: (toon('#ffffff') as THREE.MeshToonMaterial).gradientMap });
        scene.traverse((o) => {
          const m = o as THREE.Mesh;
          if (!m.isMesh) return;
          m.material = paint!;
          m.castShadow = true;
          // Its bounds are its rest pose's: sat down or mid-stride it would be culled at the screen's edge.
          m.frustumCulled = false;
        });
        this.root.add(scene);
        this.mixer = new THREE.AnimationMixer(scene);
        for (const clip of clips) this.actions.set(clip.name, this.mixer.clipAction(clip));
        this.arms = ARMS.map((name) => scene.getObjectByName(name)).filter((b): b is THREE.Object3D => !!b);
        worker.body.visible = false;
      },
      // The model didn't load: the Worker keeps its own body (and this stays its figure, so it isn't asked for again each frame).
      () => void this.root.removeFromParent(),
    );
  }

  update(dt: number, t: number) {
    const { worker, root } = this;
    if (!this.mixer) return;
    const clip: Clip = worker.walking ? 'Walk' : this.standing ? 'Idle' : 'Sitting';
    if (clip !== this.playing) {
      const next = this.actions.get(clip);
      const last = this.playing && this.actions.get(this.playing);
      if (next) {
        next.reset().play();
        if (last) next.crossFadeFrom(last, FADE, false);
      }
      this.playing = clip;
    }
    // The Worker may hang in a seat up off the floor, and be drawn small: the figure is its own size, its feet on the floor.
    const seat = worker.root.parent;
    // (Against the biggest the Worker has been drawn: it shrinks away to nothing as it leaves, and the figure goes with it.)
    this.drawn = Math.max(this.drawn, worker.root.getWorldScale(scale).y);
    const k = this.size / this.drawn;
    const floor = seat ? -seat.position.y / seat.scale.y - worker.root.position.y : 0;
    root.scale.setScalar(k);
    root.position.set(0, floor, clip === 'Sitting' ? (SIT_BACK + SIT_IN) * k : 0);
    this.lift(floor + TALL[clip] * k + OVERHEAD - NAME_Y);
    this.mixer.update(dt);
    // At work in its seat: its hands come up to the keys and tap, one after the other.
    if (clip !== 'Sitting' || worker.status !== 'working' || this.arms.length < ARMS.length) return;
    root.updateWorldMatrix(true, true);
    const m = root.matrixWorld;
    for (const side of [0, 1]) {
      const tap = Math.max(0, Math.sin(t * 14 + this.phase + side * 2)) * 0.02;
      target.set((side ? -1 : 1) * KEYS.side, KEYS.up + tap, KEYS.ahead).divideScalar(this.size).applyMatrix4(m);
      reach(this.arms[side * 3], this.arms[side * 3 + 1], this.arms[side * 3 + 2], target);
    }
  }

  /**
   * Raises the name and the card over the Worker's head by `rise`, when the figure is taller than
   * the Worker. The Worker puts them back where it has them each frame it moves them, so only one it
   * has moved since is raised again.
   */
  private lift(rise: number) {
    if (rise <= 0) return;
    for (const c of this.worker.root.children) {
      if (!(c as THREE.Sprite).isSprite || this.lifted.get(c) === c.position.y) continue;
      c.position.y += rise;
      this.lifted.set(c, c.position.y);
    }
  }

  dispose() {
    this.mixer?.stopAllAction();
    this.root.removeFromParent();
    this.worker.body.visible = true;
    if (figures.get(this.worker) === this) figures.delete(this.worker);
  }
}

const target = new THREE.Vector3();
const [a, b, c, ab, ac, at, axis] = Array.from({ length: 7 }, () => new THREE.Vector3());
const [turn, world] = [new THREE.Quaternion(), new THREE.Quaternion()];
const angle = (u: THREE.Vector3, v: THREE.Vector3) => Math.acos(THREE.MathUtils.clamp(u.dot(v) / (u.length() * v.length() || 1), -1, 1));

/** Turns `bone` by `by` radians about `about`, an axis in the world. */
function swing(bone: THREE.Object3D, about: THREE.Vector3, by: number) {
  bone.getWorldQuaternion(world).invert();
  bone.quaternion.multiply(turn.setFromAxisAngle(axis.copy(about).applyQuaternion(world).normalize(), by));
  bone.updateWorldMatrix(false, true);
}

/**
 * Puts a hand on `to` (in the world), or as near as the arm reaches: the elbow bends the way it's
 * already bent until the hand is as far from the shoulder as `to` is, then the whole arm swings
 * round the shoulder to point at it. An arm that's dead straight has no way to bend, and is left.
 */
function reach(upper: THREE.Object3D, fore: THREE.Object3D, hand: THREE.Object3D, to: THREE.Vector3) {
  upper.getWorldPosition(a);
  fore.getWorldPosition(b);
  hand.getWorldPosition(c);
  const lab = a.distanceTo(b);
  const lbc = b.distanceTo(c);
  const lat = THREE.MathUtils.clamp(a.distanceTo(to), 0.05, (lab + lbc) * 0.98);
  const bend = ab.subVectors(b, a).cross(ac.subVectors(c, b));
  if (bend.lengthSq() < 1e-8) return;
  bend.normalize();
  // The elbow's angle now, and the one that puts the hand `lat` from the shoulder.
  const elbow = angle(ac.subVectors(a, b), at.subVectors(c, b));
  swing(fore, bend, elbow - Math.acos(THREE.MathUtils.clamp((lab * lab + lbc * lbc - lat * lat) / (2 * lab * lbc), -1, 1)));
  hand.getWorldPosition(c);
  ac.subVectors(c, a);
  at.subVectors(to, a);
  const off = angle(ac, at);
  if (off > 1e-4) swing(upper, ab.crossVectors(ac, at).normalize(), off);
}

/** The figure `worker` wears, put on it the first time it's asked for: the person `seed` picks. */
export function figureOf(worker: Worker, seed: string): Figure {
  let f = figures.get(worker);
  if (!f) figures.set(worker, (f = new Figure(worker, seed)));
  return f;
}

/** Every figure, each frame. One whose Worker has left the scene goes with it. */
export function updateFigures(dt: number, t: number) {
  for (const [worker, f] of figures) {
    if (worker.root.parent) f.update(dt, t);
    else f.dispose();
  }
}
