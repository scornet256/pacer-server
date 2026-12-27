import assert from "node:assert/strict";
import test from "node:test";
import { heightsOf, linesOf } from "../static/route.js";

test("the route is one line, in parts of one kind", () => {
  const run = { segment: [0, 0, 1, 1], kinds: { 0: "RUN", 1: "WALK" } };
  assert.deepEqual(linesOf(run, { lat: [1, 2, 3, 4], lon: [5, 6, 7, 8] }), [
    { type: "RUN", coords: [[5, 1], [6, 2]] }, { type: "WALK", coords: [[6, 2], [7, 3], [8, 4]] },
  ]);
  assert.deepEqual(linesOf(run, { lat: [], lon: [] }), []);
});

test("heights are smoothed, and gaps stay gaps", () => {
  const track = { t: [0, 10_000, 20_000, 40_001, 100_000, 101_000], segment: [0, 0, 0, 0, 0, 1] };
  assert.deepEqual(heightsOf(track, { altitudeM: [1, 3, null, 5, 7, 9] }), [
    [0, 1], [10_000, 2], [25_000, null], [40_001, 5], [70_000, null], [100_000, 7], [101_000, 9],
  ]);
  assert.deepEqual(heightsOf(track, {}), []);
  const long = { t: Array.from({ length: 2000 }, (_, i) => i * 1000), segment: Array(2000).fill(0) };
  const heights = heightsOf(long, { altitudeM: Array(2000).fill(4) });
  assert.equal(heights.length, 500);
  assert.deepEqual(heights[1], [4000, 4]);
});
