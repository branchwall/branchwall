#!/usr/bin/env python3
"""Build examples/packs/christmas from the template's Pipeworks scenery.

Snow on the pump house roofs, twinkling lights under the eaves, a wreath on
the door, a Santa-hatted snowman with a scarf, a snowy birdhouse, a
candy-striped rocket, a snowy floor strip, and falling snow ("weather").

    python3 tools/christmas-pack/make.py      (needs Pillow)
"""
import json, os
from PIL import Image

ROOT = os.path.join(os.path.dirname(__file__), "..", "..")
SRC = os.path.join(ROOT, "examples", "packs", "peg-pixel", "scene-pipes.png")
OUT = os.path.join(ROOT, "examples", "packs", "christmas")

SNOW, SNOW2, ICE = (244, 248, 252, 255), (200, 216, 234, 255), (170, 214, 240, 255)
RED, RED2, GREEN, GREEN2, GOLD = (214, 52, 44, 255), (160, 32, 30, 255), (46, 150, 72, 255), (28, 104, 52, 255), (255, 207, 110, 255)
BULBS = [(255, 84, 84, 255), (90, 220, 110, 255), (255, 214, 80, 255), (96, 170, 255, 255)]

src = Image.open(SRC).convert("RGBA")
def put(im, x, y, c):
    if 0 <= x < im.width and 0 <= y < im.height: im.putpixel((x, y), c)
def opaque(im, x, y): return 0 <= x < im.width and 0 <= y < im.height and im.getpixel((x, y))[3] > 0

def roof_snow(im, x0, x1, y0, y1):
    """Turn the top opaque pixel of each column (within the box) into snow, a softer one below it."""
    for x in range(x0, x1 + 1):
        for y in range(y0, y1 + 1):
            if opaque(im, x, y):
                put(im, x, y, SNOW)
                if (x * 7) % 5 == 0 and opaque(im, x, y + 1): put(im, x, y + 1, SNOW2)
                break

# --- station: 20 frames of 34×48, origin [2, 47]
FW, FH, NF = 34, 48, 20
station = Image.new("RGBA", (FW * NF, FH))
for f in range(NF):
    fr = src.crop((f * FW, 0, f * FW + FW, FH))
    # Snow on the stepped roof (rows 21–25) and the chimney cap (row 15), leaving the smoke alone.
    roof_snow(fr, 0, 22, 21, 25); roof_snow(fr, 28, 33, 21, 25)
    for x in range(22, 29):
        if opaque(fr, x, 15): put(fr, x, 15, SNOW)
    # Icicles under the eaves.
    for x, n in ((1, 2), (32, 1), (0, 1), (33, 2)): 
        for k in range(n): put(fr, x, 26 + k, ICE)
    # String of lights along the top of the wall (row 26), twinkling every 5 frames.
    for i, x in enumerate(range(3, 31, 3)):
        on = (i + f // 5) % 4
        put(fr, x, 26, BULBS[on] if (i + f // 5) % 5 else (90, 90, 110, 255))
        put(fr, x + 1, 26, (40, 46, 70, 255))
    # Wreath on the door (door frame x18–25, rows 36–47).
    for x, y in ((20, 38), (21, 37), (22, 37), (23, 38), (19, 39), (24, 39), (19, 40), (24, 40), (20, 41), (23, 41), (21, 42), (22, 42)):
        put(fr, x, y, GREEN if (x + y) % 2 else GREEN2)
    put(fr, 20, 39, RED); put(fr, 23, 40, RED); put(fr, 21, 41, GOLD)  # berries
    put(fr, 21, 43, RED); put(fr, 22, 43, RED); put(fr, 21, 44, RED2); put(fr, 23, 44, RED2)  # bow
    station.paste(fr, (f * FW, 0))

# --- snowman 23×31: a Santa hat for the top hat, a scarf at the neck
snowman = src.crop((0, 48, 23, 79))
for y in range(0, 4):
    for x in range(10, 23): put(snowman, x, y, (0, 0, 0, 0))
for x, y in ((15, 0), (16, 0), (14, 1), (15, 1), (16, 1), (17, 1), (13, 2), (14, 2), (15, 2), (16, 2), (17, 2)): put(snowman, x, y, RED)
put(snowman, 17, 0, RED2); put(snowman, 18, 0, SNOW); put(snowman, 19, 1, SNOW); put(snowman, 18, 1, RED2)  # drooping tip, pompom
for x in range(13, 20): put(snowman, x, 3, SNOW if x % 2 else SNOW2)  # fur trim
for x in range(14, 19): put(snowman, x, 11, RED if x % 2 else GREEN)
for y, c in ((12, RED), (13, GREEN), (14, RED)): put(snowman, 18 + (y > 12), y, c)  # scarf tail

# --- birdhouse 20×19: snow on its roof
birdhouse = src.crop((0, 79, 20, 98))
roof_snow(birdhouse, 0, 19, 0, 6)

# --- rocket 21×23: candy stripes on the body (skip the window)
rocket = src.crop((0, 98, 21, 121))
for y in range(5, 15):
    for x in range(12, 19):
        p = rocket.getpixel((x, y))[:3]
        if p in ((227, 233, 240), (247, 250, 253), (174, 184, 198)) and (x + y) % 4 < 2:
            put(rocket, x, y, RED if p != (174, 184, 198) else RED2)
put(rocket, 15, 0, SNOW)

# --- edge 192×8: the floor strip with snow drifting on it
edge = src.crop((0, 179, 192, 187))
for x in range(192):
    drift = 1 + ((x * 37) % 11 > 6) + ((x * 13) % 17 > 13)  # 1–3 rows of snow
    for y in range(drift): put(edge, x, y, SNOW if y < drift - 1 or drift == 1 else SNOW2)
    if (x * 29) % 23 == 0: put(edge, x, drift, SNOW2)

# One sheet, stacked like the template.
parts = [("station", station, [2, 47], {"frames": NF, "fps": 7}), ("snowman", snowman, [0, 30], {}),
         ("birdhouse", birdhouse, [0, 18], {}), ("rocket", rocket, [0, 22], {}), ("edge", edge, [0, 0], {})]
sheet = Image.new("RGBA", (max(p[1].width for p in parts), sum(p[1].height for p in parts)))
scene, y = {"weather": "snow"}, 0
for name, im, origin, extra in parts:
    sheet.paste(im, (0, y))
    cell = [im.width // extra.get("frames", 1), im.height]
    scene[name] = dict({"sheet": "scene-pipes.png", "at": [0, y], "cell": cell}, **extra, origin=origin)
    y += im.height
os.makedirs(OUT, exist_ok=True)
sheet.save(os.path.join(OUT, "scene-pipes.png"), optimize=True)
pack = {"format": 1, "id": "christmas", "name": "Christmas", "author": "Branchwall",
        "description": "Pipeworks in the snow: snowy roofs, twinkling lights, wreaths, a Santa-hatted snowman and falling snow.",
        "scene": {"pipes": scene}}
with open(os.path.join(OUT, "pack.json"), "w") as fh: json.dump(pack, fh, indent=2); fh.write("\n")
print("wrote", OUT)
