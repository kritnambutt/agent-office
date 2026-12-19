// What the composer's attachments work out without a page, so Node tests can check it: the label a
// file's chip shows for its type, where it is said short, and the prompt the session gets.

/** The chip's type label: the name's ending in capitals ("MP4"), else from its MIME type, else FILE. */
export function kindLabel(name: string, mime = ''): string {
  const base = name.split(/[\\/]/).pop() ?? '';
  const dot = base.lastIndexOf('.');
  const ext = dot > 0 ? base.slice(dot + 1) : '';
  if (/^[a-z0-9]{1,8}$/i.test(ext)) return ext.toUpperCase();
  const sub = /^[a-z]+\/([a-z0-9]+)/i.exec(mime)?.[1];
  if (sub && sub.length <= 8) return (sub === 'jpeg' ? 'jpg' : sub).toUpperCase();
  return 'FILE';
}

/** What kind of preview a file can have: a picture, a video, or none (an icon with its type). */
export function previewKind(name: string, mime = ''): 'image' | 'video' | 'audio' | 'file' {
  const m = mime.toLowerCase();
  const ext = kindLabel(name).toLowerCase();
  if (m.startsWith('image/') || ['png', 'jpg', 'jpeg', 'gif', 'webp', 'heic', 'avif', 'bmp', 'svg'].includes(ext)) return 'image';
  if (m.startsWith('video/') || ['mp4', 'mov', 'm4v', 'webm', 'mkv', 'avi'].includes(ext)) return 'video';
  if (m.startsWith('audio/') || ['mp3', 'wav', 'm4a', 'aac', 'flac', 'ogg'].includes(ext)) return 'audio';
  return 'file';
}

/** The folder a path is in, with the home folder as ~ ("~/Downloads"). */
export function folderOf(path: string): string {
  const cut = Math.max(path.lastIndexOf('/'), path.lastIndexOf('\\'));
  const dir = cut > 0 ? path.slice(0, cut) : cut === 0 ? '/' : '';
  return dir.replace(/^\/(?:Users|home)\/[^/]+(?=\/|$)/, '~').replace(/^[a-z]:\\Users\\[^\\]+(?=\\|$)/i, '~');
}

/** The file's name from its path. */
export function nameOf(path: string): string {
  return path.split(/[\\/]/).pop() || path;
}

/** A size said short: "820 KB", "12.4 MB". */
export function sizeLabel(bytes: number): string {
  if (bytes < 1024) return `${bytes} B`;
  const units = ['KB', 'MB', 'GB'];
  let n = bytes / 1024;
  let u = 0;
  while (n >= 1024 && u < units.length - 1) {
    n /= 1024;
    u++;
  }
  return `${n >= 100 || u === 0 ? Math.round(n) : n.toFixed(1)} ${units[u]}`;
}

/** A long name cut in the middle so its ending still shows: "Kling 4.5 Previe…fl0].mp4". */
export function shortName(name: string, max = 28): string {
  const chars = Array.from(name);
  if (chars.length <= max) return name;
  const tail = Math.min(10, Math.floor(max / 3));
  return chars.slice(0, max - tail - 1).join('') + '…' + chars.slice(-tail).join('');
}

/** The file:// paths a drop carries (WebKit gives them for files from Finder), as paths. */
export function fileUrlPaths(uriList: string): string[] {
  const out: string[] = [];
  for (const line of uriList.split(/\r?\n/)) {
    const s = line.trim();
    if (!s || s.startsWith('#') || !/^file:\/\//i.test(s)) continue;
    try {
      const u = new URL(s);
      if (u.host && u.host !== 'localhost') continue;
      const p = decodeURIComponent(u.pathname);
      out.push(/^\/[a-z]:\//i.test(p) ? p.slice(1).replace(/\//g, '\\') : p);
    } catch {
      // not a URL after all
    }
  }
  return out;
}

/** The prompt a session gets: what was typed, then where each attached file is, for the agent to open. */
export function promptWithFiles(text: string, paths: string[]): string {
  const said = text.trim();
  if (!paths.length) return said;
  const list = paths.map((p) => `- ${p}`).join('\n');
  const head = paths.length === 1 ? 'Attached file (open it from this path):' : 'Attached files (open them from these paths):';
  return said ? `${said}\n\n${head}\n${list}` : `Have a look at the attached ${paths.length === 1 ? 'file' : 'files'}.\n\n${head}\n${list}`;
}
