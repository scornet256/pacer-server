import assert from "node:assert/strict";
import { readFileSync } from "node:fs";
import test from "node:test";
import { keysOf, newCode, open, readCode, seal } from "../static/seal.js";

const examples = JSON.parse(readFileSync(new URL("../testdata/seal-examples.json", import.meta.url)));
const bytes = (base64) => new Uint8Array(Buffer.from(base64, "base64"));
const keys = async (code) => keysOf((await readCode(code)).secret);

test("opens what the app sealed", async () => {
  for (const { code, login, boxes } of examples) {
    const mine = await keys(code);
    assert.deepEqual(mine.login, bytes(login));
    for (const b of boxes) assert.equal(await open(mine.key, b.kind, b.run, bytes(b.box)), b.text);
  }
});

test("a box only opens where it belongs", async () => {
  const { key } = await keys(await newCode());
  const box = await seal(key, "place", "a", "Sloterplas é ⛅");
  assert.equal(await open(key, "place", "a", box), "Sloterplas é ⛅");
  await assert.rejects(open(key, "route", "a", box));
  await assert.rejects(open(key, "place", "b", box));
  await assert.rejects(open((await keys(await newCode())).key, "place", "a", box));
  for (const i of [0, 5, 100, box.length - 1]) {
    const changed = box.slice();
    changed[i] ^= 1;
    await assert.rejects(open(key, "place", "a", changed));
  }
});

test("the size tells little", async () => {
  const { key } = await keys(await newCode());
  const size = async (text) => (await seal(key, "place", "a", text)).length;
  assert.equal(await size(""), await size("Rio de Janeiro, to Leblon"));
});

test("a typing error in the code is noticed", async () => {
  const { code } = examples[0];
  assert.equal((await readCode(` ${code.toLowerCase().replaceAll("-", " ").replaceAll("0", "o")}`)).code, code);
  assert.equal(await readCode(code.slice(1)), null);
  assert.equal(await readCode(code.slice(0, 7) + (code[7] === "Z" ? "Y" : "Z") + code.slice(8)), null);
});
