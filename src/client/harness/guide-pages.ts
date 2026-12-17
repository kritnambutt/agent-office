// The guide's pages (docs/knowledge/*.md), worked out from the files themselves so a new page needs
// nothing but its file: its id is its file name, its title its first heading, and README.md, the
// table of contents, comes first. Pure, so tests/guide.test.ts can check it without a browser.

export interface GuidePage {
  /** The file name, `01-what-it-is.md`. */
  id: string;
  title: string;
  src: string;
}

/** Where a link the guide can't show itself goes: the file on GitHub, beside docs/knowledge/. */
export const GUIDE_ON_GITHUB = 'https://github.com/kritnambutt/agent-office/blob/main/docs/knowledge/';

/** The pages from `{path: markdown}` (any path ending in the file name), contents first. */
export function guidePages(files: Record<string, string>): GuidePage[] {
  const pages = Object.entries(files).map(([path, src]) => {
    const id = path.slice(path.lastIndexOf('/') + 1);
    const heading = /^#\s+(.+)$/m.exec(src);
    return { id, title: heading ? heading[1].trim() : id.replace(/\.md$/, ''), src };
  });
  return pages.sort((a, b) => (a.id === 'README.md' ? -1 : b.id === 'README.md' ? 1 : a.id.localeCompare(b.id)));
}

/**
 * What a link in a guide page leads to: another page of the guide (`{page, hash}`), or a web address
 * to open in a new tab. Links to the rest of the repo (`../workflows.md`) go to GitHub.
 */
export function guideLink(href: string, ids: ReadonlySet<string>): { page: string; hash: string } | { url: string } {
  if (/^[a-z][a-z0-9+.-]*:/i.test(href) || href.startsWith('//')) return { url: href };
  const [raw, hash = ''] = href.split('#');
  const path = raw.replace(/^\.\//, '');
  if (!path) return { url: href };
  if (!path.includes('/') && ids.has(path)) return { page: path, hash };
  return { url: new URL(href, GUIDE_ON_GITHUB).href };
}
