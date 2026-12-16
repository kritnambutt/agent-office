// The overview's model of the building: every floor laid out side by side as a cutaway you look down
// into (see plate.ts), with its workers and their subagents standing where they sit (see pawns.ts).
// Drag to move it, wheel to zoom; a click picks a floor, a worker or a subagent. It has a renderer of
// its own, which only runs while the overview is open.
import * as THREE from 'three';
import type { MapPlan } from '../../../shared/maps';
import { h } from '../../ui/dom';
import { headline, moodOf, splitAgents, type FloorSummary } from './model';
import { Pawn } from './pawns';
import { buildPlate, standAt, type Plate } from './plate';

/** What's picked: a floor, a worker on it, or one of that worker's subagents. */
export interface Picked {
  floor: string;
  worker?: string;
  agent?: string;
}

/** Where the building is looked at from: a little round to the east of due south, and well above. */
const AZIMUTH = 0.24;
const ELEVATION = 0.93;
/** A narrow lens, so the near side of a floor is only a little bigger than the far side. */
const FOV = 28;
/** The room left between two floors laid side by side, and behind one for the row's labels. */
const GAP_X = 7;
const GAP_Z = 13;
/** How high over a floor its view leaves room: for its walls, the figures and their labels. */
const HEADROOM = 5;
/** Across the screen, up it, and from the camera: where the building is looked at from, as three axes. */
const RIGHT = new THREE.Vector3(Math.cos(AZIMUTH), 0, -Math.sin(AZIMUTH));
const UP = new THREE.Vector3(-Math.sin(AZIMUTH) * Math.sin(ELEVATION), Math.cos(ELEVATION), -Math.cos(AZIMUTH) * Math.sin(ELEVATION));
/** Subagents stand behind their parent in rows of this many, this many at most (the rest are in the panel). */
const SUBS_PER_ROW = 4;
const SUBS_SHOWN = 12;

interface PlateView {
  plate: Plate;
  /** What it was built from: the map, the floor's colors and how far its back office goes. */
  built: string;
  tag: HTMLElement;
}

interface PawnView {
  pawn: Pawn;
  picked: Picked;
  tag: HTMLElement;
  /** A subagent's place behind its parent, kept for as long as it's there. */
  slot?: number;
}

export class OverviewScene {
  private readonly renderer: THREE.WebGLRenderer;
  private readonly scene = new THREE.Scene();
  private readonly camera = new THREE.PerspectiveCamera(FOV, 1, 1, 2000);
  private readonly tags = h('div.ov-tags');
  private readonly plates = new Map<string, PlateView>();
  private readonly pawns = new Map<string, PawnView>();
  private readonly ray = new THREE.Raycaster();
  private readonly resize: ResizeObserver;
  private readonly v = new THREE.Vector3();
  /** The middle of the view on the ground and how much of it is in view (meters, top to bottom): now, and where it's heading. */
  private view = { x: 0, z: 0, h: 60 };
  private goal = { x: 0, z: 0, h: 60 };
  private settled = false;
  private frame = 0;
  private last = 0;
  private selected: Picked | null = null;
  private hovered: PawnView | null = null;
  private drag: { x: number; y: number; moved: boolean } | null = null;
  private summaries: FloorSummary[] = [];

  constructor(
    private readonly host: HTMLElement,
    private readonly on: { pick(p: Picked | null): void },
  ) {
    const canvas = h('canvas.ov-canvas');
    this.renderer = new THREE.WebGLRenderer({ canvas, antialias: true, alpha: true });
    this.renderer.setPixelRatio(Math.min(window.devicePixelRatio || 1, 2));
    host.append(canvas, this.tags);
    this.scene.add(new THREE.HemisphereLight('#ffffff', '#8a8fa0', 1.7));
    const sun = new THREE.DirectionalLight('#fff3df', 1.9);
    sun.position.set(-30, 60, 40);
    this.scene.add(sun);
    this.resize = new ResizeObserver(() => this.fitCanvas());
    this.resize.observe(host);
    this.fitCanvas();
    canvas.addEventListener('pointerdown', (e) => {
      this.drag = { x: e.clientX, y: e.clientY, moved: false };
      canvas.setPointerCapture(e.pointerId);
    });
    canvas.addEventListener('pointermove', (e) => this.moved(e));
    canvas.addEventListener('pointerup', (e) => {
      const click = this.drag && !this.drag.moved;
      this.drag = null;
      if (click) this.clicked(e);
    });
    canvas.addEventListener('pointerleave', () => this.hover(null));
    canvas.addEventListener(
      'wheel',
      (e) => {
        e.preventDefault();
        this.goal.h = Math.min(this.allInView().h * 1.6, Math.max(9, this.goal.h * Math.exp(e.deltaY * 0.0012)));
      },
      { passive: false },
    );
    this.frame = requestAnimationFrame(this.tick);
  }

