// The replay page's 🐝 tab: the swarms Antigravity runs on the office's machine, read off its own
// files and shown as they are (the office takes no part): the swarm's goal, its agents (what each
// is doing, on what model, how far behind on the board) and the board itself, kept up to date.

import { h, timeAgo } from '../ui/dom';
import { running, segments, unread, type Swarm, type SwarmBoard, type SwarmMember, type SwarmPost } from './swarms';

/** How often an open board is read again for new posts (ms). */
const POLL = 4000;
/** A post longer than this opens folded. */
const FOLD = 700;

let open = '';
let lastSeq = 0;
let timer: ReturnType<typeof setTimeout> | null = null;

async function get<T>(url: string): Promise<{ status: number; body?: T }> {
  const res = await fetch(url, { credentials: 'same-origin' });
  return { status: res.status, body: res.ok ? ((await res.json()) as T) : undefined };
}

function postText(p: SwarmPost): HTMLElement {
  const parts = segments(p.text).map((s) =>
    s.t === 'text'
      ? s.v
      : s.t === 'mention'
        ? h('span.sw-mention', {}, `@${s.v}`)
        : h('a.sw-ref', { href: `#post-${s.v}`, title: `Post #${s.v}` }, `#${s.v}`),
  );
  if (p.textCut) parts.push(h('em.sw-cut', {}, ` … (${Math.round(p.textCut / 1024)} KB, cut)`));
  const body = h('div.sw-text', {}, ...parts);
  if (p.text.length <= FOLD) return body;
  return h('details.sw-fold', {}, h('summary', {}, `${p.text.slice(0, 200).replace(/\s+/g, ' ')}…`), body);
}

function postRow(p: SwarmPost): HTMLElement {
  return h('li.sw-post', { id: `post-${p.seq}`, class: p.kind === 'brief' ? 'brief' : '' },
    h('div.sw-meta', {},
      h('span.sw-seq', {}, `#${p.seq}`),
      h('strong', {}, p.agent),
      p.kind ? h('span.sw-kind', {}, p.kind) : '',
      h('time', { title: p.at ? new Date(p.at).toLocaleString() : '' }, p.at ? new Date(p.at).toLocaleTimeString() : ''),
    ),
    postText(p),
  );
}

function memberCard(m: SwarmMember, last: number): HTMLElement {
  const behind = unread(m, last);
  return h('li.sw-member', { class: running(m) ? '' : 'gone' },
    h('div', {}, h('strong', {}, m.name), m.role ? h('span.sw-role', {}, m.role) : ''),
    h('div.sw-sub', {}, [m.phase, m.model, m.wakeMode ? `wakes on ${m.wakeMode}` : ''].filter(Boolean).join(' · ')),
    h('div.sw-sub', {}, `${m.posts} posts · ${behind ? `${behind} unread` : 'read up'}`),
    m.task ? h('div.sw-task', { title: m.task }, m.task) : '',
  );
}

function renderBoard(root: HTMLElement, b: SwarmBoard): void {
  const s = b.swarm;
  const last = Math.max(s.posts, b.posts.at(-1)?.seq ?? 0);
  root.replaceChildren(
    h('section.sp-card', {},
      h('h3', {}, `${s.app} · ${s.running} of ${s.agents} agents running · ${s.posts} posts`),
      h('p.sw-goal', {}, s.title),
      s.goal && s.goal !== s.title ? h('p', {}, s.goal) : '',
      s.goalLine ? h('p.sw-sub', {}, s.goalLine) : '',
      s.threads?.length ? h('ul.sw-threads', {}, ...s.threads.map((t) => h('li', {}, h('strong', {}, t.title), t.tasks?.length ? ` · ${t.tasks.join(', ')}` : ''))) : '',
    ),
    h('ul.sw-members', {}, ...(s.members ?? []).map((m) => memberCard(m, last))),
    h('ol.sw-posts', { id: 'sw-posts' }, ...b.posts.map(postRow)),
  );
}

async function openSwarm(root: HTMLElement, id: string): Promise<void> {
  open = id;
  lastSeq = 0;
  if (timer) clearTimeout(timer);
  const { body } = await get<SwarmBoard>(`/api/agy-swarms/${encodeURIComponent(id)}?limit=5000`);
  if (open !== id) return;
  if (!body) {
    root.replaceChildren(h('p.rp-note', {}, "Couldn't read that swarm."));
    return;
  }
  renderBoard(root, body);
  lastSeq = body.posts.at(-1)?.seq ?? 0;
  root.querySelector('#sw-posts li:last-child')?.scrollIntoView({ block: 'end' });
  const poll = async () => {
    if (open !== id) return;
    if (!document.hidden) {
      const { body: next } = await get<SwarmBoard>(`/api/agy-swarms/${encodeURIComponent(id)}?after=${lastSeq}&limit=1000`);
      if (open !== id) return;
      if (next) {
        const list = root.querySelector('#sw-posts');
        const atEnd = innerHeight + scrollY >= document.body.scrollHeight - 40;
        // The members change as the board moves: draw the swarm again, keeping the posts.
        const posts = [...(list?.children ?? [])];
        renderBoard(root, { ...next, posts: [] });
        root.querySelector('#sw-posts')!.append(...posts, ...next.posts.map(postRow));
        if (next.posts.length) lastSeq = next.posts.at(-1)!.seq;
        if (next.posts.length && atEnd) root.querySelector('#sw-posts li:last-child')?.scrollIntoView({ block: 'end' });
      }
    }
    timer = setTimeout(() => void poll(), POLL);
  };
  timer = setTimeout(() => void poll(), POLL);
}

/** Draws the tab into root: the swarms found, and the one picked (or the latest). */
export async function showSwarms(root: HTMLElement, pick: string | null, onPick: (id: string) => void): Promise<void> {
  const { status, body } = await get<{ swarms: Swarm[] }>('/api/agy-swarms');
  if (!body) {
    root.replaceChildren(h('p.rp-note', {}, status === 404 ? "Antigravity's swarms are read by the Go office. This office can't read them." : `Couldn't load the swarms (${status}).`));
    return;
  }
  if (!body.swarms.length) {
    root.replaceChildren(h('p.rp-note', {}, 'No Antigravity swarms on this machine. Once one runs (in the Antigravity app, agy or the IDE), it shows here.'));
    return;
  }
  const id = body.swarms.some((s) => s.id === pick) ? pick! : body.swarms[0].id;
  const board = h('div.sw-board');
  const list = h('ul.sw-list', {}, ...body.swarms.map((s) =>
    h('li', {},
      h('button.sw-pick', { type: 'button', class: s.id === id ? 'on' : '', onclick: () => onPick(s.id) },
        h('strong', {}, s.title),
        h('span.sw-sub', {}, `${s.app} · ${s.running}/${s.agents} agents · ${s.posts} posts · ${timeAgo(s.lastAt)}`),
      ))));
  root.replaceChildren(h('div.sw-cols', {}, list, board));
  await openSwarm(board, id);
}
