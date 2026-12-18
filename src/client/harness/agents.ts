// Settings › Sign-ins: every agent CLI on the office's computer, whether it's installed and signed in,
// and a Sign in button of its own for the ones that sign in through the browser (Claude Code,
// Codex, Antigravity, Cursor). The office runs that CLI's own sign-in (internal/agentlogin), which
// opens the provider's page in the browser; once the page hands the sign-in back to the CLI, this
// sees it, says so and brings the app's window back to the front.
//
// It polls /api/agents/login: every second while a sign-in is under way, now and then otherwise.

import '../ui/setup.css';
import './agents.css';
import { store } from '../state';
import { h, toast } from '../ui/dom';
import { forgetReadiness, type Readiness } from '../ui/readiness';
import { focusApp } from '../shared/outside';
import { providerMeta } from '../../shared/providers';

interface Flow {
  provider: string;
  state: 'running' | 'done' | 'failed';
  url?: string;
  sent?: boolean;
  error?: string;
  at: number;
}

interface LoginState {
  agents: Readiness[];
  flows: Flow[];
  oneClick: string[];
}

const FAST_MS = 1000;
const SLOW_MS = 5000;

const ROUTES: Record<string, string> = {
  subscription: 'your plan',
  'api-key': 'an API key',
  bedrock: 'Amazon Bedrock',
  vertex: 'Google Vertex AI',
  foundry: 'Microsoft Foundry',
  gateway: 'a gateway',
  google: 'your Google account',
};

async function call(path: string, body?: Record<string, unknown>): Promise<LoginState | string> {
  try {
    const res = await fetch(path, body ? { method: 'POST', headers: { 'Content-Type': 'application/json' }, body: JSON.stringify(body), credentials: 'same-origin' } : { cache: 'no-store', credentials: 'same-origin' });
    const json = (await res.json()) as LoginState & { error?: string };
    if (!res.ok) return json.error ?? `The office answered ${res.status}`;
    return json;
  } catch {
    return 'Couldn’t reach the office';
  }
}

/** What the row says under the name: how it's signed in, or what's missing. */
function status(r: Readiness): { text: string; tone: 'ok' | 'miss' | '' } {
  if (!r.installed) return { text: 'Not installed on this computer', tone: '' };
  if (r.signedIn === false) return { text: 'Not signed in', tone: 'miss' };
  const via = r.route ? ROUTES[r.route] ?? r.route : '';
  const detail = r.detail ? ` (${r.detail})` : '';
  if (r.signedIn) return { text: `Signed in${via ? ` with ${via}` : ''}${detail}`, tone: 'ok' };
  return { text: via ? `Uses ${via}${detail}: it can’t say whether that works` : 'Installed: it can’t say whether it’s signed in', tone: '' };
}

export interface AgentsPanel {
  el: HTMLElement;
  close(): void;
}

