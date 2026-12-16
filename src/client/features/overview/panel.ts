// The overview's panel, on the right: the whole building floor by floor; a floor, with its workers
// and what they've spent; or one worker, with its task, the trail of its work, the subagents it
// spawned, the tools it called, its tokens and its model.
import { fmtCost, fmtTokens, tokensOf, type AgentRecord, type OverviewWorker, type Usage } from '../../../shared/protocol';
import { PROVIDER_META } from '../../../shared/providers';
import { store } from '../../state';
import { clip, h, timeAgo } from '../../ui/dom';
import { engineLabel, providerUsageNote, providerUsageState, resolvedProvider } from '../../ui/provider';
import { MOODS, PHASES, costOf, currentStep, fmtSpan, headline, mergeTools, moodOf, splitAgents, topSpender, type FloorSummary } from './model';
import type { Picked } from './scene';

export interface PanelActions {
  pick(p: Picked | null): void;
  /** Goes to a floor (closing the overview). */
  go(floor: string): void;
  /** Opens a worker's terminal: only for one on the floor you're on. */
  openTerminal(workerId: string): void;
}

const ICON = { tool: '🔧', hook: '🪝', agent: '🤖' } as const;

const engine = (w: OverviewWorker) => (w.info.kind === 'shell' ? 'Shared shell' : engineLabel(w.info, store.project));
const stat = (label: string, value: string, title?: string) => h('div.ov-stat', { title }, h('b', {}, value), h('span', {}, label));
const pill = (w: OverviewWorker) => {
  const mood = moodOf(w.info);
  return h('span.ov-pill', { 'data-mood': mood }, MOODS[mood].label);
};
/** What a worker has spent, in a few words. */
function spent(u: Usage | undefined): string {
  if (!u) return '';
  const cost = costOf(u);
  return `${cost !== undefined ? `${fmtCost(cost)} · ` : ''}${fmtTokens(tokensOf(u))} tokens`;
}

/** Bars of tool counts, the most called first. */
function toolBars(tools: readonly (readonly [string, number])[], shown = 10): HTMLElement {
  const max = Math.max(1, ...tools.map(([, n]) => n));
  return h(
    'div.ov-bars',
    {},
    ...tools.slice(0, shown).map(([name, n]) => h('div.ov-bar', { title: `${name}: ${n} call${n === 1 ? '' : 's'}` }, h('span.name', {}, name), h('span.track', {}, h('i', { style: `width:${Math.max(4, (n / max) * 100).toFixed(1)}%` })), h('span.n', {}, String(n)))),
    tools.length > shown ? h('div.ov-more', {}, `and ${tools.length - shown} more`) : null,
  );
}

function section(title: string, ...children: (Node | string | null | false | undefined)[]): HTMLElement {
  return h('section.ov-sec', {}, h('h4', {}, title), ...children);
}

// ---- The building -----------------------------------------------------------------------------------

function building(floors: FloorSummary[], act: PanelActions): HTMLElement[] {
  const everyone = floors.flatMap((f) => f.workers);
  const sum = (pick: (f: FloorSummary) => number) => floors.reduce((n, f) => n + pick(f), 0);
  const costs = floors.map((f) => f.cost).filter((c): c is number => c !== undefined);
  const top = topSpender(everyone);
  const topFloor = top && floors.find((f) => f.workers.includes(top));
  return [
    h('div.ov-head', {}, h('h3', {}, '🏢 The building'), h('p.note', {}, 'Every floor at once. Click a floor or an agent, here or on the model, to see what it’s doing.')),
    h(
      'div.ov-stats',
      {},
      stat('working', String(sum((f) => f.counts.working))),
      stat('need you', String(sum((f) => f.counts.asking + f.counts.review)), 'Asking something, or done and waiting for someone to look'),
      stat('subagents now', String(sum((f) => f.agentsWorking)), `${sum((f) => f.agentsSpawned)} spawned so far`),
      stat('tool calls', String(sum((f) => f.toolCalls))),
      stat('tokens', fmtTokens(sum((f) => f.tokens))),
      stat('spent', costs.length ? fmtCost(costs.reduce((a, b) => a + b, 0)) : '—', costs.length ? undefined : 'No agent here reports a cost yet'),
    ),
    top && topFloor
      ? h('button.ov-top', { type: 'button', onclick: () => act.pick({ floor: topFloor.floor.id, worker: top.info.id }) }, '💸 Highest spend: ', h('b', {}, top.info.name), ` on ${topFloor.number}F ${topFloor.floor.name} · ${spent(top.info.usage)}`)
      : null,
    section(
      'Floors',
      ...(floors.length
        ? floors.map((f) =>
            h(
              'button.ov-card',
              { type: 'button', class: f.counts.asking ? 'asking' : f.counts.review ? 'review' : f.counts.working ? 'working' : '', onclick: () => act.pick({ floor: f.floor.id }) },
              h('div.ov-card-top', {}, h('b', {}, `${f.number}F`), h('span.name', {}, f.floor.name), f.floor.id === store.floor ? h('span.here', {}, 'you’re here') : null),
              h('div.ov-card-what', {}, headline(f), f.agentsWorking ? ` · 🤖 ${f.agentsWorking} subagent${f.agentsWorking === 1 ? '' : 's'}` : ''),
              f.tags.length ? h('div.ov-tagsline', {}, ...f.tags.slice(0, 4).map((t) => h('span.ov-chip', {}, t)), f.tags.length > 4 ? h('span.ov-chip.more', {}, `+${f.tags.length - 4}`) : null) : null,
              f.tokens ? h('div.ov-card-spend', {}, `${f.cost !== undefined ? `${fmtCost(f.cost)} · ` : ''}${fmtTokens(f.tokens)} tokens · ${f.toolCalls} tool calls`) : null,
            ),
          )
        : [h('p.note', {}, 'No floors yet: add a project from the elevator.')]),
    ),
  ].filter((e): e is HTMLElement => !!e);
}

