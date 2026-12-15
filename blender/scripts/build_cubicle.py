"""The desks' cubicle kit: the fabric partition that stands between two desks back to back, the
shorter divider between neighbours, a drawer pedestal and the office copier, modelled by this script
and exported to src/client/models/cubicle.glb for src/client/world/office/cubicles.ts, which stands
them round the desk pods. The shared helpers are in aokit.py and the conventions in blender/README.md.

Headless, from the repo root (`-- --shots` also writes a review sheet per piece and one of them all
side by side):

    blender --background --factory-startup --python blender/scripts/build_cubicle.py [-- --shots]

Each piece is one object and a root of its own, standing on the floor at its origin (the middle of
its footprint) and facing forward (-Y here, +Z in the office) like every model:

- `partition`: PARTITION_W wide across X (one desk), PARTITION_H tall, a fabric panel in a cream
  frame on two feet, with a few notes pinned to both faces.
- `divider`: DIVIDER_L long along Y, DIVIDER_H tall, the same panel without notes.
- `pedestal`: a three-drawer cabinet that stands on the floor beside a desk.
- `copier`: the floor-standing copier, its paper trays to the front and an output tray out to +X.

The object and material names are a contract with world/office/cubicles.ts and
tests/cubicle-model.test.ts, so rename them in all three places.
"""
import bpy, bmesh, math, os, sys

# Run headless, Blender doesn't put this folder on the import path.
sys.path.insert(0, os.path.dirname(os.path.abspath(__file__)))
import aokit as ao

# Preview colours only: world/office/cubicles.ts paints every material by name with the same colours.
COLORS = {
    "Fabric": "#2f5d62",
    "Frame": "#e9dfc6",
    "Foot": "#5c6470",
    "NoteYellow": "#ffd166",
    "NoteOrange": "#f4a261",
    "Cabinet": "#cfd4da",
    "Handle": "#5c6470",
    "CopierBody": "#e6e8eb",
    "CopierDark": "#3a3f4b",
    "CopierLed": "#52d273",
    "Paper": "#fffaf3",
}

PIECES = ("partition", "divider", "pedestal", "copier")

PARTITION_W, PARTITION_H, PANEL_T = 2.2, 1.28, 0.05
DIVIDER_L, DIVIDER_H = 1.5, 1.12
RAIL = 0.05     # how wide the frame's posts and rails are
LIFT = 0.07     # how far the panel stands off the floor on its feet


class Shapes:
    """One object's shapes in one bmesh, a material slot per material, every face shaded flat."""

    def __init__(self):
        self.bm = bmesh.new()
        self.mats = []

    def add(self, mat, build, *args, **kw):
        if mat not in self.mats:
            self.mats.append(mat)
        start = len(self.bm.faces)
        build(self.bm, *args, **kw)
        self.bm.faces.ensure_lookup_table()
        for f in self.bm.faces[start:]:
            f.smooth = False
            f.material_index = self.mats.index(mat)

    def box(self, mat, center, size, bevel=0.0):
        self.add(mat, ao.box, center, size, bevel=bevel, segments=1)

    def finish(self, name):
        me = bpy.data.meshes.new(name)
        self.bm.to_mesh(me)
        self.bm.free()
        for m in self.mats:
            me.materials.append(ao.material(m, COLORS[m]))
        me.validate()
        ob = bpy.data.objects.new(name, me)
        bpy.context.scene.collection.objects.link(ob)
        return ob


def panel(s, length, height, along):
    """A framed fabric panel standing on the floor, `length` long along axis `along` (0 = X, 1 = Y)
    and centred on the origin: the fabric, a post at each end, a rail top and bottom, and two feet."""
    def size(a, t, z):
        return (a, t, z) if along == 0 else (t, a, z)

    def at(a, z):
        return (a, 0, z) if along == 0 else (0, a, z)

    mid = (LIFT + height) / 2
    s.box("Fabric", at(0, mid), size(length - 2 * RAIL + 0.01, PANEL_T * 0.6, height - LIFT - 2 * RAIL + 0.01))
    for end in (-1, 1):
        s.box("Frame", at(end * (length - RAIL) / 2, mid), size(RAIL, PANEL_T, height - LIFT), bevel=0.008)
        s.box("Foot", at(end * (length / 2 - 0.22), LIFT / 2), size(0.07, 0.3, LIFT), bevel=0.012)
    s.box("Frame", at(0, height - RAIL / 2), size(length, PANEL_T + 0.012, RAIL), bevel=0.01)
    s.box("Frame", at(0, LIFT + RAIL / 2), size(length, PANEL_T, RAIL), bevel=0.008)


def partition():
    s = Shapes()
    panel(s, PARTITION_W, PARTITION_H, 0)
    # A few notes pinned to each face, at heights a seated worker's eyes are at.
    face = PANEL_T * 0.3 + 0.004
    for mat, x, z, side, w, h in [
        ("NoteYellow", -0.62, 0.86, -1, 0.13, 0.13), ("NoteOrange", -0.44, 0.8, -1, 0.11, 0.11), ("NoteYellow", 0.55, 0.92, -1, 0.2, 0.05),
        ("NoteOrange", 0.5, 0.84, 1, 0.13, 0.13), ("NoteYellow", -0.3, 0.9, 1, 0.2, 0.05), ("NoteYellow", -0.7, 0.78, 1, 0.11, 0.11),
    ]:
        s.box(mat, (x, side * face, z), (w, 0.006, h))
    return s.finish("partition")


