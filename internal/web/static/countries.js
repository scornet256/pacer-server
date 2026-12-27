// Tells in which country a place is, without asking anyone. The borders are those of Natural Earth; tools/country made
// the file. The app has the same in Countries.kt.
const grid = 500; // steps in a degree
const near = 0.1; // degrees; a run along the sea may be just outside a simplified coast

export const parse = (bytes) => {
  let at = 0;
  const number = () => {
    let value = 0;
    let shift = 1;
    for (;;) {
      if (at >= bytes.length) throw new Error("the borders are damaged");
      const b = bytes[at++];
      value += (b & 0x7f) * shift;
      if (b < 0x80) return value;
      shift *= 128;
    }
  };
  const signed = () => { const n = number(); return n % 2 ? -(n + 1) / 2 : n / 2; };
  const all = [];
  while (at < bytes.length) {
    const code = String.fromCharCode(bytes[at++], bytes[at++]);
    const name = number(); // how long it is; first, as reading it moves on too
    at += name;
    const box = [Infinity, Infinity, -Infinity, -Infinity];
    const rings = Array.from({ length: number() }, () => {
      let x = 0;
      let y = 0;
      return Array.from({ length: number() }, () => {
        x += signed();
        y += signed();
        const p = [x / grid, y / grid];
        box[0] = Math.min(box[0], p[0]);
        box[1] = Math.min(box[1], p[1]);
        box[2] = Math.max(box[2], p[0]);
        box[3] = Math.max(box[3], p[1]);
        return p;
      });
    });
    all.push({ code, box, rings });
  }
  return all;
};

// Counts how many borders are crossed on the way out; a hole crosses one more.
const holds = (rings, x, y) => {
  let inside = false;
  for (const ring of rings) {
    let a = ring.at(-1);
    for (const b of ring) {
      if ((a[1] > y) !== (b[1] > y) && x < (b[0] - a[0]) * (y - a[1]) / (b[1] - a[1]) + a[0]) inside = !inside;
      a = b;
    }
  }
  return inside;
};

// In degrees of latitude.
const distance = (rings, x, y) => {
  const squeeze = Math.cos(y * Math.PI / 180);
  let least = Infinity;
  for (const ring of rings) {
    let a = ring.at(-1);
    for (const b of ring) {
      const [ax, ay, dx, dy] = [(x - a[0]) * squeeze, y - a[1], (b[0] - a[0]) * squeeze, b[1] - a[1]];
      const size = dx * dx + dy * dy;
      const f = size > 0 ? Math.max(0, Math.min(1, (ax * dx + ay * dy) / size)) : 0;
      least = Math.min(least, Math.hypot(ax - f * dx, ay - f * dy));
      a = b;
    }
  }
  return least;
};

// The code of the country at a place, such as NL; undefined when that is nowhere near one.
export const countryAt = (all, lat, lon) => {
  let closest = near;
  let code;
  for (const c of all) {
    const [west, south, east, north] = c.box;
    if (lon < west - near || lon > east + near || lat < south - near || lat > north + near) continue;
    if (holds(c.rings, lon, lat)) return c.code;
    const d = distance(c.rings, lon, lat);
    if (d < closest) [closest, code] = [d, c.code];
  }
  return code;
};

export const load = async () => {
  const file = await fetch(new URL("./borders/borders.bin.gz", import.meta.url));
  if (!file.ok) throw new Error("no borders");
  return parse(new Uint8Array(await new Response(file.body.pipeThrough(new DecompressionStream("gzip"))).arrayBuffer()));
};
