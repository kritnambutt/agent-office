import * as THREE from 'three';
import type { Ctx } from '../../core/context';
import type { Parts } from '../../core/parts';

/**
 * Indoors the light that casts shadows comes from the lamps overhead, not the street's sun: the office is
 * lit as if it had no roof, so the sun's shadows fell across the walls from nowhere anyone could see.
 * INDOOR_LIGHT is where that light comes from (high, but well off straight down, so the two sides of a
 * desk or a person take different shades and their facets show), how dark its shadows are, how bright
 * it is by day (key) and once the lamps are on (lamp), how warm, and how much of the sky's soft light
 * from all round (fill) is left indoors: little, or it washes the shading flat.
 */
const INDOOR_LIGHT = { dir: new THREE.Vector3(0.5, 1, 0.35).normalize(), shadow: 0.85, key: 1.9, lamp: 1.6, fill: 0.55, color: new THREE.Color('#ffe2b8') };

/** Indoors in the office, after the sky's had its say (core/loop.ts's env tick): the shadows come from overhead and the walls take none. */
export function installLamplight(ctx: Ctx, parts: Pick<Parts, 'stage' | 'place'>) {
  /** 0 outdoors to 1 indoors, eased as you come in or go out. */
  let indoorness = 0;
  /**
   * The office's outside walls, the back office's too (tagged `userData.wall` in world/office/shell.ts):
   * indoors they take no shadows, or the light from overhead would streak them down from the hoop, the TV
   * and the boards hanging on them, and speckle the wall itself, nearly side-on to it.
   */
  let wallsShaded = true;
  /** How far the back office was built out when the walls were last gone over: building it out makes new ones. */
  let wing = -1;
  const from = new THREE.Vector3();

  ctx.ticks.add('env', ({ dt }) => {
    const { sun, hemi, ambient } = parts.stage;
    const { sky } = ctx;
    // A map of its own (the castle) lights itself (see World.mood), and the roof's out under the sky.
    const inside = ctx.inOffice() && !ctx.upTop() && parts.place.indoors();
    indoorness += ((inside ? 1 : 0) - indoorness) * (1 - Math.exp(-dt * 3));
    if (indoorness > 0.001) {
      from.copy(sun.position).sub(sun.target.position).normalize();
      sun.position.copy(sun.target.position).addScaledVector(from.lerp(INDOOR_LIGHT.dir, indoorness).normalize(), 45);
      const lamp = INDOOR_LIGHT.key + (INDOOR_LIGHT.lamp - INDOOR_LIGHT.key) * sky.lampsOn;
      const fill = 1 + (INDOOR_LIGHT.fill - 1) * indoorness;
      hemi.intensity *= fill;
      ambient.intensity *= fill;
      if (lamp > sun.intensity) {
        sun.color.lerp(INDOOR_LIGHT.color, indoorness * Math.min(1, (lamp - sun.intensity) / lamp));
        sun.intensity += (lamp - sun.intensity) * indoorness;
      }
    }
    sun.shadow.intensity = 1 + (INDOOR_LIGHT.shadow - 1) * indoorness;
    if (wallsShaded !== indoorness < 0.5 || wing !== ctx.office.wing.level) {
      wallsShaded = indoorness < 0.5;
      wing = ctx.office.wing.level;
      ctx.office.group.traverse((o) => {
        if (o.userData.wall) o.receiveShadow = wallsShaded;
      });
    }
  });
}
