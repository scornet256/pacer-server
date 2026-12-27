// What only the phones and browsers of a profile have, never the server. The app has the same in ProfileKey.kt;
// seal-examples.json keeps the two in step.
const prefix = "pacer/v1";
const alphabet = "0123456789ABCDEFGHJKMNPQRSTVWXYZ"; // without I, L, O and U, which look like something else
const text = new TextEncoder();
const nonceBytes = 12;
const step = 1024; // sizes are rounded up to this, so they tell little about what is inside

const join = (...parts) => {
  const all = new Uint8Array(parts.reduce((n, p) => n + p.length, 0));
  let at = 0;
  for (const p of parts) { all.set(p, at); at += p.length; }
  return all;
};

const through = async (bytes, stream) =>
  new Uint8Array(await new Response(new Blob([bytes]).stream().pipeThrough(stream)).arrayBuffer());

// 12 bits, in two bytes.
const check = async (secret) => {
  const hash = new Uint8Array(await crypto.subtle.digest("SHA-256", join(text.encode(prefix + " check"), secret)));
  return Uint8Array.of(hash[0], hash[1] & 0xf0);
};

const encode = (bits) => {
  let code = "";
  for (let i = 0; i < 28; i++) {
    let five = 0;
    for (let at = i * 5; at < i * 5 + 5; at++) five = five << 1 | bits[at >> 3] >> (7 - at % 8) & 1;
    code += (i && i % 4 === 0 ? "-" : "") + alphabet[five];
  }
  return code;
};

export const newCode = async () => {
  const secret = crypto.getRandomValues(new Uint8Array(16));
  return encode(join(secret, await check(secret)));
};

// Null for a code with a typing error. Capitals, spaces and dashes do not matter.
export const readCode = async (code) => {
  const letters = code.toUpperCase().replace(/[\s-]/g, "").replace(/O/g, "0").replace(/[IL]/g, "1");
  if (letters.length !== 28) return null;
  const bits = new Uint8Array(18);
  for (let i = 0; i < 28; i++) {
    const five = alphabet.indexOf(letters[i]);
    if (five < 0) return null;
    for (let b = 0; b < 5; b++) if (five >> (4 - b) & 1) bits[(i * 5 + b) >> 3] |= 0x80 >> (i * 5 + b) % 8;
  }
  const secret = bits.slice(0, 16);
  const sum = await check(secret);
  return sum[0] === bits[16] && sum[1] === bits[17] ? { secret, code: encode(bits) } : null;
};

// The key to seal with, and what proves to the server that someone has the code. The browser can use the key, but
// scripts cannot read it.
export const keysOf = async (secret) => {
  const base = await crypto.subtle.importKey("raw", secret, "HKDF", false, ["deriveBits", "deriveKey"]);
  const how = (purpose) =>
    ({ name: "HKDF", hash: "SHA-256", salt: new Uint8Array(0), info: text.encode(prefix + " " + purpose) });
  return {
    key: await crypto.subtle.deriveKey(how("seal"), base, { name: "AES-GCM", length: 256 }, false, ["encrypt", "decrypt"]),
    login: new Uint8Array(await crypto.subtle.deriveBits(how("login"), base, 256)),
  };
};

const how = (nonce, kind, run) =>
  ({ name: "AES-GCM", iv: nonce, additionalData: text.encode(`${prefix} ${kind} ${run}`) });

// Its length in 4 bytes, the compressed text, and zeros.
const pack = async (content) => {
  const small = await through(text.encode(content), new CompressionStream("gzip"));
  const packed = new Uint8Array(Math.ceil((4 + small.length) / step) * step);
  new DataView(packed.buffer).setUint32(0, small.length);
  packed.set(small, 4);
  return packed;
};

const unpack = async (packed) => {
  const length = new DataView(packed.buffer, packed.byteOffset).getUint32(0);
  if (length > packed.length - 4) throw new Error("cut off");
  return new TextDecoder().decode(await through(packed.slice(4, 4 + length), new DecompressionStream("gzip")));
};

// It only opens again as the same kind of the same run.
export const seal = async (key, kind, run, content) => {
  const nonce = crypto.getRandomValues(new Uint8Array(nonceBytes));
  const packed = await pack(content);
  return join(Uint8Array.of(1), nonce, new Uint8Array(await crypto.subtle.encrypt(how(nonce, kind, run), key, packed)));
};

// Rejects for a box of another key, run or kind, or one that was changed.
export const open = async (key, kind, run, box) => {
  if (box.length <= 1 + nonceBytes || box[0] !== 1) throw new Error("not a box of version 1");
  const packed = await crypto.subtle.decrypt(how(box.slice(1, 1 + nonceBytes), kind, run), key, box.slice(1 + nonceBytes));
  return unpack(new Uint8Array(packed));
};

// In parts, as a route is too large to pass at once.
export const toBase64 = (bytes) => {
  let letters = "";
  for (let i = 0; i < bytes.length; i += 8192) letters += String.fromCharCode(...bytes.subarray(i, i + 8192));
  return btoa(letters);
};
export const fromBase64 = (value) => Uint8Array.from(atob(value), (c) => c.charCodeAt(0));

// What the server knows of a code: the proof that someone has it, and the short name of its key.
export const proofOf = async (code) => {
  const read = await readCode(code);
  if (!read) return null;
  const proof = toBase64((await keysOf(read.secret)).login);
  const hash = new Uint8Array(await crypto.subtle.digest("SHA-256", text.encode(proof)));
  return { code: read.code, proof, id: [...hash.slice(0, 8)].map((b) => b.toString(16).padStart(2, "0")).join("") };
};

const curve = { name: "ECDH", namedCurve: "P-256" };

// One side of handing over a code. The secret is only in the QR code, so the server, that passes on the public keys and
// the box, cannot get in between.
export const newLock = async (secret = crypto.getRandomValues(new Uint8Array(16)), pair = undefined) => {
  pair ??= await crypto.subtle.generateKey(curve, false, ["deriveBits"]);
  const mine = new Uint8Array(await crypto.subtle.exportKey("raw", pair.publicKey));
  const withPhone = async (phoneKey) => {
    const theirs = fromBase64(phoneKey);
    const other = await crypto.subtle.importKey("raw", theirs, curve, false, []);
    const shared = new Uint8Array(await crypto.subtle.deriveBits({ name: "ECDH", public: other }, pair.privateKey, 256));
    const base = await crypto.subtle.importKey("raw", join(shared, secret), "HKDF", false, ["deriveKey"]);
    const info = join(text.encode(prefix + " link "), mine, theirs);
    return crypto.subtle.deriveKey({ name: "HKDF", hash: "SHA-256", salt: new Uint8Array(0), info }, base,
      { name: "AES-GCM", length: 256 }, false, ["encrypt", "decrypt"]);
  };
  return {
    publicKey: toBase64(mine),
    // For in the QR code, in letters that are safe in an address.
    secret: toBase64(secret).replaceAll("+", "-").replaceAll("/", "_").replaceAll("=", ""),
    give: async (phoneKey, code) => toBase64(await seal(await withPhone(phoneKey), "key", "link", code)),
    take: async (phoneKey, box) => open(await withPhone(phoneKey), "key", "link", fromBase64(box)),
  };
};
