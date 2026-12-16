// The overview window: the building's model on the left (scene.ts), and on the right what's picked on
// it (panel.ts). It asks the office for every floor's workers while it's open (see overview.watch).
import './ui.css';
import type { Net } from '../../net';
import { store } from '../../state';
import { h, openModal, type Modal } from '../../ui/dom';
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

export function openOverview(net: Net, deps: OverviewDeps) {
  if (open) return;
  const stage = h('div.ov-stage');
  const panel = h('aside.ov-panel');
  const legend = h(
    'div.ov-legend',
    {},
    ...(['working', 'asking', 'review', 'idle'] as Mood[]).map((m) => h('span', {}, h('i', { style: `background:${MOODS[m].color}` }), MOODS[m].label)),
    h('span.ov-hint', {}, 'Drag to move · wheel to zoom'),
  );
  const all = h('button.btn.ov-all', { type: 'button', title: 'Back to every floor at once' }, '🏢 All floors');
  const el = h('div.modal.ov', { role: 'dialog', 'aria-label': 'Building overview' }, h('header', {}, h('h2', {}, '🏢 Building overview'), all), h('div.ov-body', {}, h('div.ov-main', {}, stage, legend), panel));

  let picked: Picked | null = null;
  /** The mouse is down in the panel: it isn't redrawn under a click. */
  let pressing = false;
  let stale = false;
  let shownHtml = '';
  const pick = (p: Picked | null) => {
    picked = p;
    panel.scrollTop = 0;
    scene.select(p);
    render(true);
  };
  const scene = new OverviewScene(stage, { pick });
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
    scene.setData(floors, store.plan(), now);
    all.classList.toggle('hidden', !picked);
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
      scene.dispose();
      net.send({ t: 'overview.watch', on: false });
    },
  });
  open = modal;
  render();
}

/** Closes it if it's up; says whether it was. */
export function closeOverview(): boolean {
  if (!open) return false;
  open.close();
  return true;
}
