// The harness's Artifacts: the pages agents made with `office-artifact` (a plan, a report, a demo;
// internal/artifacts). The list down the left, by project and newest first, with a search box; the one
// you pick on the right, running in a sandboxed frame (/a/<id>). Share makes a public link (/p/<token>)
// or takes it back; Tailscale Funnel opens public links to the internet from this computer. Each one
// can be deleted, and Clear deletes every private one nobody has opened for 90 days.

import './artifacts.css';
import { h, openModal, timeAgo, toast } from '../ui/dom';

export interface Artifact {
  id: string;
  title: string;
  kind: 'html' | 'markdown';
  floor?: string;
  floorName?: string;
  worker?: string;
  by?: string;
  created: number;
  updated: number;
  opened?: number;
  version: number;
  size: number;
  public?: string;
  stale?: boolean;
}

export interface FunnelState {
  available: boolean;
  on: boolean;
  busy?: boolean;
  url?: string;
  error?: string;
  enableUrl?: string;
}

interface Listing {
  items: Artifact[];
  funnel?: FunnelState;
}

export interface ArtifactsView {
  /** Shows the artifacts in the pane, with this one open (or the newest). */
  show(id?: string): void;
  hide(): void;
  isOpen(): boolean;
}

async function call(method: string, path: string, body?: unknown): Promise<any> {
  const res = await fetch(path, {
    method,
    cache: 'no-store',
    headers: body === undefined ? {} : { 'content-type': 'application/json' },
    body: body === undefined ? undefined : JSON.stringify(body),
  });
  const json = await res.json().catch(() => ({}));
  if (!res.ok) throw new Error(json.error ?? `${res.status} ${res.statusText}`);
  return json;
}

/** The address a public link opens at: through the Funnel when it's on, else this office's own. */
export function publicLink(a: Artifact, funnel?: FunnelState): string {
  const base = funnel?.on && funnel.url ? funnel.url : location.origin;
  return `${base}/p/${a.public}`;
}

/** Artifacts by project, in the order their newest one was made. */
export function grouped(items: Artifact[], query: string): [string, Artifact[]][] {
  const q = query.trim().toLowerCase();
  const groups = new Map<string, Artifact[]>();
  for (const a of items) {
    if (q && !`${a.title} ${a.by ?? ''} ${a.floorName ?? ''}`.toLowerCase().includes(q)) continue;
    const key = a.floorName || 'Other';
    if (!groups.has(key)) groups.set(key, []);
    groups.get(key)!.push(a);
  }
  return [...groups];
}

function confirmDialog(title: string, text: string, yes: string, run: () => Promise<void>) {
  const go = h('button.btn.danger', { type: 'button' }, yes);
  const modal = openModal(
    h(
      'div.modal.hx-confirm',
      { role: 'dialog', 'aria-label': title },
      h('header', {}, h('h2', {}, title)),
      h('div.body', {}, h('p', {}, text)),
      h('footer', {}, h('button.btn', { type: 'button', onclick: () => modal.close() }, 'Cancel'), go),
    ),
  );
  go.addEventListener('click', async () => {
    go.disabled = true;
    try {
      await run();
      modal.close();
    } catch (e) {
      toast((e as Error).message, 'error');
      go.disabled = false;
    }
  });
  go.focus();
}

