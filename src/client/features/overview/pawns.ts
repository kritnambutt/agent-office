// The workers on the overview's model of the building: a low-poly figure each, in the worker's color,
// on a ring that says how it's doing. Its subagents are smaller ones standing behind it. A figure
// pops up where it's hired (or spawned), a finished subagent pales, and one that leaves rises and
// fades out.
import * as THREE from 'three';
import { MOODS, type Mood } from './model';
import { lambert } from './plate';

/** How long a figure takes to pop up, and to fade out. */
const APPEAR_S = 0.55;
const LEAVE_S = 0.9;

const BODY = new THREE.CylinderGeometry(0.2, 0.44, 0.95, 6);
const HEAD = new THREE.IcosahedronGeometry(0.31, 0);
const RING = new THREE.RingGeometry(0.62, 0.9, 20);
const RIPPLE = new THREE.RingGeometry(0.85, 1, 24);
const SHADOW = new THREE.CircleGeometry(0.5, 12);
const BAG = new THREE.IcosahedronGeometry(0.6, 0);
const FLAG = new THREE.OctahedronGeometry(0.22, 0);
for (const g of [RING, RIPPLE, SHADOW]) g.rotateX(-Math.PI / 2);

export interface PawnLook {
  color: string;
  mood: Mood;
  /** A subagent: smaller, and pale once it's done. */
  sub?: boolean;
  /** A finished subagent, still standing there until its parent's work is looked at. */
  ghost?: boolean;
  /** On a bean bag. */
  beanbag?: boolean;
}

/** One figure. `key` is its worker's id, with its own after a colon for a subagent. */
export class Pawn {
  readonly root = new THREE.Group();
  /** What a click on it lands on. */
  readonly hit: THREE.Mesh;
  private readonly figure = new THREE.Group();
  private readonly body: THREE.MeshLambertMaterial;
  private readonly head: THREE.MeshLambertMaterial;
  private readonly ring: THREE.MeshBasicMaterial;
  private readonly ringMesh: THREE.Mesh;
  private readonly ripple: THREE.MeshBasicMaterial;
  private readonly rippleMesh: THREE.Mesh;
  private readonly shadow: THREE.MeshBasicMaterial;
  private readonly flag: THREE.Mesh;
  private readonly flagMat: THREE.MeshBasicMaterial;
  private bag?: THREE.Mesh;
  private look: PawnLook;
  private age = 0;
  private leaving = -1;
  private readonly size: number;
  private readonly phase = Math.random() * Math.PI * 2;
  selected = false;
  hovered = false;

  constructor(
    readonly key: string,
    look: PawnLook,
  ) {
    this.look = look;
    this.size = look.sub ? 0.95 : 1.65;
    this.body = lambert({ transparent: true });
    this.head = lambert({ transparent: true });
    this.ring = new THREE.MeshBasicMaterial({ transparent: true, depthWrite: false });
    this.ripple = new THREE.MeshBasicMaterial({ transparent: true, depthWrite: false, color: '#ffffff' });
    this.shadow = new THREE.MeshBasicMaterial({ transparent: true, depthWrite: false, color: '#000000', opacity: 0.18 });
    this.flagMat = new THREE.MeshBasicMaterial({ transparent: true });
    const body = new THREE.Mesh(BODY, this.body);
    body.position.y = 0.475;
    const head = new THREE.Mesh(HEAD, this.head);
    head.position.y = 1.2;
    this.flag = new THREE.Mesh(FLAG, this.flagMat);
    this.flag.position.y = 2.05;
    this.figure.add(body, head, this.flag);
    this.figure.scale.setScalar(this.size);
    this.ringMesh = new THREE.Mesh(RING, this.ring);
    this.ringMesh.position.y = 0.03;
    this.ringMesh.scale.setScalar(this.size);
    this.rippleMesh = new THREE.Mesh(RIPPLE, this.ripple);
    this.rippleMesh.position.y = 0.05;
    const shadow = new THREE.Mesh(SHADOW, this.shadow);
    shadow.position.y = 0.02;
    shadow.scale.setScalar(this.size);
    // Bigger than the figure, so a small one far off is still easy to click.
    this.hit = new THREE.Mesh(new THREE.CylinderGeometry(0.75 * this.size, 0.75 * this.size, 1.8 * this.size, 8), new THREE.MeshBasicMaterial({ visible: false }));
    this.hit.position.y = 0.9 * this.size;
    this.hit.userData.pawn = this;
    this.root.add(shadow, this.ringMesh, this.rippleMesh, this.figure, this.hit);
    this.setLook(look);
  }

