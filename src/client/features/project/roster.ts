import { MAX_BUILDERS, MAX_VERIFIERS, SWARM_SIZES, doers, fitsMode, kindOf, roleStage, sizedSwarm, suggestedRoles } from '../../../shared/project';
import type { AgentProvider, ProjectInfo, ProjectMode, ProjectRole, RoleKind } from '../../../shared/protocol';
import { isValidOpenCodeModel } from '../../../shared/providers';
import { h } from '../../ui/dom';
import { agentFields, catalogueModels, choiceLabel, officeChoice, type AgentFields } from '../../ui/provider';

export function projectRoster(floor: string, project: ProjectInfo, installed: AgentProvider[], changed: () => void, reset?: () => void) {
  const key = 'agent-office.project.' + floor;
  const defaults = officeChoice(project);
  const filtered = { ...project, agentProviders: installed };
  const element = h('div.pc-roster');
  const list = h('div.pc-list');
  const again = h('button.pc-link', { type: 'button', onclick: () => (reset?.(), draw(suggestedRoles(mode, installed, defaults))) }, 'Reset roles');
  const add = h('button.pc-link', { type: 'button', onclick: addBuilder }, '+ Add builder');
  const check = h('button.pc-link', { type: 'button', onclick: addVerifier, title: 'A verifier checks the result and sends it back with what failed' }, '+ Add verifier');
  // A swarm's size: how many workers do the work, its planner and lead included.
  const sizes = h('span.pc-sizes', { role: 'group', 'aria-label': 'Swarm size' }, h('small', {}, 'Size'),
    ...SWARM_SIZES.map((n) => h('button.pc-link', { type: 'button', 'data-size': String(n), onclick: () => draw(sizedSwarm(explicit(), n)) }, String(n))));
  element.append(h('div.pc-line', {}, h('strong', {}, 'Assignments'), sizes, add, check, again), list);
  let mode: ProjectMode = 'team';
  const drafts = new Map<ProjectMode, ProjectRole[]>();
  /** What a stages workflow gave a role besides its name, focus and CLI: kept as it came. */
  type Extra = Pick<ProjectRole, 'stage' | 'ask' | 'approve' | 'back'>;
  const rows: { role: HTMLInputElement; focus: HTMLInputElement; fields: AgentFields; details: HTMLDetailsElement; kind?: RoleKind; extra: Extra }[] = [];
  const roles = (): ProjectRole[] => rows.map(({ role, focus, fields, kind, extra }) => ({ role: role.value.trim(), focus: focus.value.trim(), ...fields.choice(), ...(kind ? { kind } : {}), ...extra }));
  /** The roster with every role's part written out, so one can be added anywhere. */
  const explicit = () => roles().map((r, i, all) => ({ ...r, kind: kindOf(all, i) }));
  const count = (team: ProjectRole[], kind: RoleKind) => team.filter((_, i) => kindOf(team, i) === kind).length;

  // A Copilot selection is always an explicit OpenCode model. Never run a separate copilot binary.
  const copilot = installed.includes('opencode')
    ? catalogueModels('opencode').then((models) => models.filter(({ id }) => isValidOpenCodeModel(id) && /^github-copilot(?:-enterprise)?\//.test(id)))
    : undefined;

  const copilotNote = h('span');
  void copilot?.then((models) => {
    copilotNote.textContent = models.length ? 'GitHub Copilot via OpenCode · ' + models.length + ' models' : 'Copilot models unavailable · check /connect in OpenCode';
  });

  function addBuilder() {
    const team = explicit();
    if (count(team, 'build') >= MAX_BUILDERS) return;
    const first = team.findIndex((r) => r.kind === 'lead' || r.kind === 'verify');
    const next = first < 0 ? team.length : first;
    const like = team.find((r) => r.kind === 'build') ?? team[0];
    let letter = 65;
    const names = new Set(team.map((r) => r.role));
    while (names.has('Developer ' + String.fromCharCode(letter))) letter++;
    team.splice(next, 0, { ...like, role: 'Developer ' + String.fromCharCode(letter), focus: '', kind: 'build' });
    draw(team);
    rows[next].details.open = true;
    rows[next].role.select();
  }

  function addVerifier() {
    const team = explicit();
    if (count(team, 'verify') >= MAX_VERIFIERS) return;
    const names = new Set(team.map((r) => r.role));
    let name = 'Verifier';
    for (let n = 2; names.has(name); n++) name = 'Verifier ' + n;
    const lead = [...team].reverse().find((r) => r.kind !== 'verify') ?? team[0];
    team.push({ ...lead, role: name, focus: 'Run the checks, try the result and send it back with what failed.', kind: 'verify' });
    draw(team);
  }

  /** Puts a roster in, as the office's pick or a workflow gave it. */
  function load(next: ProjectMode, team: ProjectRole[]) {
    mode = next;
    drafts.set(mode, team);
    draw(team);
  }

  function draw(team: ProjectRole[]) {
    list.replaceChildren();
    rows.length = 0;
    add.hidden = mode !== 'swarm' || count(team, 'build') >= MAX_BUILDERS;
    sizes.hidden = mode !== 'swarm';
    again.hidden = mode === 'stages';
    for (const b of sizes.querySelectorAll<HTMLButtonElement>('button')) b.classList.toggle('on', Number(b.dataset.size) === doers(team));
    check.hidden = mode === 'stages' || count(team, 'verify') >= MAX_VERIFIERS;
    for (const [i, r] of team.entries()) {
      const id = 'pc-role-' + i;
      const stage = roleStage(team, i);
      const role = h('input', { 'aria-label': 'Role name', type: 'text', value: r.role, maxlength: 40, required: true });
      const focus = h('input', { 'aria-label': 'Role focus', type: 'text', value: r.focus, placeholder: 'Let the planner decide', maxlength: 240 });
      const fields = agentFields(filtered, id, r);
      const label = h('strong');
      const note = h('small');
      const engine = h('span.pc-choice');
      const named = mode === 'stages' ? (r.stage || r.role) + (r.ask ? ' · asks you' : '') + (r.approve ? ' · you approve' : '') : stage;
      const summary = h('summary', {}, h('span.pc-stage', { 'data-stage': stage, 'data-named': mode === 'stages' ? '' : undefined }, named), h('span.pc-what', {}, label, note), engine);
      const edit = h('div.pc-edit', {}, h('div.pc-names', {}, h('label', {}, 'Role', role), h('label', {}, 'Focus', focus)), fields.element);
      const details = h('details.pc-row', {}, summary, edit);
      rows.push({ role, focus, fields, details, kind: r.kind, extra: mode === 'stages' ? { stage: r.stage, ask: r.ask, approve: r.approve, back: r.back } : {} });
      list.append(details);
      const paint = () => {
        label.textContent = role.value || 'Name this role';
        note.textContent = focus.value || 'Let the planner decide';
        engine.textContent = choiceLabel(fields.choice()).replace('OpenCode · github-copilot/', 'Copilot · ');
        engine.title = choiceLabel(fields.choice());
      };
      paint();
      edit.addEventListener('input', paint);
      edit.addEventListener('change', paint);
      if (copilot) {
        const select = h('select.provider-select', { 'aria-label': 'GitHub Copilot via OpenCode', disabled: true }, h('option', { value: '' }, 'Loading models…'));
        edit.append(h('div.pc-copilot', {}, h('strong', {}, 'GitHub Copilot via OpenCode'), select));
        void copilot.then((models) => {
          select.replaceChildren(h('option', { value: '' }, models.length ? 'Choose a Copilot model…' : 'Use /connect in OpenCode first'),
            ...models.map(({ id }) => h('option', { value: id }, id.slice(id.indexOf('/') + 1))));
          select.disabled = !models.length;
          sync();
        });
        const sync = () => {
          select.value = fields.value() === 'opencode' ? fields.model() ?? '' : '';
          if (select.selectedIndex < 0) select.selectedIndex = 0;
        };
        fields.element.addEventListener('input', sync);
        fields.element.addEventListener('change', sync);
        select.addEventListener('change', () => {
          if (select.value) fields.set({ provider: 'opencode', model: select.value });
          else if (fields.value() === 'opencode') fields.set({ provider: 'opencode' });
          paint();
        });
      }
      const left = explicit().filter((_, j) => j !== i);
      if (mode !== 'stages' && (stage === 'Build' || stage === 'Verify') && fitsMode(mode, left)) {
        edit.append(h('button.pc-link', { type: 'button', onclick: () => draw(left) }, stage === 'Verify' ? 'Remove verifier' : 'Remove builder'));
      }
    }
    changed();
  }

  function show(next: ProjectMode) {
    if (rows.length) drafts.set(mode, roles());
    mode = next;
    let team = drafts.get(mode);
    if (!team) {
      try {
        const saved: ProjectRole[] = JSON.parse(localStorage.getItem(key + '.' + mode) ?? 'null');
        if (Array.isArray(saved) && fitsMode(mode, saved)
          && saved.every((r) => installed.includes(r.provider) && typeof r.role === 'string' && typeof r.focus === 'string')) team = saved;
      } catch {
        // Storage may be blocked or an old choice may no longer be usable.
      }
    }
    draw(team ?? suggestedRoles(mode, installed, defaults));
  }

  function valid() {
    const seen = new Set<string>();
    for (const { role, fields, details } of rows) {
      const name = role.value.trim().toLowerCase();
      role.setCustomValidity(!name || seen.has(name) ? 'Choose a unique role name.' : '');
      if (!role.checkValidity() || !fields.valid()) {
        details.open = true;
        if (!role.reportValidity()) role.focus();
        else fields.valid();
        return false;
      }
      seen.add(name);
    }
    return true;
  }

  function save() {
    try {
      localStorage.setItem(key + '.' + mode, JSON.stringify(roles()));
    } catch {
      // This launch still works.
    }
  }
  return { element, show, load, valid, save, roles, copilotNote, mode: () => mode };
}