  /** The floors as they are now, on the building's map. */
  setData(floors: FloorSummary[], plan: MapPlan, now: number) {
    this.summaries = floors;
    this.layPlates(floors, plan);
    this.syncPawns(floors, plan, now);
    if (!this.settled && floors.length) {
      this.settled = true;
      this.goal = this.focusOf(this.selected);
      this.view = { ...this.goal };
    }
  }

  /** Picks a floor, a worker or nothing (the whole building), and brings it into view. */
  select(p: Picked | null, move = true) {
    const floorChanged = p?.floor !== this.selected?.floor;
    this.selected = p;
    for (const [id, pv] of this.plates) pv.tag.classList.toggle('on', id === p?.floor);
    for (const [key, v] of this.pawns) {
      const on = !!p?.worker && (key === p.worker || key === `${p.worker}:${p.agent}`);
      v.pawn.selected = on;
      v.tag.classList.toggle('on', on);
    }
    if (move && (floorChanged || !p)) this.goal = this.focusOf(p);
  }

  // ---- The floors ---------------------------------------------------------------------------------

  private layPlates(floors: FloorSummary[], plan: MapPlan) {
    const ids = new Set(floors.map((f) => f.floor.id));
    for (const [id, pv] of this.plates) {
      if (ids.has(id)) continue;
      pv.plate.dispose();
      pv.tag.remove();
      this.plates.delete(id);
    }
    for (const f of floors) {
      const built = `${plan.id}/${f.floor.palette}/${f.floor.wing}`;
      let pv = this.plates.get(f.floor.id);
      if (pv && pv.built !== built) {
        pv.plate.dispose();
        pv.tag.remove();
        pv = undefined;
      }
      if (!pv) {
        const plate = buildPlate(plan, f.floor);
        for (const g of plate.ground) g.userData.floor = f.floor.id;
        this.scene.add(plate.group);
        const tag = h('button.ov-floor-tag', { type: 'button' });
        tag.addEventListener('click', () => this.on.pick({ floor: f.floor.id }));
        this.tags.append(tag);
        pv = { plate, built, tag };
        this.plates.set(f.floor.id, pv);
      }
      const { asking, review, working } = f.counts;
      pv.tag.replaceChildren(h('b', {}, `${f.number}F`), h('span.name', {}, f.floor.name), h('span.what', {}, headline(f)));
      pv.tag.className = `ov-floor-tag${asking ? ' asking' : review ? ' review' : working ? ' working' : ''}${this.selected?.floor === f.floor.id ? ' on' : ''}`;
    }
    // Side by side, a row at a time from the back, the first floor first.
    const cols = Math.ceil(Math.sqrt(floors.length)) || 1;
    const boxes = floors.map((f) => this.plates.get(f.floor.id)!.plate.box);
    const cw = Math.max(1, ...boxes.map((b) => b.maxX - b.minX)) + GAP_X;
    const cd = Math.max(1, ...boxes.map((b) => b.maxZ - b.minZ)) + GAP_Z;
    floors.forEach((f, i) => {
      const { plate } = this.plates.get(f.floor.id)!;
      const row = Math.floor(i / cols);
      // Their south walls on a line, so a floor with a back office grows backwards out of its row;
      // and each row along from the one behind, so that seen at this angle the columns are upright.
      plate.group.position.set((i % cols) * cw + row * cd * Math.tan(AZIMUTH) - (plate.box.minX + plate.box.maxX) / 2, 0, row * cd - plate.box.maxZ);
    });
  }

