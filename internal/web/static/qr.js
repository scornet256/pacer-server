// Draws a QR code, here and not on the server, as it has a secret in it. Text up to 213 bytes, with error correction M.
const eccPerBlock = [10, 16, 26, 18, 24, 16, 18, 22, 22, 26];
const blocks = [1, 1, 1, 2, 2, 4, 4, 4, 5, 5];

// Arithmetic in the field of 256 elements that Reed-Solomon needs.
const times = (a, b) => {
  let z = 0;
  for (let i = 7; i >= 0; i--) z = z << 1 ^ (z >> 7) * 0x11d ^ (b >> i & 1) * a;
  return z;
};

const correction = (data, size) => {
  let divisor = Array(size).fill(0);
  divisor[size - 1] = 1;
  for (let i = 0, root = 1; i < size; i++, root = times(root, 2)) {
    divisor = divisor.map((v, j) => times(v, root) ^ (divisor[j + 1] ?? 0));
  }
  const rest = Array(size).fill(0);
  for (const b of data) {
    const factor = b ^ rest.shift();
    rest.push(0);
    divisor.forEach((v, i) => { rest[i] ^= times(v, factor); });
  }
  return rest;
};

const marks = (version) => {
  if (version === 1) return [];
  const count = Math.floor(version / 7) + 2;
  const step = Math.ceil((version * 4 + 4) / (count * 2 - 2)) * 2;
  const at = Array.from({ length: count - 1 }, (_, i) => version * 4 + 10 - i * step);
  return [6, ...at.reverse()];
};

const room = (version) => {
  let bits = (16 * version + 128) * version + 64;
  if (version >= 2) {
    const count = Math.floor(version / 7) + 2;
    bits -= (25 * count - 10) * count - 55;
    if (version >= 7) bits -= 36;
  }
  return bits >> 3;
};

const codewords = (bytes, version) => {
  const count = blocks[version - 1];
  const ecc = eccPerBlock[version - 1];
  const total = room(version);
  const most = total - count * ecc;
  const bits = [];
  const put = (value, size) => { for (let i = size - 1; i >= 0; i--) bits.push(value >> i & 1); };
  put(4, 4);
  put(bytes.length, version < 10 ? 8 : 16);
  bytes.forEach((b) => put(b, 8));
  put(0, Math.min(4, most * 8 - bits.length));
  put(0, -bits.length & 7);
  for (let pad = 0xec; bits.length < most * 8; pad ^= 0xfd) put(pad, 8);
  const data = Array.from({ length: most }, (_, i) => parseInt(bits.slice(i * 8, i * 8 + 8).join(""), 2));

  const short = Math.floor(total / count) - ecc;
  const long = total % count; // so many blocks at the end have one more
  const parts = Array.from({ length: count }, (_, i) => data.splice(0, short + (i >= count - long ? 1 : 0)));
  const checks = parts.map((part) => correction(part, ecc));
  const out = [];
  for (let i = 0; i <= short; i++) parts.forEach((part) => { if (i < part.length) out.push(part[i]); });
  for (let i = 0; i < ecc; i++) checks.forEach((check) => out.push(check[i]));
  return out;
};

const masks = [
  (x, y) => (x + y) % 2, (x, y) => y % 2, (x) => x % 3, (x, y) => (x + y) % 3,
  (x, y) => (Math.floor(x / 3) + Math.floor(y / 2)) % 2, (x, y) => x * y % 2 + x * y % 3,
  (x, y) => (x * y % 2 + x * y % 3) % 2, (x, y) => ((x + y) % 2 + x * y % 3) % 2,
];

