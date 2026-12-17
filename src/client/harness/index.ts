// The harness (/harness): the office as a desktop app for running agents, without the 3D. Every
// project down the side with its sessions (workers), the one you pick open on the right in its
// terminal, and with none open, a box to start a new one. Settings has the default worker, the
// office's prompts, and the rules, skills and MCP servers every session gets. Light or dark: theme.ts.

import './harness.css';
import { terminalTheme } from './theme';
import { Net } from '../net';
import { AVATAR_COLORS, loadProfile, store } from '../state';
import { randomLook } from '../../shared/avatar';
import { ROOF } from '../../shared/rooftop';
import { isAsleep } from '../../shared/status';
import { $, closeAllModals, toast } from '../ui/dom';
import { closeTerminal, openTerminal, openTerminalFor, routeTerminalMessage } from '../ui/terminal';
import { openChanges, openChangesFor, routeChangesMessage } from '../ui/changes';
import { routeWorktreeMessage } from '../ui/prompt';
import { openBoard } from '../ui/boards';
import type { BoardActions } from '../ui/github/prompts';
import { openPull, routePullMessage } from '../ui/pull';
import { openQueue } from '../ui/queue';
import { openMeeting, type MeetingPreset } from '../ui/meeting';
import { openSignIns } from '../ui/signins';
import { renderTitle } from '../shared/title';
import { installOutside } from '../shared/outside';
import { installAddProject, routeAddProjectMessage } from './add-project';
import { renderSessions } from './sessions';
import { composer } from './composer';
import { openHarnessSettings, routeSettingsMessage } from './settings';
import { routeTeamMessage } from './team';
import { inspectRun, routeRunMessage, runCard } from './run';
import { openPairPhone } from '../ui/pairphone';
import { openGuide } from './guide';
import { openBrowser } from './browser';
import { artifactCount, artifactsView } from './artifacts';
import { checkSetup } from '../ui/setup';

const saved = loadProfile();
store.profile = { name: saved?.name ?? 'Guest', color: saved?.color ?? AVATAR_COLORS[1], look: saved?.look ?? randomLook() };
// On the 2D view's footing: in the office, but not standing anywhere in it (PeerInfo.lite).
const net = new Net(() => store.profile, () => null, true);
const dock = $('hx-dock');
const main = $('hx-main');
const artCount = (n: number | undefined) => ($('hx-artifacts').querySelector('.n')!.textContent = n ? String(n) : '');
// The pages agents made (artifacts.ts): over the pane while they're open.
const arts = artifactsView(main, artCount);

/** The session open on the right. */
let selected: string | null = null;
/** A session just started from the composer: its desk, to open its terminal once it's there. */
let starting: string | null = null;

const compose = composer(net, (desk) => {
  starting = desk;
});

function showing() {
  main.classList.toggle('open', !!selected);
  if (!selected) compose.render();
  if (!arts.isOpen()) history.replaceState(null, '', selected ? `#${selected}` : location.pathname);
  render();
}

/** Opens a session in the pane, waking it first if it's asleep. */
function open(id: string) {
  const w = store.workers.get(id);
  if (!w) return;
  arts.hide();
  if (isAsleep(w.status)) {
    if (!w.sessionId && w.kind !== 'shell') toast(`${w.name} has no saved session, so a fresh one starts`, 'warn');
    net.send({ t: 'worker.resume', workerId: id });
  }
  selected = id;
  openTerminal(net, id, () => openChanges(net, id, () => open(id)), undefined, { dock, theme: terminalTheme() });
  showing();
}

/** Back to the composer: the pane's terminal was hidden or closed. */
function closed() {
  if (selected && openTerminalFor() === selected) return;
  selected = null;
  showing();
}
new MutationObserver(() => {
  if (!dock.firstChild) closed();
}).observe(dock, { childList: true });

// The windows it shares with the office (terminal, changes, boards) keep the office's labels; here
// their buttons and titles go without the emoji in front.
const EMOJI = /^(\p{Extended_Pictographic}|[\u2190-\u21ff\u2300-\u23ff\u2700-\u27bf])\uFE0F?\s+/u;
function plain(root: Node) {
  const els = root instanceof Element ? [root, ...root.querySelectorAll('button, header h2, h3')] : [];
  for (const el of els) {
    if (!el.matches('button, header h2, h3')) continue;
    const first = el.firstChild;
    if (first?.nodeType === Node.TEXT_NODE && EMOJI.test(first.textContent ?? '')) first.textContent = first.textContent!.replace(EMOJI, '');
  }
}
for (const root of [dock, $('modal-root')]) {
  new MutationObserver((list) => {
    for (const m of list) {
      if (m.type === 'characterData') plain(m.target.parentNode!);
      else m.addedNodes.forEach(plain);
      if (m.type === 'childList' && m.target instanceof Element && m.target.matches('button, header h2, h3')) plain(m.target);
    }
  }).observe(root, { childList: true, subtree: true, characterData: true });
}

function render() {
  renderSessions({ net, selected: () => selected, open, run: () => runCard(net, open) });
  renderTitle();
}