  /** What a floor covers on the ground where it's laid. */
  private boxOf(id: string) {
    const pv = this.plates.get(id);
    if (!pv) return undefined;
    const { box, group } = pv.plate;
    return { minX: box.minX + group.position.x, maxX: box.maxX + group.position.x, minZ: box.minZ + group.position.z, maxZ: box.maxZ + group.position.z };
  }

  // ---- The camera ---------------------------------------------------------------------------------

  /** The view that fits these boxes on the ground, with room over them for the walls, the figures and the labels. */
  private fit(boxes: { minX: number; maxX: number; minZ: number; maxZ: number }[]) {
    // Every corner, on the ground and at head height, as the screen has it: across and up.
    let r0 = Infinity, r1 = -Infinity, u0 = Infinity, u1 = -Infinity;
    for (const b of boxes)
      for (const x of [b.minX, b.maxX])
        for (const z of [b.minZ, b.maxZ])
          for (const y of [0, HEADROOM]) {
            const r = this.v.set(x, y, z).dot(RIGHT);
            const u = this.v.dot(UP);
            r0 = Math.min(r0, r);
            r1 = Math.max(r1, r);
            u0 = Math.min(u0, u);
            u1 = Math.max(u1, u);
          }
    const aspect = this.host.clientWidth / Math.max(1, this.host.clientHeight);
    // The point of the ground that's in the middle of all that.
    const across = (r0 + r1) / 2;
    const into = -(u0 + u1) / 2 / Math.sin(ELEVATION);
    return { x: across * Math.cos(AZIMUTH) + into * Math.sin(AZIMUTH), z: -across * Math.sin(AZIMUTH) + into * Math.cos(AZIMUTH), h: Math.max(u1 - u0, (r1 - r0) / aspect) * 1.12 };
  }

  private allInView() {
    const boxes = [...this.plates.keys()].map((id) => this.boxOf(id)!);
    if (!boxes.length) return { x: 0, z: 0, h: 60 };
    return this.fit(boxes);
  }

  private focusOf(p: Picked | null) {
    const box = p && this.boxOf(p.floor);
    return box ? this.fit([box]) : this.allInView();
  }

  private fitCanvas() {
    const w = Math.max(1, this.host.clientWidth);
    const hgt = Math.max(1, this.host.clientHeight);
    this.renderer.setSize(w, hgt, false);
  }

  private aim() {
    const { x, z, h: height } = this.view;
    const c = this.camera;
    c.aspect = this.host.clientWidth / Math.max(1, this.host.clientHeight);
    // Far enough off that `height` meters fill the view where it's looking.
    const far = height / 2 / Math.tan(THREE.MathUtils.degToRad(FOV / 2));
    c.position.set(x + Math.sin(AZIMUTH) * Math.cos(ELEVATION) * far, Math.sin(ELEVATION) * far, z + Math.cos(AZIMUTH) * Math.cos(ELEVATION) * far);
    c.lookAt(x, 0, z);
    c.updateProjectionMatrix();
  }

  // ---- The workers --------------------------------------------------------------------------------

