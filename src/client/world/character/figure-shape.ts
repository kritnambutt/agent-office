import * as THREE from 'three';

// What the low-poly people are made of: flat-faced solids with a colour on every face, gathered into one
// geometry per moving part. Each solid is a loft, a stack of chamfered rectangles joined by flat faces,
// which is all a low-poly limb, body or head is. No smooth normals anywhere: the facets are the look.

/** One cross-section of a loft: a `w` by `d` rectangle at height `y`, centred on (x, z), its corners cut by `c` of its shorter side (0 is a sharp box). */
export interface Ring {
  y: number;
  w: number;
  d: number;
  x?: number;
  z?: number;
  c?: number;
}

/** The corners cut off a ring that doesn't say. */
const CHAMFER = 0.24;
/** How much lighter a face that looks up is than one that looks sideways, and how much darker one that looks down. */
const FACET = 0.2;

const linear = new Map<number, THREE.Color>();
const colorOf = (hex: number) => {
  let c = linear.get(hex);
  if (!c) linear.set(hex, (c = new THREE.Color(hex)));
  return c;
};

/** `hex` darker (k under 1) or lighter (over 1). */
export function shade(hex: number, k: number): number {
  const ch = (s: number) => Math.max(0, Math.min(255, Math.round(((hex >> s) & 255) * k)));
  return (ch(16) << 16) | (ch(8) << 8) | ch(0);
}

/** A CSS colour ("#4ecdc4") as a number. */
export const hexOf = (css: string) => new THREE.Color(css).getHex();

const [pa, pb, pc, ref, n, e1, e2] = Array.from({ length: 7 }, () => new THREE.Vector3());

export class Shape {
  private pos: number[] = [];
  private col: number[] = [];
  private m = new THREE.Matrix4();

  /** Everything `fn` adds is moved to (x, y, z) and turned by (rx, ry, rz) there, on top of any move it's already inside. */
  at(x: number, y: number, z: number, rx: number, ry: number, rz: number, fn: () => void): this {
    const before = this.m.clone();
    this.m.multiply(new THREE.Matrix4().compose(new THREE.Vector3(x, y, z), new THREE.Quaternion().setFromEuler(new THREE.Euler(rx, ry, rz)), new THREE.Vector3(1, 1, 1)));
    fn();
    this.m = before;
    return this;
  }

  /** A triangle facing away from `inside`. One with no area (two corners of a sharp ring are the same point) is left out. */
  private tri(a: number[], b: number[], c: number[], inside: number[], color: THREE.Color) {
    pa.fromArray(a).applyMatrix4(this.m);
    pb.fromArray(b).applyMatrix4(this.m);
    pc.fromArray(c).applyMatrix4(this.m);
    n.crossVectors(e1.subVectors(pb, pa), e2.subVectors(pc, pa));
    if (n.lengthSq() < 1e-14) return;
    ref.fromArray(inside).applyMatrix4(this.m);
    const out = n.dot(e1.copy(pa).add(pb).add(pc).divideScalar(3).sub(ref)) >= 0;
    // A little of each face's own light is painted in (its top lighter, its underside darker), so the facets show in any light.
    n.normalize().multiplyScalar(out ? 1 : -1);
    const k = 1 + FACET * (n.y * 0.8 + n.z * 0.35 - 0.15);
    for (const p of out ? [pa, pb, pc] : [pa, pc, pb]) {
      this.pos.push(p.x, p.y, p.z);
      this.col.push(color.r * k, color.g * k, color.b * k);
    }
  }

  /** A solid through `rings`, bottom to top, closed at both ends. `color` is the whole of it, or one for each band between two rings. */
  loft(rings: Ring[], color: number | number[]): this {
    const pts = rings.map(({ y, w, d, x = 0, z = 0, c = CHAMFER }) => {
      const [hw, hd, k] = [w / 2, d / 2, c * Math.min(w, d)];
      return [[hw - k, hd], [hw, hd - k], [hw, -hd + k], [hw - k, -hd], [-hw + k, -hd], [-hw, -hd + k], [-hw, hd - k], [-hw + k, hd]].map(([px, pz]) => [x + px, y, z + pz]);
    });
    const mid = rings.map((r) => [r.x ?? 0, r.y, r.z ?? 0]);
    const band = (i: number) => colorOf(typeof color === 'number' ? color : color[Math.min(i, color.length - 1)]);
    for (let i = 0; i + 1 < rings.length; i++) {
      const inside = [(mid[i][0] + mid[i + 1][0]) / 2, (mid[i][1] + mid[i + 1][1]) / 2, (mid[i][2] + mid[i + 1][2]) / 2];
      for (let j = 0; j < 8; j++) {
        const [a, b, c, d] = [pts[i][j], pts[i][(j + 1) % 8], pts[i + 1][(j + 1) % 8], pts[i + 1][j]];
        this.tri(a, b, c, inside, band(i));
        this.tri(a, c, d, inside, band(i));
      }
    }
    const last = rings.length - 1;
    for (const [i, toward, c] of [[0, 1, band(0)], [last, last - 1, band(last - 1)]] as const) {
      for (let j = 1; j < 7; j++) this.tri(pts[i][0], pts[i][j], pts[i][j + 1], mid[toward], c);
    }
    return this;
  }

  /** A box, centred on (x, y, z). */
  box(w: number, h: number, d: number, color: number, x = 0, y = 0, z = 0): this {
    return this.loft([{ y: y - h / 2, w, d, x, z, c: 0 }, { y: y + h / 2, w, d, x, z, c: 0 }], color);
  }

  /** A lump with twenty flat faces, `r` across the middle, squashed to `sy` of that in height. */
  gem(r: number, color: number, x = 0, y = 0, z = 0, sy = 1): this {
    const g = new THREE.IcosahedronGeometry(r, 0);
    const p = g.getAttribute('position');
    const v = (i: number) => [x + p.getX(i), y + p.getY(i) * sy, z + p.getZ(i)];
    for (let i = 0; i < p.count; i += 3) this.tri(v(i), v(i + 1), v(i + 2), [x, y, z], colorOf(color));
    g.dispose();
    return this;
  }

  /** How many triangles it has so far. */
  get triangles(): number {
    return this.pos.length / 9;
  }

  /** Everything added, as one geometry with a flat normal and a colour on each face. */
  geometry(): THREE.BufferGeometry {
    const g = new THREE.BufferGeometry();
    g.setAttribute('position', new THREE.Float32BufferAttribute(this.pos, 3));
    g.setAttribute('color', new THREE.Float32BufferAttribute(this.col, 3));
    g.computeVertexNormals();
    return g;
  }
}