// ---- A floor ----------------------------------------------------------------------------------------

function floorView(f: FloorSummary, act: PanelActions): HTMLElement[] {
  const here = f.floor.id === store.floor;
  const maxCost = Math.max(0, ...f.workers.map((w) => costOf(w.info.usage) ?? 0));
  const maxTokens = Math.max(0, ...f.workers.map((w) => (w.info.usage ? tokensOf(w.info.usage) : 0)));
  const models = new Map<string, number>();
  for (const w of f.workers) if (w.info.kind === 'agent') models.set(engine(w), (models.get(engine(w)) ?? 0) + 1);
  const order = { asking: 0, review: 1, working: 2, idle: 3, asleep: 4 } as const;
  const workers = [...f.workers].sort((a, b) => order[moodOf(a.info)] - order[moodOf(b.info)]);
  return [
    h('button.ov-crumb', { type: 'button', onclick: () => act.pick(null) }, '← The building'),
    h(
      'div.ov-head',
      {},
      h('h3', {}, `${f.number}F · ${f.floor.name}`),
      h('p.note', {}, [f.floor.repo, f.floor.branch && `🌿 ${f.floor.branch}`].filter(Boolean).join(' · ') || f.floor.dir),
      here ? h('span.here', {}, 'You’re on this floor') : h('button.btn.primary', { type: 'button', onclick: () => act.go(f.floor.id) }, '🛗 Go to this floor'),
    ),
    h('p.ov-headline', {}, headline(f)),
    f.tags.length ? h('div.ov-tagsline', {}, ...f.tags.map((t) => h('span.ov-chip', {}, t))) : null,
    h(
      'div.ov-stats',
      {},
      stat('working', String(f.counts.working)),
      stat('need you', String(f.counts.asking + f.counts.review), 'Asking something, or done and waiting for someone to look'),
      stat('subagents now', String(f.agentsWorking), `${f.agentsSpawned} spawned so far`),
      stat('tool calls', String(f.toolCalls)),
      stat('tokens', fmtTokens(f.tokens)),
      stat('spent', f.cost !== undefined ? fmtCost(f.cost) : '—', f.cost !== undefined ? undefined : 'No agent on this floor reports a cost yet'),
    ),
    section(
      `Agents (${f.workers.length})`,
      ...(workers.length
        ? workers.map((w) => {
            const step = currentStep(w);
            const cost = costOf(w.info.usage);
            const tokens = w.info.usage ? tokensOf(w.info.usage) : 0;
            const share = maxCost > 0 ? (cost ?? 0) / maxCost : maxTokens > 0 ? tokens / maxTokens : 0;
            const live = w.insight.agents.filter((a) => a.status === 'working').length;
            return h(
              'button.ov-row',
              { type: 'button', onclick: () => act.pick({ floor: f.floor.id, worker: w.info.id }) },
              h('span.dot', { style: `background:${w.info.color}` }),
              h(
                'span.main',
                {},
                h('span.line', {}, h('b', {}, w.info.name), pill(w), w === f.top && f.workers.length > 1 ? h('span.ov-chip.top', { title: 'Has spent the most on this floor' }, '💸 highest') : null),
                w.info.task ? h('span.task', {}, w.info.task.name) : null,
                step ? h('span.sub', {}, `${PHASES[step.phase].icon} ${PHASES[step.phase].label}${step.text ? ` · ${step.text}` : ''}`) : null,
                h('span.sub', {}, [engine(w), spent(w.info.usage), w.insight.toolCalls ? `${w.insight.toolCalls} tool calls` : '', w.insight.spawned ? `🤖 ${live}/${w.insight.spawned} subagents` : ''].filter(Boolean).join(' · ')),
                share > 0 ? h('span.track', {}, h('i', { style: `width:${Math.max(3, share * 100).toFixed(1)}%` })) : null,
              ),
            );
          })
        : [h('p.note', {}, 'Nobody is working here yet. Hire an agent at a desk, and it shows up on the model as it starts.')]),
    ),
    f.tools.length ? section('Tools called on this floor', toolBars(f.tools, 8)) : null,
    models.size ? section('Models', h('div.ov-tagsline', {}, ...[...models].map(([name, n]) => h('span.ov-chip', {}, n > 1 ? `${name} × ${n}` : name)))) : null,
  ].filter((e): e is HTMLElement => !!e);
}

