// Settings › Notifications, the rest of Settings › Workers, and Settings › Phone: the office-wide
// settings the 3D office's own ⚙️ Settings had and the harness didn't, so they're all in one place.
// The Slack / Discord webhook, the most workers at once, whether a merged worker goes home, where new
// projects are cloned, and pairing a phone. Admins change the office-wide ones; everyone else reads them.

import type { Net } from '../net';
import { store } from '../state';
import type { WebhookKind } from '../../shared/protocol';
import { h, timeAgo } from '../ui/dom';
import { openPairPhone } from '../ui/pairphone';
import { dropdown } from './choice';

const WEBHOOK_NAME: Record<WebhookKind, string> = { slack: 'Slack', discord: 'Discord', other: 'a webhook' };

/** The boxes being typed into, kept across repaints so a server message doesn't wipe them. */
let boxes: { hook: HTMLInputElement; limit: HTMLInputElement; dir: HTMLInputElement } | null = null;

function input(label: string, placeholder: string, onEnter: () => void): HTMLInputElement {
  const el = h('input.hx-set-input', { type: 'text', placeholder, 'aria-label': label, spellcheck: 'false', autocomplete: 'off' }) as HTMLInputElement;
  el.addEventListener('keydown', (e) => e.key === 'Enter' && onEnter());
  return el;
}

function inputs(net: Net) {
  if (boxes) return boxes;
  const hook = input('Slack or Discord webhook URL', 'https://hooks.slack.com/services/…', () => saveHook(net));
  const limit = input('Most workers at once', 'e.g. 6', () => saveLimit(net));
  const dir = input('Workspace folder', '~/Workspace', () => saveDir(net));
  boxes = { hook, limit, dir };
  return boxes;
}

function saveHook(net: Net) {
  const box = boxes!.hook;
  const url = box.value.trim();
  if (!url) return box.focus();
  net.send({ t: 'notify.webhook', url });
  box.value = '';
}

function saveLimit(net: Net) {
  const box = boxes!.limit;
  const n = Number(box.value.trim());
  if (!box.value.trim() || !Number.isInteger(n) || n < 1) return box.focus();
  net.send({ t: 'machine.limit', limit: n });
  box.value = '';
}

function saveDir(net: Net) {
  const box = boxes!.dir;
  const dir = box.value.trim();
  if (!dir) return box.focus();
  if (dir !== store.projectsDir.dir) net.send({ t: 'floor.projectsDir', dir });
}

const row = (...children: (HTMLElement | null)[]) => h('div.hx-set-actions.hx-set-row', {}, ...children);
const by = (who?: string, at?: number) => (who ? ` Set by ${who}${at ? ` ${timeAgo(at)}` : ''}.` : '');

/** Settings › Notifications: the team channel the office posts to when a worker needs someone. */
export function notifyPane(net: Net): (HTMLElement | null)[] {
  const { hook } = inputs(net);
  const admin = store.me.admin;
  const { webhook, error, lastSentAt } = store.notify;
  const status = !webhook
    ? 'Paste an incoming webhook from Slack or Discord, and the office posts to that channel when a worker needs input or finishes and nobody has its terminal open. It’s for everyone in the office.'
    : error
      ? `Posting to ${WEBHOOK_NAME[webhook.kind]} (${webhook.hint}) failed: ${error}`
      : `Posting to ${WEBHOOK_NAME[webhook.kind]} (${webhook.hint}), set by ${webhook.by} ${timeAgo(webhook.at)}${lastSentAt ? `, last message ${timeAgo(lastSentAt)}` : ''}.`;
  return [
    h('h3', {}, 'Team notifications (Slack / Discord)'),
    h('p.hx-set-note', { class: error ? 'bad' : '' }, status),
    admin ? row(hook, h('button.btn.primary', { type: 'button', onclick: () => saveHook(net) }, webhook ? 'Replace' : 'Save')) : h('p.hx-set-note', {}, 'Admins can change it.'),
    admin && webhook
      ? row(h('button.btn', { type: 'button', onclick: () => net.send({ t: 'notify.test' }) }, 'Send a test'), h('button.btn.danger', { type: 'button', onclick: () => net.send({ t: 'notify.webhook', url: '' }) }, 'Remove'))
      : null,
  ];
}

