import type { AgentProvider } from '../../shared/protocol';

/** One agent CLI on the office's machine, as GET /api/agents/status says. */
export interface Readiness {
  provider: AgentProvider;
  installed: boolean;
  /** Null when its CLI can't say (a gateway, a cloud, a key it can't see). */
  signedIn: boolean | null;
  route?: string;
  signInWith?: string;
  /** Settings › Sign-ins signs it in, through its own browser sign-in. */
  oneClick?: boolean;
  /** The account or the credentials it uses, as its CLI names them. */
  detail?: string;
  name?: string;
}

const READINESS_TTL_MS = 60_000;
let kept: { list: Readiness[]; at: number } | undefined;
let request: Promise<void> | undefined;

/** Asks the office which CLIs are installed and signed in, unless it asked within the minute. */
export function loadReadiness(): Promise<void> | undefined {
  if (kept && Date.now() - kept.at < READINESS_TTL_MS) return undefined;
  request ??= fetch('/api/agents/status', { credentials: 'same-origin', cache: 'no-store' })
    .then(async (res) => {
      if (!res.ok) throw new Error(`HTTP ${res.status}`);
      const body = (await res.json()) as { agents?: unknown };
      kept = { list: Array.isArray(body.agents) ? (body.agents as Readiness[]) : [], at: Date.now() };
    })
    .catch(() => {
      kept = { list: [], at: Date.now() };
    })
    .finally(() => {
      request = undefined;
    });
  return request;
}

/** Forgets the readiness it has, so the next load asks the office again (after a sign-in). */
export function forgetReadiness(): void {
  kept = undefined;
}

/** What the hire dialog says under a provider its CLI says is signed out, or not installed. */
export function readinessNote(provider: AgentProvider): string {
  const r = kept?.list.find((x) => x.provider === provider);
  if (!r) return '';
  if (!r.installed) return 'Not installed on the office’s machine.';
  if (r.signedIn === false && r.oneClick) return 'Not signed in: sign it in from Settings › Sign-ins first.';
  if (r.signedIn === false) return r.signInWith ? `Not signed in: run \`${r.signInWith}\` on the office’s machine first.` : 'Not signed in on the office’s machine.';
  return '';
}