// The rows of the code, true for black.
export const encode = (content) => {
  const bytes = new TextEncoder().encode(content);
  let version = 1;
  while (room(version) - blocks[version - 1] * eccPerBlock[version - 1] < bytes.length + (version < 10 ? 2 : 3)) {
    if (++version > 10) throw new Error("too long for a QR code");
  }
  const size = version * 4 + 17;
  const code = Array.from({ length: size }, () => Array(size).fill(false));
  const fixed = Array.from({ length: size }, () => Array(size).fill(false));
  const set = (x, y, black) => { code[y][x] = Boolean(black); fixed[y][x] = true; };

  for (let i = 0; i < size; i++) { set(6, i, i % 2 === 0); set(i, 6, i % 2 === 0); }
  for (const [cx, cy] of [[3, 3], [size - 4, 3], [3, size - 4]]) {
    for (let dy = -4; dy <= 4; dy++) {
      for (let dx = -4; dx <= 4; dx++) {
        const far = Math.max(Math.abs(dx), Math.abs(dy));
        const [x, y] = [cx + dx, cy + dy];
        if (x >= 0 && x < size && y >= 0 && y < size) set(x, y, far !== 2 && far !== 4);
      }
    }
  }
  const at = marks(version);
  const last = at.length - 1;
  at.forEach((cy, i) => at.forEach((cx, j) => {
    if (i === 0 && (j === 0 || j === last) || i === last && j === 0) return;
    for (let dy = -2; dy <= 2; dy++) {
      for (let dx = -2; dx <= 2; dx++) set(cx + dx, cy + dy, Math.max(Math.abs(dx), Math.abs(dy)) !== 1);
    }
  }));
  if (version >= 7) {
    let rest = version;
    for (let i = 0; i < 12; i++) rest = rest << 1 ^ (rest >> 11) * 0x1f25;
    const bits = version << 12 | rest;
    for (let i = 0; i < 18; i++) {
      const [a, b] = [size - 11 + i % 3, Math.floor(i / 3)];
      set(a, b, bits >> i & 1);
      set(b, a, bits >> i & 1);
    }
  }
  const format = (mask) => {
    let rest = mask; // error correction M is 0
    for (let i = 0; i < 10; i++) rest = rest << 1 ^ (rest >> 9) * 0x537;
    const bits = (mask << 10 | rest) ^ 0x5412;
    const bit = (i) => bits >> i & 1;
    for (let i = 0; i <= 5; i++) set(8, i, bit(i));
    set(8, 7, bit(6));
    set(8, 8, bit(7));
    set(7, 8, bit(8));
    for (let i = 9; i < 15; i++) set(14 - i, 8, bit(i));
    for (let i = 0; i < 8; i++) set(size - 1 - i, 8, bit(i));
    for (let i = 8; i < 15; i++) set(8, size - 15 + i, bit(i));
    set(8, size - 8, true);
  };
  format(0);

  const words = codewords(bytes, version);
  let i = 0;
  for (let right = size - 1; right >= 1; right -= 2) {
    if (right === 6) right = 5;
    for (let step = 0; step < size; step++) {
      const y = right + 1 & 2 ? step : size - 1 - step;
      for (const x of [right, right - 1]) {
        if (!fixed[y][x] && i < words.length * 8) code[y][x] = Boolean(words[i >> 3] >> (7 - (i & 7)) & 1), i++;
      }
    }
  }

  // The mask that leaves the fewest patterns that are hard to scan.
  const flip = (mask) => code.forEach((row, y) => row.forEach((_, x) => { if (!fixed[y][x] && masks[mask](x, y) === 0) row[x] = !row[x]; }));
  const cost = () => {
    let sum = 0;
    for (const lines of [code, code.map((_, x) => code.map((row) => row[x]))]) {
      for (const line of lines) {
        const marksOf = line.map((v) => (v ? "1" : "0")).join("");
        for (const run of marksOf.match(/0+|1+/g)) if (run.length >= 5) sum += run.length - 2;
        sum += 40 * [...marksOf.matchAll(/(?=10111010000|00001011101)/g)].length;
      }
    }
    for (let y = 1; y < size; y++) {
      for (let x = 1; x < size; x++) {
        if (code[y][x] === code[y - 1][x] && code[y][x] === code[y][x - 1] && code[y][x] === code[y - 1][x - 1]) sum += 3;
      }
    }
    const black = code.flat().filter(Boolean).length / size / size;
    return sum + 10 * Math.floor(Math.abs(black - 0.5) * 20);
  };
  let best = 0;
  let lowest = Infinity;
  for (let mask = 0; mask < 8; mask++) {
    flip(mask);
    format(mask);
    const sum = cost();
    if (sum < lowest) [best, lowest] = [mask, sum];
    flip(mask);
  }
  flip(best);
  format(best);
  return code;
};

// An SVG path, with the white edge a scanner needs.
export const draw = (svg, content) => {
  const code = encode(content);
  const size = code.length + 8;
  svg.setAttribute("viewBox", `0 0 ${size} ${size}`);
  svg.querySelector("path").setAttribute("d", code.flatMap((row, y) =>
    row.map((black, x) => (black ? `M${x + 4} ${y + 4}h1v1h-1z` : ""))).join(""));
};
