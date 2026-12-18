// A worker's conversation as a chat, for the phone (session.ts): what was asked of it, what it
// answered, and the tools it used on the way, folded into one line per run of steps. It's read from
// the office (/api/conversation, internal/convo) every few seconds while it's on screen, and only
// drawn again when it has changed.

import { h } from '../ui/dom';
import { markdownFile } from '../ui/markdown';
import { groupMessages, stepsLabel, when, type ChatMessage, type ChatPage, type Group } from './shape';

export type { ChatMessage, ChatPage } from './shape';

function bubble(m: ChatMessage): HTMLElement {
  const body = m.role === 'agent' ? markdownFile(m.text ?? '') : h('div.pc-text', {}, m.text ?? '');
  // An agent's links open outside, and its pictures stay put: nothing loads from elsewhere.
  for (const img of body.querySelectorAll('img')) img.replaceWith(h('span.pc-img', {}, `🖼 ${img.getAttribute('alt') || 'picture'}`));
  return h(
    `div.pc-msg.pc-${m.role}`,
    {},
    body,
    m.cut ? h('div.pc-cut', {}, 'Cut short here: the rest is in its terminal') : null,
    m.at ? h('time.pc-at', {}, when(m.at)) : null,
  );
}

function stepsRow(g: Group): HTMLElement {
  const list = h(
    'ol.pc-steps-list',
    {},
    ...g.messages.map((s) => h('li', {}, h('b', {}, s.tool || 'tool'), s.text ? h('code', {}, s.text) : null)),
  );
  return h('details.pc-steps', {}, h('summary', {}, stepsLabel(g.messages)), list);
}

/** The chat drawn into el, keeping the reader where they were unless they were at the bottom. */
export function drawChat(el: HTMLElement, page: ChatPage, scroller: HTMLElement) {
  const atBottom = scroller.scrollHeight - scroller.scrollTop - scroller.clientHeight < 80;
  const open = new Set([...el.querySelectorAll('details.pc-steps[open]')].map((d) => (d as HTMLElement).dataset.i));
  const rows: HTMLElement[] = [];
  if (!page.messages.length) rows.push(h('p.pc-empty', {}, 'Nothing said yet. Send it something below.'));
  if (page.source === 'log' && page.messages.length) rows.push(h('p.pc-source', {}, 'Its CLI keeps no transcript the office can read, so this shows what was asked and the tools it used. Its answers are in its terminal.'));
  groupMessages(page.messages).forEach((g, i) => {
    let row: HTMLElement;
    if (g.kind === 'steps') row = stepsRow(g);
    else if (g.kind === 'note') row = h('p.pc-note', {}, g.messages[0].text ?? '');
    else row = bubble(g.messages[0]);
    row.dataset.i = String(i);
    if (open.has(String(i)) && row instanceof HTMLDetailsElement) row.open = true;
    rows.push(row);
  });
  el.replaceChildren(...rows);
  if (atBottom) scroller.scrollTop = scroller.scrollHeight;
}
