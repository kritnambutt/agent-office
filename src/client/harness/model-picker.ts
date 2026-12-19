// The composer's agent pickers, under its box the way Claude Code's desktop app has them: one chip
// for the provider and one for its model and effort ("Opus 5.5 High ⌄"), each opening a small menu.
// They start on the worker set in Settings › Workers; a pick holds for the next sessions you start
// from this window until you go back to that default.

import './model-picker.css';
import type { AgentChoice, AgentEffort, AgentProvider, ProjectInfo } from '../../shared/protocol';
import { AGENT_EFFORTS } from '../../shared/protocol';
import { PROVIDER_META, type ModelOption } from '../../shared/providers';
import { store } from '../state';
import { h } from '../ui/dom';
import { EFFORT_LABEL, PROVIDER_LABEL, catalogueModels, modelName, officeChoice, providerUsageNote, supportedProviders, type ProviderPicker } from '../ui/provider';
import { loadReadiness, readinessNote } from '../ui/readiness';
import { claudeDefaultName, learnClaudeAliases } from '../ui/claude-names';

/** What was picked here, kept while the window is open (the composer is built again on every floor change). */
let picked: AgentChoice | null = null;
/** Each provider's models as its CLI listed them; an empty list is one that couldn't be had. */
const listed = new Map<AgentProvider, ModelOption[]>();
const loading = new Set<AgentProvider>();

const CHECK = '<svg viewBox="0 0 16 16" aria-hidden="true"><path d="M3.5 8.5l3 3 6-7"/></svg>';
const CARET = '<svg viewBox="0 0 16 16" aria-hidden="true"><path d="M4.5 6.5 8 10l3.5-3.5"/></svg>';
const NEXT = '<svg viewBox="0 0 16 16" aria-hidden="true"><path d="M6.5 4.5 10 8l-3.5 3.5"/></svg>';

const icon = (cls: string, svg: string) => {
  const el = h('span', { class: cls });
  el.innerHTML = svg;
  return el;
};

/** The provider, model and effort a new session starts on: the one picked here, else Settings' default. */
function current(project: ProjectInfo | null): AgentChoice {
  if (picked && supportedProviders(project).includes(picked.provider)) return picked;
  return officeChoice(project);
}

const tidy = (c: AgentChoice): AgentChoice => ({ provider: c.provider, ...(c.model ? { model: c.model } : {}), ...(c.effort ? { effort: c.effort } : {}) });

/** Its models: the ones it always has, or the ones its CLI listed. */
const main = (provider: AgentProvider): readonly ModelOption[] => {
  const list = listed.get(provider);
  return list?.length ? list.filter((m) => !m.more) : (PROVIDER_META[provider].models?.fixed ?? []);
};
/** The older ones it takes too, behind "More models". */
const older = (provider: AgentProvider): readonly ModelOption[] => listed.get(provider)?.filter((m) => m.more) ?? [];
const known = (provider: AgentProvider): readonly ModelOption[] => [...main(provider), ...older(provider)];

/** A model id is typed for a provider that takes one typed, and for one whose list couldn't be had (Claude Code falls back on its aliases). */
function typed(provider: AgentProvider): boolean {
  const field = PROVIDER_META[provider].models;
  if (!field) return false;
  return field.pick === 'typed' || (!!field.catalog && !field.fixed && listed.get(provider)?.length === 0);
}

/** What its CLI calls it; failing that, what the office knows it as (ui/provider.ts modelName). */
const nameOf = (provider: AgentProvider, model: string) => (listed.get(provider)?.find((m) => m.id === model)?.name ?? modelName(provider, model));

/** Asks the provider's CLI for its models, once; `then` runs when they're in. */
function fetchModels(provider: AgentProvider, then: () => void) {
  if (!PROVIDER_META[provider].models?.catalog || listed.has(provider) || loading.has(provider)) return;
  loading.add(provider);
  void catalogueModels(provider).then((list) => {
    listed.set(provider, list);
    loading.delete(provider);
    then();
  });
}

