// The overview's flying camera: the real office, the floor you're on, seen from above as you'd see it
// walking round it (the same room, furniture and people), with the building cut off over head height
// so you look down into it. Drag to move over the floor, wheel to come down close or go back up, and
// drag with the right button (or Q and E) to turn. A click on a worker picks it.
import * as THREE from 'three';
import { wingLevel, wingMinZ } from '../../../shared/layout';
import type { Ctx } from '../../core/context';
import { isTyping } from '../../player';
import { store } from '../../state';
import { h } from '../../ui/dom';
import { MOODS, moodOf, type FloorSummary } from './model';
import { standAt } from './plate';

/** Everything over this height (m above the floor) is cut away: the ceiling, the loft, the floors above. */
const CUT = 2.8;
/** A narrower lens than walking round has: from up there the room keeps its shape. */
export const FLY_FOV = 36;
/** How near the camera comes to what it looks at, and how steeply it looks down from there and from high up. */
const NEAR = 7;
const PITCH_NEAR = 0.56;
const PITCH_FAR = 1.02;
/** Round to the east of due south, like the building's map. */
const HOME_YAW = 0.26;
/** Meters a second the keys move it, per meter of distance; and radians a second they turn it. */
const KEY_PAN = 0.9;
const KEY_TURN = 1.6;
/** From this far off, a worker's name is on a label of its own (nearer, its card in the room is readable). */
const LABELS_FROM = 15;

interface View {
  x: number;
  z: number;
  d: number;
  yaw: number;
}

interface Spot {
  id: string;
  x: number;
  z: number;
  tag: HTMLElement;
}

export class FlyCam {
  private readonly cut = new THREE.Plane(new THREE.Vector3(0, -1, 0), CUT);
  private readonly tags = h('div.ov-tags');
  private readonly spots = new Map<string, Spot>();
  private readonly ring: THREE.Mesh;
  private readonly v = new THREE.Vector3();
  private readonly held = new Set<string>();
  private view: View = { x: 0, z: 0, d: 30, yaw: HOME_YAW };
  private goal: View = { ...this.view };
  private drag: { x: number; y: number; moved: boolean; turn: boolean } | null = null;
  private offs: (() => void)[] = [];
  private selected: string | null = null;
  private wasBeforeRender: THREE.Scene['onBeforeRender'] | null = null;
  private on: { pick(worker: string | null): void } = { pick: () => {} };
  /** The part of the screen the floor is fitted into. */
  private frame: HTMLElement | null = null;
  active = false;

  constructor(private readonly ctx: Ctx) {
    const mat = new THREE.MeshBasicMaterial({ color: '#ff7b54', transparent: true, opacity: 0.9, depthWrite: false, side: THREE.DoubleSide });
    mat.userData.outlineParameters = { visible: false };
    this.ring = new THREE.Mesh(new THREE.RingGeometry(0.95, 1.12, 40).rotateX(-Math.PI / 2), mat);
    this.ring.visible = false;
    this.ring.renderOrder = 5;
    // The camera's the overview's from once you've moved, each frame it's open; and a narrower lens.
    ctx.ticks.add('play', ({ dt, t }) => this.active && this.tick(dt, t));
    ctx.view.add({ fov: (fov) => (this.active ? FLY_FOV : fov) });
    // The haze is set for someone walking round: from up here the far side of the floor would be lost in it.
    ctx.ticks.add('env', () => this.active && this.clearHaze());
    // While it's up the camera's the overview's: you stand where you were, in view, and your hands are down.
    ctx.activities.add({ id: 'overview', active: () => this.active, stop: () => {}, takesCamera: true, hidesHands: true });
  }

  /** Whether there's a floor under you to fly over: not up on the roof, nor on the way to another floor. */
  canFly(): boolean {
    return !!store.floor && !this.ctx.upTop() && !this.ctx.trip();
  }

