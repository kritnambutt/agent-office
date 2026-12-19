// Files attached to a new session's prompt in the composer: the + under the box (the computer's own
// file picker in the desktop app, the browser's elsewhere), files dragged onto the composer, and
// pictures pasted into it. Each shows as a chip above the text, with a preview (a picture or a
// video's first frame, else its type), its name, its type and where it is, and a ✕ to take it off.
// A file that came from the browser is sent to the office, which keeps it on its machine
// (internal/attach); one picked in the app, or dropped from Finder there, is used where it is. The
// session's prompt lists every file's path (attach-shape.ts), which Claude Code, Codex and
// Antigravity all open the same way.

import './attachments.css';
import { h, toast } from '../ui/dom';
import { nativeFiles, pickNativeFiles } from '../shared/native-files';
import { fileUrlPaths, folderOf, kindLabel, nameOf, previewKind, promptWithFiles, shortName, sizeLabel } from './attach-shape';

interface Item {
  id: number;
  name: string;
  mime: string;
  size?: number;
  /** Where the agent will find it: known at once for a path, once sent for a file from the browser. */
  path: string | null;
  /** Sent from the browser, so `path` is the office's copy. */
  uploaded?: boolean;
  /** Sent to the office yet (0-1), while it's on its way. */
  progress?: number;
  error?: string;
  /** An object URL of the file, for its preview; let go when it's taken off. */
  url?: string;
  xhr?: XMLHttpRequest;
  chip?: HTMLElement;
}

export interface Attachments {
  /** The row of chips, above the text in the box: empty and hidden with nothing attached. */
  tray: HTMLElement;
  /** The + that opens the file picker. */
  button: HTMLElement;
  /**
   * Takes files dropped anywhere in the window while `zone` (the composer) shows, and pictures
   * pasted into `field`.
   */
  bind(zone: HTMLElement, field: () => HTMLTextAreaElement | null): void;
  /** Says what's in the way of starting, if anything: a file still on its way, or one that failed. */
  blocked(): string | null;
  /** Any files attached. */
  any(): boolean;
  /** The prompt with every attached file's path after what was typed. */
  prompt(text: string): string;
  /** Takes everything off, once the session has started with them. */
  clear(): void;
}

let nextId = 1;

/** Sends a file from the browser to the office; resolves to where the office keeps it. */
function upload(item: Item, f: File, progress: () => void): Promise<string> {
  return new Promise((resolve, reject) => {
    const xhr = new XMLHttpRequest();
    item.xhr = xhr;
    xhr.open('POST', `/api/attach?${new URLSearchParams({ name: f.name })}`);
    xhr.setRequestHeader('content-type', f.type || 'application/octet-stream');
    xhr.upload.onprogress = (e) => {
      if (!e.lengthComputable) return;
      item.progress = e.loaded / e.total;
      progress();
    };
    xhr.onload = () => {
      let r: { path?: string; error?: string } = {};
      try {
        r = JSON.parse(xhr.responseText);
      } catch {
        // not JSON: said below
      }
      if (xhr.status === 200 && r.path) resolve(r.path);
      else reject(new Error(r.error ?? `${f.name} could not be attached`));
    };
    xhr.onerror = () => reject(new Error(`${f.name} could not be sent to the office`));
    xhr.onabort = () => reject(new Error('aborted'));
    xhr.send(f);
  });
}

const FILE_ICON =
  '<svg viewBox="0 0 24 24" aria-hidden="true"><path d="M14 3H7a2 2 0 0 0-2 2v14a2 2 0 0 0 2 2h10a2 2 0 0 0 2-2V8z"/><path d="M14 3v5h5"/></svg>';
const PLAY_ICON = '<svg viewBox="0 0 24 24" aria-hidden="true"><path d="M8 5.5v13l11-6.5z"/></svg>';
const AUDIO_ICON = '<svg viewBox="0 0 24 24" aria-hidden="true"><path d="M9 18V5l11-2v13"/><circle cx="6" cy="18" r="3"/><circle cx="17" cy="16" r="3"/></svg>';