/** The rest of Settings › Workers: how many at once, merged ones going home, where projects are cloned. */
export function workerLimits(net: Net): (HTMLElement | null)[] {
  const { limit, dir } = inputs(net);
  const admin = store.me.admin;
  const m = store.machine;
  limit.placeholder = m.ceiling ? `1 to ${m.ceiling}` : 'e.g. 6';
  const now =
    m.limit === undefined
      ? `No limit: a worker for every free seat. ${m.workers} ${m.workers === 1 ? 'is' : 'are'} running now, across every project.`
      : `At most ${m.limit} worker${m.limit === 1 ? '' : 's'} at once, across every project (${m.workers} now), shells and board agents too. Starting more is refused.`;
  const cap = m.ceiling ? ` The office was started with --max-workers ${m.ceiling}, so it can't go higher.` : '';
  const merge = store.leaveOnMerge;
  const pd = store.projectsDir;
  if (document.activeElement !== dir) dir.value = pd.dir;
  return [
    h('h3', {}, 'How many run at once'),
    h('p.hx-set-note', {}, now + by(m.set?.by, m.set?.at) + cap + (admin ? '' : ' Admins can change it.')),
    admin
      ? row(
          limit,
          h('button.btn.primary', { type: 'button', onclick: () => saveLimit(net) }, 'Set limit'),
          m.set ? h('button.btn', { type: 'button', onclick: () => net.send({ t: 'machine.limit', limit: null }) }, m.ceiling ? `Back to ${m.ceiling}` : 'No limit') : null,
        )
      : null,
    h('h3', {}, 'When a session’s pull request merges'),
    h(
      'p.hx-set-note',
      {},
      (merge.on
        ? 'It closes by itself once it isn’t working or waiting on you and nobody has it open, and its worktree and branch are deleted. A worktree with uncommitted or unpushed work is kept.'
        : 'It stays in the list until you close it.') + by(merge.by, merge.at),
    ),
    dropdown('When a session’s pull request merges', [{ id: 'on', label: 'Close it by itself' }, { id: 'off', label: 'Keep it until I close it' }], merge.on ? 'on' : 'off', (id) => net.send({ t: 'leaveOnMerge.set', on: id === 'on' }), !admin),
    h('h3', {}, 'Where new projects are cloned'),
    h('p.hx-set-note', {}, `Projects added from GitHub are cloned into ${pd.dir}/<owner>/<repo> on the office’s computer. Folders you add with + stay where they are.${pd.custom ? by(pd.by, pd.at) : ''}${admin ? '' : ' Admins can move it.'}`),
    admin
      ? row(dir, pd.custom ? h('button.btn', { type: 'button', onclick: () => net.send({ t: 'floor.projectsDir', dir: '' }) }, 'Use the default') : null, h('button.btn.primary', { type: 'button', onclick: () => saveDir(net) }, 'Save'))
      : null,
  ];
}

/** Settings › Phone: a one-time code that signs a phone in as you. */
export function phonePane(): (HTMLElement | null)[] {
  return [
    h('h3', {}, 'Pair a phone'),
    h('p.hx-set-note', {}, 'Shows a QR code and a 6-digit code that sign your phone in as you, once, for 2 minutes. The phone lands on the light view of your sessions, ready to add to its Home Screen.'),
    h('div.hx-set-actions.hx-set-start', {}, h('button.btn.primary', { type: 'button', onclick: () => openPairPhone() }, 'Pair a phone')),
  ];
}

/** Forget the boxes when Settings closes. */
export function closeOfficeSettings() {
  boxes = null;
}
