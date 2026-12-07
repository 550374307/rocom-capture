#!/usr/bin/env python3
"""Decode RocoKingdomWorld landscape heightmap tiles into a height field.

Format (verified against LevelEditor CachedLocalBox):
  per tile <Name>.umap: LandscapeStreamingProxy
      RootComponent.RelativeLocation = tile origin (cm), RelativeScale3D = 200 (x/y/z)
      LandscapeSectionOffset = (baseX, baseY) in landscape quads
  each LandscapeComponent (4 per tile, 63x63 quads):
      SectionBaseX/Y, HeightmapScaleBias.Z/W -> atlas quadrant offset (0 or 0.5)
      HeightmapTexture -> Texture2D, 128x128 PF_B8G8R8A8
  height = (R<<8 | G) as uint16; local Z(cm) = (v - 32768) / 128
  world Z(cm) = origin.Z + localZ * scale.Z
"""
import json, os, sys, glob, re
from PIL import Image

def q(name):
    m = re.search(r"SectionBase\{(-?\d+),(-?\d+)\}", name)
    return (int(m.group(1)), int(m.group(2))) if m else None

def parse_tile(tile_json, png_dir):
    d = json.load(open(tile_json))
    proxy = None; bias = {}; htex = {}
    for o in d:
        t = o.get("Type")
        if t == "LandscapeStreamingProxy":
            proxy = o
        elif t == "LandscapeComponent":
            p = o["Properties"]
            sbx = p.get("SectionBaseX", 0); sby = p.get("SectionBaseY", 0)
            bias[(sbx, sby)] = (p["HeightmapScaleBias"]["Z"], p["HeightmapScaleBias"]["W"])
            htex[(sbx, sby)] = p["HeightmapTexture"]["ObjectPath"].split(".")[-1]
    if proxy is None: return None
    pp = proxy["Properties"]
    root = None
    for o in d:
        if o.get("Type") == "SceneComponent" and "LandscapeStreamingProxy" in o.get("Outer", {}).get("ObjectName", ""):
            root = o["Properties"]
    atlas_name = None
    for o in d:
        if o.get("Type") == "Texture2D" and o["Name"] == "Texture2D_0":
            atlas_name = "Texture2D_0"
    if atlas_name is None:
        # fall back: the texture object referenced by components
        idx = list(htex.values())[0]
        atlas_name = d[int(idx)]["Name"]
    atlas = os.path.join(png_dir, os.path.basename(tile_json)[:-5] + "." + atlas_name + ".png")
    if not os.path.exists(atlas):
        cands = [f for f in glob.glob(os.path.join(png_dir, "*.png")) if "Layer" not in f and "Pigment" not in f and "BuiltData" not in f]
        if not cands: return None
        atlas = cands[0]
    im = Image.open(atlas).convert("RGBA"); px = im.load(); W, H = im.size
    vox = min(b[0] for b in bias); voy = min(b[1] for b in bias)
    grid = {}
    for b, (z, w) in bias.items():
        ox, oy = int(round(z * W)), int(round(w * H))
        gx = 0 if b[0] == vox else 63
        gy = 0 if b[1] == voy else 63
        for j in range(64):
            for i in range(64):
                r, g, bb, a = px[min(ox + i, W - 1), min(oy + j, H - 1)]
                grid[(gx + i, gy + j)] = (r << 8) | g
    return {
        "name": os.path.basename(tile_json)[:-5],
        "origin": root["RelativeLocation"], "scale": root["RelativeScale3D"],
        "sectionOffset": pp.get("LandscapeSectionOffset") or {"X": min(b[0] for b in bias), "Y": min(b[1] for b in bias)},
        "biasMin": (vox, voy),
        "grid": grid,
    }

def main():
    root = sys.argv[1]
    out = sys.argv[2]
    tiles = []
    for f in sorted(glob.glob(os.path.join(root, "**", "HeightMap_x*_y*.json"), recursive=True)):
        if "BuiltData" in f: continue
        d = os.path.dirname(f)
        t = parse_tile(f, d)
        if t: tiles.append(t)
    print("tiles decoded:", len(tiles))
    # world position of a vertex: X = origin.X + (gridx) * scale.X ; but tile grid starts at SectionOffset
    all_pts = []
    for t in tiles:
        sx, sy = t["sectionOffset"]["X"], t["sectionOffset"]["Y"]
        bx, by = t["biasMin"]
        ox, oy, oz = t["origin"]["X"], t["origin"]["Y"], t["origin"]["Z"]
        sc = t["scale"]["X"]
        # vertex (bx + i, by + j) sits at world quad (sx + i, sy + j)
        for (i, j), v in t["grid"].items():
            wx = ox + i * sc
            wy = oy + j * sc
            wz = oz + ((v - 32768) / 128.0) * t["scale"]["Z"]
            all_pts.append((wx, wy, wz, i, j, t["name"]))
    zs = [p[2] for p in all_pts]
    xs = [p[0] for p in all_pts]; ys = [p[1] for p in all_pts]
    print("points", len(all_pts))
    print("world X %.0f..%.0f  Y %.0f..%.0f  Z %.0f..%.0f (uu/cm) => relief %.0f m"
          % (min(xs), max(xs), min(ys), max(ys), min(zs), max(zs), (max(zs) - min(zs)) / 100))
    json.dump({"tiles": [{"name": t["name"], "origin": t["origin"], "scale": t["scale"],
                          "sectionOffset": t["sectionOffset"], "biasMin": t["biasMin"]} for t in tiles]},
              open(os.path.join(out, "tiles_index.json"), "w"), indent=1)
    # write a coarse global heightmap image (max-sampling per cell) + raw npz-ish dump
    import math
    minx, maxx, miny, maxy = min(xs), max(xs), min(ys), max(ys)
    N = 1024
    cell = max((maxx - minx), (maxy - miny)) / N
    hgt = [[None] * N for _ in range(N)]
    for wx, wy, wz, *_ in all_pts:
        cx = min(N - 1, int((wx - minx) / cell)); cy = min(N - 1, int((wy - miny) / cell))
        if hgt[cy][cx] is None or wz > hgt[cy][cx]: hgt[cy][cx] = wz
    lo = min(zs); hi = max(zs)
    img = Image.new("L", (N, N), 0)
    img.putdata([int(((hgt[y][x] if hgt[y][x] is not None else lo) - lo) * 255 / max(1, hi - lo)) for y in range(N) for x in range(N)])
    img.save(os.path.join(out, "heightfield_preview.png"))
    print("preview ->", os.path.join(out, "heightfield_preview.png"), "cell(m)", round(cell / 100, 2))

main()
