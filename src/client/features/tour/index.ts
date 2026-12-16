/**
 * The guided tour (☰ → 🧭 Guided tour): a walk through the office a step at a time, in English or
 * Thai. It opens by itself the first time you arrive on a floor. A step about something on the screen
 * puts a spotlight round it; one about somewhere in the building flies the camera there and pins it.
 * Closing it (✕, Esc, Skip, or the last step's button) flies the camera back and gives you the mouse.
 */
import * as THREE from 'three';
import type { Ctx } from '../../core/context';
import type { Parts } from '../../core/parts';
import { store } from '../../state';
import { modalOpen, onModalChange, toast } from '../../ui/dom';
import { HELP_ROWS } from '../../ui/help';
import { EN } from './copy';
import { TH } from './copy-th';
import { loadTour, saveTour } from './seen';
import { shotFor } from './shot';
import { stepsFor, type HudTarget, type Lang, type Step, type TourCopy } from './steps';
import { spotFor, type Spot } from './targets';
import { openTourCard, type Card } from './ui';

const COPY: Record<Lang, TourCopy> = { en: EN, th: TH };

/** How long the camera takes to fly to a step's spot, and back to you (seconds). */
const FLY = 0.9;
/** How long after you first arrive on a floor the tour opens by itself, so the office is there to see first (ms). */
const FIRST_DELAY = 1200;

/** The thing on the screen a HUD step is about (see HudTarget), looked up each time: the top bar redraws its buttons. */
function hudElement(target: HudTarget): Element | null {
  switch (target) {
    case 'project':
      return document.getElementById('project');
    case 'menu':
      return document.querySelector('#dock .dock-menu');
    case 'workers':
      return [...document.querySelectorAll('#dock .dock-panel')].find((b) => b.textContent?.includes('🤖')) ?? null;
  }
}

/** Whether this office has the building overview (I): it does once its row is in the controls help. */
const hasOverview = () => HELP_ROWS.some(([k]) => k === 'I');

export type TourParts = Pick<Parts, 'worlds'>;

