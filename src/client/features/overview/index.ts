/**
 * The building overview: the floor you're on seen from above as it really is (fly.ts), every floor at
 * once as a model (scene.ts), each floor's agents and their subagents where they sit, and a panel that
 * says what any of them is doing (see ui.ts). I opens and closes it; it's in the ☰ menu too.
 */
import type { Ctx } from '../../core/context';
import { store } from '../../state';
import { modalOpen } from '../../ui/dom';
import { FlyCam } from './fly';
import { closeOverview, openOverview, overviewOpen, type OverviewDeps } from './ui';

export function installOverview(ctx: Ctx, deps: OverviewDeps) {
  const { net } = ctx;
  const fly = new FlyCam(ctx);
  /** A floor gone to from the overview: it opens again over it once you're there, to look round it from above. */
  let landing: { floor: string; until: number } | null = null;
  const go = (floor: string) => {
    landing = { floor, until: performance.now() + 30_000 };
    deps.go(floor);
  };
  const showOverview = () => openOverview(net, { ...deps, go }, fly);
  ctx.ticks.add('hud', ({ now }) => {
    if (!landing) return;
    if (now > landing.until) landing = null;
    else if (store.floor === landing.floor && fly.canFly() && !modalOpen()) {
      landing = null;
      showOverview();
    }
  });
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