export function agentsPanel(): AgentsPanel {
  const el = h('div.setup.agents');
  let state: LoginState | null = null;
  let problem = '';
  let closed = false;
  let timer: ReturnType<typeof setTimeout> | undefined;
  /** The sign-ins seen under way, so the one that finishes brings the app back once. */
  const watching = new Set<string>();
  /** What's typed in each code box, kept across repaints. */
  const codes = new Map<string, string>();

  const settle = (next: LoginState) => {
    for (const f of next.flows) {
      if (f.state === 'running') watching.add(f.provider);
      else if (watching.delete(f.provider) && f.state === 'done') {
        const name = providerMeta(f.provider)?.name ?? f.provider;
        toast(`Signed in to ${name}`);
        forgetReadiness();
        focusApp();
      }
    }
    state = next;
  };

  const refresh = async () => {
    clearTimeout(timer);
    const r = await call('/api/agents/login');
    if (closed) return;
    if (typeof r === 'string') problem = r;
    else ((problem = ''), settle(r));
    paint();
    const busy = state?.flows.some((f) => f.state === 'running');
    timer = setTimeout(() => void refresh(), busy ? FAST_MS : SLOW_MS);
  };
  const act = async (what: string, body: Record<string, unknown>) => {
    const r = await call(`/api/agents/login/${what}`, body);
    if (closed) return;
    if (typeof r === 'string') toast(r, 'warn');
    else settle(r);
    if (what === 'signout') forgetReadiness();
    paint();
    void refresh();
  };

  const row = (r: Readiness): HTMLElement => {
    const p = r.provider;
    const name = providerMeta(p)?.name ?? r.name ?? p;
    const f = state?.flows.find((x) => x.provider === p);
    const running = f?.state === 'running';
    const admin = store.me.admin;
    const st = status(r);
    const mark = h('span.setup-mark', { class: running ? 'busy' : st.tone === 'ok' ? 'ok' : st.tone === 'miss' ? 'miss' : 'opt', 'aria-hidden': 'true' }, running ? '' : st.tone === 'ok' ? '✓' : '•');
    const lines: (HTMLElement | null)[] = [h('div.setup-title', {}, h('b', {}, name)), h('p.setup-why', { class: st.tone === 'miss' ? 'agents-miss' : '' }, st.text)];
    const buttons: HTMLElement[] = [];

    if (running) {
      const box = h('input.agents-code', {
        type: 'text',
        placeholder: 'Paste the code here',
        autocomplete: 'off',
        spellcheck: 'false',
        value: codes.get(p) ?? '',
        'aria-label': `The code from ${name}’s sign-in page`,
        oninput: (e: Event) => codes.set(p, (e.target as HTMLInputElement).value),
      });
      const send = () => {
        const code = (codes.get(p) ?? '').trim();
        if (!code) return;
        codes.delete(p);
        void act('code', { provider: p, code });
      };
      box.addEventListener('keydown', (e) => e.key === 'Enter' && send());
      lines.push(
        h(
          'div.agents-flow',
          {},
          h('p.setup-why', {}, f.sent ? `Checking the code with ${name}…` : `Finish signing in on ${name}’s page in your browser. You come back here by yourself once it’s done.`),
          f.url ? h('p.setup-why', {}, 'Didn’t open? ', h('a', { href: f.url, target: '_blank', rel: 'noopener noreferrer' }, 'Open the sign-in page ↗')) : null,
          f.url ? h('div.agents-paste', {}, h('span', {}, 'If the page shows a code instead:'), box, h('button.btn.small', { type: 'button', onclick: send }, 'Send')) : null,
          f.error ? h('p.setup-why.agents-err', {}, f.error) : null,
        ),
      );
      if (admin) buttons.push(h('button.btn.small', { type: 'button', onclick: () => void act('cancel', { provider: p }) }, 'Cancel'));
    } else {
      if (f?.state === 'failed' && f.error) lines.push(h('p.setup-why.agents-err', {}, f.error));
      if (admin && r.oneClick && r.installed) {
        if (r.signedIn) buttons.push(h('button.btn.small', { type: 'button', onclick: () => void act('signout', { provider: p }) }, 'Sign out'));
        else buttons.push(h('button.btn.small.primary', { type: 'button', onclick: () => void act('start', { provider: p }) }, f?.state === 'failed' ? 'Try again' : `Sign in with ${name}`));
      } else if (r.installed && !r.oneClick && r.signedIn !== true && r.signInWith) {
        lines.push(h('p.setup-where', {}, `In a terminal: ${r.signInWith}`));
      }
    }
    return h('li.setup-row', { 'data-id': p }, mark, h('div.setup-text', {}, ...lines.filter((e): e is HTMLElement => !!e)), h('div.setup-actions', {}, ...buttons));
  };

  const paint = () => {
    // Don't repaint over someone typing a code while its sign-in still waits: the box would lose its caret.
    const typing = document.activeElement instanceof HTMLInputElement && el.contains(document.activeElement) ? document.activeElement.closest('li')?.getAttribute('data-id') : null;
    if (typing && state?.flows.some((f) => f.provider === typing && f.state === 'running')) return;
    if (!state) {
      el.replaceChildren(h('p.setup-note', {}, problem || 'Asking each agent whether it’s signed in…'));
      return;
    }
    const installed = state.agents.filter((r) => r.installed);
    const missing = state.agents.filter((r) => !r.installed);
    const parts: (HTMLElement | null)[] = [
      h('p.setup-note', {}, 'Each agent signs in with its own account, on its own website: Sign in opens it in your browser, and the app comes back when you’re done. The sign-in stays with the agent’s own CLI on this computer; Hive Deck never sees it.'),
      problem ? h('p.setup-note.agents-err', {}, problem) : null,
      store.me.admin ? null : h('p.setup-note', {}, 'Only whoever runs the office can sign its agents in.'),
      installed.length ? h('div.setup-group', {}, h('h3', {}, 'On this computer'), h('ul.setup-list', {}, ...installed.map(row))) : h('p.setup-note', {}, 'No agent CLI is installed on this computer yet.'),
      missing.length ? h('div.setup-group', {}, h('h3', {}, 'Not installed'), h('ul.setup-list', {}, ...missing.map(row))) : null,
    ];
    el.replaceChildren(...parts.filter((e): e is HTMLElement => !!e));
  };

  paint();
  void refresh();
  return {
    el,
    close() {
      closed = true;
      clearTimeout(timer);
    },
  };
}

let pane: AgentsPanel | null = null;

/** Settings › Sign-ins. */
export function agentsPane(): HTMLElement[] {
  pane ??= agentsPanel();
  return [h('h3', {}, 'Sign-ins'), pane.el];
}

export function closeAgentsPane() {
  pane?.close();
  pane = null;
}