  /**
   * Takes off from where you're standing, over `stage` (where it's steered from, and the labels drawn);
   * the floor is fitted into `frame`, the part of the screen nothing's drawn over. A click on a worker
   * goes to `pick`.
   */
  open(stage: HTMLElement, pick: (worker: string | null) => void, frame: HTMLElement = stage) {
    if (this.active) return;
    const { ctx } = this;
    this.on = { pick };
    this.frame = frame;
    this.active = true;
    const p = ctx.player;
    this.view = { x: p.pos.x, z: p.pos.z, d: NEAR, yaw: p.camYaw };
    this.goal = this.home();
    // The short way round to the view it settles in.
    this.goal.yaw += Math.round((this.view.yaw - this.goal.yaw) / (Math.PI * 2)) * Math.PI * 2;
    ctx.renderer.clippingPlanes = [this.cut];
    // The toon outline is drawn with materials of its own, which have to be told to be cut as well.
    const scene = ctx.scene;
    this.wasBeforeRender = scene.onBeforeRender;
    scene.onBeforeRender = (...args) => {
      this.wasBeforeRender?.apply(scene, args);
      cutOutlines(scene);
    };
    scene.add(this.ring);
    stage.append(this.tags);

    const listen = <K extends keyof WindowEventMap>(el: Window | HTMLElement, type: K, fn: (e: WindowEventMap[K]) => void, opts?: AddEventListenerOptions) => {
      el.addEventListener(type, fn as EventListener, opts);
      this.offs.push(() => el.removeEventListener(type, fn as EventListener, opts));
    };
    listen(stage, 'pointerdown', (e) => {
      if (e.target !== stage) return;
      this.drag = { x: e.clientX, y: e.clientY, moved: false, turn: e.button === 2 || e.shiftKey };
      stage.setPointerCapture(e.pointerId);
    });
    listen(stage, 'pointermove', (e) => this.moved(e));
    listen(stage, 'pointerup', (e) => {
      const click = this.drag && !this.drag.moved && !this.drag.turn;
      this.drag = null;
      if (click) this.on.pick(this.workerAt(e.clientX, e.clientY));
    });
    listen(stage, 'contextmenu', (e) => e.preventDefault());
    listen(
      stage,
      'wheel',
      (e) => {
        e.preventDefault();
        this.goal.d = THREE.MathUtils.clamp(this.goal.d * Math.exp(e.deltaY * 0.0013), NEAR, this.home().d * 1.25);
      },
      { passive: false },
    );
    listen(window, 'keydown', (e) => !isTyping(e) && !e.metaKey && !e.ctrlKey && this.held.add(e.code));
    listen(window, 'keyup', (e) => this.held.delete(e.code));
    listen(window, 'blur', () => this.held.clear());
  }

  /** Lands: the camera's yours again, and the building is whole. */
  close() {
    if (!this.active) return;
    this.active = false;
    const { ctx } = this;
    ctx.renderer.clippingPlanes = [];
    ctx.scene.onBeforeRender = this.wasBeforeRender ?? (() => {});
    this.wasBeforeRender = null;
    this.ring.removeFromParent();
    this.ring.visible = false;
    for (const off of this.offs) off();
    this.offs = [];
    this.held.clear();
    this.drag = null;
    this.on = { pick: () => {} };
    this.frame = null;
    for (const s of this.spots.values()) s.tag.remove();
    this.spots.clear();
    this.tags.remove();
  }

  /** The workers on the floor it's over, as they are now: a label each, and where a click finds them. */
  setFloor(f: FloorSummary | undefined) {
    const world = this.ctx.world();
    const seen = new Set<string>();
    for (const w of f?.workers ?? []) {
      const desk = world.desks.get(w.info.deskId);
      if (!desk) continue;
      const at = standAt(desk.def);
      let s = this.spots.get(w.info.id);
      if (!s) {
        const tag = h('button.ov-tag', { type: 'button' });
        const id = w.info.id;
        tag.addEventListener('click', () => this.on.pick(id));
        this.tags.append(tag);
        this.spots.set(id, (s = { id, x: at.x, z: at.z, tag }));
      }
      s.x = at.x;
      s.z = at.z;
      seen.add(s.id);
      const mood = moodOf(w.info);
      s.tag.replaceChildren(h('b', {}, w.info.name), h('span', {}, w.info.task?.name ?? (mood === 'idle' ? 'Idle' : mood === 'asleep' ? 'Asleep' : (w.info.activity ?? ''))));
      s.tag.dataset.mood = mood;
      s.tag.style.setProperty('--mood', MOODS[mood].color);
    }
    for (const [id, s] of this.spots) {
      if (seen.has(id)) continue;
      s.tag.remove();
      this.spots.delete(id);
    }
    this.select(this.selected, false);
  }