export interface AgentMenus extends ProviderPicker {
  /** Closes whichever menu is open. */
  close(): void;
}

export function agentMenus(project: ProjectInfo | null): AgentMenus {
  const providers = supportedProviders(project);
  const providerChip = h('button.mp-chip', { type: 'button', 'aria-haspopup': 'menu', 'aria-expanded': 'false', title: 'Which agent runs the session' }) as HTMLButtonElement;
  const modelChip = h('button.mp-chip', { type: 'button', 'aria-haspopup': 'menu', 'aria-expanded': 'false', title: 'Its model and effort' }) as HTMLButtonElement;
  const providerWrap = h('div.mp-wrap', {}, providerChip);
  const modelWrap = h('div.mp-wrap', {}, modelChip);
  const element = h('div.mp', {}, providerWrap, modelWrap);
  let open: { chip: HTMLButtonElement; menu: HTMLElement } | null = null;

  const choose = (c: AgentChoice | null) => {
    const def = officeChoice(project);
    // Back on exactly the default is the default again: it then follows Settings.
    picked = c && JSON.stringify(tidy(c)) !== JSON.stringify(tidy(def)) ? tidy(c) : null;
    fetchModels(current(project).provider, paint);
    paint();
  };

  const paint = () => {
    const c = current(project);
    const meta = PROVIDER_META[c.provider];
    const ready = readinessNote(c.provider);
    providerChip.replaceChildren(...[h('span.mp-name', {}, PROVIDER_LABEL[c.provider]), ready ? h('span.mp-warn', { title: ready }, '!') : null, icon('mp-caret', CARET)].filter((n): n is HTMLElement => !!n));
    providerChip.title = ready || `Which agent runs the session${picked ? '' : ' (the default from Settings)'}`;
    const model = c.model ? nameOf(c.provider, c.model) : 'Default model';
    const effort = meta.takesEffort && c.effort ? EFFORT_LABEL[c.effort] : null;
    modelChip.replaceChildren(...[h('span.mp-name', {}, model), effort ? h('span.mp-dim', {}, effort) : null, icon('mp-caret', CARET)].filter((n): n is HTMLElement => !!n));
    modelWrap.hidden = !meta.models && !meta.takesEffort;
    if (open) build(open.chip, open.menu);
  };

  const close = () => {
    if (!open) return;
    open.menu.remove();
    open.chip.setAttribute('aria-expanded', 'false');
    open.chip.classList.remove('on');
    open = null;
  };

  const item = (label: Node | string, on: boolean, act: () => void, opts: { note?: string; disabled?: boolean; keepOpen?: boolean } = {}) => {
    const b = h('button.mp-item', { type: 'button', role: 'menuitemradio', 'aria-checked': String(on), disabled: opts.disabled }, h('span.mp-label', {}, label, opts.note ? h('small', {}, opts.note) : null), on ? icon('mp-check', CHECK) : null);
    b.addEventListener('click', () => {
      act();
      if (!opts.keepOpen) close();
    });
    return b;
  };

  const providerMenu = (menu: HTMLElement) => {
    const c = current(project);
    menu.append(h('div.mp-head', {}, 'Agent'));
    const list = h('div.mp-list');
    menu.append(list);
    for (const p of providers) list.append(item(PROVIDER_LABEL[p], p === c.provider, () => choose(p === officeChoice(project).provider ? officeChoice(project) : { provider: p }), { note: readinessNote(p) || undefined }));
    const note = providerUsageNote(c.provider);
    if (note) menu.append(h('div.mp-foot', {}, note));
  };

  const modelMenu = (menu: HTMLElement) => {
    const c = current(project);
    fetchModels(c.provider, paint);
    learnClaudeAliases(store.workers.values());
    const meta = PROVIDER_META[c.provider];
    const field = meta.models;
    if (field) {
      menu.append(h('div.mp-head', {}, 'Model'));
      const list = h('div.mp-list');
      const models = main(c.provider);
      const takeModel = (m: ModelOption) => () => choose({ ...c, model: m.id, effort: m.efforts && c.effort && !m.efforts.includes(c.effort) ? undefined : c.effort });
      // Claude Code's says what it ran on last time, as its /model does; a catalogue's, where its default comes from.
      const defaultNote = field.fixed ? (c.provider === 'claude' ? claudeDefaultName() : undefined) : field.unset.replace(/^Default \((.*)\)$/, '$1');
      list.append(item('Default', !c.model, () => choose({ ...c, model: undefined }), { note: defaultNote }));
      // A catalogue's names can hide which id they are (or its own note says); Claude Code's few need no ids beside them.
      for (const m of models) list.append(item(nameOf(c.provider, m.id), c.model === m.id, takeModel(m), { note: field.fixed ? undefined : (m.note ?? (m.name && m.name !== m.id ? m.id : undefined)) }));
      if (c.model && !known(c.provider).some((m) => m.id === c.model)) list.append(item(nameOf(c.provider, c.model), true, () => undefined));
      if (loading.has(c.provider)) list.append(h('div.mp-foot', {}, `Loading ${meta.label} models…`));
      menu.append(list);
      const more = older(c.provider);
      if (more.length) {
        const on = more.find((m) => m.id === c.model);
        menu.append(flyout('More models', on ? nameOf(c.provider, on.id) : '', (sub) => more.forEach((m) => sub.append(item(nameOf(c.provider, m.id), m === on, takeModel(m))))));
      }
      if (typed(c.provider)) menu.append(typedRow(c, list));
    } else if (meta.unpicked) {
      menu.append(h('div.mp-foot', {}, meta.unpicked));
    }
    if (meta.takesEffort) {
      menu.append(h('div.mp-line'));
      menu.append(effortRow(c));
    }
    if (field?.hint) menu.append(h('div.mp-foot', {}, field.hint));
    if (picked) {
      menu.append(h('div.mp-line'));
      menu.append(item(`Use the default (${defaultLabel()})`, false, () => choose(null)));
    }
  };

  const defaultLabel = () => {
    const d = officeChoice(project);
    return [PROVIDER_LABEL[d.provider], d.model ? nameOf(d.provider, d.model) : null, d.effort && PROVIDER_META[d.provider].takesEffort ? EFFORT_LABEL[d.effort] : null].filter(Boolean).join(' · ');
  };

  /** A box to type a model id in; it narrows the list too, and Enter takes what's typed. */
  const typedRow = (c: AgentChoice, list: HTMLElement) => {
    const meta = PROVIDER_META[c.provider];
    const input = h('input.mp-input', { type: 'text', placeholder: 'Type a model id', autocomplete: 'off', spellcheck: 'false', maxlength: meta.models?.max ?? 256, 'aria-label': `${meta.label} model id` }) as HTMLInputElement;
    const error = h('small.mp-error');
    input.addEventListener('input', () => {
      const q = input.value.trim().toLowerCase();
      error.textContent = '';
      for (const b of list.querySelectorAll<HTMLElement>('.mp-item')) b.hidden = !!q && !b.textContent!.toLowerCase().includes(q);
    });
    input.addEventListener('keydown', (e) => {
      if (e.key !== 'Enter') return;
      e.preventDefault();
      const id = input.value.trim();
      if (!id) return;
      if (!meta.validModel?.(id)) {
        error.textContent = meta.models?.invalid ?? meta.invalidModel ?? 'That isn’t a model id this provider takes.';
        return;
      }
      choose({ ...c, model: id });
      close();
    });
    return h('div.mp-typed', {}, input, error);
  };

  /** "Effort  High ›", opening the efforts beside the menu. */
  const effortRow = (c: AgentChoice) => {
    const meta = PROVIDER_META[c.provider];
    const label = meta.effortLabel ?? 'Effort';
    const takes = c.model ? known(c.provider).find((m) => m.id === c.model)?.efforts : undefined;
    const row = flyout(label, c.effort ? EFFORT_LABEL[c.effort] : 'Default', (sub) => {
      sub.append(h('div.mp-head', {}, label));
      // A model of agy's list is one of its efforts (`gemini-4-neon-high`): Default runs that one.
      const runs = c.provider === 'antigravity' && takes?.length ? /-(low|medium|high|xhigh|max)$/.exec(c.model ?? '')?.[1] : undefined;
      sub.append(item('Default', !c.effort, () => choose({ ...c, effort: undefined }), { note: runs ? EFFORT_LABEL[runs as AgentEffort] : undefined }));
      for (const e of AGENT_EFFORTS) sub.append(item(EFFORT_LABEL[e], c.effort === e, () => choose({ ...c, effort: e as AgentEffort }), { disabled: !!takes && !takes.includes(e) }));
    });
    const button = row.querySelector('button')!;
    button.disabled = takes?.length === 0;
    if (takes?.length === 0) button.title = 'This model has no reasoning effort to pick';
    return row;
  };

  /** A row ("Effort  High ›", "More models ›") that opens its own small menu beside this one. */
  /** The flyout that is open now, so two never show at once. */
  let shown: { shut: () => void; sub: HTMLElement } | undefined;
  /** The mouse's last two spots, to tell where it's heading. */
  let was = { x: 0, y: 0 }, now = { x: 0, y: 0 };
  element.addEventListener('pointermove', (e) => { was = now; now = { x: e.clientX, y: e.clientY }; });
  /** Whether the mouse is moving sideways toward the open flyout (so a row it crosses shouldn't take over). */
  const headingTo = (sub: HTMLElement) => {
    const dx = now.x - was.x, dy = now.y - was.y;
    const toward = sub.classList.contains('left') ? -dx : dx;
    return toward > 0 && toward >= Math.abs(dy) / 2;
  };
  const flyout = (label: string, value: string, fill: (sub: HTMLElement) => void) => {
    const row = h('button.mp-item.mp-more', { type: 'button', 'aria-haspopup': 'menu', 'aria-expanded': 'false' }, h('span.mp-label', {}, label), value ? h('span.mp-dim', {}, value) : null, icon('mp-next', NEXT));
    const sub = h('div.mp-menu.mp-sub', { role: 'menu', 'aria-label': label });
    sub.hidden = true;
    fill(sub);
    const show = (on: boolean) => {
      sub.hidden = !on;
      row.setAttribute('aria-expanded', String(on));
      row.classList.toggle('on', on);
      if (!on) return;
      // Beside the menu, on whichever side has the room.
      const r = row.getBoundingClientRect();
      sub.classList.toggle('left', r.right + 200 > window.innerWidth);
      sub.style.top = '';
      const over = sub.getBoundingClientRect().bottom - (window.innerHeight - 8);
      if (over > 0) sub.style.top = `${-6 - over}px`;
    };
    // Moving the mouse from the row to the menu beside it crosses a gap (and, going
    // down to "Max", other rows), so leaving only closes it after a short grace.
    let timer = 0;
    const stay = () => clearTimeout(timer);
    const shut = () => {
      stay();
      show(false);
      if (shown?.sub === sub) shown = undefined;
    };
    const reveal = () => {
      stay();
      if (shown && shown.sub !== sub) shown.shut();
      shown = { shut, sub };
      show(true);
    };
    // Passing over this row on the way to another row's open flyout shouldn't swap them,
    // so while the mouse heads toward that one, this row takes over only if it rests here.
    let intent = 0;
    row.addEventListener('click', reveal);
    row.addEventListener('pointerenter', () => {
      clearTimeout(intent);
      if (shown && shown.sub !== sub && shown.sub.isConnected && headingTo(shown.sub)) intent = window.setTimeout(reveal, 250);
      else reveal();
    });
    row.addEventListener('pointerleave', () => clearTimeout(intent));
    row.addEventListener('keydown', (e) => {
      if (e.key !== 'ArrowRight' && e.key !== 'ArrowLeft') return;
      e.preventDefault();
      reveal();
      sub.querySelector<HTMLElement>('.mp-item:not(:disabled)')?.focus();
    });
    const wrap = h('div.mp-subwrap', {}, row, sub);
    wrap.addEventListener('pointerenter', stay);
    wrap.addEventListener('pointerleave', () => { stay(); timer = window.setTimeout(shut, 400); });
    return wrap;
  };

  const build = (chip: HTMLButtonElement, menu: HTMLElement) => {
    menu.replaceChildren();
    (chip === providerChip ? providerMenu : modelMenu)(menu);
    if (menu.isConnected) place(chip, menu);
  };

  /** Under its chip, or over it when there's more room there. */
  const place = (chip: HTMLButtonElement, menu: HTMLElement) => {
    const r = chip.getBoundingClientRect();
    const below = window.innerHeight - r.bottom - 12;
    const above = r.top - 12;
    menu.classList.toggle('up', menu.offsetHeight > below && above > below);
  };

  const toggle = (chip: HTMLButtonElement, wrap: HTMLElement) => {
    const was = open?.chip;
    close();
    if (was === chip) return;
    const menu = h('div.mp-menu', { role: 'menu' });
    open = { chip, menu };
    build(chip, menu);
    wrap.append(menu);
    place(chip, menu);
    chip.setAttribute('aria-expanded', 'true');
    chip.classList.add('on');
    (menu.querySelector<HTMLElement>('.mp-item[aria-checked="true"]') ?? menu.querySelector<HTMLElement>('.mp-item'))?.focus();
  };
  providerChip.addEventListener('click', () => toggle(providerChip, providerWrap));
  modelChip.addEventListener('click', () => toggle(modelChip, modelWrap));

  // Up and down walk the menu; Esc closes it and goes back to its chip.
  element.addEventListener('keydown', (e) => {
    if (!open) return;
    if (e.key === 'Escape') {
      e.preventDefault();
      e.stopPropagation();
      const chip = open.chip;
      close();
      chip.focus();
      return;
    }
    if (e.key !== 'ArrowDown' && e.key !== 'ArrowUp') return;
    const at = document.activeElement as HTMLElement | null;
    const scope = at?.closest('.mp-sub:not([hidden])') ?? open.menu;
    const items = [...scope.querySelectorAll<HTMLElement>('.mp-item:not(:disabled)')].filter((b) => !b.hidden && b.closest('.mp-menu') === scope);
    if (!items.length) return;
    e.preventDefault();
    const i = items.indexOf(at as HTMLElement);
    items[(i + (e.key === 'ArrowDown' ? 1 : items.length - 1)) % items.length].focus();
  });
  const outside = (e: PointerEvent) => {
    if (!element.isConnected) return document.removeEventListener('pointerdown', outside);
    if (open && !element.contains(e.target as Node)) close();
  };
  document.addEventListener('pointerdown', outside);

  learnClaudeAliases(store.workers.values());
  paint();
  void loadReadiness()?.then(paint);
  fetchModels(current(project).provider, paint);
  // Settings' default can change while this is showing; it stops listening once it's gone.
  const off = store.on('prompts', () => (element.isConnected ? paint() : off()));

  return {
    element,
    close,
    value: () => current(project).provider,
    model: () => {
      const c = current(project);
      return c.model && PROVIDER_META[c.provider].validModel?.(c.model) ? c.model : undefined;
    },
    effort: () => {
      const c = current(project);
      return PROVIDER_META[c.provider].takesEffort ? c.effort : undefined;
    },
    valid: () => true,
  };
}
