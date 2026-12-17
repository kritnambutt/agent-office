// Guide in the harness: the user's guide in docs/knowledge/ (what the office does, how to run it, how
// it works), read inside the app. The pages are built into the page from the Markdown files, so the
// guide on GitHub and the one here are always the same text.

import { h, openModal } from '../ui/dom';
import { markdownFile } from '../ui/markdown';
import { guideLink, guidePages } from './guide-pages';

const FILES = import.meta.glob('../../../docs/knowledge/*.md', { query: '?raw', import: 'default', eager: true }) as Record<string, string>;
const PAGES = guidePages(FILES);
const IDS = new Set(PAGES.map((p) => p.id));

/** The last page read, so the guide opens where you left it. */
let last = PAGES[0]?.id ?? '';

export function openGuide() {
  const nav = h('nav.hx-set-nav');
  const body = h('div.hx-set-body.hx-guide-body');
  const el = h('div.modal.hx-settings.hx-guide', { role: 'dialog', 'aria-label': 'Guide' }, h('header', {}, h('h2', {}, 'Guide')), h('div.hx-set-main', {}, nav, body));

  const show = (id: string, hash = '') => {
    const page = PAGES.find((p) => p.id === id) ?? PAGES[0];
    if (!page) return;
    last = page.id;
    nav.replaceChildren(
      ...PAGES.map((p) =>
        h('button.hx-set-tab', { type: 'button', class: p.id === page.id ? 'on' : '', 'aria-current': p.id === page.id ? 'page' : undefined, onclick: () => show(p.id) }, p.title),
      ),
    );
    body.replaceChildren(markdownFile(page.src));
    const target = hash && body.querySelector(`#${CSS.escape(hash)}`);
    if (target) target.scrollIntoView();
    else body.scrollTop = 0;
  };

  // Links between the pages stay in the guide; the rest open on GitHub or their own site.
  body.addEventListener('click', (e) => {
    const a = (e.target as Element).closest('a');
    const href = a?.getAttribute('href');
    if (!a || !href) return;
    e.preventDefault();
    if (href.startsWith('#')) return body.querySelector(`#${CSS.escape(href.slice(1))}`)?.scrollIntoView();
    const to = guideLink(href, IDS);
    if ('page' in to) show(to.page, to.hash);
    else window.open(to.url, '_blank', 'noopener');
  });

  openModal(el);
  show(last);
}