  /** Marks a worker as the one picked, and (with `go`) comes down over its desk. */
  select(worker: string | null, go = true) {
    this.selected = worker;
    const s = worker ? this.spots.get(worker) : undefined;
    for (const o of this.spots.values()) o.tag.classList.toggle('on', o === s);
    this.ring.visible = !!s;
    if (!s) return;
    this.ring.position.set(s.x, 0.06, s.z);
    if (go) this.goal = { ...this.goal, x: s.x, z: s.z, d: Math.min(this.goal.d, 13) };
  }

  /** Back up to where the whole floor is in view. */
  goHome() {
    const yaw = this.goal.yaw;
    this.goal = { ...this.home(), yaw };
  }

  /** The view that has the whole floor in it, the back office too if it's built. */
  private home(): View {
    const b = this.ctx.plan().bounds;
    const wing = this.ctx.inOffice() ? wingLevel(store.floors.find((f) => f.id === store.floor)?.wing) : 0;
    const north = wing ? wingMinZ(wing) : b.minZ;
    const w = b.maxX - b.minX + 3;
    const deep = b.maxZ - north + 3;
    const { width, height } = this.rect(this.frame);
    const half = Math.tan(THREE.MathUtils.degToRad(FLY_FOV / 2));
    // Turned round by HOME_YAW, the floor's corners spread wider across the screen and deeper into it,
    // and its depth is foreshortened from PITCH_FAR (the walls' tops stand up into the view). The lens
    // spans the window's height, of which the stage is only part (the header, and the panel beside it).
    const across = w * Math.cos(HOME_YAW) + deep * Math.sin(HOME_YAW);
    const into = (w * Math.sin(HOME_YAW) + deep * Math.cos(HOME_YAW)) * Math.sin(PITCH_FAR) + CUT * Math.cos(PITCH_FAR);
    const perMeter = 2 * half / window.innerHeight;
    const d = Math.max(into / height, across / width) / perMeter;
    return { x: (b.minX + b.maxX) / 2, z: (north + b.maxZ) / 2, d: d * 1.08, yaw: HOME_YAW };
  }

  /** Where `el` is on the screen (the whole window, when it isn't there). */
  private rect(el: Element | null | undefined) {
    const r = el?.getBoundingClientRect();
    return { width: Math.max(1, r?.width ?? window.innerWidth), height: Math.max(1, r?.height ?? window.innerHeight), left: r?.left ?? 0, top: r?.top ?? 0 };
  }

  /** How steeply it looks down from `d` away: nearly level with the desks close up, well above from afar. */
  private pitch(d: number): number {
    return THREE.MathUtils.lerp(PITCH_NEAR, PITCH_FAR, THREE.MathUtils.smoothstep(d, NEAR + 2, 34));
  }

  private moved(e: PointerEvent) {
    const g = this.drag;
    if (!g) return;
    const dx = e.clientX - g.x;
    const dy = e.clientY - g.y;
    if (!g.moved && Math.hypot(dx, dy) < 5) return;
    g.moved = true;
    g.x = e.clientX;
    g.y = e.clientY;
    if (g.turn) {
      this.goal.yaw = this.view.yaw -= dx * 0.006;
      return;
    }
    // The floor follows the mouse: across the screen, and into it (further for a pixel, seen at a slant).
    const perPx = (2 * this.view.d * Math.tan(THREE.MathUtils.degToRad(FLY_FOV / 2))) / window.innerHeight;
    this.pan(-dx * perPx, (-dy * perPx) / Math.sin(this.pitch(this.view.d)), true);
  }

  /** Moves over the floor: `across` to the camera's right, `back` towards it. */
  private pan(across: number, back: number, now = false) {
    const { yaw } = this.view;
    const b = this.ctx.plan().bounds;
    const x = THREE.MathUtils.clamp(this.goal.x + across * Math.cos(yaw) + back * Math.sin(yaw), b.minX - 14, b.maxX + 14);
    const z = THREE.MathUtils.clamp(this.goal.z - across * Math.sin(yaw) + back * Math.cos(yaw), b.minZ - 20, b.maxZ + 14);
    this.goal.x = x;
    this.goal.z = z;
    if (now) Object.assign(this.view, { x, z });
  }