  setLook(look: PawnLook) {
    this.look = look;
    const base = new THREE.Color(look.color);
    // A subagent is a paler one of its parent; a finished one is nearly grey.
    if (look.sub) base.lerp(new THREE.Color('#ffffff'), 0.28);
    if (look.ghost || look.mood === 'asleep') base.lerp(new THREE.Color('#9aa1ab'), 0.7);
    this.body.color.copy(base);
    this.head.color.set(look.ghost || look.mood === 'asleep' ? '#c9ccd1' : '#f3d3b4');
    const mood = look.ghost ? '#8d99ae' : MOODS[look.mood].color;
    this.ring.color.set(mood);
    this.flagMat.color.set(mood);
    this.flag.visible = !look.ghost && (look.mood === 'asking' || look.mood === 'review');
    if (look.beanbag && !this.bag) {
      this.bag = new THREE.Mesh(BAG, lambert({ color: '#e07a5f', transparent: true }));
      this.bag.scale.set(1.3, 0.55, 1.3);
      this.bag.position.y = 0.3;
      this.root.add(this.bag);
    }
  }

  /** Starts it fading out; update() says when it has gone. */
  leave() {
    if (this.leaving < 0) this.leaving = 0;
  }

  get gone(): boolean {
    return this.leaving >= LEAVE_S;
  }

  get isLeaving(): boolean {
    return this.leaving >= 0;
  }

  /** Where its label goes: over its head. */
  top(out: THREE.Vector3): THREE.Vector3 {
    return this.root.getWorldPosition(out).setY(out.y + (this.flag.visible ? 2.45 : 1.75) * this.size);
  }

  update(dt: number, t: number) {
    this.age += dt;
    const { mood, ghost } = this.look;
    // Popping up: out of the floor and a little past its size, with a ring spreading out from under it.
    const a = Math.min(1, this.age / APPEAR_S);
    const pop = a < 1 ? 1 + 2.7 * Math.pow(a - 1, 3) + 1.7 * Math.pow(a - 1, 2) : 1;
    let alpha = ghost ? 0.5 : mood === 'asleep' ? 0.6 : 1;
    let lift = 0;
    if (this.leaving >= 0) {
      this.leaving += dt;
      const k = Math.min(1, this.leaving / LEAVE_S);
      alpha *= 1 - k;
      lift = k * k * 1.6 * this.size;
    }
    const busy = mood === 'working' && !ghost && this.leaving < 0;
    const bob = busy ? Math.abs(Math.sin(t * 4.2 + this.phase)) * 0.12 : 0;
    this.figure.scale.setScalar(this.size * Math.max(0.001, pop) * (this.hovered || this.selected ? 1.12 : 1));
    this.figure.position.y = lift + bob * this.size;
    this.body.opacity = this.head.opacity = alpha;
    this.flagMat.opacity = alpha * (mood === 'asking' ? 0.55 + 0.45 * Math.abs(Math.sin(t * 5)) : 1);
    this.flag.rotation.y = t * 2;
    // The ring breathes while it works, and stands out when it's picked.
    const pulse = busy ? 1 + 0.12 * Math.sin(t * 4.2 + this.phase) : 1;
    this.ringMesh.scale.setScalar(this.size * pulse * (this.selected ? 1.35 : 1));
    this.ring.opacity = alpha * (this.selected ? 1 : busy ? 0.85 : 0.6);
    this.shadow.opacity = 0.18 * alpha;
    const r = Math.min(1, this.age / 0.9);
    this.rippleMesh.visible = r < 1;
    this.rippleMesh.scale.setScalar(this.size * (0.6 + r * 2.4));
    this.ripple.opacity = (1 - r) * 0.8;
    if (this.bag) (this.bag.material as THREE.Material).opacity = alpha;
  }

  dispose() {
    this.root.removeFromParent();
    for (const m of [this.body, this.head, this.ring, this.ripple, this.shadow, this.flagMat]) m.dispose();
    this.hit.geometry.dispose();
    (this.hit.material as THREE.Material).dispose();
    (this.bag?.material as THREE.Material | undefined)?.dispose();
  }
}
