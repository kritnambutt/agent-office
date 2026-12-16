/**
 * The building overview: every floor at once, as a model you look down into, with each floor's agents
 * and their subagents where they sit, and a panel that says what any of them is doing (see ui.ts).
 * I opens and closes it; it's in the ☰ menu too.
 */
import type { Ctx } from '../../core/context';
import { closeOverview, openOverview, overviewOpen, type OverviewDeps } from './ui';

export function installOverview(ctx: Ctx, deps: OverviewDeps) {
  const { net } = ctx;
  const showOverview = () => openOverview(net, deps);
  // The office forgot who was watching when the connection dropped.
  net.onStatus((up) => {
    if (up && overviewOpen()) net.send({ t: 'overview.watch', on: true });
  });
  ctx.keys.bind({
    code: 'KeyI',
    run: () => {
      if (!closeOverview()) showOverview();
    },
  });
  return { showOverview };
}
