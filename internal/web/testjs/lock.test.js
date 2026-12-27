import assert from "node:assert/strict";
import { readFileSync } from "node:fs";
import test from "node:test";
import { newCode, newLock, proofOf } from "../static/seal.js";

const example = JSON.parse(readFileSync(new URL("../testdata/lock-example.json", import.meta.url)));
const curve = { name: "ECDH", namedCurve: "P-256" };

test("takes the code from the app", async () => {
  const { x, y, d } = example.browser;
  const jwk = { kty: "EC", crv: "P-256", x, y, d };
  const pair = {
    privateKey: await crypto.subtle.importKey("jwk", jwk, curve, false, ["deriveBits"]),
    publicKey: await crypto.subtle.importKey("jwk", { ...jwk, d: undefined }, curve, true, []),
  };
  const lock = await newLock(new Uint8Array(Buffer.from(example.secret, "base64url")), pair);
  assert.equal(lock.publicKey, example.browser.publicKey);
  assert.equal(lock.secret, example.secret);
  assert.equal(await lock.take(example.phone.publicKey, example.box), example.code);
});

test("knows a code by its proof", async () => {
  const { code, proof, id } = example;
  assert.deepEqual(await proofOf(code.toLowerCase()), { code, proof, id });
  assert.equal(await proofOf("nonsense"), null);
});

test("without the secret of the QR code the box stays closed", async () => {
  const pair = await crypto.subtle.generateKey(curve, false, ["deriveBits"]);
  const lock = await newLock(undefined, pair);
  const box = await lock.give(example.phone.publicKey, await newCode());
  const other = await newLock(undefined, pair);
  await assert.rejects(other.take(example.phone.publicKey, box));
  await assert.rejects(lock.take(example.browser.publicKey, box));
});
