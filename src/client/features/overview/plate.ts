// One floor of the building as the overview's model shows it: a cutaway you look down into, with its
// far walls up and its near ones down to a curb, its desks, the board agents' kiosks and a few things
// to know the room by. Drawn from the building's map (see shared/maps), in the map's own coordinates.
import * as THREE from 'three';
import { floorPalette, withColours } from '../../../shared/floors';
import { BOARDS, DESK_SIZE, ELEVATOR, FLOOR, KIOSK, MEETING_ROOM, MEETING_TABLE, SEATING, STATION_AGENT, WHITEBOARD, WING, deskBuilt, deskSeat, plantsAt, wingLevel, wingMinZ, type DeskDef } from '../../../shared/layout';
import type { MapPlan } from '../../../shared/maps';
import type { FloorInfo } from '../../../shared/protocol';

/** How high the far walls stand, and the curb along the near ones. */
const WALL = 2.6;
const CURB = 0.35;
const THICK = 0.3;

/** The colors of a map that isn't the office: its floor, its walls and its furniture. */
const STYLES: Record<string, { floor: string; wall: string; trim: string; wood: string }> = {
  castle: { floor: '#8f897b', wall: '#b3ad9f', trim: '#5d584e', wood: '#7a5a3c' },
  station: { floor: '#4a5368', wall: '#6d7892', trim: '#2b3142', wood: '#8892a8' },
};

/**
 * A flat-shaded material lit only by the overview's own lights. (The office gives every lit material
 * its lamps and weather by where it is in the building, see world/sky.ts: these floors aren't there.)
 */
export function lambert(params: THREE.MeshLambertMaterialParameters = {}): THREE.MeshLambertMaterial {
  const m = new THREE.MeshLambertMaterial({ flatShading: true, ...params });
  m.onBeforeCompile = () => {};
  return m;
}

export interface Plate {
  group: THREE.Group;
  /** What it covers on the ground, the back office and the walls included: for fitting it in view. */
  box: { minX: number; maxX: number; minZ: number; maxZ: number };
  /** The slab, for telling a click on the floor from one beside it. */
  ground: THREE.Mesh[];
  dispose(): void;
}

/** Where a worker at `desk` is: in its chair, behind its kiosk, or on its bean bag. */
export function standAt(desk: DeskDef): { x: number; z: number; rotY: number } {
  if (desk.beanbag || desk.room) return { x: desk.x, z: desk.z, rotY: desk.rotY };
  return { ...deskSeat(desk, desk.station ? KIOSK.stand : 0.85), rotY: desk.rotY };
}

