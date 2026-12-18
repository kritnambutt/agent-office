// The right panel's Artifacts: the pages agents made, small enough to sit beside a session. The
// list (this project's first, a search box), and the one you pick running in the same sandboxed
// frame the big Artifacts view uses. Sharing, deleting and Clear stay in the big view ("Open large",
// or "Manage" for all of them).

import { store } from '../state';
import { h, timeAgo } from '../ui/dom';
import { grouped, type Artifact } from './artifacts';

/** How often the list looks for new pages while it shows. */
const POLL_MS = 15_000;

export interface SideArtifacts {
  el: HTMLElement;
  show(): void;
  stop(): void;
}

export function sideArtifacts(openLarge: (id?: string) => void): SideArtifacts {
  const search = h('input.hx-lg-filter', { type: 'search', placeholder: 'Search artifacts', 'aria-label': 'Search artifacts', spellcheck: 'false' }) as HTMLInputElement;
  const list = h('div.hx-sa-list');
  const viewer = h('div.hx-sa-view');
  const all = h('button.btn.small', { type: 'button', title: 'Every artifact in the big view: share, delete, Clear, the public link', onclick: () => openLarge() }, 'Manage');
  const el = h('div.hx-sa', {}, h('div.hx-lg-head.hx-sa-head', {}, search, all), list, viewer);

  let items: Artifact[] = [];
  let picked: Artifact | null = null;
  let timer: ReturnType<typeof setInterval> | undefined;

  async function load() {
    try {
      const res = await fetch('/api/artifacts', { cache: 'no-store' });
      if (!res.ok) throw new Error(String(res.status));
      items = ((await res.json()) as { items: Artifact[] }).items;
    } catch {
      list.replaceChildren(h('p.hx-r-empty', {}, 'Couldn’t load the artifacts.'));
      return;
    }
    renderList();
  }

  function renderList() {
    const here = store.floors.find((f) => f.id === store.floor)?.name;
    const groups = grouped(items, search.value);
    // This project's pages first.
    groups.sort(([a], [b]) => Number(b === here) - Number(a === here));
    if (!groups.length) {
      list.replaceChildren(h('p.hx-r-empty', {}, items.length ? 'None match.' : 'No artifacts yet. When an agent makes a page (a plan, a report, a demo), it shows here.'));
      return;
    }
    list.replaceChildren(
      ...groups.flatMap(([name, group]) => [
        h('h3.hx-a-group', {}, name),
        ...group.map((a) =>
          h(
            'button.hx-a-item',
            { type: 'button', onclick: () => pick(a) },
            h('span.hx-a-title', {}, a.title),
            h('span.hx-a-sub', {}, [a.by, timeAgo(a.updated)].filter(Boolean).join(' · ')),
          ),
        ),
      ]),
    );
  }

  function pick(a: Artifact | null) {
    picked = a;
    el.classList.toggle('viewing', !!a);
    if (!a) return void viewer.replaceChildren();
    viewer.replaceChildren(
      h(
        'div.hx-sa-bar',
        {},
        h('button.hx-icon', { type: 'button', title: 'All artifacts', 'aria-label': 'All artifacts', onclick: () => pick(null) }, '‹'),
        h('span.hx-sa-title', { title: a.title }, a.title),
        h('button.btn.small', { type: 'button', title: 'Open it in the big Artifacts view, to share or delete it', onclick: () => openLarge(a.id) }, 'Open large'),
      ),
      h('iframe.hx-a-frame', {
        src: `/a/${a.id}`,
        title: a.title,
        sandbox: 'allow-scripts allow-forms allow-popups allow-popups-to-escape-sandbox allow-modals allow-downloads allow-pointer-lock',
      }),
    );
  }

  search.addEventListener('input', renderList);
  search.addEventListener('keydown', (e) => e.key === 'Escape' && search.value && (e.stopPropagation(), (search.value = ''), renderList()));

  return {
    el,
    show() {
      void load();
      clearInterval(timer);
      timer = setInterval(() => document.visibilityState === 'visible' && !picked && void load(), POLL_MS);
    },
    stop() {
      clearInterval(timer);
    },
  };
}