  private syncPawns(floors: FloorSummary[], plan: MapPlan, now: number) {
    const seen = new Set<string>();
    for (const f of floors) {
      const pv = this.plates.get(f.floor.id);
      if (!pv) continue;
      const origin = pv.plate.group.position;
      for (const w of f.workers) {
        const desk = plan.byId.get(w.info.deskId);
        const at = desk ? standAt(desk) : { x: plan.spawn.x, z: plan.spawn.z, rotY: 0 };
        const mood = moodOf(w.info);
        const key = w.info.id;
        seen.add(key);
        const me = this.pawnFor(key, { floor: f.floor.id, worker: w.info.id }, { color: w.info.color, mood, beanbag: desk?.beanbag });
        me.pawn.root.position.set(origin.x + at.x, 0, origin.z + at.z);
        me.tag.replaceChildren(h('b', {}, w.info.name), h('span', {}, w.info.task?.name ?? (mood === 'idle' ? 'Idle' : mood === 'asleep' ? 'Asleep' : (w.info.activity ?? ''))));
        me.tag.dataset.mood = mood;

        // Its subagents, behind it (a board agent's stand out in the room, in front of its kiosk).
        const out = desk?.station ? -1 : 1;
        const taken = new Set<number>();
        const { shown } = splitAgents(w, now);
        const subs = shown.map((a) => ({ a, key: `${key}:${a.id}` }));
        for (const s of subs) {
          const slot = this.pawns.get(s.key)?.slot;
          if (slot !== undefined) taken.add(slot);
        }
        for (const { a, key: subKey } of subs) {
          let slot = this.pawns.get(subKey)?.slot;
          if (slot === undefined) {
            slot = Array.from({ length: SUBS_SHOWN }, (_, i) => i).find((i) => !taken.has(i));
            if (slot === undefined) continue;
            taken.add(slot);
          }
          seen.add(subKey);
          const sub = this.pawnFor(subKey, { floor: f.floor.id, worker: w.info.id, agent: a.id }, { color: w.info.color, mood: a.status === 'working' ? 'working' : 'idle', sub: true, ghost: a.status === 'done' });
          sub.slot = slot;
          const back = (1.55 + Math.floor(slot / SUBS_PER_ROW) * 1.05) * out;
          const side = ((slot % SUBS_PER_ROW) - (Math.min(SUBS_PER_ROW, Math.max(subs.length, slot + 1)) - 1) / 2) * 1.05;
          const b = pv.plate.box;
          const x = Math.min(b.maxX - 1.6, Math.max(b.minX + 1.6, at.x + Math.sin(at.rotY) * back + Math.cos(at.rotY) * side));
          const z = Math.min(b.maxZ - 1.6, Math.max(b.minZ + 1.6, at.z + Math.cos(at.rotY) * back - Math.sin(at.rotY) * side));
          sub.pawn.root.position.set(origin.x + x, 0, origin.z + z);
          sub.tag.replaceChildren(h('b', {}, a.type), h('span', {}, a.status === 'done' ? 'done' : (a.activity ?? a.task ?? 'starting…')));
          sub.tag.dataset.mood = a.status === 'done' ? 'ghost' : 'working';
        }
      }
    }
    for (const [key, v] of this.pawns) if (!seen.has(key)) v.pawn.leave();
    this.select(this.selected, false);
  }

  private pawnFor(key: string, picked: Picked, look: ConstructorParameters<typeof Pawn>[1]): PawnView {
    let v = this.pawns.get(key);
    // One on its way out is somebody else now (a subagent's id used again): it gets a new figure.
    if (v?.pawn.isLeaving) {
      this.drop(key, v);
      v = undefined;
    }
    if (!v) {
      const pawn = new Pawn(key, look);
      this.scene.add(pawn.root);
      const tag = h('button.ov-tag', { type: 'button', class: look.sub ? 'sub' : '' });
      tag.addEventListener('click', () => this.on.pick(picked));
      this.tags.append(tag);
      v = { pawn, picked, tag };
      this.pawns.set(key, v);
    } else v.pawn.setLook(look);
    return v;
  }

  private drop(key: string, v: PawnView) {
    v.pawn.dispose();
    v.tag.remove();
    this.pawns.delete(key);
    if (this.hovered === v) this.hovered = null;
  }

  // ---- The mouse ----------------------------------------------------------------------------------

  private pointAt(e: PointerEvent) {
    const r = this.host.getBoundingClientRect();
    this.ray.setFromCamera(new THREE.Vector2(((e.clientX - r.left) / r.width) * 2 - 1, -((e.clientY - r.top) / r.height) * 2 + 1), this.camera);
  }

  private pawnUnder(e: PointerEvent): PawnView | null {
    this.pointAt(e);
    const hits = this.ray.intersectObjects([...this.pawns.values()].filter((v) => !v.pawn.isLeaving).map((v) => v.pawn.hit), false);
    const pawn = hits[0]?.object.userData.pawn as Pawn | undefined;
    return pawn ? (this.pawns.get(pawn.key) ?? null) : null;
  }

