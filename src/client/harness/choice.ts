// A dropdown for Settings' choices: one of a list, the current one shown, the change sent on pick.

import { h } from '../ui/dom';

export interface Choice {
  id: string;
  label: string;
  disabled?: boolean;
}

/** A labelled dropdown of choices with now picked; pick gets the id of the one chosen. */
export function dropdown(label: string, choices: Choice[], now: string, pick: (id: string) => void, disabled = false): HTMLSelectElement {
  const select = h(
    'select.hx-choice',
    { 'aria-label': label, disabled, onchange: () => pick(select.value) },
    ...choices.map((c) => h('option', { value: c.id, disabled: c.disabled, selected: c.id === now }, c.label)),
  ) as HTMLSelectElement;
  select.value = now;
  return select;
}
