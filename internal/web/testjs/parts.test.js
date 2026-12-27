import assert from "node:assert/strict";
import { readFileSync } from "node:fs";
import test from "node:test";
import { gunzipSync } from "node:zlib";
import { join, split } from "../static/parts.js";

const read = (path) => readFileSync(new URL(path, import.meta.url));
const { country, run, parts } = JSON.parse(read("../testdata/run-parts.json"));

test("splits as the app does", () => {
  assert.deepEqual(split(run, country), parts);
  assert.deepEqual(join(parts), run);
});

test("the open part tells no place", () => {
  const open = JSON.stringify(parts.open);
  for (const word of [run.name, "lat", "lon", "altitude", "accuracy", "weather", "country"]) assert(!open.includes(word), word);
});

test("every demo run comes back whole", () => {
  const { runs } = JSON.parse(gunzipSync(read("../../demo/runs.json.gz")));
  assert(runs.length > 50);
  for (const r of runs) assert.deepEqual(join(split(r, "NL")), r);
});

test("a run without a route", () => {
  const empty = { ...run, track: { t: [], lat: [], lon: [], accuracyM: [], speedMps: [], segment: [] } };
  delete empty.name;
  delete empty.weather;
  assert.deepEqual(split(empty).place, {});
  assert.deepEqual(join(split(empty)), empty);
});