export function attachments(onChange: () => void = () => {}): Attachments {
  const items: Item[] = [];
  const tray = h('div.hx-att-tray', { hidden: true, role: 'list', 'aria-label': 'Attached files' });
  const input = h('input', { type: 'file', multiple: true, hidden: true, tabindex: -1 }) as HTMLInputElement;
  const button = h('button.hx-att-add', { type: 'button', title: 'Attach files', 'aria-label': 'Attach files' });
  button.innerHTML = '<svg viewBox="0 0 20 20" aria-hidden="true"><path d="M10 4v12M4 10h12"/></svg>';
  tray.append(input);

  const preview = (it: Item) => {
    const kind = previewKind(it.name, it.mime);
    const box = h('div.hx-att-thumb', { class: kind });
    if (it.url && kind === 'image') box.append(h('img', { src: it.url, alt: '' }));
    else if (it.url && kind === 'video') {
      const v = h('video', { src: `${it.url}#t=0.1`, muted: true, preload: 'metadata', playsinline: true }) as HTMLVideoElement;
      v.muted = true;
      box.append(v);
    }
    const mark = h('span.hx-att-mark');
    mark.innerHTML = kind === 'video' ? PLAY_ICON : kind === 'audio' ? AUDIO_ICON : it.url && kind === 'image' ? '' : FILE_ICON;
    box.append(mark, h('span.hx-att-kind', {}, kindLabel(it.name, it.mime)));
    return box;
  };

  /** The second line: where it is, or how far it's got. */
  const where = (it: Item) => {
    if (it.error) return it.error;
    if (!it.path) return `Uploading${it.progress != null ? ` ${Math.round(it.progress * 100)}%` : '…'}${it.size != null ? ` · ${sizeLabel(it.size)}` : ''}`;
    // A file from the browser is a copy in the office's own folder, which says nothing useful: its
    // whole path is in the chip's tooltip, and in the prompt.
    if (it.uploaded) return `Uploaded · ${sizeLabel(it.size ?? 0)}`;
    return folderOf(it.path);
  };

  const chip = (it: Item) => {
    const remove = h('button.hx-att-x', { type: 'button', title: `Remove ${it.name}`, 'aria-label': `Remove ${it.name}` }, '✕');
    remove.addEventListener('click', () => take(it));
    const bar = h('span.hx-att-bar');
    const el = h(
      'div.hx-att',
      { role: 'listitem', title: it.path ?? it.name, class: it.error ? 'failed' : it.path ? '' : 'sending' },
      preview(it),
      h('div.hx-att-text', {}, h('span.hx-att-name', {}, shortName(it.name)), h('span.hx-att-where', {}, where(it))),
      bar,
      remove,
    );
    if (!it.path && !it.error) bar.style.width = `${Math.round((it.progress ?? 0) * 100)}%`;
    return el;
  };

  const draw = (it: Item) => {
    const next = chip(it);
    if (it.chip?.isConnected) it.chip.replaceWith(next);
    else tray.append(next);
    it.chip = next;
  };

  const changed = () => {
    tray.hidden = items.length === 0;
    onChange();
  };

  const take = (it: Item) => {
    const i = items.indexOf(it);
    if (i < 0) return;
    items.splice(i, 1);
    it.xhr?.abort();
    if (it.url) URL.revokeObjectURL(it.url);
    it.chip?.remove();
    changed();
  };

  const addPaths = (paths: string[]) => {
    for (const p of paths) {
      if (items.some((it) => it.path === p)) continue;
      const it: Item = { id: nextId++, name: nameOf(p), mime: '', path: p };
      items.push(it);
      draw(it);
    }
    changed();
  };

  const addFiles = (files: File[]) => {
    for (const f of files) {
      const it: Item = { id: nextId++, name: f.name || 'Pasted picture.png', mime: f.type, size: f.size, path: null, progress: 0, uploaded: true };
      if (previewKind(it.name, f.type) !== 'file') it.url = URL.createObjectURL(f);
      items.push(it);
      draw(it);
      upload(it, f, () => draw(it)).then(
        (path) => {
          it.path = path;
          it.xhr = undefined;
          if (items.includes(it)) draw(it);
          onChange();
        },
        (err: Error) => {
          it.xhr = undefined;
          if (!items.includes(it)) return;
          it.error = err.message;
          draw(it);
          toast(err.message, 'warn');
          onChange();
        },
      );
    }
    changed();
  };

  input.addEventListener('change', () => {
    addFiles([...(input.files ?? [])]);
    input.value = '';
  });
  button.addEventListener('click', () => {
    if (!nativeFiles()) return input.click();
    pickNativeFiles().then(addPaths, (err: Error) => toast(err.message, 'warn'));
  });

  const hasFiles = (e: DragEvent) => !!e.dataTransfer?.types.includes('Files');

  return {
    tray,
    button,
    bind(zone, field) {
      // While the composer shows, the whole window takes a drop, as Claude's does: the area it's in
      // (`zone`'s main panel) is outlined and the box says "Drop files here". With a session open
      // the composer is hidden and its terminal takes drops itself.
      const area = zone.closest('main') ?? zone;
      const live = () => !!field()?.isConnected && zone.offsetParent !== null;
      const shade = h('div.hx-att-drop', { hidden: true, 'aria-hidden': 'true' });
      document.body.append(shade);
      let depth = 0;
      const show = (on: boolean) => {
        zone.querySelector('.hx-c-box')?.classList.toggle('dropping', on);
        if (on) {
          const r = area.getBoundingClientRect();
          Object.assign(shade.style, { left: `${r.left}px`, top: `${r.top}px`, width: `${r.width}px`, height: `${r.height}px` });
        }
        shade.hidden = !on;
      };
      const end = () => {
        depth = 0;
        show(false);
      };
      document.addEventListener('dragenter', (e) => {
        if (!hasFiles(e) || !live()) return;
        e.preventDefault();
        if (depth++ === 0) show(true);
      });
      document.addEventListener('dragover', (e) => {
        if (!hasFiles(e) || !live()) return;
        e.preventDefault();
        e.dataTransfer!.dropEffect = 'copy';
      });
      document.addEventListener('dragleave', (e) => {
        if (hasFiles(e) && depth > 0 && --depth === 0) end();
      });
      document.addEventListener('dragend', end);
      document.addEventListener('drop', (e) => {
        if (!hasFiles(e)) return;
        end();
        if (!live()) return;
        e.preventDefault();
        const files = [...e.dataTransfer!.files];
        // In the app the office runs on this computer, so a file from Finder can stay where it is.
        const paths = nativeFiles() ? fileUrlPaths(e.dataTransfer!.getData('text/uri-list')) : [];
        if (paths.length && paths.length === files.length) addPaths(paths);
        else addFiles(files);
        field()?.focus();
      });
      // A file on the clipboard (a screenshot, or a file copied in Finder) attaches rather than pastes.
      zone.addEventListener('paste', (e) => {
        if (!(e.target instanceof HTMLTextAreaElement) || e.target !== field()) return;
        const files = [...(e.clipboardData?.files ?? [])];
        if (!files.length) return;
        e.preventDefault();
        addFiles(files);
      });
    },
    blocked() {
      if (items.some((it) => it.error)) return 'Remove the files that couldn’t be attached first';
      if (items.some((it) => !it.path)) return 'Wait a moment: a file is still being attached';
      return null;
    },
    any: () => items.length > 0,
    prompt: (text) => promptWithFiles(text, items.flatMap((it) => (it.path ? [it.path] : []))),
    clear() {
      for (const it of [...items]) {
        if (it.url) URL.revokeObjectURL(it.url);
        it.chip?.remove();
      }
      items.length = 0;
      changed();
    },
  };
}
