import type { Ctx } from '../../core/context';
import type { Parts } from '../../core/parts';
import { store } from '../../state';
import { toast } from '../../ui/dom';
import type { HudAction } from '../../ui/menu';
import type { PaletteEntry } from '../../ui/palette';
import { openProject } from './ui';

export function installProject(ctx: Ctx, parts: Pick<Parts, 'waiting'>) {
  const open = () => {
    if (!store.floor || !store.project) return void toast('Take the elevator to a project floor first.', 'warn');
    if (!ctx.net.up) return void toast('Reconnecting to the office…', 'warn');
    openProject(ctx, store.floor, store.project, (id) => parts.waiting.openWorkerTerminal(id));
  };
  ctx.keys.bind({
    code: 'KeyJ',
    run: (e) => {
      e.preventDefault();
      open();
    },
  });
  const icon = '🚀';
  const title = 'Project command';
  const detail = 'Give a goal to one worker, a team or a swarm';
  const menu: HudAction = {
    id: 'project-command', icon, label: title, section: 'Open', key: 'J', title: () => detail, run: open,
    status: () => !!store.floor && !!store.project && store.workers.size === 0,
    chip: () => 'Start project',
  };
  const entry: PaletteEntry = { icon, title, detail, kind: 'Action', keywords: ['team', 'swarm', 'launch', 'plan', 'agents'], open };
  return { menu, entry };
}
