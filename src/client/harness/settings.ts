// The harness's Settings, every setting in one place: light or dark, notifications, dictation, pairing a
// phone, the worker every session starts on and how many run at once, the office's own prompts, the
// rules, skills, MCP servers and plugins every session gets (CustomState) for the whole machine or the
// floor you're on, workflows, learning, the browser, the marketplace and setup. Admins change the
// office-wide ones; everyone else sees them. Open it from the side, with ⌘, or from the app's menu.

import type { Net } from '../net';
import { store } from '../state';
import type { CustomScope, CustomSkillInfo, CustomState, ServerMsg } from '../../shared/protocol';
import { h, openModal, timeAgo } from '../ui/dom';
import { agentFields, choiceLabel, officeChoice } from '../ui/provider';
import { openPromptEditor, rewrittenPrompts } from '../ui/prompts';
import { appearance, setAppearance, type Appearance } from './theme';
import { closeWorkflows, routeWorkflowMessage, workflowsPane } from './workflows';
import { closeLearning, learningPane, routeLearnMessage } from './learning';
import { pluginsPane } from './plugins';
import { closeImport, routeImportMessage } from './import';
import { browserPane, closeBrowserSettings } from './browser-settings';
import { closeSetupPane, setupPane } from '../ui/setup';
import { closeMarket, marketPane } from './market';
import { closeOfficeSettings, notifyPane, phonePane, workerLimits } from './settings-office';
import { closeDictationSettings, dictationPane } from './settings-dictation';
import { agentsPane, closeAgentsPane } from './agents';
import { dropdown } from './choice';

export type Pane = 'look' | 'notify' | 'dictation' | 'phone' | 'signins' | 'worker' | 'rules' | 'skills' | 'mcp' | 'plugins' | 'workflows' | 'learning' | 'web' | 'market' | 'setup';
/** The panes down the side, in groups. */
const GROUPS: { label: string; panes: { id: Pane; label: string }[] }[] = [
  {
    label: 'General',
    panes: [
      { id: 'look', label: 'Appearance' },
      { id: 'notify', label: 'Notifications' },
      { id: 'dictation', label: 'Dictation' },
      { id: 'phone', label: 'Phone' },
    ],
  },
  {
    label: 'Agents',
    panes: [
      { id: 'signins', label: 'Sign-ins' },
      { id: 'worker', label: 'Workers' },
      { id: 'rules', label: 'Rules' },
      { id: 'skills', label: 'Skills' },
      { id: 'mcp', label: 'MCP servers' },
      { id: 'plugins', label: 'Plugins' },
      { id: 'workflows', label: 'Workflows' },
      { id: 'learning', label: 'Learning' },
    ],
  },
  {
    label: 'Tools',
    panes: [
      { id: 'web', label: 'Browser & web' },
      { id: 'market', label: 'Marketplace' },
      { id: 'setup', label: 'Setup' },
    ],
  },
];
/** Whether an address's #settings/<pane> names a pane. */
export const isPane = (id: string): id is Pane => GROUPS.some((g) => g.panes.some((p) => p.id === id));
/** The panes that paint from CustomState, and so repaint when it comes in. */
const CUSTOM: Pane[] = ['rules', 'skills', 'mcp', 'plugins'];
const LOOKS: { id: Appearance; label: string }[] = [
  { id: 'system', label: 'System' },
  { id: 'light', label: 'Light' },
  { id: 'dark', label: 'Dark' },
];

const MCP_EXAMPLE = '{\n  "mcpServers": {\n    "docs": { "command": "npx", "args": ["-y", "some-docs-mcp"] }\n  }\n}';

let onCustom: ((state: CustomState) => void) | null = null;

/** The harness feeds every server message through here, so an open Settings can take its state. */
export function routeSettingsMessage(msg: ServerMsg) {
  if (msg.t === 'custom') onCustom?.(msg.state);
  routeImportMessage(msg);
  routeWorkflowMessage(msg);
  routeLearnMessage(msg);
}

/** The open Settings, so a second ⌘, shows the pane asked for instead of opening another. */
let showing: ((pane: Pane) => void) | null = null;

