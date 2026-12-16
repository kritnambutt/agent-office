// The overview window: on the left the floor you're on as it really is, seen from above (fly.ts), or
// every floor at once as a model (scene.ts); on the right what's picked (panel.ts). It asks the office
// for every floor's workers while it's open (see overview.watch).
import './ui.css';
import type { Net } from '../../net';
import { store } from '../../state';
import { h, openModal, type Modal } from '../../ui/dom';
import type { FlyCam } from './fly';
import { MOODS, summarize, type Mood } from './model';
import { renderPanel } from './panel';
import { OverviewScene, type Picked } from './scene';

export interface OverviewDeps {
  /** Goes to a floor. */
  go(floor: string): void;
  /** Opens the terminal of a worker on the floor you're on. */
  openTerminal(workerId: string): void;
}

let open: Modal | null = null;

/** Whether the overview is up: the office is asked again for it once the connection is back. */
export const overviewOpen = () => !!open;

const HINTS = {
  fly: 'Drag or WASD to move · right-drag or Q/E to turn · wheel to zoom',
  model: 'Drag to move · wheel to zoom',
};

/**
 * Opens it over the floor you're on, seen from above as it is (the same room and people as walking
 * round it), or, when there's no floor under you (up on the roof, on the way somewhere), on the model.
 */
export function openOverview(net: Net, deps: OverviewDeps, fly: FlyCam) {
  if (open) return;
  const stage = h('div.ov-stage');
  /** The part of the screen the header and the panel leave clear, which the floor is fitted into. */
  const frame = h('div.ov-frame');
  const panel = h('aside.ov-panel');
  const hint = h('span.ov-hint');
  const legend = h('div.ov-legend', {}, ...(['working', 'asking', 'review', 'idle'] as Mood[]).map((m) => h('span', {}, h('i', { style: `background:${MOODS[m].color}` }), MOODS[m].label)), hint);
  const all = h('button.btn.ov-all', { type: 'button', title: 'Every floor at once, as a model' }, '🏢 All floors');
  const here = h('button.btn.ov-all', { type: 'button', title: 'The floor you’re on, as it really is, from above' }, '🔍 This floor up close');
  const el = h('div.modal.ov', { role: 'dialog', 'aria-label': 'Building overview' }, h('header', {}, h('h2', {}, '🏢 Building overview'), here, all), h('div.ov-body', {}, h('div.ov-main', {}, stage, frame, legend), panel));

  let picked: Picked | null = null;
  /** The mouse is down in the panel: it isn't redrawn under a click. */
  let pressing = false;
  let stale = false;
  let shownHtml = '';
  /** The model of every floor, made the first time it's shown. */
  let scene: OverviewScene | null = null;
  const flying = () => fly.active;
  /** The floor you're on (always one, while flying: see canFly). */
  const mine = () => store.floor ?? '';
  /** Over the floor you're on, or out to the model of them all. */
  const show = (up: 'fly' | 'model') => {
    if (up === 'fly' && fly.canFly()) {
      scene?.dispose();
      scene = null;
      fly.open(stage, (worker) => pick(worker ? { floor: mine(), worker } : { floor: mine() }), frame);
    } else {
      fly.close();
      scene ??= new OverviewScene(stage, { pick });
    }
    el.classList.toggle('fly', flying());
    modal.backdrop.classList.toggle('ov-see', flying());
    hint.textContent = HINTS[flying() ? 'fly' : 'model'];
  };
  const pick = (p: Picked | null) => {
    // Another floor, or the building, is on the model: the floor you're on is seen as it is.
    if (flying() && p?.floor !== mine()) show('model');
    else if (!flying() && p?.floor === mine() && p.worker && fly.canFly()) show('fly');
    picked = p;
    panel.scrollTop = 0;
    if (flying()) {
      fly.select(p?.worker ?? null);
      if (!p?.worker) fly.goHome();
    } else scene?.select(p);
    render(true);
  };
  const act = {
    pick,
    go: (floor: string) => {
      modal.close();
      deps.go(floor);
    },
    openTerminal: (id: string) => {
      modal.close();
      deps.openTerminal(id);
    },
  };

  function render(force = false) {
    const now = Date.now();
    const floors = summarize(store.floors, store.overview);
    if (flying()) fly.setFloor(floors.find((f) => f.floor.id === mine()));
    else scene?.setData(floors, store.plan(), now);
    all.classList.toggle('hidden', !flying() && !picked);
    here.classList.toggle('hidden', flying() || !fly.canFly());
    if (pressing && !force) return void (stale = true);
    stale = false;
    // Drawn aside first, and only swapped in when it says something new: what's under the mouse stays put.
    const next = document.createElement('div');
    renderPanel(next, floors, picked, now, act);
    if (next.innerHTML === shownHtml) return;
    shownHtml = next.innerHTML;
    panel.replaceChildren(...next.childNodes);
  }
  panel.addEventListener('pointerdown', () => (pressing = true));
  const released = () => {
    pressing = false;
    // After the click the press was for has landed.
    if (stale) setTimeout(() => stale && render(), 0);
  };
  window.addEventListener('pointerup', released);
  all.addEventListener('click', () => pick(null));
  here.addEventListener('click', () => {
    show('fly');
    pick({ floor: mine() });
  });

  const unsubs = [store.on('overview', () => render()), store.on('floors', () => render()), store.on('map', () => render())];
  // Keeps "for 42s" going, and lets a finished subagent go once it has lingered.
  const tick = setInterval(() => render(), 1000);
  net.send({ t: 'overview.watch', on: true });
  const modal = openModal(el, {
    doing: '🏢 looking over the building',
    onClose: () => {
      open = null;
      unsubs.forEach((u) => u());
      clearInterval(tick);
      window.removeEventListener('pointerup', released);
      fly.close();
      scene?.dispose();
      net.send({ t: 'overview.watch', on: false });
    },
  });
  open = modal;
  show('fly');
  if (flying()) picked = { floor: mine() };
  render();
}

/** Closes it if it's up; says whether it was. */
export function closeOverview(): boolean {
  if (!open) return false;
  open.close();
  return true;
}