export function installTour(ctx: Ctx, parts: TourParts) {
  const { camera, canvas } = ctx;
  const memory = loadTour();
  const reduceMotion = window.matchMedia('(prefers-reduced-motion: reduce)');

  let card: Card | null = null;
  let steps: Step[] = [];
  let index = 0;
  /** Where the pin is in the building, and what it says. */
  let pinned: { spot: Spot; label?: string } | null = null;
  /** What the spotlight is on now. */
  let lit: Element | null = null;
  let frames = 0;

  // ---- The camera -----------------------------------------------------------------------------------
  // The office moves the camera with you every frame; while the tour has it, it puts it where the step
  // looks from afterwards (see ctx.view), easing from wherever it was.
  type Pose = { pos: THREE.Vector3; quat: THREE.Quaternion };
  const pose = (): Pose => ({ pos: camera.position.clone(), quat: camera.quaternion.clone() });
  /** Where the flight started from, and where it's going: null for back to your own view. */
  let flight: { from: Pose; to: Pose | null; t0: number } | null = null;
  /** The pose the tour holds the camera at, while it holds it. */
  let held: Pose | null = null;
  const aim = new THREE.Object3D();

  function flyTo(spot: Spot | null, step: Step) {
    const from = held ?? pose();
    if (!spot) {
      // Back to your own view, if the camera was off somewhere.
      flight = held ? { from, to: null, t0: performance.now() } : null;
      return;
    }
    const plan = parts.worlds.plan();
    const shot = shotFor(spot.at, { bounds: plan.bounds, height: plan.height }, step.shot);
    aim.position.set(shot.from.x, shot.from.y, shot.from.z);
    aim.lookAt(shot.look.x, shot.look.y, shot.look.z);
    // Object3D.lookAt points +z at the target; a camera looks down -z.
    aim.rotateY(Math.PI);
    flight = { from, to: { pos: aim.position.clone(), quat: aim.quaternion.clone() }, t0: performance.now() };
  }

  const ease = (x: number) => (x < 0.5 ? 2 * x * x : 1 - (-2 * x + 2) ** 2 / 2);
  ctx.view.add({
    update: () => {
      if (!flight && !held) return;
      if (flight) {
        const k = reduceMotion.matches ? 1 : Math.min(1, (performance.now() - flight.t0) / (FLY * 1000));
        // Flying home, home is wherever the office puts the camera this frame (you may have looked round).
        const to = flight.to ?? pose();
        const e = ease(k);
        camera.position.lerpVectors(flight.from.pos, to.pos, e);
        camera.quaternion.slerpQuaternions(flight.from.quat, to.quat, e);
        held = pose();
        if (k >= 1) {
          held = flight.to ? to : null;
          flight = null;
        }
        return;
      }
      if (held) {
        camera.position.copy(held.pos);
        camera.quaternion.copy(held.quat);
      }
    },
    // While it's off looking at something, your hands aren't in front of it.
    covers: () => !!held || !!flight,
  });

  // ---- The pin and the spotlight, each frame ------------------------------------------------------
  const v = new THREE.Vector3();
  ctx.ticks.add('hud', () => {
    if (!card) return;
    // The top bar redraws its buttons, so the spotlight looks for its thing again now and then.
    const step = steps[index];
    if (step?.hud && (frames++ % 15 === 0 || !lit?.isConnected)) {
      lit = hudElement(step.hud);
      card.spotlight(lit);
    }
    if (!pinned) return card.pin(null);
    camera.updateMatrixWorld();
    v.set(pinned.spot.at.x, pinned.spot.at.y + 0.35, pinned.spot.at.z).project(camera);
    // Behind the camera, or still on the way there: no pin yet.
    if (v.z > 1 || flight) return card.pin(null);
    const r = canvas.getBoundingClientRect();
    card.pin({ x: r.left + ((v.x + 1) / 2) * r.width, y: r.top + ((1 - v.y) / 2) * r.height }, pinned.label);
  });

  // ---- The steps ----------------------------------------------------------------------------------
  function show() {
    if (!card) return;
    const step = steps[index];
    const copy = COPY[memory.lang];
    card.show(step, copy, memory.lang, index, steps.length);
    lit = step.hud ? hudElement(step.hud) : null;
    card.spotlight(lit);
    const taken = new Set([...store.workers.values()].map((w) => w.deskId));
    const spot = step.world ? spotFor(step.world, parts.worlds.plan(), taken) : null;
    pinned = spot ? { spot, label: copy.steps[step.id].pin?.[spot.is] } : null;
    flyTo(spot, step);
  }

  function go(to: number) {
    const next = Math.max(0, Math.min(steps.length - 1, to));
    if (next === index) return;
    index = next;
    show();
  }

  /** Opens the tour at its first step; it's already open, nothing. */
  function start() {
    if (card) return;
    steps = stepsFor({ overview: hasOverview() });
    index = 0;
    card = openTourCard({
      next: () => go(index + 1),
      back: () => go(index - 1),
      lang: (lang) => {
        memory.lang = lang;
        saveTour(memory);
        show();
      },
      closed: () => {
        card = null;
        pinned = null;
        lit = null;
        flyTo(null, steps[index]);
        const first = !memory.seen;
        memory.seen = true;
        saveTour(memory);
        // Where to find it again, the first time it closes.
        if (first) toast(COPY[memory.lang].ui.replay);
      },
    });
    show();
  }

  // ---- The first time ---------------------------------------------------------------------------
  // Once you're on a floor and nothing else is open (picking your character, say), the tour opens itself.
  if (!memory.seen) {
    let arrived = false;
    let timer = 0;
    const tryStart = () => {
      if (memory.seen || card) return;
      // Still loading, or something else is open: it waits (another window closing tries again).
      if (document.getElementById('loading')?.classList.contains('gone') === false) timer = window.setTimeout(tryStart, FIRST_DELAY);
      else if (!modalOpen()) start();
    };
    const later = () => {
      window.clearTimeout(timer);
      if (arrived && !memory.seen && !card) timer = window.setTimeout(tryStart, FIRST_DELAY);
    };
    const offFloor = store.on('floor', () => {
      offFloor();
      arrived = true;
      later();
    });
    onModalChange((open) => (open ? window.clearTimeout(timer) : later()));
  }

  return { start, open: () => !!card };
}