def divider():
    s = Shapes()
    panel(s, DIVIDER_L, DIVIDER_H, 1)
    return s.finish("divider")


def pedestal():
    """Three drawers: two shallow over a deep one, each with a bar handle, on a recessed plinth."""
    s = Shapes()
    w, d, h, plinth = 0.42, 0.52, 0.62, 0.05
    s.box("Handle", (0, 0.02, plinth / 2), (w - 0.06, d - 0.08, plinth))
    s.box("Cabinet", (0, 0, plinth + (h - plinth) / 2), (w, d, h - plinth), bevel=0.012)
    z = h - 0.02
    for tall in (0.13, 0.13, 0.25):
        s.box("Cabinet", (0, -d / 2 - 0.006, z - tall / 2), (w - 0.04, 0.016, tall - 0.02), bevel=0.006)
        s.box("Handle", (0, -d / 2 - 0.022, z - 0.04), (0.16, 0.018, 0.018), bevel=0.005)
        z -= tall
    return s.finish("pedestal")


def copier():
    """A floor copier: two paper drawers under a body with a scanner lid, a control panel sloping to
    the front, and an output tray with a sheet on it out to +X."""
    s = Shapes()
    w, d = 0.68, 0.62
    s.box("CopierDark", (0, 0, 0.03), (w - 0.08, d - 0.08, 0.06))
    s.box("CopierBody", (0, 0, 0.06 + 0.33), (w, d, 0.66), bevel=0.02)
    for z in (0.22, 0.48):
        s.box("CopierBody", (0, -d / 2 - 0.006, z), (w - 0.06, 0.016, 0.2), bevel=0.008)
        s.box("CopierDark", (0, -d / 2 - 0.02, z + 0.05), (0.2, 0.014, 0.022), bevel=0.004)
    # The paper path's dark gap, then the scanner and its lid.
    s.box("CopierDark", (0, 0, 0.75), (w - 0.04, d - 0.04, 0.06))
    s.box("CopierBody", (0, 0.02, 0.84), (w, d - 0.04, 0.12), bevel=0.02)
    s.box("CopierDark", (0.0, 0.03, 0.915), (w - 0.08, d - 0.14, 0.03), bevel=0.01)
    # The control panel, tipped toward whoever stands at it, with its start button lit.
    s.add("CopierDark", ao.box, (0.1, -d / 2 + 0.02, 0.86), (0.34, 0.1, 0.035), bevel=0.008, rot=(math.radians(-35), 0, 0), segments=1)
    s.add("CopierLed", ao.box, (0.21, -d / 2 + 0.0, 0.882), (0.05, 0.03, 0.02), bevel=0.006, rot=(math.radians(-35), 0, 0), segments=1)
    # The output tray and a sheet lying on it.
    s.box("CopierBody", (w / 2 + 0.13, 0.0, 0.66), (0.3, d - 0.2, 0.025), bevel=0.008)
    s.box("Paper", (w / 2 + 0.11, 0.0, 0.677), (0.22, 0.3, 0.008))
    return s.finish("copier")


MAKERS = {"partition": partition, "divider": divider, "pedestal": pedestal, "copier": copier}


def main(write=True):
    ao.clear()
    obs = [MAKERS[name]() for name in PIECES]
    for ob in obs:
        size = ob.dimensions
        print(f"{ob.name}: {ao.tris(ob)} tris, {len(ob.data.materials)} materials, "
              f"{size.x:.3f} x {size.y:.3f} x {size.z:.3f} m")
    if write:
        ao.export("cubicle")
    return obs


# ---- Review renders -------------------------------------------------------------------------------

def only(name):
    """Shows just the piece `name` in the review renders, or with None all of them in a row along x."""
    def setup():
        x = 0.0
        for piece in PIECES:
            ob = bpy.data.objects[piece]
            ob.hide_render = not (name is None or piece == name)
            ob.location = (x, 0, 0) if name is None else (0, 0, 0)
            x += 1.6 if piece == "partition" else 1.0
    return setup


def review():
    # three's toon materials draw front faces only; show the same, so a face turned the wrong way
    # shows here as a hole rather than first in the office.
    bpy.context.scene.display.shading.show_backface_culling = True
    paths = [ao.sheet(f"cubicle_{name}", [(only(name), v) for v in ("tq", "front", "side", "back")], cell=(420, 420), target=(0, 0, 0.6), dist=3.0)
             for name in PIECES]
    paths.append(ao.sheet("cubicle_lineup", [(only(None), v) for v in ("front", "tq")], cell=(1100, 480), target=(1.6, 0, 0.6), dist=5.2))
    for piece in PIECES:
        ob = bpy.data.objects[piece]
        ob.location = (0, 0, 0)
        ob.hide_render = False
    return paths


if __name__ == "__main__" and bpy.app.background:
    main()
    if "--shots" in ao.args():
        for path in review():
            print("sheet:", path)
