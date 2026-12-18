// The folder a worker works in, for the phone (session.ts): its folders and files, one to look at
// (a picture, or the text of anything else), to save to the phone, or to ask the worker about, and
// a file from the phone put in it (/api/workfiles, internal/workfiles).

import { h, toast } from '../ui/dom';
import { crumbs, sizeLabel } from './shape';

export interface FileEntry {
  name: string;
  dir?: boolean;
  size?: number;
  mod: number;
}

interface Folder {
  path: string;
  entries: FileEntry[];
  more?: boolean;
}

const PICTURE = /\.(png|jpe?g|gif|webp)$/i;

export interface FilesView {
  el: HTMLElement;
  /** Shows the folder it's in again (it may have changed). */
  refresh(): void;
}

/**
 * The Files tab for a worker. ask puts a file's path in the chat's box, to ask the worker about it.
 */
export function filesView(floor: () => string, worker: string, ask: (path: string) => void): FilesView {
  const head = h('div.pf-head');
  const list = h('div.pf-list');
  const upload = h('input', { type: 'file', multiple: true, hidden: true }) as HTMLInputElement;
  const el = h('div.pf', {}, head, list, upload);
  let path = '';

  const url = (p: string, extra: Record<string, string> = {}) => `/api/workfiles?${new URLSearchParams({ floor: floor(), worker, path: p, ...extra })}`;

  const show = async (p: string) => {
    list.replaceChildren(h('p.pc-empty', {}, 'Loading…'));
    try {
      const res = await fetch(url(p), { cache: 'no-store' });
      const body = (await res.json()) as Folder & { error?: string };
      if (!res.ok) throw new Error(body.error ?? 'Could not open that folder');
      path = body.path;
      drawHead();
      const rows: HTMLElement[] = body.entries.map((e) => row(e));
      if (!rows.length) rows.push(h('p.pc-empty', {}, 'This folder is empty.'));
      if (body.more) rows.push(h('p.pc-source', {}, 'Only the first 1,000 are shown.'));
      list.replaceChildren(...rows);
    } catch (e) {
      list.replaceChildren(h('p.pc-empty', {}, (e as Error).message));
    }
  };

  const drawHead = () => {
    const trail = h('nav.pf-crumbs', { 'aria-label': 'Folder' });
    crumbs(path).forEach(([name, to], i, all) => {
      if (i) trail.append(h('span.pf-sep', {}, '/'));
      trail.append(i === all.length - 1 ? h('b', {}, name) : h('button.pf-crumb', { type: 'button', onclick: () => void show(to) }, name));
    });
    const up = h('button.btn', { type: 'button', title: 'Put a file from this phone in this folder', onclick: () => upload.click() }, 'Upload');
    head.replaceChildren(trail, up);
  };

  const row = (e: FileEntry) => {
    const full = path ? `${path}/${e.name}` : e.name;
    return h(
      'button.pf-row',
      { type: 'button', onclick: () => (e.dir ? void show(full) : openFile(full, e)) },
      h('span.pf-icon', { 'aria-hidden': 'true' }, e.dir ? '📁' : PICTURE.test(e.name) ? '🖼' : '📄'),
      h('span.pf-name', {}, e.name),
      h('span.pf-meta', {}, e.dir ? '' : sizeLabel(e.size)),
    );
  };

  const openFile = (full: string, e: FileEntry) => {
    const body = h('div.pf-body', {}, h('p.pc-empty', {}, 'Loading…'));
    const back = h('button.btn', { type: 'button', onclick: () => void show(path) }, '‹ Back');
    const save = h('a.btn', { href: url(full, { download: '1' }), download: e.name }, 'Save');
    const askBtn = h('button.btn.primary', { type: 'button', onclick: () => ask(full) }, 'Ask about it');
    head.replaceChildren(back, h('b.pf-file', {}, e.name), save, askBtn);
    list.replaceChildren(body);
    if (PICTURE.test(e.name)) {
      body.replaceChildren(h('img.pf-pic', { src: url(full), alt: e.name }));
      return;
    }
    if ((e.size ?? 0) > 2 * 1024 * 1024) {
      body.replaceChildren(h('p.pc-empty', {}, `${sizeLabel(e.size)} is too big to show here: save it instead.`));
      return;
    }
    void fetch(url(full), { cache: 'no-store' })
      .then(async (res) => {
        const text = await res.text();
        if (!res.ok) throw new Error((JSON.parse(text) as { error?: string }).error ?? 'Could not open it');
        body.replaceChildren(/\0/.test(text.slice(0, 2000)) ? h('p.pc-empty', {}, 'Not a text file: save it to open it.') : h('pre.pf-text', {}, text));
      })
      .catch((err: Error) => body.replaceChildren(h('p.pc-empty', {}, err.message)));
  };

  upload.addEventListener('change', async () => {
    const files = [...(upload.files ?? [])];
    upload.value = '';
    for (const f of files) {
      try {
        const res = await fetch(url(path, { name: f.name }), { method: 'POST', headers: { 'content-type': f.type || 'application/octet-stream' }, body: f });
        const r = (await res.json().catch(() => ({}))) as { path?: string; error?: string };
        if (!res.ok || !r.path) throw new Error(r.error ?? `${f.name} could not be uploaded`);
        toast(`Put ${r.path} on the computer`, 'info');
      } catch (e) {
        toast((e as Error).message, 'warn');
      }
    }
    void show(path);
  });

  return { el, refresh: () => void show(path) };
}