export function openHarnessSettings(net: Net, first?: Pane) {
  if (showing) {
    if (first) showing(first);
    return;
  }
  let pane: Pane = first ?? 'look';
  let custom: CustomState | null = null;
  let scope: 'machine' | 'floor' = 'machine';
  const nav = h('nav.hx-set-nav', { 'aria-label': 'Settings' });
  const body = h('div.hx-set-body');
  const el = h('div.modal.hx-settings', { role: 'dialog', 'aria-label': 'Settings' }, h('header', {}, h('h2', {}, 'Settings')), h('div.hx-set-main', {}, nav, body));

  const tabs = () =>
    nav.replaceChildren(
      ...GROUPS.flatMap((g) => [
        h('h4.hx-set-group', {}, g.label),
        ...g.panes.map((p) =>
          h('button.hx-set-tab', { type: 'button', class: p.id === pane ? 'on' : '', 'aria-current': p.id === pane ? 'page' : undefined, onclick: () => ((pane = p.id), paint()) }, p.label),
        ),
      ]),
    );

  // ---- Light, dark, or as the computer is -------------------------------------------------------
  const lookPane = () => [
    h('h3', {}, 'Appearance'),
    h('p.hx-set-note', {}, 'System follows your computer’s light or dark setting. Kept in this browser.'),
    h(
      'div.hx-looks',
      { role: 'radiogroup', 'aria-label': 'Appearance' },
      ...LOOKS.map((l) =>
        h(
          'button.hx-look',
          { type: 'button', role: 'radio', class: appearance() === l.id ? 'on' : '', 'aria-checked': appearance() === l.id ? 'true' : 'false', onclick: () => (setAppearance(l.id), paint()) },
          h('i', { class: l.id }),
          l.label,
        ),
      ),
    ),
  ];

  // ---- The worker every session starts on, and the office's prompts ---------------------------
  const workerPane = () => {
    const admin = store.me.admin;
    const picked = store.prompts.agent;
    const fields = agentFields(store.project, 'hx-set-agent', officeChoice(store.project));
    const save = h('button.btn.primary', { type: 'button', onclick: () => fields.valid() && net.send({ t: 'prompts.agent', choice: fields.choice() }) }, 'Save');
    const back = picked ? h('button.btn', { type: 'button', onclick: () => net.send({ t: 'prompts.agent', choice: null }) }, 'Use the office’s --agent') : null;
    const n = rewrittenPrompts();
    return [
      h('h3', {}, 'The worker every session starts on'),
      h('p.hx-set-note', {}, `Now: ${choiceLabel(officeChoice(store.project))}. ${picked ? `Set by ${picked.by} ${timeAgo(picked.at)}.` : 'The agent the office was started with.'} A new session can still pick another.`),
      admin ? fields.element : h('p.hx-set-note', {}, 'Admins can change it.'),
      admin ? h('div.hx-set-actions', {}, back, save) : null,
      h('h3', {}, 'The office’s prompts'),
      h('p.hx-set-note', {}, `What the office tells workers by itself: naming a task, the worktree note, the boards. ${n ? `${n} rewritten.` : 'All on their defaults.'}`),
      h('div.hx-set-actions', {}, h('button.btn', { type: 'button', onclick: () => openPromptEditor(net) }, 'Edit the prompts')),
      ...workerLimits(net),
    ];
  };

  const panes: Partial<Record<Pane, () => (HTMLElement | null)[]>> = {
    look: lookPane,
    notify: () => notifyPane(net),
    dictation: () => dictationPane(() => pane === 'dictation' && paint(), () => ((pane = 'setup'), paint())),
    phone: phonePane,
    worker: workerPane,
    workflows: () => workflowsPane(net, paint),
    learning: () => learningPane(net, paint),
    web: () => browserPane(paint),
    market: marketPane,
    setup: setupPane,
    signins: agentsPane,
  };

  // ---- Rules, skills and MCP servers -------------------------------------------------------------
  const scopeOf = (): CustomScope | null => (custom ? (scope === 'floor' ? custom.floor : custom.machine) : null);
  const scopePicker = () => {
    const floor = store.currentFloor();
    return dropdown('Applies to', [{ id: 'machine', label: 'For every project' }, { id: 'floor', label: floor ? `Only for ${floor.name}` : 'Only for this project', disabled: !custom?.floor }], scope, (id) => ((scope = id as 'machine' | 'floor'), paint()));
  };
  const problems = (s: CustomScope) => (s.problems.length ? h('ul.hx-set-problems', {}, ...s.problems.map((p) => h('li', {}, p))) : null);
  const fileEditor = (key: 'rules' | 'mcp', s: CustomScope, placeholder: string, note: string) => {
    const ta = h('textarea.hx-set-text', { spellcheck: 'false', placeholder, 'aria-label': key === 'rules' ? 'Rules' : 'mcp.json', disabled: !store.me.admin }) as HTMLTextAreaElement;
    ta.value = s[key];
    const save = h('button.btn.primary', { type: 'button', onclick: () => net.send({ t: 'custom.set', scope, [key]: ta.value }) }, 'Save');
    return [
      scopePicker(),
      h('p.hx-set-note', {}, note),
      ta,
      problems(s),
      store.me.admin ? h('div.hx-set-actions', {}, h('small.hx-set-where', {}, `${s.dir}/${key === 'rules' ? 'rules.md' : 'mcp.json'}`), save) : h('p.hx-set-note', {}, 'Admins can change them.'),
    ];
  };
  const skillList = (skills: CustomSkillInfo[]) =>
    skills.length ? h('ul.hx-set-skills', {}, ...skills.map((k) => h('li', {}, h('b', {}, k.name), h('span', {}, k.description)))) : h('p.hx-set-note', {}, 'None yet.');
  // The office's own code tools (office-code): on, off, or (for a floor) as the machine has them.
  const codeToolsRow = (s: CustomScope) => {
    const choices: { id: CustomScope['codeTools']; label: string }[] =
      scope === 'floor' ? [{ id: '', label: 'As every project' }, { id: 'on', label: 'On' }, { id: 'off', label: 'Off' }] : [{ id: '', label: 'On' }, { id: 'off', label: 'Off' }];
    const now = scope === 'machine' && s.codeTools === 'on' ? '' : s.codeTools;
    return [
      h('h3', {}, 'The office’s code tools'),
      h('p.hx-set-note', {}, 'office-code: outline, symbol, refs, impls, rename and more through a language server, so agents read code by symbol instead of whole files. Off, new sessions don’t get them and aren’t nudged toward them.'),
      dropdown('The office’s code tools', choices, now, (id) => net.send({ t: 'custom.set', scope, codeTools: id as CustomScope['codeTools'] }), !store.me.admin),
    ];
  };
  const customPane = (): (HTMLElement | null)[] => {
    const s = scopeOf();
    if (!custom || !s) return [h('p.hx-set-note', {}, 'Loading…')];
    if (pane === 'rules')
      return fileEditor('rules', s, 'Always run the tests before you commit.\nWrite commit messages in English.', 'What every session is told before it starts, on top of the project’s own AGENTS.md or CLAUDE.md. More files can go in rules/*.md beside it.');
    if (pane === 'plugins') return pluginsPane(net, s, scope, scopePicker());
    if (pane === 'mcp') return [...fileEditor('mcp', s, MCP_EXAMPLE, 'MCP servers every session can call, in the same shape Claude Code writes them. Claude Code, Codex and OpenCode take them.'), ...codeToolsRow(s)];
    return [
      scopePicker(),
      h('p.hx-set-note', {}, `A skill is a folder with a SKILL.md in it. Put one in ${s.dir}/skills/<name>/ and new sessions get it: Claude Code everywhere, the others in a worktree the office made.`),
      h('h3', {}, scope === 'floor' ? 'This project’s' : 'Every project’s'),
      skillList(s.skills),
      problems(s),
      h('h3', {}, 'The office’s own'),
      skillList(custom.builtin),
    ];
  };

  const paint = () => {
    tabs();
    if (pane !== 'market') closeMarket();
    if (pane !== 'signins') closeAgentsPane();
    body.replaceChildren(...(panes[pane] ?? customPane)().filter((e): e is HTMLElement => !!e));
  };
  onCustom = (state) => {
    custom = state;
    if (!state.floor) scope = 'machine';
    if (CUSTOM.includes(pane)) paint();
  };
  const on = (which: Pane[]) => () => which.includes(pane) && paint();
  // The machine's news comes with every worker that starts or stops: only a new limit repaints.
  const limitKey = () => `${store.machine.limit}|${store.machine.set?.at}|${store.machine.ceiling}`;
  let limitWas = limitKey();
  const offs = [
    store.on('prompts', on(['worker'])),
    store.on('machine', () => limitWas !== (limitWas = limitKey()) && on(['worker'])()),
    store.on('leaveOnMerge', on(['worker'])),
    store.on('projectsDir', on(['worker'])),
    store.on('me', on(['worker', 'notify'])),
    store.on('notify', on(['notify'])),
    store.on('floor', () => (net.send({ t: 'custom.get' }), closeWorkflows(), closeLearning(), (pane === 'workflows' || pane === 'learning') && paint())),
  ];
  showing = (to) => ((pane = to), paint());
  openModal(el, {
    onClose: () => {
      showing = null;
      onCustom = null;
      closeOfficeSettings();
      closeDictationSettings();
      closeImport();
      closeWorkflows();
      closeLearning();
      closeBrowserSettings();
      closeSetupPane();
      closeMarket();
      closeAgentsPane();
      offs.forEach((off) => off());
    },
  });
  net.send({ t: 'custom.get' });
  paint();
}
