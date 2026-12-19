import './folderpicker.css';
import type { FolderEntry, ServerMsg } from '../../shared/protocol';
import type { Net } from '../net';
import { store } from '../state';
import { h, openModal, type Modal } from './dom';

// The elevator's folder picker: look through the folders on the office's machine, tick the project
// folders there, git checkouts or not, and make them all floors at once, without typing a path. Each
// one is used as it is (see floor.add with a folder): nothing is cloned or moved. Admins only, like
// the folders they look through. The desktop app uses the computer's own picker instead
// (harness/add-project.ts).

type Added = Extract<ServerMsg, { t: 'floor.added' }>;
type Folders = Extract<ServerMsg, { t: 'floor.folders' }>;

export interface FolderPickerOptions {
  net: Net;
  /** Hears every floor.added until the returned function is called. */
  watchAdded(fn: (msg: Added) => boolean): () => void;
  /** The floors it added, once it's done with every folder ticked (some may have failed). */
  done(floors: string[]): void;
}

/** Where it looked last, to open there again. */
const DIR_KEY = 'agent-office.folderpicker.dir';
/** Longer than the office takes to set up a floor in a checkout. */
const ADD_MS = 60_000;

let listing: ((msg: Folders) => void) | null = null;

/** The elevator feeds server messages through here, so the open picker hears its folders. */
export function routeFolderPickerMessage(msg: ServerMsg) {
  if (msg.t === 'floor.folders') listing?.(msg);
}

let current: Modal | null = null;