  private hover(v: PawnView | null) {
    if (this.hovered === v) return;
    if (this.hovered) {
      this.hovered.pawn.hovered = false;
      this.hovered.tag.classList.remove('hover');
    }
    this.hovered = v;
    if (v) {
      v.pawn.hovered = true;
      v.tag.classList.add('hover');
    }
    this.host.style.cursor = v ? 'pointer' : '';
  }

  private moved(e: PointerEvent) {
    const d = this.drag;
    if (!d) return this.hover(this.pawnUnder(e));
    const dx = e.clientX - d.x;
    const dy = e.clientY - d.y;
    if (!d.moved && Math.hypot(dx, dy) < 5) return;
    d.moved = true;
    d.x = e.clientX;
    d.y = e.clientY;
    // The ground follows the mouse: across the screen, and into it (further for a pixel, seen at a slant).
    const perPx = this.view.h / Math.max(1, this.host.clientHeight);
    const depth = (dy * perPx) / Math.sin(ELEVATION);
    this.goal.x = this.view.x -= dx * perPx * Math.cos(AZIMUTH) + depth * Math.sin(AZIMUTH);
    this.goal.z = this.view.z -= -dx * perPx * Math.sin(AZIMUTH) + depth * Math.cos(AZIMUTH);
  }

  private clicked(e: PointerEvent) {
    const v = this.pawnUnder(e);
    if (v) return this.on.pick(v.picked);
    const ground = this.ray.intersectObjects([...this.plates.values()].flatMap((pv) => pv.plate.ground), false)[0];
    const floor = ground?.object.userData.floor as string | undefined;
    this.on.pick(floor ? { floor } : null);
  }

  // ---- Each frame ---------------------------------------------------------------------------------

  private readonly tick = (ms: number) => {
    this.frame = requestAnimationFrame(this.tick);
    const dt = Math.min(0.1, (ms - (this.last || ms)) / 1000);
    this.last = ms;
    const t = ms / 1000;
    const k = 1 - Math.exp(-dt * 7);
    this.view.x += (this.goal.x - this.view.x) * k;
    this.view.z += (this.goal.z - this.view.z) * k;
    this.view.h += (this.goal.h - this.view.h) * k;
    this.aim();
    for (const [key, v] of this.pawns) {
      v.pawn.update(dt, t);
      if (v.pawn.gone) this.drop(key, v);
    }
    this.renderer.render(this.scene, this.camera);
    this.placeTags();
  };

  /** Where a point of the model is on the page, in pixels from the host's top left. */
  private onScreen(p: THREE.Vector3): { x: number; y: number } {
    p.project(this.camera);
    return { x: ((p.x + 1) / 2) * this.host.clientWidth, y: ((1 - p.y) / 2) * this.host.clientHeight };
  }

  private placeTags() {
    const perMeter = this.host.clientHeight / this.view.h;
    // From far off there's only room for names; from further, only for whoever needs someone.
    this.tags.classList.toggle('far', perMeter < 13);
    this.tags.classList.toggle('farther', perMeter < 7.5);
    this.tags.classList.toggle('near', perMeter >= 26);
    for (const [id, pv] of this.plates) {
      const b = this.boxOf(id)!;
      const { x, y } = this.onScreen(this.v.set(b.minX + 1, 3.2, b.minZ + 1));
      pv.tag.style.transform = `translate(${x.toFixed(1)}px, ${y.toFixed(1)}px) translateY(-100%)`;
    }
    for (const v of this.pawns.values()) {
      const { x, y } = this.onScreen(v.pawn.top(this.v));
      v.tag.style.transform = `translate(${x.toFixed(1)}px, ${y.toFixed(1)}px) translate(-50%, -100%)`;
      v.tag.classList.toggle('leaving', v.pawn.isLeaving);
    }
  }

  /** The floors it shows, for the window to say when there are none. */
  get empty(): boolean {
    return !this.summaries.length;
  }

  dispose() {
    cancelAnimationFrame(this.frame);
    this.resize.disconnect();
    for (const [key, v] of this.pawns) this.drop(key, v);
    for (const pv of this.plates.values()) pv.plate.dispose();
    this.plates.clear();
    this.renderer.dispose();
    this.renderer.forceContextLoss();
    this.host.replaceChildren();
  }
}
