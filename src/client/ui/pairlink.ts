// Where a phone opens the office, for the Pair a phone window (ui/pairphone.ts): what /api/phone
// says (internal/phone), and the link its QR code carries.

/** What /api/phone answers. */
export interface PhoneStatus {
  /** server: on a tailnet already; missing / stopped: no Tailscale here, or not connected; off / on: Serve. */
  state: 'server' | 'missing' | 'stopped' | 'off' | 'on';
  url?: string;
  host?: string;
  https?: boolean;
  enable?: string;
  error?: string;
}

/** Whether a page's host is this computer only, which no phone can open. */
export function isLocalHost(hostname: string): boolean {
  const h = hostname.replace(/^\[|\]$/g, '').toLowerCase();
  return h === 'localhost' || h.endsWith('.localhost') || h === '::1' || h.startsWith('127.');
}

/**
 * The address a phone opens: the office's https address on the tailnet, or else the address this
 * page came from, when that's one a phone can reach. "" when there's none yet.
 */
export function phoneBase(status: PhoneStatus | null, origin: string): string {
  if (status?.url && (status.state === 'on' || status.state === 'server')) return status.url.replace(/\/+$/, '');
  try {
    const u = new URL(origin);
    return isLocalHost(u.hostname) ? '' : u.origin;
  } catch {
    return '';
  }
}

/**
 * The link the QR code carries: the sign-in page, straight onto pairing, headed for the 2D view,
 * with the code after the # so it never reaches a server log (login.ts takes it from there).
 */
export function pairLink(base: string, code?: string): string {
  const link = `${base}/login?next=/lite&pair`;
  return code && /^\d{6}$/.test(code) ? `${link}#code=${code}` : link;
}