export function buildPlate(plan: MapPlan, floor: FloorInfo): Plate {
  const group = new THREE.Group();
  const made: THREE.Mesh[] = [];
  const mats = new Map<string, THREE.MeshLambertMaterial>();
  const mat = (color: string, opacity = 1) => {
    const key = `${color}/${opacity}`;
    let m = mats.get(key);
    if (!m) mats.set(key, (m = lambert({ color, transparent: opacity < 1, opacity, depthWrite: opacity === 1 })));
    return m;
  };
  /** A box with its middle at (x, z), standing on `y`. */
  const box = (parent: THREE.Object3D, w: number, h: number, d: number, x: number, y: number, z: number, color: string, opacity = 1) => {
    const mesh = new THREE.Mesh(new THREE.BoxGeometry(w, h, d), mat(color, opacity));
    mesh.position.set(x, y + h / 2, z);
    parent.add(mesh);
    made.push(mesh);
    return mesh;
  };

  const office = plan.style === 'office';
  const pal = withColours(floorPalette(floor.palette), floor.colours);
  const look = office ? { floor: pal.floor, wall: pal.wall, trim: pal.trim, wood: '#c99a62' } : (STYLES[plan.style] ?? STYLES.castle);
  const b = plan.bounds;
  const w = b.maxX - b.minX;
  const d = b.maxZ - b.minZ;
  const cx = (b.minX + b.maxX) / 2;
  const cz = (b.minZ + b.maxZ) / 2;
  const wing = office ? wingLevel(floor.wing) : 0;
  const north = wing ? wingMinZ(wing) : b.minZ;

  // The slab, on a darker base that shows as its edge.
  const ground = [box(group, w + THICK * 2, 0.4, d + THICK * 2, cx, -0.4, cz, look.floor)];
  box(group, w + THICK * 2 + 0.8, 0.5, d + THICK * 2 + 0.8, cx, -0.9, cz, look.trim);
  // The far walls (north and west, from where the building is looked at), and a curb along the near ones.
  const wingGap = wing ? { x0: WING.minX, x1: WING.maxX } : undefined;
  if (wingGap) box(group, wingGap.x0 - b.minX, WALL, THICK, (b.minX + wingGap.x0) / 2, 0, b.minZ - THICK / 2, look.wall);
  else box(group, w + THICK * 2, WALL, THICK, cx, 0, b.minZ - THICK / 2, look.wall);
  box(group, THICK, WALL, d, b.minX - THICK / 2, 0, cz, look.wall);
  box(group, THICK, CURB, d, b.maxX + THICK / 2, 0, cz, look.trim);
  box(group, w + THICK * 2, CURB, THICK, cx, 0, b.maxZ + THICK / 2, look.trim);
  if (wing) {
    // The back office: knocked through the north wall, a bay of its own.
    const wd = b.minZ - north;
    const wx = (WING.minX + WING.maxX) / 2;
    const ww = WING.maxX - WING.minX;
    ground.push(box(group, ww + THICK * 2, 0.4, wd, wx, -0.4, north + wd / 2, look.floor));
    box(group, ww + THICK * 2 + 0.8, 0.5, wd + 0.4, wx, -0.9, north + wd / 2 - 0.2, look.trim);
    box(group, ww + THICK * 2, WALL, THICK, wx, 0, north - THICK / 2, look.wall);
    box(group, THICK, WALL, wd, WING.minX - THICK / 2, 0, north + wd / 2, look.wall);
    box(group, THICK, CURB, wd, WING.maxX + THICK / 2, 0, north + wd / 2, look.trim);
  }

  if (office) {
    // The boards along the north wall, and the elevator between them and the gong.
    const colors = { issues: '#ef476f', queue: '#06d6a0', pulls: '#118ab2' } as const;
    for (const k of ['issues', 'queue', 'pulls'] as const) box(group, BOARDS[k].width, 1.5, 0.1, BOARDS[k].x, 0.7, b.minZ + 0.06, colors[k]);
    box(group, ELEVATOR.width, WALL + 0.5, ELEVATOR.depth, ELEVATOR.x, 0, FLOOR.minZ + ELEVATOR.depth / 2, '#9aa3ad');
    box(group, ELEVATOR.doorWidth, 2.1, 0.08, ELEVATOR.x, 0, FLOOR.minZ + ELEVATOR.depth + 0.04, '#5c6772');
    // The lounge: its rug and its couch, facing the TV on the east wall.
    const couch = SEATING.find((s) => s.id === 'couch');
    if (couch) {
      box(group, 6.4, 0.04, 7, couch.x + 2.6, 0, couch.z, '#f3b6c4');
      box(group, 1, 0.75, 3.8, couch.x - 0.2, 0, couch.z, '#5b78c7');
    }
    box(group, 0.15, 1.9, 6.4, b.maxX - 0.1, 0, 0, '#2b2f3a');
    // The meeting room under the loft: glass round a long table.
    const m = MEETING_ROOM;
    box(group, m.maxX - m.minX, 2.1, 0.08, (m.minX + m.maxX) / 2, 0, m.minZ, '#bfe3f2', 0.28);
    box(group, 0.08, 2.1, m.maxZ - m.minZ, m.minX, 0, (m.minZ + m.maxZ) / 2, '#bfe3f2', 0.28);
    box(group, MEETING_TABLE.width, 0.12, MEETING_TABLE.depth, MEETING_TABLE.x, MEETING_TABLE.height - 0.12, MEETING_TABLE.z, look.wood);
    box(group, WHITEBOARD.width, 1.6, 0.1, WHITEBOARD.x, 0.4, WHITEBOARD.z, '#ffffff');
    for (const [x, z, s] of plantsAt(wing)) {
      box(group, 0.5 * s, 0.45 * s, 0.5 * s, x, 0, z, '#b5653a');
      const leaves = new THREE.Mesh(new THREE.ConeGeometry(0.55 * s, 1.3 * s, 5), mat('#3f9c5a'));
      leaves.position.set(x, 0.45 * s + 0.65 * s, z);
      group.add(leaves);
      made.push(leaves);
    }
  } else {
    for (const t of plan.tables) {
      const table = box(group, t.width, 0.14, t.length, t.x, 0.7, t.z, look.wood);
      table.rotation.y = t.rotY;
    }
  }

  // The desks (the back office's once it's built), each with its screen; and the board agents' kiosks.
  for (const desk of plan.desks) {
    if (office && !deskBuilt(desk, wing)) continue;
    if (desk.beanbag || desk.room) continue;
    const g = new THREE.Group();
    g.position.set(desk.x, 0, desk.z);
    g.rotation.y = desk.rotY;
    box(g, DESK_SIZE.width - 0.12, 0.1, DESK_SIZE.depth - 0.1, 0, DESK_SIZE.height - 0.1, 0, look.wood);
    for (const sx of [-1, 1]) box(g, 0.08, DESK_SIZE.height - 0.1, DESK_SIZE.depth - 0.2, sx * (DESK_SIZE.width / 2 - 0.12), 0, 0, look.trim);
    box(g, 0.8, 0.5, 0.06, 0, DESK_SIZE.height + 0.12, -0.22, '#2b2f3a');
    group.add(g);
  }
  for (const s of plan.stations) {
    const color = s.station ? STATION_AGENT[s.station].color : look.trim;
    box(group, KIOSK.width, KIOSK.height + 0.4, KIOSK.depth, s.x, 0, s.z, color);
  }

  return {
    group,
    box: { minX: b.minX - 1, maxX: b.maxX + 1, minZ: north - 1, maxZ: b.maxZ + 1 },
    ground,
    dispose() {
      for (const m of made) m.geometry.dispose();
      for (const m of mats.values()) m.dispose();
      group.removeFromParent();
    },
  };
}
