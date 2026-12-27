// What the page of a run shows of its route. The server cannot make this, as the positions are sealed.

// The route in parts of one kind. Each starts where the one before it ended, so the route stays connected.
export const linesOf = ({ segment, kinds }, { lat, lon }) => {
  const lines = [];
  lat.forEach((_, i) => {
    if (i === 0 || segment[i] !== segment[i - 1]) {
      lines.push({ type: kinds[segment[i]], coords: i ? [[lon[i - 1], lat[i - 1]]] : [] });
    }
    lines.at(-1).coords.push([lon[i], lat[i]]);
  });
  return lines;
};

const windowMs = 30_000;
const gapMs = 30_000;

// A moving average within one segment, as [time, value]; where nothing was recorded a sample without a value marks the
// gap. The server does the same for the pace, in calc.go.
const smoothed = ({ t, segment }, values) => {
  const out = [];
  let first = 0; // of the window
  const known = [];
  let sum = 0;
  let last = -1;
  values.forEach((value, i) => {
    if (value === null) return;
    known.push(i);
    sum += value;
    while (t[i] - t[known[first]] > windowMs || segment[known[first]] !== segment[i]) sum -= values[known[first++]];
    if (last >= 0 && (t[i] - t[last] > gapMs || segment[i] - segment[last] > 1)) out.push([Math.floor((t[last] + t[i]) / 2), null]);
    out.push([t[i], sum / (known.length - first)]);
    last = i;
  });
  return out;
};

// Keeps a graph light; a gap anywhere in a step stays a gap.
const fewer = (samples, most) => {
  if (samples.length <= most) return samples;
  return Array.from({ length: most }, (_, i) => {
    const part = samples.slice(Math.floor(i * samples.length / most), Math.floor((i + 1) * samples.length / most));
    return part.find((s) => s[1] === null) ?? part[0];
  });
};

// Metres above sea level.
export const heightsOf = (track, { altitudeM }) => (altitudeM ? fewer(smoothed(track, altitudeM), 500) : []);
