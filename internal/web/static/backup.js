// Backup files, as the app makes them too: readable, so they are only opened and made on this side.
import { join } from "./parts.js";

const exportSchema = "pacer.export/v1";
const runSchema = "pacer.run/v1";

const failed = (reason) => Object.assign(new Error(reason), { reason });

// Fails with "broken" or "other" as the reason. A file with a single run is fine too.
export const read = async (file) => {
  let bytes = new Uint8Array(await file.arrayBuffer());
  if (bytes[0] === 0x1f && bytes[1] === 0x8b) {
    try {
      const plain = new Blob([bytes]).stream().pipeThrough(new DecompressionStream("gzip"));
      bytes = new Uint8Array(await new Response(plain).arrayBuffer());
    } catch (e) {
      throw failed("broken");
    }
  }
  let all;
  try {
    all = JSON.parse(new TextDecoder().decode(bytes));
  } catch (e) {
    throw failed("other");
  }
  if (all?.schema === runSchema) return { runs: [all] };
  if (all?.schema !== exportSchema) throw failed("other");
  return { runs: Array.isArray(all.runs) ? all.runs : [], units: all.units };
};

const within = (list, length, most) =>
  Array.isArray(list) && list.length === length && list.every((v) => Number.isFinite(v) && Math.abs(v) <= most);

// Whether a run can be split. The server checks the open part.
export const isRun = (run) => {
  const track = run?.track;
  if (run?.schema !== runSchema || typeof run.id !== "string" || !Array.isArray(track?.t)) return false;
  const size = track.t.length;
  return within(track.lat, size, 90) && within(track.lon, size, 180) &&
    [track.accuracyM, track.altitudeM].every((column) => column === undefined || column === null || (Array.isArray(column) && column.length === size));
};

// A run from the server as it was. One without boxes was never sealed.
export const whole = async (run, open) => {
  if (run.schema !== "pacer.sealed/v1") return run;
  if (!run.place) return run.open;
  if (!open) throw failed("key");
  const { id } = run.open;
  const [place, route] = await Promise.all([open("place", id, run.place), open("route", id, run.route)]);
  return join({ open: run.open, place, route });
};

// Everything the server has, as a file that the app can read.
export const wholeExport = async (all, open) => {
  const runs = [];
  for (const run of all.runs) runs.push(await whole(run, open));
  const { runs: _, ...head } = all;
  return `${JSON.stringify(head).slice(0, -1)},"runs":[${runs.map((r) => JSON.stringify(r)).join(",\n")}]}\n`;
};
