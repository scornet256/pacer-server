import assert from "node:assert/strict";
import { createHash } from "node:crypto";
import test from "node:test";
import { encode } from "../static/qr.js";

test("draws what a scanner could read when this was written", () => {
  const code = encode("https://pacer.example.com/link#A.b");
  assert.equal(code.length, 29);
  const hash = createHash("sha256").update(JSON.stringify(code)).digest("hex");
  assert.equal(hash, "7054c8b44a8815c44e9b653559ca25e30e9e2c23c1b0700e87088fd961ee1f91");
  assert.throws(() => encode("x".repeat(214)));
});
