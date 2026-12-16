import * as THREE from 'three';
import type { WorkerAction } from '../../../shared/protocol';
import { BONES, TALL, buildBody, type Body } from './figure-body';
import { HEAD_SCALE, SKULL, HAIR_RISE } from './figure-head';
import { lookOf } from './figure-look';
import { HANDS, MOUTH, actFor, applyFace, applyPose, blended, easeTo, reach, type Blend } from './figure-pose';
import type { Worker } from './worker';

// A worker as a person: a low-poly human, built in code (figure-body.ts) and unlike any other (figure-look.ts),
// worn over the little Worker, whose own bean of a body is put away. The Worker still does everything it
// did (its name, its card, where it is, whether it's walking); the figure only follows, and acts out how
// the work is going (figure-pose.ts): walking in or out, typing, reading, watching its tests, waiting on
// you with a hand up, sat back when it's done.

/** How high a seat's top is above the Worker's own origin in it (the desks' chairs), in the seat's metres. */
const SEAT_TOP = 0.15;
/** The hips of someone sat, above the top of the seat (metres, at height 1): half a thigh, and the joint. */
const SAT_ON = 0.085 + BONES.hipDrop;
/** Where the Worker keeps the name over its own head, and how far over a figure's head it goes. */
const NAME_Y = 1.55;
const OVERHEAD = 0.24;
/** Seconds to ease from one act to the next. */
const FADE = 0.35;
/** How far two steps carry someone of height 1 (metres), and how fast one walks on the spot when the Worker says it's walking but isn't getting anywhere. */
const STRIDE = 1.45;
const PACE = 1.1;
/** Seconds between blinks, at least and at most, and how long one takes. */
const BLINK = { least: 1.8, most: 5.5, takes: 0.14 };

const figures = new Map<Worker, Figure>();
const scale = new THREE.Vector3();
const [now, hand] = [new THREE.Vector3(), new THREE.Vector3()];

export class Figure {
  readonly root = new THREE.Group();
  /** On its feet when it isn't walking (a board agent, a subagent), rather than in a seat. */
  standing = false;
  /** How big it is: 1 is life size, whatever size the Worker it's on is drawn at. */
  size = 1;
  /** What its latest tool call was, to act out while it works (see WorkerInfo.action). */
  action: WorkerAction | undefined;
  readonly body: Body;
  /** The name and the card over the Worker's head, and how high this last put each (see lift). */
  private drawn = 0;
  private lifted = new Map<THREE.Object3D, number>();
  private blend: Blend = new Map();
  /** Its own offset in time, so no two figures breathe, look about or type in step. */
  private offset = Math.random() * 40;
  private stride = 0;
  private last: THREE.Vector3 | null = null;
  private blinkIn = Math.random() * BLINK.most;

  constructor(
    private worker: Worker,
    seed: string,
  ) {
    this.body = buildBody(lookOf(seed, worker.color));
    this.root.add(this.body.root);
    worker.root.add(this.root);
    worker.body.visible = false;
  }

  update(dt: number, t: number) {
    const { worker, root, body } = this;
    const tall = body.look.height;
    // The Worker may hang in a seat up off the floor, and be drawn small: the figure is its own size, its feet on the floor.
    const seat = worker.root.parent;
    // (Against the biggest the Worker has been drawn: it shrinks away to nothing as it leaves, and the figure goes with it.)
    this.drawn = Math.max(this.drawn, worker.root.getWorldScale(scale).y);
    const k = this.size / this.drawn;
    const floor = seat ? -seat.position.y / seat.scale.y - worker.root.position.y : 0;
    root.scale.setScalar(k);
    root.position.set(0, floor, 0);

    // How far it has come since the last frame sets how far through its stride it is, so its feet don't slide.
    worker.root.getWorldPosition(now);
    const moved = this.last ? Math.hypot(now.x - this.last.x, now.z - this.last.z) : 0;
    (this.last ??= new THREE.Vector3()).copy(now);
    if (worker.walking) this.stride += (Math.max(moved < 1 ? moved : 0, PACE * dt * 0.5) / (STRIDE * this.size * tall)) * Math.PI * 2;

    easeTo(this.blend, actFor({ walking: worker.walking, standing: this.standing, status: worker.status, action: this.action }), dt / FADE);
    const { pose, most } = blended(this.blend, t, this.offset, this.stride);
    // The seat's top, in the figure's own metres, and its hips on it.
    const hips = ((seat?.position.y ?? 0.4) + SEAT_TOP) / (this.size * tall) + SAT_ON;
    applyPose(body, pose, hips);
    this.blinkIn -= dt;
    if (this.blinkIn < -BLINK.takes) this.blinkIn = BLINK.least + Math.random() * (BLINK.most - BLINK.least);
    applyFace(body, pose, MOUTH[most], this.blinkIn < 0 ? Math.sin((-this.blinkIn / BLINK.takes) * Math.PI) : 0);
    this.lift(floor + (body.hips.position.y + BONES.waist + BONES.neck + (SKULL + HAIR_RISE) * HEAD_SCALE) * tall * k + OVERHEAD - NAME_Y);

    // At work in its seat: its hands on the keys (or the mouse), tapping one after the other.
    let on = false;
    for (const [act, w] of this.blend) {
      const spots = HANDS[act];
      if (!spots) continue;
      if (!on) root.updateWorldMatrix(true, true);
      on = true;
      spots.forEach((spot, i) => {
        if (!spot) return;
        const tap = spot.tap ? Math.max(0, Math.sin(t * 14 + this.offset + i * 2)) * 0.022 : Math.sin(t * 1.3 + this.offset) * 0.012;
        hand.set(spot.x + (spot.tap ? 0 : tap), spot.y + (spot.tap ? tap : 0), spot.z).applyMatrix4(root.matrixWorld);
        reach(body.arms[i], hand, w);
      });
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
    this.root.removeFromParent();
    // Its colours are on its own geometry (the materials are everyone's).
    this.root.traverse((o) => (o as THREE.Mesh).geometry?.dispose());
    this.worker.body.visible = true;
    if (figures.get(this.worker) === this) figures.delete(this.worker);
  }
}

/** How tall the tallest figure stands (metres), for what frames one. */
export const FIGURE_TALL = TALL;

/** The figure `worker` wears, put on it the first time it's asked for: the person `seed` makes, in the worker's colour. */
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