net.onStatus((up) => $('conn').classList.toggle('hidden', up));
net.onMessage((msg) => {
  store.apply(msg);
  routeTerminalMessage(msg);
  routeChangesMessage(msg);
  routePullMessage(msg);
  routeWorktreeMessage(msg);
  routeSettingsMessage(msg);
  routeTeamMessage(net, msg);
  routeRunMessage(msg, render);
  routeAddProjectMessage(msg);
  switch (msg.t) {
    case 'welcome': {
      inspectRun(net);
      if (store.floor === ROOF) {
        const to = store.floors.find((f) => !f.cloning);
        if (to) net.send({ t: 'floor.go', floor: to.id });
      }
      // After a reconnect the office has forgotten which terminal was open.
      const id = openTerminalFor();
      if (id && store.workers.has(id)) net.send({ t: 'worker.attach', workerId: id });
      const watching = openChangesFor();
      if (watching && store.workers.has(watching.workerId)) net.send({ t: 'changes.watch', ...watching });
      break;
    }
    case 'toast':
      toast(msg.text, msg.level);
      break;
    case 'signins.needed':
      openSignIns(net, msg.why);
      break;
  }
});

store.on('floors', render);
store.on('floor', () => {
  // Another floor: the session open was on the one you left.
  if (selected && !store.workers.has(selected)) closeTerminal();
  inspectRun(net);
  compose.render();
  render();
});
store.on('project', () => {
  if (!selected) compose.render();
  render();
});
store.on('workers', () => {
  if (starting) {
    const w = store.workerAtDesk(starting);
    if (w) {
      starting = null;
      open(w.id);
    }
  }
  // The open one went home.
  if (selected && !store.workers.has(selected)) closeTerminal();
  render();
});
// "3m ago" moves on by itself.
setInterval(render, 30_000);

// ---- The boards, the queue and the meeting room ----------------------------------------------
function boardActions(): BoardActions {
  const toComposer = (text: string, issue?: number) => {
    closeAllModals();
    closeTerminal();
    compose.fill(text, issue);
  };
  return {
    queue: (prompt, title, issue, provider, model, effort) => net.send({ t: 'queue.add', prompt, title, issue, provider, model, effort }),
    assign: (prompt, _title, issue) => toComposer(prompt, issue),
    ask: (context) => toComposer(`${context}\n\n`),
    goToDesk: (deskId) => {
      const w = store.workerAtDesk(deskId);
      if (!w) return;
      closeAllModals();
      open(w.id);
    },
    meeting: (preset) => showMeeting(preset),
  };
}

function showMeeting(preset?: MeetingPreset) {
  openMeeting(
    net,
    {
      openTerminal: open,
      openPr: (id) => {
        const w = store.workers.get(id);
        if (!w) return;
        const it = w.pr && store.pulls.items.find((p) => p.number === w.pr!.number);
        if (it) openPull(it, net, boardActions());
        else if (w.pr) window.open(w.pr.url, '_blank', 'noopener');
        else net.send({ t: 'worker.pr', workerId: id });
      },
    },
    preset,
  );
}

$('hx-issues').addEventListener('click', () => openBoard('issues', net, boardActions()));
$('hx-pulls').addEventListener('click', () => openBoard('pulls', net, boardActions()));
$('hx-queue').addEventListener('click', () => openQueue(net, { openTerminal: open }));
$('hx-pair').addEventListener('click', () => openPairPhone());
$('hx-guide').addEventListener('click', () => openGuide());
$('hx-browser').addEventListener('click', () => (store.me.account ? toast('Only the office’s owner can use its browser', 'warn') : openBrowser()));
$('hx-settings').addEventListener('click', () => openHarnessSettings(net));
$('hx-artifacts').addEventListener('click', () => {
  closeTerminal();
  arts.show();
});
$('hx-new').addEventListener('click', () => {
  arts.hide();
  closeTerminal();
  history.replaceState(null, '', location.pathname);
  compose.focus();
});

function renderNav() {
  const count = (id: string, n: number) => ($(id).querySelector('.n')!.textContent = n ? String(n) : '');
  count('hx-issues', store.issues.items.filter((i) => i.state === 'OPEN').length);
  count('hx-pulls', store.pulls.items.filter((p) => p.state === 'OPEN').length);
  count('hx-queue', store.queue.tasks.filter((t) => t.status !== 'done').length);
}
store.on('issues', renderNav);
store.on('pulls', renderNav);
store.on('queue', renderNav);

// ---- In ----------------------------------------------------------------------------------------
void (async () => {
  try {
    const res = await fetch('/api/whoami', { cache: 'no-store' });
    if (res.status === 401) return void (location.href = '/login?next=/harness');
    const { me } = (await res.json()) as { me?: typeof store.me };
    if (me) store.me = me;
  } catch {
    // the welcome message says it too
  }
  if (store.me.account) store.profile.name = store.me.account.name;
  net.connect();
  // The first run, or a feature that needs something new: the Setup window installs it.
  void checkSetup();
  // The session the address names, once its floor's workers are in.
  const want = location.hash.slice(1);
  if (want.startsWith('artifacts')) arts.show(want.split('/')[1]);
  else void artifactCount().then(artCount);
  if (want && !want.startsWith('artifacts')) {
    const off = store.on('workers', () => {
      off();
      if (store.workers.has(want)) open(want);
    });
  }
})();

compose.render();
render();
renderNav();

// Debug handle for quick checks from the console / headless screenshots.
// In the desktop app, the Agent Office and other sites open in the browser (shared/outside.ts).
installOutside();
installAddProject(net);
(window as any).__harness = { store, net };