export function openFolderPicker(opts: FolderPickerOptions): void {
  if (current) return;
  const { net } = opts;
  let dir = localStorage.getItem(DIR_KEY) ?? '';
  let parent: string | undefined;
  let folders: FolderEntry[] = [];
  let loading = true;
  let error = '';
  /** Ticked folders, by path, kept while you look in other folders. */
  const ticked = new Map<string, FolderEntry>();
  /** While it adds them: the ones left, and how it went. */
  let queue: FolderEntry[] | null = null;
  let doing: FolderEntry | null = null;
  const addedFloors: string[] = [];
  const failed: string[] = [];
  let timer: number | undefined;

  const pathEl = h('span.fp-path');
  const upBtn = h('button.btn', { type: 'button', title: 'The folder this one is in', 'aria-label': 'Up a folder' }, '⬆');
  const homeBtn = h('button.btn', { type: 'button', title: 'Your home folder', 'aria-label': 'Home folder' }, '🏠');
  const listEl = h('div.fp-list', { role: 'list', 'aria-label': 'Folders' });
  const statusEl = h('div.fp-status');
  const countEl = h('span.grow');
  const addBtn = h('button.btn.primary', { type: 'button' }, '🛗 Add');

  const browse = (to?: string) => {
    loading = true;
    error = '';
    render();
    net.send({ t: 'floor.browse', dir: to });
  };

  const floorNo = (id: string) => store.floors.findIndex((f) => f.id === id) + 1;

  const row = (f: FolderEntry) => {
    const pickable = !f.floor;
    const box = h('input', { type: 'checkbox', 'aria-label': `Add ${f.name}`, disabled: !pickable || !!queue }) as HTMLInputElement;
    box.checked = ticked.has(f.path);
    const tick = () => {
      if (!pickable || queue) return;
      if (ticked.has(f.path)) ticked.delete(f.path);
      else ticked.set(f.path, f);
      render();
    };
    box.addEventListener('click', (e) => {
      e.stopPropagation();
      tick();
    });
    const open = h('button.btn.fp-open', { type: 'button', title: `Look inside ${f.name}`, 'aria-label': `Open ${f.name}`, disabled: !!queue }, '›');
    open.addEventListener('click', (e) => {
      e.stopPropagation();
      browse(f.path);
    });
    const tag = f.floor ? h('span.pill', {}, floorNo(f.floor) ? `floor ${floorNo(f.floor)}` : 'a floor') : f.checkout ? h('span.pill.fp-git', {}, 'git') : null;
    const el = h(
      'div.fp-row',
      { role: 'listitem', class: [pickable ? 'pickable' : '', ticked.has(f.path) ? 'sel' : ''].join(' '), title: f.path },
      pickable ? box : h('span.fp-nobox'),
      h('span.fp-icon', {}, f.checkout ? '📦' : '📁'),
      h('span.fp-text', {}, h('span.fp-name', {}, f.name), f.repo ? h('span.fp-sub', {}, f.repo) : null),
      tag,
      open,
    );
    // A click ticks it, as in Finder; a double click or › opens it, to look for projects in it.
    el.addEventListener('click', () => (pickable ? tick() : !queue && browse(f.path)));
    el.addEventListener('dblclick', () => !queue && browse(f.path));
    return el;
  };

  const render = () => {
    pathEl.textContent = dir || '~';
    upBtn.disabled = !parent || loading || !!queue;
    homeBtn.disabled = loading || !!queue;
    const rows = folders.map(row);
    if (!rows.length) rows.push(h('p.empty', {}, loading ? 'Looking…' : error ? '' : 'No folders in here.'));
    listEl.replaceChildren(...rows);
    const n = ticked.size;
    const lines: HTMLElement[] = [];
    if (queue) lines.push(h('p.note.busy', {}, `⏳ Adding ${doing?.name ?? '…'} (${addedFloors.length + failed.length + 1} of ${addedFloors.length + failed.length + queue.length + (doing ? 1 : 0)})…`));
    else lines.push(h('p.note', {}, 'Tick the project folders to add, with git or without (📦 is a git checkout); double-click one to look inside. Each is used where it is: nothing is cloned or moved.'));
    for (const e of [error, ...failed]) if (e) lines.push(h('p.err', {}, e));
    statusEl.replaceChildren(...lines);
    countEl.textContent = n ? [...ticked.values()].map((f) => f.name).join(', ') : 'Nothing ticked yet';
    addBtn.disabled = !n || !!queue;
    addBtn.textContent = queue ? '⏳ Adding…' : n > 1 ? `🛗 Add ${n} projects` : n ? `🛗 Add ${[...ticked.values()][0].name}` : '🛗 Add';
  };

  listing = (msg) => {
    loading = false;
    if (msg.error) {
      error = msg.error;
      // Where it looked last is gone: start again from home.
      if (dir && msg.dir === dir && !folders.length) dir = '';
    } else {
      dir = msg.dir;
      parent = msg.parent;
      folders = msg.folders;
      localStorage.setItem(DIR_KEY, dir);
    }
    render();
    listEl.scrollTop = 0;
  };

  /** Adds the next ticked folder, once the last one's answer is in. */
  const next = () => {
    clearTimeout(timer);
    doing = queue?.shift() ?? null;
    if (!doing) {
      queue = null;
      render();
      if (!failed.length) {
        modal.close();
        opts.done(addedFloors);
      }
      return;
    }
    render();
    const repo = doing.path;
    net.send({ t: 'floor.add', repo });
    timer = window.setTimeout(() => {
      if (doing?.path !== repo) return;
      failed.push(`${doing.name}: the office didn't answer — try again`);
      next();
    }, ADD_MS);
  };

  const stopWatching = opts.watchAdded((msg) => {
    if (!doing || msg.repo !== doing.path) return false;
    if (msg.floor) {
      addedFloors.push(msg.floor);
      ticked.delete(doing.path);
      const shown = folders.find((f) => f.path === doing!.path);
      if (shown) shown.floor = msg.floor;
    } else failed.push(`${doing.name}: ${msg.error ?? "couldn't be added"}`);
    next();
    return true;
  });

  addBtn.addEventListener('click', () => {
    if (queue || !ticked.size) return;
    failed.length = 0;
    queue = [...ticked.values()];
    next();
  });
  upBtn.addEventListener('click', () => parent && browse(parent));
  homeBtn.addEventListener('click', () => browse('~'));

  const el = h(
    'div.modal.folder-picker',
    { role: 'dialog', 'aria-label': 'Choose project folders' },
    h('header', {}, h('h2', {}, '📂 Choose project folders')),
    h('div.body', {}, h('div.fp-bar', {}, upBtn, homeBtn, pathEl), listEl, statusEl),
    h('footer', {}, countEl, addBtn),
  );
  const modal = openModal(el, {
    doing: '🛗 at the elevator',
    onClose: () => {
      current = null;
      listing = null;
      clearTimeout(timer);
      stopWatching();
      // Closed partway: what was added stays, and the elevator shows it.
      if (addedFloors.length && (queue || failed.length)) opts.done(addedFloors);
    },
  });
  current = modal;
  browse(dir || undefined);
}