  private tick(dt: number, t: number) {
    const k = this.held;
    const any = (...codes: string[]) => codes.some((c) => k.has(c));
    const step = this.goal.d * KEY_PAN * dt;
    const across = (any('KeyD', 'ArrowRight') ? 1 : 0) - (any('KeyA', 'ArrowLeft') ? 1 : 0);
    const back = (any('KeyS', 'ArrowDown') ? 1 : 0) - (any('KeyW', 'ArrowUp') ? 1 : 0);
    if (across || back) this.pan(across * step, back * step);
    const turn = (any('KeyE') ? 1 : 0) - (any('KeyQ') ? 1 : 0);
    if (turn) this.goal.yaw += turn * KEY_TURN * dt;
    const zoom = (any('Minus', 'NumpadSubtract', 'KeyF') ? 1 : 0) - (any('Equal', 'NumpadAdd', 'KeyR') ? 1 : 0);
    if (zoom) this.goal.d = THREE.MathUtils.clamp(this.goal.d * Math.exp(zoom * 1.4 * dt), NEAR, this.home().d * 1.25);

    const ease = 1 - Math.exp(-dt * 6);
    const v = this.view;
    v.x += (this.goal.x - v.x) * ease;
    v.z += (this.goal.z - v.z) * ease;
    v.d += (this.goal.d - v.d) * ease;
    v.yaw += (this.goal.yaw - v.yaw) * ease;

    const cam = this.ctx.camera;
    const pitch = this.pitch(v.d);
    cam.position.set(v.x + Math.sin(v.yaw) * Math.cos(pitch) * v.d, 1 + Math.sin(pitch) * v.d, v.z + Math.cos(v.yaw) * Math.cos(pitch) * v.d);
    cam.lookAt(v.x, 1, v.z);
    // What it looks at sits in the middle of the frame, which the panel leaves off-center on the screen.
    const f = this.rect(this.frame);
    const perPx = (2 * v.d * Math.tan(THREE.MathUtils.degToRad(FLY_FOV / 2))) / window.innerHeight;
    cam.translateX((window.innerWidth / 2 - (f.left + f.width / 2)) * perPx);
    cam.translateY(-(window.innerHeight / 2 - (f.top + f.height / 2)) * perPx);
    cam.updateMatrixWorld();

    if (this.ring.visible) {
      const pulse = 1 + 0.06 * Math.sin(t * 4);
      this.ring.scale.set(pulse, 1, pulse);
    }
    this.tags.classList.toggle('close', v.d < LABELS_FROM);
    const s = this.rect(this.tags.parentElement);
    for (const sp of this.spots.values()) {
      const p = this.project(this.v.set(sp.x, 2.35, sp.z));
      sp.tag.style.transform = `translate(${(p.x - s.left).toFixed(1)}px, ${(p.y - s.top).toFixed(1)}px) translate(-50%, -100%)`;
    }
  }

  /** Pushes the haze back past the far side of the floor, however high up the camera is. */
  private clearHaze() {
    const fog = this.ctx.scene.fog;
    if (!(fog instanceof THREE.Fog)) return;
    const reach = this.view.d + 40;
    fog.near = Math.max(fog.near, reach);
    fog.far = Math.max(fog.far, reach + 60);
  }

  /** Where a point of the room is on the page. */
  private project(p: THREE.Vector3): { x: number; y: number } {
    p.project(this.ctx.camera);
    return { x: ((p.x + 1) / 2) * window.innerWidth, y: ((1 - p.y) / 2) * window.innerHeight };
  }

  /** The worker whose seat a click at (x, y) on the page is nearest to, if it's on one. */
  private workerAt(x: number, y: number): string | null {
    let best: string | null = null;
    // A seat is about this many pixels across, from where the camera is.
    const reach = (1.1 * window.innerHeight) / (2 * this.view.d * Math.tan(THREE.MathUtils.degToRad(FLY_FOV / 2)));
    let bestD = Math.max(28, reach);
    for (const s of this.spots.values()) {
      const p = this.project(this.v.set(s.x, 0.9, s.z));
      const d = Math.hypot(p.x - x, p.y - y);
      if (d < bestD) {
        bestD = d;
        best = s.id;
      }
    }
    return best;
  }
}

/** Every outline material in the scene right now (see OutlineEffect) is cut by the renderer's planes like what it outlines. */
function cutOutlines(scene: THREE.Scene) {
  scene.traverseVisible((o) => {
    const m = (o as THREE.Mesh).material;
    if (!m) return;
    for (const mat of Array.isArray(m) ? m : [m]) {
      if (mat.type !== 'OutlineEffect' || (mat as THREE.ShaderMaterial).clipping) continue;
      (mat as THREE.ShaderMaterial).clipping = true;
      mat.needsUpdate = true;
    }
  });
}
