import assert from "node:assert/strict";
import { readFileSync } from "node:fs";
import test from "node:test";
import { gzipSync } from "node:zlib";
import { isRun, read, whole, wholeExport } from "../static/backup.js";
import { split } from "../static/parts.js";
import { fromBase64, keysOf, newCode, open, readCode, seal, toBase64 } from "../static/seal.js";

const { run } = JSON.parse(readFileSync(new URL("../testdata/run-parts.json", import.meta.url)));
const file = (content) => new Blob([typeof content === "string" ? content : content instanceof Uint8Array ? content : JSON.stringify(content)]);
const all = { schema: "pacer.export/v1", units: { imperial: true }, runs: [run] };

test("reads the files of the app", async () => {
  assert.deepEqual(await read(file(all)), { runs: [run], units: { imperial: true } });
  assert.deepEqual(await read(file(gzipSync(JSON.stringify(all)))), { runs: [run], units: { imperial: true } });
  assert.deepEqual(await read(file(run)), { runs: [run] });
});

test("says what is wrong with a file", async () => {
  const half = gzipSync(JSON.stringify(all));
  for (const [content, reason] of [["", "other"], ["{", "other"], ["null", "other"], [{ schema: "x" }, "other"], [half.subarray(0, half.length / 2), "broken"]]) {
    await assert.rejects(read(file(content)), { reason });
  }
});

test("a damaged run is not split", () => {
  assert(isRun(run));
  for (const track of [undefined, {}, { ...run.track, lat: [1] }, { ...run.track, lon: run.track.lon.map(() => 181) }, { ...run.track, altitudeM: [1] }]) {
    assert(!isRun({ ...run, track }));
  }
  for (const bad of [null, {}, { ...run, schema: "pacer.run/v2" }]) assert(!isRun(bad));
});

test("an export comes back whole", async () => {
  const { key } = await keysOf((await readCode(await newCode())).secret);
  const parts = split(run, "NL");
  const box = async (kind) => toBase64(await seal(key, kind, run.id, JSON.stringify(parts[kind])));
  const sealed = { schema: "pacer.sealed/v1", open: parts.open, place: await box("place"), route: await box("route") };
  const opener = async (kind, id, b) => JSON.parse(await open(key, kind, id, fromBase64(b)));
  assert.deepEqual(await whole(sealed, opener), run);
  assert.deepEqual(await whole({ schema: "pacer.sealed/v1", open: run, place: null, route: null }, null), run);
  await assert.rejects(whole(sealed, null), { reason: "key" });
  assert.deepEqual(JSON.parse(await wholeExport({ ...all, runs: [sealed, run] }, opener)), { ...all, runs: [run, run] });
  assert.deepEqual(JSON.parse(await wholeExport({ ...all, runs: [] }, opener)), { ...all, runs: [] });
});
