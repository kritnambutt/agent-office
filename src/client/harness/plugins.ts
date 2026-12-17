// Settings › Plugins: each plugin in the machine's or this floor's customization folder, with what's
// in it, on or off. Admins turn them on and off; a plugin's own files are changed in its folder.

import type { Net } from '../net';
import { store } from '../state';
import type { CustomPluginInfo, CustomScope, FloorColours } from '../../shared/protocol';
import { h } from '../ui/dom';
import { importSection } from './import';

const HAS: Record<string, string> = { rules: 'Rules', skills: 'Skills', mcp: 'MCP servers', hooks: 'Hooks', theme: 'Theme' };

const swatches = (t: FloorColours) =>
  h('span.hx-plugin-theme', {}, ...[t.wall, t.floor, t.accent].filter((c): c is string => !!c).map((c) => h('i', { style: `background:${c}`, title: c })));

function row(net: Net, scope: 'machine' | 'floor', p: CustomPluginInfo): HTMLElement {
  const toggle = h('input', { type: 'checkbox', checked: p.enabled, disabled: !store.me.admin || !!p.problem, 'aria-label': `${p.name} on` }) as HTMLInputElement;
  toggle.addEventListener('change', () => net.send({ t: 'custom.plugin', scope, name: p.name, on: toggle.checked }));
  return h(
    'li.hx-plugin',
    { class: p.enabled ? '' : 'off' },
    h('label', {}, toggle, h('b', {}, p.name), p.version ? h('small', {}, ` ${p.version}`) : null),
    p.description ? h('span', {}, p.description) : null,
    h('small.hx-plugin-has', {}, p.has.length ? p.has.map((x) => HAS[x] ?? x).join(' · ') : 'Nothing in it yet'),
    p.theme ? swatches(p.theme) : null,
    p.problem ? h('small.hx-plugin-problem', {}, p.problem) : null,
  );
}

/** The Plugins pane's elements, under Settings' own scope picker. */
export function pluginsPane(net: Net, s: CustomScope, scope: 'machine' | 'floor', picker: HTMLElement): (HTMLElement | null)[] {
  return [
    picker,
    h(
      'p.hx-set-note',
      {},
      `A plugin is a folder in ${s.dir}/plugins/<name>/ with a plugin.json, and any of rules.md, skills/, mcp.json, hooks.json and a theme (its wall, floor and trim colours). New sessions get what's in the plugins that are on, ahead of the folder's own.`,
    ),
    s.plugins.length ? h('ul.hx-plugins', {}, ...s.plugins.map((p) => row(net, scope, p))) : h('p.hx-set-note', {}, 'None yet.'),
    store.me.admin ? importSection(net, scope) : h('p.hx-set-note', {}, 'Admins can turn them on and off, and import a setup.'),
  ];
}
