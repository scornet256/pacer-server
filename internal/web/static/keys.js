// The recovery code of the profile that this browser is logged in to. It never goes to the server.
import { fromBase64, keysOf, newCode, open, proofOf, readCode, seal, toBase64 } from "./seal.js";

const name = "pacer-key";

export const keep = (mine) => localStorage.setItem(name, JSON.stringify({ code: mine.code, id: mine.id }));
export const forget = () => localStorage.removeItem(name);

// Which key this profile has, empty when it has none yet. The code of a demo is no secret, so that is in the page.
const { key: wanted, code: demo } = document.body.dataset;

// Null when this browser does not have the key of this profile.
export const mine = () => {
  if (demo) return demo;
  try {
    const kept = JSON.parse(localStorage.getItem(name));
    return kept && kept.id === wanted ? kept.code : null;
  } catch (e) {
    return null;
  }
};

export const missing = () => Boolean(wanted) && !mine();

// For adding a phone: the code with its proof. A profile without a key gets one here.
export const mineOrNew = async () => {
  if (wanted) {
    const code = mine();
    return code && proofOf(code);
  }
  return proofOf(await newCode());
};

const keyOf = async (code) => (await keysOf((await readCode(code)).secret)).key;

// Opens a box from the server; null when this browser cannot.
export const opener = async (code = mine()) => {
  if (!code) return null;
  const key = await keyOf(code);
  return async (kind, run, box) => JSON.parse(await open(key, kind, run, fromBase64(box)));
};

// Makes a box for the server.
export const sealer = async (code = mine()) => {
  if (!code) return null;
  const key = await keyOf(code);
  return async (kind, run, content) => toBase64(await seal(key, kind, run, JSON.stringify(content)));
};
