#!/usr/bin/env python3
"""Packs the borders of all countries, for the flags next to runs.

usage: make.py ne_10m_admin_0_countries.geojson   (writes internal/web/static/borders/borders.bin.gz)

The borders are of Natural Earth (public domain, naturalearthdata.com), version 5.1.2. They are simplified to some 400 m.
Per country: the code, the name, and its rings as steps of 1/500 degree. Every number is a varint, steps are zigzag.
"""

import gzip
import json
import math
import pathlib
import sys

GRID, SLACK = 500, 0.004


def simplify(ring):
    # Less for the smallest ones, or Vatican City would be gone.
    slack = min(SLACK, max(max(p[i] for p in ring) - min(p[i] for p in ring) for i in (0, 1)) / 10)
    keep, todo = {0, len(ring) - 1}, []
    far = max(range(len(ring)), key=lambda i: math.dist(ring[0], ring[i]))
    keep.add(far)
    todo += [(0, far), (far, len(ring) - 1)]
    while todo:
        a, b = todo.pop()
        (ax, ay), (bx, by) = ring[a], ring[b]
        dx, dy = bx - ax, by - ay
        size = dx * dx + dy * dy
        worst, at = slack, None
        for i in range(a + 1, b):
            x, y = ring[i][0] - ax, ring[i][1] - ay
            f = max(0, min(1, (x * dx + y * dy) / size)) if size else 0
            off = math.hypot(x - f * dx, y - f * dy)
            if off > worst:
                worst, at = off, i
        if at:
            keep.add(at)
            todo += [(a, at), (at, b)]
    return [ring[i] for i in sorted(keep)]


def varint(n):
    out = bytearray()
    while n > 127:
        out.append(n & 127 | 128)
        n >>= 7
    out.append(n)
    return bytes(out)


def step(n):
    return varint(n * 2 if n >= 0 else -n * 2 - 1)


def main():
    out, points = [], 0
    features = json.loads(pathlib.Path(sys.argv[1]).read_text())["features"]
    for f in sorted(features, key=lambda f: f["properties"]["ISO_A2_EH"]):
        code, name = f["properties"]["ISO_A2_EH"], f["properties"]["NAME_EN"].encode()
        if len(code) != 2 or not code.isalpha():
            continue  # disputed or a base: no flag of its own
        shape = f["geometry"]
        rings = []
        for polygon in [shape["coordinates"]] if shape["type"] == "Polygon" else shape["coordinates"]:
            for ring in polygon:
                line = []
                for lon, lat in simplify([p[:2] for p in ring]):
                    p = round(lon * GRID), round(lat * GRID)
                    if not line or p != line[-1]:
                        line.append(p)
                if len(line) > 3:
                    rings.append(line[:-1])
        out.append(code.encode() + varint(len(name)) + name + varint(len(rings)))
        for ring in rings:
            points += len(ring)
            out.append(varint(len(ring)))
            x = y = 0
            for a, b in ring:
                out.append(step(a - x) + step(b - y))
                x, y = a, b
    target = pathlib.Path(__file__).parent / "../../internal/web/static/borders/borders.bin.gz"
    target.write_bytes(gzip.compress(b"".join(out), 9, mtime=0))
    print(points, "points,", target.stat().st_size // 1024, "kB")


if __name__ == "__main__":
    main()
