// A run document in three parts: an open one, that the server may read, and two to seal with what tells a place. The
// app has the same in RunParts.kt; run-parts.json keeps the two in step.

const tenths = (v) => Math.floor(v * 10 + 0.5) / 10;

const metres = (lat1, lon1, lat2, lon2) => {
  const rad = Math.PI / 180;
  const h = Math.sin((lat2 - lat1) * rad / 2) ** 2 +
    Math.cos(lat1 * rad) * Math.cos(lat2 * rad) * Math.sin((lon2 - lon1) * rad / 2) ** 2;
  return 2 * 6371000 * Math.asin(Math.min(1, Math.sqrt(h)));
};

// How far it was at every point, as the server cannot work that out without the positions.
const distances = ({ lat, lon }) => {
  let sum = 0;
  return lat.map((_, i) => tenths(i ? sum += metres(lat[i - 1], lon[i - 1], lat[i], lon[i]) : 0));
};

// The shape of the route as an SVG path in a box of 1000 by 1000, for lists.
const outline = ({ lat, lon }) => {
  if (lat.length < 2) return undefined;
  const ends = (values) => values.reduce(([a, b], v) => [Math.min(a, v), Math.max(b, v)], [Infinity, -Infinity]);
  const [south, north] = ends(lat);
  const [west, east] = ends(lon);
  const squeeze = Math.cos((south + north) / 2 * Math.PI / 180);
  const width = (east - west) * squeeze;
  const height = north - south;
  const size = Math.max(width, height);
  if (size === 0) return undefined;
  const scale = 880 / size;
  const step = Math.max(1, Math.floor(lat.length / 150));
  let path = "";
  for (let i = 0; i < lat.length; i += step) {
    const x = Math.floor(500 + ((lon[i] - west) * squeeze - width / 2) * scale + 0.5);
    const y = Math.floor(500 - (lat[i] - south - height / 2) * scale + 0.5);
    path += `${i ? "L" : "M"}${x} ${y}`;
  }
  return path;
};

// Without the fields that have no value.
const some = (fields) => Object.fromEntries(Object.entries(fields).filter(([, v]) => v !== undefined && v !== null));

export const split = (run, country) => {
  const { name, weather, track, ...open } = run;
  const { lat, lon, accuracyM, altitudeM, ...columns } = track;
  return {
    open: { ...open, schema: "pacer.run/v2", track: { ...columns, distanceM: distances(track) } },
    place: some({ name, country, weather, outline: outline(track) }),
    route: some({ lat, lon, accuracyM, altitudeM }),
  };
};

// The document as it was, as in a backup file.
export const join = ({ open, place, route }) => {
  const { distanceM: _, ...columns } = open.track;
  const { name, weather } = place;
  return { ...open, schema: "pacer.run/v1", ...some({ name, weather }), track: { ...columns, ...route } };
};
