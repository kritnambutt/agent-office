import './session.css';
import type { Net } from '../net';
import { store } from '../state';
import { h, openModal, STATUS_LABEL, toast } from '../ui/dom';
import { DROP_MAX_BYTES, droppedPaths } from '../../shared/drops';
import { drawChat, type ChatPage } from './chat';
import { filesView } from './files';

// A session on the phone (/lite): the worker's conversation as a chat, with a box under it to send
// it the next prompt (and a picture or file from the phone), and the folder it works in. Its
// terminal is a tap away for what a chat can't do, like picking an answer in a menu.

/** How often the chat asks the office again, while it's on screen and the worker is busy, and when it isn't. */
const POLL_BUSY = 2_000;
const POLL_IDLE = 6_000;

export interface SessionOptions {
  /** Opens its terminal (with the phone's keypad), over this. */
  openTerminal: () => void;
  /** Wakes it up first, if it's asleep: sending it a prompt needs it running. */
  wake: () => void;
}

export function openSession(net: Net, workerId: string, opts: SessionOptions) {
  const worker = () => store.workers.get(workerId);
  const floor = () => store.floor ?? '';
  const title = h('h2.ps-title', {}, worker()?.name ?? 'Session');
  const status = h('span.ps-status');
  const term = h('button.btn', { type: 'button', title: 'Its terminal, for what the chat can’t do' }, 'Terminal');
  term.addEventListener('click', () => opts.openTerminal());
  const banner = h('div.ps-banner', { hidden: true });

  // Tabs: the chat and the files.
  const tabChat = h('button.ps-tab.on', { type: 'button', role: 'tab', 'aria-selected': 'true' }, 'Chat');
  const tabFiles = h('button.ps-tab', { type: 'button', role: 'tab', 'aria-selected': 'false' }, 'Files');
  const messages = h('div.pc-list', { role: 'log', 'aria-live': 'polite' });
  const scroller = h('div.ps-scroll', {}, messages);
  const files = filesView(floor, workerId, (path) => {
    pick('chat');
    box.value = `${box.value.trim() ? `${box.value.trim()} ` : ''}${droppedPaths([path])} `;
    box.focus();
  });
  files.el.hidden = true;

  // The box to send it a prompt, and what to attach.
  const box = h('textarea.ps-box', { rows: 1, placeholder: 'Message', 'aria-label': 'Message', enterkeyhint: 'send' }) as HTMLTextAreaElement;
  const attach = h('input', { type: 'file', multiple: true, hidden: true }) as HTMLInputElement;
  const clip = h('button.ps-icon', { type: 'button', title: 'Attach a picture or file', 'aria-label': 'Attach' }, '📎');
  const send = h('button.ps-send', { type: 'submit', 'aria-label': 'Send' }, '↑');
  const form = h('form.ps-compose', {}, clip, box, send, attach);

  const el = h(
    'div.modal.phone-session',
    { role: 'dialog', 'aria-label': 'Session' },
    h('header', {}, h('div.ps-who', {}, title, status), term),
    h('div.ps-tabs', { role: 'tablist' }, tabChat, tabFiles),
    banner,
    scroller,
    files.el,
    form,
  );

  let mark = '';
  let timer = 0;
  let closed = false;
  let tab: 'chat' | 'files' = 'chat';

  const pick = (t: 'chat' | 'files') => {
    tab = t;
    tabChat.classList.toggle('on', t === 'chat');
    tabFiles.classList.toggle('on', t === 'files');
    tabChat.setAttribute('aria-selected', String(t === 'chat'));
    tabFiles.setAttribute('aria-selected', String(t === 'files'));
    scroller.hidden = form.hidden = t !== 'chat';
    files.el.hidden = t !== 'files';
    if (t === 'files') files.refresh();
    else void load();
  };
  tabChat.addEventListener('click', () => pick('chat'));
  tabFiles.addEventListener('click', () => pick('files'));

  // Its name, how it's doing, and what it's waiting on.
  const drawWorker = () => {
    const w = worker();
    if (!w) return;
    title.textContent = w.name;
    status.textContent = STATUS_LABEL[w.status] ?? w.status;
    status.dataset.status = w.status;
    const waiting = w.status === 'needs_input';
    banner.hidden = !waiting;
    if (waiting)
      banner.replaceChildren(
        h('span', {}, w.activity ? `🙋 ${w.activity}` : '🙋 It’s waiting for you'),
        h('button.btn', { type: 'button', onclick: () => opts.openTerminal() }, 'Answer'),
      );
  };
  const offWorkers = store.on('workers', drawWorker);

  const load = async () => {
    if (closed || tab !== 'chat' || document.hidden) return;
    try {
      const q = new URLSearchParams({ floor: floor(), worker: workerId, mark });
      const res = await fetch(`/api/conversation?${q}`, { cache: 'no-store' });
      const body = (await res.json()) as ChatPage & { same?: boolean; error?: string };
      if (!res.ok) throw new Error(body.error ?? 'Could not read the chat');
      if (!body.same) {
        mark = body.mark;
        drawChat(messages, body, scroller);
      }
    } catch (e) {
      if (!mark) messages.replaceChildren(h('p.pc-empty', {}, (e as Error).message));
    }
  };
  const loop = () => {
    window.clearTimeout(timer);
    if (closed) return;
    const busy = worker()?.status === 'working';
    timer = window.setTimeout(async () => {
      await load();
      loop();
    }, busy ? POLL_BUSY : POLL_IDLE);
  };
  const onVisible = () => {
    if (!document.hidden) void load();
  };
  document.addEventListener('visibilitychange', onVisible);

  // The box grows with what's typed, up to a few lines.
  const fit = () => {
    box.style.height = 'auto';
    box.style.height = `${Math.min(box.scrollHeight, 140)}px`;
  };
  box.addEventListener('input', fit);
  box.addEventListener('keydown', (e) => {
    // Enter sends on a computer; on a phone the keyboard's own return key makes a new line.
    if (e.key === 'Enter' && !e.shiftKey && !matchMedia('(pointer: coarse)').matches) {
      e.preventDefault();
      form.requestSubmit();
    }
  });
  form.addEventListener('submit', (e) => {
    e.preventDefault();
    const text = box.value.trim();
    if (!text) return;
    opts.wake();
    net.send({ t: 'worker.prompt', workerId, prompt: text });
    box.value = '';
    fit();
    // Show it straight away; the transcript has it a moment later.
    messages.querySelector('.pc-empty')?.remove();
    messages.append(h('div.pc-msg.pc-you.pc-pending', {}, h('div.pc-text', {}, text)));
    scroller.scrollTop = scroller.scrollHeight;
    window.setTimeout(() => void load(), 800);
  });

  clip.addEventListener('click', () => attach.click());
  attach.addEventListener('change', async () => {
    const picked = [...(attach.files ?? [])];
    attach.value = '';
    const paths: string[] = [];
    for (const f of picked) {
      if (f.size > DROP_MAX_BYTES) {
        toast(`${f.name} is too big (${DROP_MAX_BYTES / 1024 / 1024} MB at most)`, 'warn');
        continue;
      }
      try {
        const q = new URLSearchParams({ floor: floor(), worker: workerId, name: f.name });
        const res = await fetch(`/api/term/drop?${q}`, { method: 'POST', headers: { 'content-type': f.type || 'application/octet-stream' }, body: f });
        const r = (await res.json().catch(() => ({}))) as { path?: string; error?: string };
        if (!res.ok || !r.path) throw new Error(r.error ?? `${f.name} could not be sent`);
        paths.push(r.path);
      } catch (err) {
        toast((err as Error).message, 'warn');
      }
    }
    if (!paths.length) return;
    box.value = `${box.value.trim() ? `${box.value.trim()} ` : ''}${droppedPaths(paths)} `;
    fit();
    box.focus();
  });

  openModal(el, {
    doing: 'in a chat',
    onClose: () => {
      closed = true;
      window.clearTimeout(timer);
      document.removeEventListener('visibilitychange', onVisible);
      offWorkers?.();
    },
  });
  drawWorker();
  void load().then(() => {
    scroller.scrollTop = scroller.scrollHeight;
    loop();
  });
}