export function artifactsView(pane: HTMLElement, count: (n: number) => void): ArtifactsView {
  let open = false;
  let items: Artifact[] = [];
  let funnel: FunnelState | undefined;
  let picked: string | null = null;
  let query = '';
  let timer: ReturnType<typeof setInterval> | undefined;

  const search = h('input.hx-a-search', { type: 'search', placeholder: 'Search artifacts', 'aria-label': 'Search artifacts' });
  search.addEventListener('input', () => {
    query = search.value;
    renderList();
  });
  const clearBtn = h('button.btn.small', { type: 'button', title: 'Delete every private artifact nobody has opened for 90 days' }, 'Clear old');
  clearBtn.addEventListener('click', () => {
    const stale = items.filter((a) => a.stale).length;
    confirmDialog('Clear old artifacts', `Delete ${stale} private artifact${stale === 1 ? '' : 's'} nobody has opened for 90 days? Public ones stay.`, 'Delete', async () => {
      const { removed } = await call('POST', '/api/artifacts/clear');
      toast(`Deleted ${removed} old artifact${removed === 1 ? '' : 's'}`);
      await load();
    });
  });
  const list = h('nav.hx-a-list', { 'aria-label': 'Artifacts' });
  const viewer = h('section.hx-a-view');
  const root = h(
    'div.hx-artifacts',
    {},
    h('aside.hx-a-side', {}, h('div.hx-a-head', {}, h('h2', {}, 'Artifacts'), clearBtn), search, list),
    viewer,
  );
  pane.append(root);

  async function load() {
    try {
      const got = (await call('GET', '/api/artifacts')) as Listing;
      items = got.items;
      funnel = got.funnel;
    } catch (e) {
      if (open) toast(`Couldn't load the artifacts: ${(e as Error).message}`, 'error');
      return;
    }
    count(items.length);
    if (!open) return;
    if (picked && !items.some((a) => a.id === picked)) picked = null;
    if (!picked && items.length) picked = items[0].id;
    renderList();
    renderViewer();
  }

  function renderList() {
    const stale = items.filter((a) => a.stale).length;
    clearBtn.disabled = stale === 0;
    clearBtn.textContent = stale ? `Clear old (${stale})` : 'Clear old';
    const groups = grouped(items, query);
    if (!groups.length) {
      list.replaceChildren(h('p.hx-a-empty', {}, items.length ? 'Nothing matches.' : 'No artifacts yet. Ask a session for a plan or a report "as an artifact".'));
      return;
    }
    list.replaceChildren(
      ...groups.flatMap(([name, group]) => [
        h('h3.hx-a-group', {}, name),
        ...group.map((a) =>
          h(
            'button.hx-a-item',
            { type: 'button', class: a.id === picked ? 'on' : '', 'aria-current': a.id === picked ? 'true' : undefined, onclick: () => pick(a.id) },
            h('span.hx-a-title', {}, a.title),
            h(
              'span.hx-a-sub',
              {},
              [a.by, timeAgo(a.updated)].filter(Boolean).join(' · '),
              a.public ? h('span.hx-a-badge', { title: 'Anyone with the link can open it' }, 'Public') : null,
            ),
          ),
        ),
      ]),
    );
  }

  function pick(id: string) {
    picked = id;
    history.replaceState(null, '', `#artifacts/${id}`);
    renderList();
    renderViewer();
  }

  /** The share box: private or public, the link, and the Funnel that takes it to the internet. */
  function sharePanel(a: Artifact): HTMLElement {
    const set = async (pub: boolean) => {
      try {
        const next = (await call('POST', `/api/artifacts/${a.id}`, { public: pub })) as Artifact;
        items = items.map((x) => (x.id === a.id ? { ...x, ...next } : x));
        renderList();
        renderViewer();
      } catch (e) {
        toast((e as Error).message, 'error');
      }
    };
    const seg = h(
      'div.hx-seg',
      { role: 'group', 'aria-label': 'Who can open it' },
      h('button', { type: 'button', class: a.public ? '' : 'on', onclick: () => a.public && set(false) }, 'Private'),
      h('button', { type: 'button', class: a.public ? 'on' : '', onclick: () => !a.public && set(true) }, 'Public'),
    );
    const parts: HTMLElement[] = [seg];
    if (!a.public) {
      parts.push(h('p.hx-a-note', {}, 'Only people signed in to this office can open it.'));
    } else {
      const link = publicLink(a, funnel);
      const input = h('input.hx-a-link', { type: 'text', readonly: true, value: link, 'aria-label': 'Public link' });
      input.addEventListener('focus', () => input.select());
      const copy = h('button.btn.small', { type: 'button' }, 'Copy');
      copy.addEventListener('click', async () => {
        await navigator.clipboard?.writeText(link).catch(() => input.select());
        copy.textContent = 'Copied';
        setTimeout(() => (copy.textContent = 'Copy'), 1500);
      });
      parts.push(h('div.hx-a-linkrow', {}, input, copy));
      parts.push(h('p.hx-a-note', {}, 'Anyone with the link can open it, without signing in. Make it private to turn the link off.'));
      parts.push(funnelRow());
    }
    return h('div.hx-a-share', {}, ...parts);
  }

  function funnelRow(): HTMLElement {
    const f = funnel;
    if (!f?.available) {
      return h('p.hx-a-note', {}, 'The link works wherever this office can be reached. To open it to the internet from this computer, install Tailscale and turn on Funnel here.');
    }
    const btn = h('button.btn.small', { type: 'button', disabled: !!f.busy }, f.busy ? 'Working…' : f.on ? 'Turn off' : 'Turn on');
    btn.addEventListener('click', async () => {
      btn.disabled = true;
      btn.textContent = 'Working…';
      try {
        funnel = (await call('POST', '/api/artifacts/funnel', { on: !f.on })) as FunnelState;
      } catch (e) {
        toast((e as Error).message, 'error');
      }
      renderViewer();
    });
    const state = f.on ? `On: public links open from anywhere at ${f.url}` : 'Off: public links only open where this office can be reached.';
    return h(
      'div.hx-a-funnel',
      {},
      h('div.hx-a-funnel-row', {}, h('span', {}, h('b', {}, 'Tailscale Funnel '), state), btn),
      f.error ? h('p.hx-a-note.bad', {}, f.error, ' ', f.enableUrl ? h('a', { href: f.enableUrl, target: '_blank', rel: 'noopener' }, 'Allow Funnel') : null) : null,
    );
  }

  let shareOpen = false;
  let shown: string | null = null;
  // The bar and the share box are drawn again as things change; the frame only when it's another
  // artifact or a new version, since moving an iframe in the page reloads it.
  const bar = h('header.hx-a-bar');
  const shareBox = h('div.hx-a-sharebox');
  let frame: HTMLIFrameElement | null = null;
  function renderViewer() {
    const a = items.find((x) => x.id === picked);
    if (!a) {
      shown = null;
      frame = null;
      viewer.replaceChildren(h('div.hx-a-none', {}, h('p', {}, 'Pick an artifact to open it.')));
      return;
    }
    if (shown !== a.id) shareOpen = false;
    shown = a.id;
    const share = h('button.btn.small', { type: 'button', class: shareOpen ? 'on' : '', 'aria-expanded': String(shareOpen) }, a.public ? 'Shared' : 'Share');
    share.addEventListener('click', () => {
      shareOpen = !shareOpen;
      renderViewer();
    });
    const del = h('button.btn.small', { type: 'button', title: 'Delete this artifact' }, 'Delete');
    del.addEventListener('click', () =>
      confirmDialog('Delete artifact', `Delete "${a.title}"?${a.public ? ' Its public link stops working.' : ''}`, 'Delete', async () => {
        await call('DELETE', `/api/artifacts/${a.id}`);
        picked = null;
        await load();
      }),
    );
    const meta = [a.by && `by ${a.by}`, a.floorName, `updated ${timeAgo(a.updated)}`, a.version > 1 && `version ${a.version}`].filter(Boolean).join(' · ');
    bar.replaceChildren(
      h('div.hx-a-name', {}, h('h2', {}, a.title), h('p', {}, meta)),
      share,
      h('a.btn.small', { href: `/a/${a.id}`, target: '_blank', rel: 'noopener' }, 'Open'),
      h('a.btn.small', { href: `/a/${a.id}?download=1` }, 'Download'),
      del,
    );
    shareBox.replaceChildren(shareOpen ? sharePanel(a) : '');
    const key = `${a.id}@${a.version}`;
    if (!frame || frame.dataset.key !== key) {
      frame = h('iframe.hx-a-frame', {
        src: `/a/${a.id}`,
        title: a.title,
        sandbox: 'allow-scripts allow-forms allow-popups allow-popups-to-escape-sandbox allow-modals allow-downloads allow-pointer-lock',
        'data-key': key,
      });
      viewer.replaceChildren(bar, shareBox, frame);
    } else if (!viewer.contains(bar)) viewer.prepend(bar, shareBox);
  }

  return {
    show(id) {
      if (id) picked = id;
      open = true;
      pane.classList.add('artifacts');
      history.replaceState(null, '', picked ? `#artifacts/${picked}` : '#artifacts');
      void load();
      clearInterval(timer);
      // An agent may publish while you look: check now and then.
      timer = setInterval(() => document.visibilityState === 'visible' && void load(), 15_000);
    },
    hide() {
      if (!open) return;
      open = false;
      clearInterval(timer);
      pane.classList.remove('artifacts');
      viewer.replaceChildren();
      frame = null;
      shown = null;
    },
    isOpen: () => open,
  };
}

/** How many artifacts there are, for the side's count; undefined when it couldn't tell. */
export async function artifactCount(): Promise<number | undefined> {
  try {
    return ((await call('GET', '/api/artifacts')) as Listing).items.length;
  } catch {
    return undefined;
  }
}
