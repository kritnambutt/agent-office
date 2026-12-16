import type { OverviewFloor } from '../../../shared/protocol';
import type { Slice } from '../store';

declare module '../store' {
  interface Store {
    /** Every floor's workers and what each has been through, while the overview is open (see features/overview). */
    overview: OverviewFloor[];
  }
  interface Topics {
    overview: true;
  }
}

export const overview: Slice = {
  init(s) {
    s.overview = [];
  },
  on: {
    overview(s, m) {
      s.overview = m.floors;
      return ['overview'];
    },
  },
};
