import { MAX_BUILDERS, roleStage, suggestedRoles } from '../../../shared/project';
import type { AgentProvider, ProjectInfo, ProjectMode, ProjectRole } from '../../../shared/protocol';
import { isValidOpenCodeModel } from '../../../shared/providers';
import { h } from '../../ui/dom';
import { agentFields, catalogueModels, choiceLabel, officeChoice, type AgentFields } from '../../ui/provider';

export function projectRoster(floor: string, project: ProjectInfo, installed: AgentProvider[], changed: () => void) {
  const key = 'agent-office.project.' + floor;
  const defaults = officeChoice(project);
  const filtered = { ...project, agentProviders: installed };
  const element = h('div.pc-roster');
  const list = h('div.pc-list');
  const reset = h('button.pc-link', { type: 'button', onclick: () => draw(suggestedRoles(mode, installed, defaults)) }, 'Reset roles');
  const add = h('button.pc-link', { type: 'button', onclick: addBuilder }, '+ Add builder');
  element.append(h('div.pc-line', {}, h('strong', {}, 'Assignments'), add, reset), list);
  let mode: ProjectMode = 'team';
  const drafts = new Map<ProjectMode, ProjectRole[]>();
  const rows: { role: HTMLInputElement; focus: HTMLInputElement; fields: AgentFields; details: HTMLDetailsElement }[] = [];
  const roles = () => rows.map(({ role, focus, fields }) => ({ role: role.value.trim(), focus: focus.value.trim(), ...fields.choice() }));

  // A Copilot selection is always an explicit OpenCode model. Never run a separate copilot binary.
  const copilot = installed.includes('opencode')
    ? catalogueModels('opencode').then((models) => models.filter(({ id }) => isValidOpenCodeModel(id) && /^github-copilot(?:-enterprise)?\//.test(id)))
    : undefined;

  const copilotNote = h('span');
  void copilot?.then((models) => {
    copilotNote.textContent = models.length ? 'GitHub Copilot via OpenCode · ' + models.length + ' models' : 'Copilot models unavailable · check /connect in OpenCode';
  });

  function addBuilder() {
    const team = roles();
    if (team.length >= MAX_BUILDERS + 2) return;
    const next = team.length - 1;
    let letter = 65;
    const names = new Set(team.map((r) => r.role));
    while (names.has('Developer ' + String.fromCharCode(letter))) letter++;
    team.splice(next, 0, { ...team[1], role: 'Developer ' + String.fromCharCode(letter), focus: '' });
    draw(team);
    rows[next].details.open = true;
    rows[next].role.select();
  }

  function draw(team: ProjectRole[]) {
    list.replaceChildren();
    rows.length = 0;
    add.hidden = mode !== 'swarm' || team.length >= MAX_BUILDERS + 2;
    for (const [i, r] of team.entries()) {
      const id = 'pc-role-' + i;
      const stage = roleStage(team.length, i);
      const role = h('input', { 'aria-label': 'Role name', type: 'text', value: r.role, maxlength: 40, required: true });
      const focus = h('input', { 'aria-label': 'Role focus', type: 'text', value: r.focus, placeholder: 'Let the planner decide', maxlength: 240 });
      const fields = agentFields(filtered, id, r);
      const label = h('strong');
      const note = h('small');
      const engine = h('span.pc-choice');
      const summary = h('summary', {}, h('span.pc-stage', { 'data-stage': stage }, stage), h('span.pc-what', {}, label, note), engine);
      const edit = h('div.pc-edit', {}, h('div.pc-names', {}, h('label', {}, 'Role', role), h('label', {}, 'Focus', focus)), fields.element);
      const details = h('details.pc-row', {}, summary, edit);
      rows.push({ role, focus, fields, details });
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
      if (stage === 'Build' && team.length > 4) {
        edit.append(h('button.pc-link', { type: 'button', onclick: () => draw(roles().filter((_, j) => j !== i)) }, 'Remove builder'));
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
        if (Array.isArray(saved) && (mode === 'solo' ? saved.length === 1 : mode === 'team' ? saved.length === 3 : saved.length >= 4 && saved.length <= MAX_BUILDERS + 2)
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
  return { element, show, valid, save, roles, copilotNote };
}