// ---- A worker ---------------------------------------------------------------------------------------

function agentRow(a: AgentRecord, now: number, on: boolean, gone: boolean): HTMLElement {
  const took = fmtSpan((a.endedAt ?? now) - a.startedAt);
  const what = a.status === 'working' ? (a.activity ?? a.task ?? 'starting…') : `done · ${a.tools} tool call${a.tools === 1 ? '' : 's'} · ${took}`;
  return h('div.ov-agent', { class: [a.status, gone && 'gone', on && 'on'].filter(Boolean).join(' '), title: a.task ?? '' }, h('span.who', {}, `🤖 ${a.type}`), a.task ? h('span.task', {}, a.task) : null, h('span.what', {}, a.status === 'working' ? `${what} · ${took}` : what));
}

function usageRows(w: OverviewWorker): HTMLElement {
  const provider = resolvedProvider(w.info.provider, store.project);
  const u = w.info.usage;
  const state = providerUsageState(w.info.provider, store.project, u);
  if (!u) return h('p.note', {}, state === 'waiting' ? `${PROVIDER_META[provider].usage.waiting ?? 'Waiting for its first numbers'}.` : `No numbers for this agent. ${providerUsageNote(provider)}`);
  const cost = costOf(u);
  const row = (label: string, n: number | undefined, title?: string) => (n ? h('div.ov-kv', { title }, h('span', {}, label), h('b', {}, fmtTokens(n))) : null);
  return h(
    'div',
    {},
    h('div.ov-stats', {}, stat('tokens', fmtTokens(tokensOf(u))), stat('spent', cost !== undefined ? fmtCost(cost) : '—', cost !== undefined ? undefined : 'This provider doesn’t say what it costs'), u.callsKnown === false ? null : stat('model calls', String(u.calls))),
    row('Read (input)', u.input, 'Input tokens that missed the prompt cache'),
    row('Read from cache', u.cacheRead),
    row('Written to cache', u.cacheWrite),
    row('Written (output)', u.output),
    row('Reasoning', u.reasoning),
    u.contextSize ? h('div.ov-kv', {}, h('span', {}, 'Context window'), h('b', {}, fmtTokens(u.contextSize))) : null,
    u.incomplete ? h('p.note', {}, 'Partial: some of its session’s history is still loading.') : null,
    h('p.note', {}, providerUsageNote(provider)),
  );
}

function workerView(f: FloorSummary, w: OverviewWorker, picked: Picked, now: number, act: PanelActions): HTMLElement[] {
  const { info, insight } = w;
  const mood = moodOf(info);
  const here = f.floor.id === store.floor;
  const { shown, gone } = splitAgents(w, now);
  const steps = insight.steps;
  const waited = (mood === 'asking' || mood === 'review') && info.waitingSince ? ` · waiting ${fmtSpan(now - info.waitingSince)}` : '';
  return [
    h('button.ov-crumb', { type: 'button', onclick: () => act.pick({ floor: f.floor.id }) }, `← ${f.number}F · ${f.floor.name}`),
    h(
      'div.ov-head',
      {},
      h('h3', {}, h('span.dot', { style: `background:${info.color}` }), info.name, pill(w)),
      h('p.note', {}, [engine(w), info.worktree && `🌿 ${info.worktree.branch}`, `hired ${timeAgo(info.createdAt)} by ${info.createdBy}`].filter(Boolean).join(' · ')),
      h(
        'div.ov-actions',
        {},
        here ? h('button.btn.primary', { type: 'button', onclick: () => act.openTerminal(info.id) }, mood === 'review' ? '👀 Review its work' : '🖥️ Open its terminal') : h('button.btn.primary', { type: 'button', onclick: () => act.go(f.floor.id) }, '🛗 Go to its floor'),
        info.pr ? h('a.btn', { href: info.pr.url, target: '_blank', rel: 'noopener' }, `🔀 PR #${info.pr.number} ↗`) : null,
      ),
    ),
    section(
      'Task',
      info.task ? h('div.ov-task', {}, h('b', {}, info.task.name), h('span', {}, info.task.summary)) : h('p.note', {}, info.kind === 'shell' ? 'A shared shell: no task of its own.' : 'No task yet: it’s waiting for a prompt.'),
      info.prompt ? h('blockquote.ov-prompt', { title: info.prompt }, clip(info.prompt, 220)) : null,
      h('div.ov-now', { 'data-mood': mood }, h('b', {}, `${MOODS[mood].label}${waited}`), info.activity ? h('span', {}, info.activity) : null),
    ),
    section(
      `Process${insight.turns ? ` · turn ${insight.turns}` : ''}`,
      steps.length
        ? h(
            'ol.ov-steps',
            {},
            ...steps.map((s, i) =>
              h(
                'li',
                { class: i === steps.length - 1 ? 'now' : '' },
                h('span.icon', {}, PHASES[s.phase].icon),
                h('span.main', {}, h('b', {}, PHASES[s.phase].label), s.text ? h('span.text', {}, s.text) : null),
                h('span.meta', {}, [s.tools ? `${s.tools} tool${s.tools === 1 ? '' : 's'}` : '', i === steps.length - 1 ? `for ${fmtSpan(now - s.at)}` : fmtSpan(steps[i + 1].at - s.at)].filter(Boolean).join(' · ')),
              ),
            ),
          )
        : h('p.note', {}, 'Nothing has happened yet.'),
    ),
    section(
      `Subagents · ${insight.agents.filter((a) => a.status === 'working').length} working, ${insight.spawned} spawned`,
      insight.agents.length
        ? h(
            'div',
            {},
            ...shown.map((a) => agentRow(a, now, a.id === picked.agent, false)),
            gone.length ? h('div.ov-more', {}, `Finished and gone (${gone.length})`) : null,
            ...gone
              .slice(-12)
              .reverse()
              .map((a) => agentRow(a, now, a.id === picked.agent, true)),
          )
        : h('p.note', {}, 'It hasn’t spawned any. When it does, each one appears behind it on the model, and fades out once it’s done and you’ve looked at the work.'),
    ),
    section(
      `Tools · ${insight.toolCalls} call${insight.toolCalls === 1 ? '' : 's'}`,
      insight.tools.length ? toolBars(mergeTools([insight.tools])) : h('p.note', {}, 'No tool calls yet.'),
      insight.failed || insight.hooks ? h('p.note', {}, [insight.failed && `${insight.failed} failed`, insight.hooks && `${insight.hooks} hook${insight.hooks === 1 ? '' : 's'} ran`].filter(Boolean).join(' · ')) : null,
    ),
    info.kind === 'agent' ? section('Tokens and cost', usageRows(w)) : null,
    info.feed?.length
      ? section(
          'Latest',
          h(
            'div.ov-feed',
            {},
            ...[...info.feed].reverse().map((e) => {
              const whose = e.kind !== 'agent' && e.agent ? insight.agents.find((a) => a.id === e.agent)?.type : undefined;
              return h('div', { class: e.ok === false ? 'bad' : '' }, h('span.at', {}, fmtSpan(now - e.at)), `${ICON[e.kind]} ${whose ? `${whose} › ` : ''}${e.text}`);
            }),
          ),
        )
      : null,
  ].filter((e): e is HTMLElement => !!e);
}

/** Draws the panel for what's picked: a worker, its floor, or the building. */
export function renderPanel(el: HTMLElement, floors: FloorSummary[], picked: Picked | null, now: number, act: PanelActions) {
  const f = picked && floors.find((x) => x.floor.id === picked.floor);
  const w = f && picked?.worker ? f.workers.find((x) => x.info.id === picked.worker) : undefined;
  const top = el.scrollTop;
  el.replaceChildren(...(f && w && picked ? workerView(f, w, picked, now, act) : f ? floorView(f, act) : building(floors, act)));
  el.scrollTop = top;
}
