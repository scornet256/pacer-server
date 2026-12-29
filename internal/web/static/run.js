import { opener, sealer } from "./keys.js";
import { cleanName, countryName, flag, weatherText } from "./place.js";
import { heightsOf, linesOf } from "./route.js";

const data = JSON.parse(document.getElementById("run-data").textContent);
const color = (name) => getComputedStyle(document.documentElement).getPropertyValue(name).trim();
// a part of one #rrggbb over another
const channels = (hex) => [1, 3, 5].map((i) => parseInt(hex.slice(i, i + 2), 16));
const mix = (over, under, part) => {
  const below = channels(under);
  return `rgb(${channels(over).map((c, i) => Math.round(c * part + below[i] * (1 - part))).join(", ")})`;
};
// how well two colours stand apart, from 1 to 21, as in WCAG
const contrast = (a, b) => {
  const light = [a, b].map((hex) => {
    const [r, g, b] = channels(hex).map((c) => (c / 255 <= 0.04045 ? c / 255 / 12.92 : ((c / 255 + 0.055) / 1.055) ** 2.4));
    return 0.2126 * r + 0.7152 * g + 0.0722 * b + 0.05;
  });
  return Math.max(...light) / Math.min(...light);
};
const isLight = () => getComputedStyle(document.documentElement).colorScheme.includes("light");
const clock = (seconds) => {
  const s = Math.round(seconds);
  const pad = (n) => String(n).padStart(2, "0");
  return s >= 3600 ? `${Math.floor(s / 3600)}:${pad(Math.floor(s / 60) % 60)}:${pad(s % 60)}` : `${Math.floor(s / 60)}:${pad(s % 60)}`;
};

// ---------- what only this browser can open ----------

const opened = async (kind) => {
  try {
    const open = await opener();
    return open && data[kind] ? await open(kind, data.id, data[kind]) : null;
  } catch (e) {
    console.warn(`the ${kind} does not open`, e);
    return null;
  }
};
const [place, route] = await Promise.all([opened("place"), opened("route")]);
const lines = route?.lat ? linesOf(data, route) : [];
data.altitude = route ? heightsOf(data, route) : [];

const plan = document.querySelector(".show-title").textContent;
const showName = () => {
  document.querySelector(".show-title").textContent = place.name || plan;
  document.title = `${place.name || plan} · Pacer`;
  document.querySelector("[data-schedule]")?.toggleAttribute("hidden", !place.name);
};
const rename = document.querySelector("[data-rename]");
if (place) {
  showName();
  const slot = document.querySelector("[data-flag]");
  if (flag(place.country)) {
    slot.textContent = flag(place.country);
    slot.title = countryName(place.country);
    slot.setAttribute("aria-label", slot.title);
    slot.hidden = false;
  }
  if (place.weather) {
    const w = weatherText(place.weather, data.units);
    const line = document.querySelector("[data-weather]");
    for (const name of ["emoji", "words", "temperature", "wind"]) line.querySelector(`[data-${name}]`).textContent = w[name];
    line.querySelector("[data-from]").title = `wind from the ${w.from}`;
    line.querySelector("path").setAttribute("transform", `rotate(${w.arrow} 12 12)`);
    line.hidden = false;
    document.querySelector("[data-weather-by]").hidden = false;
  }
  const form = rename.querySelector("form");
  const input = form.elements.name;
  const said = form.querySelector("[role=alert]");
  input.value = input.defaultValue = place.name ?? "";
  form.addEventListener("submit", async (e) => {
    e.preventDefault();
    said.textContent = "";
    const { name: _, ...rest } = place;
    const name = cleanName(input.value);
    const changed = name ? { name, ...rest } : rest;
    try {
      const seal = await sealer();
      const answer = await fetch(form.action, {
        method: "POST", headers: { "Content-Type": "application/json" },
        body: JSON.stringify({ place: await seal("place", data.id, changed) }),
      });
      if (!answer.ok || answer.redirected) throw new Error(`answered ${answer.status}`);
    } catch (problem) {
      console.warn(problem);
      said.textContent = "That name is not saved.";
      return;
    }
    delete place.name;
    Object.assign(place, changed);
    input.value = input.defaultValue = name;
    showName();
    rename.open = false;
    rename.querySelector("summary").focus();
  });
} else {
  rename.replaceWith(rename.querySelector(".show-title")); // there is nothing to put a name in
}

// ---------- the graphs ----------

const svgNS = "http://www.w3.org/2000/svg";
const make = (name, attributes = {}, text) => {
  const el = document.createElementNS(svgNS, name);
  Object.entries(attributes).forEach(([k, v]) => el.setAttribute(k, v));
  if (text !== undefined) el.textContent = text;
  return el;
};

const { imperial, speed } = data.units;
const unit = imperial ? 1.609344 : 1;
if (speed) data.pace = data.pace.map(([t, v]) => [t, v === null ? null : v / unit]);
else data.pace = data.pace.map(([t, v]) => [t, v === null ? null : v * unit]);
if (imperial) data.altitude = data.altitude.map(([t, v]) => [t, v === null ? null : v / 0.3048]);

const kinds = {
  pace: speed
    ? { format: (v) => v.toFixed(1), steps: [0.5, 1, 2, 5, 10], least: 2 }
    : { flip: true, format: clock, steps: [5, 10, 15, 30, 60, 120, 300], least: 60 },
  cadence: { format: (v) => String(Math.round(v)), steps: [5, 10, 20, 25, 50, 100], least: 20 },
  altitude: { format: (v) => String(Math.round(v)), steps: [1, 2, 5, 10, 20, 50, 100, 200, 500], least: 8, area: true },
};
const nearest = (list, at, time) => {
  let low = 0;
  let high = list.length - 1;
  while (low < high) {
    const middle = (low + high) >> 1;
    if (time(list[middle]) < at) low = middle + 1; else high = middle;
  }
  return low > 0 && at - time(list[low - 1]) < time(list[low]) - at ? low - 1 : low;
};

const charts = [...document.querySelectorAll(".chart")].map((box) => {
  const kind = kinds[box.dataset.series];
  const samples = data[box.dataset.series] ?? [];
  const head = document.createElement("div");
  head.className = "chart-head";
  const title = Object.assign(document.createElement("h3"), { className: "chart-title", textContent: box.dataset.title });
  const readout = Object.assign(document.createElement("span"), { className: "chart-value", textContent: box.dataset.summary ?? "" });
  head.append(title, readout);
  const svg = make("svg", {
    role: "img", tabindex: 0, "aria-label": `${box.dataset.title} over time${box.dataset.summary ? `, on average ${box.dataset.summary}` : ""}`,
  });
  box.append(head, svg);

  const known = samples.filter((s) => s[1] !== null).map((s) => s[1]).sort((a, b) => a - b);
  if (known.length === 0) { box.remove(); return null; }
  // the very slowest and fastest moments would flatten everything else
  let low = known[Math.floor(known.length * 0.01)];
  let high = known[Math.ceil(known.length * 0.99) - 1];
  if (high - low < kind.least) {
    const middle = (high + low) / 2;
    low = middle - kind.least / 2;
    high = middle + kind.least / 2;
  }
  // at round numbers, and never more than four lines
  const step = kind.steps.find((s) => Math.ceil(high / s) - Math.floor(low / s) <= 3) ?? (high - low) / 3;
  low = Math.floor(low / step) * step;
  high = Math.ceil(high / step) * step;

  let height = 150;
  const edge = { left: 44, right: 10, top: 8, bottom: 22 };
  let width = 0;
  let cross;
  let dot;
  const x = (t) => edge.left + (t / data.duration) * (width - edge.left - edge.right);
  const y = (v) => {
    const part = (Math.max(low, Math.min(high, v)) - low) / (high - low);
    return edge.top + (kind.flip ? part : 1 - part) * (height - edge.top - edge.bottom);
  };

  const draw = () => {
    width = box.clientWidth;
    height = Math.max(150, svg.parentElement.clientHeight - head.offsetHeight - 6);
    svg.setAttribute("viewBox", `0 0 ${width} ${height}`);
    svg.replaceChildren();
    const bottom = height - edge.bottom;
    data.bands.forEach(([from, to]) => svg.append(make("rect", {
      class: "band", x: x(from), y: edge.top, width: Math.max(1, x(to) - x(from)), height: bottom - edge.top,
    })));
    for (let v = low; v <= high + step / 100; v += step) {
      svg.append(make("line", { class: "grid", x1: edge.left, x2: width - edge.right, y1: y(v), y2: y(v) }));
      svg.append(make("text", { x: edge.left - 8, y: y(v) + 4, "text-anchor": "end" }, kind.format(v)));
    }
    const minutes = data.duration / 60000;
    const every = [1, 2, 5, 10, 15, 20, 30, 60, 120].find((m) => minutes / m <= width / 80) ?? 240;
    for (let m = 0; m <= minutes; m += every) {
      svg.append(make("text", { x: x(m * 60000), y: height - 4, "text-anchor": m === 0 ? "start" : "middle" }, m === 0 ? "0" : `${m} min`));
    }
    let path = "";
    let area = "";
    let open = null;
    let previous = null;
    const close = () => { if (open !== null) area += `L${x(previous).toFixed(1)} ${bottom}L${x(open).toFixed(1)} ${bottom}Z`; open = null; };
    samples.forEach(([t, v]) => {
      if (v === null) { close(); return; }
      const at = `${x(t).toFixed(1)} ${y(v).toFixed(1)}`;
      path += (open === null ? "M" : "L") + at;
      area += (open === null ? "M" : "L") + at;
      open ??= t;
      previous = t;
    });
    close();
    if (kind.area) svg.append(make("path", { class: "area", d: area }));
    svg.append(make("path", { class: "line", d: path }));
    cross = make("line", { class: "cross", y1: edge.top, y2: bottom, visibility: "hidden" });
    dot = make("circle", { class: "here", r: 5, visibility: "hidden" });
    svg.append(cross, dot);
  };

  const show = (t) => {
    if (t === null) {
      cross.setAttribute("visibility", "hidden");
      dot.setAttribute("visibility", "hidden");
      readout.textContent = box.dataset.summary ?? "";
      return;
    }
    cross.setAttribute("visibility", "visible");
    cross.setAttribute("x1", x(t));
    cross.setAttribute("x2", x(t));
    const [, value] = samples[nearest(samples, t, (s) => s[0])];
    dot.setAttribute("visibility", value === null ? "hidden" : "visible");
    if (value !== null) {
      dot.setAttribute("cx", x(t));
      dot.setAttribute("cy", y(value));
    }
    readout.textContent = `${value === null ? "–" : `${kind.format(value)} ${box.dataset.unit}`} at ${clock(t / 1000)}`;
  };
  const timeAt = (event) => {
    const part = (event.clientX - svg.getBoundingClientRect().left - edge.left) / (width - edge.left - edge.right);
    return Math.max(0, Math.min(1, part)) * data.duration;
  };
  return { box, svg, draw, show, timeAt };
}).filter(Boolean);

charts.forEach((c) => c.draw());

// one moment, shown in every graph and on the map
let moment = null;
let marker;
const showAll = (t) => {
  moment = t;
  charts.forEach((c) => c.show(t));
  if (!marker) return;
  marker.getElement().hidden = t === null;
  if (t !== null) {
    const i = nearest(data.t, t, (v) => v);
    marker.setLngLat([route.lon[i], route.lat[i]]);
  }
};
charts.forEach((c) => {
  c.svg.addEventListener("pointermove", (e) => showAll(c.timeAt(e)));
  c.svg.addEventListener("pointerdown", (e) => showAll(c.timeAt(e)));
  c.svg.addEventListener("pointerleave", () => showAll(null));
  c.svg.addEventListener("blur", () => showAll(null));
  c.svg.addEventListener("keydown", (e) => {
    const direction = { ArrowLeft: -1, ArrowRight: 1 }[e.key];
    if (!direction) return;
    e.preventDefault();
    showAll(Math.max(0, Math.min(data.duration, (moment ?? 0) + direction * 10000)));
  });
});
let known = innerWidth;
addEventListener("resize", () => {
  if (innerWidth === known) return;
  known = innerWidth;
  charts.forEach((c) => c.draw());
});

// ---------- the map ----------

// after the graphs, as the library is large
const holder = document.getElementById("map");
if (holder && !lines.length) {
  holder.replaceWith(Object.assign(document.createElement("p"), {
    textContent: data.route ? "This browser cannot open the route." : "Your phone has not encrypted this route yet.",
  }));
  document.querySelector("[data-map-help]").remove();
} else if (holder) {
  const { AttributionControl, LngLatBounds, Map: MapView, Marker, NavigationControl } =
    await import("./maplibre/maplibre-gl.mjs");
  const style = () => `https://tiles.openfreemap.org/styles/${isLight() ? "positron" : "dark"}`;
  const bounds = new LngLatBounds();
  lines.forEach((l) => l.coords.forEach((c) => bounds.extend(c)));
  const map = new MapView({
    container: holder, style: style(), bounds, fitBoundsOptions: { padding: { top: 64, right: 44, bottom: 44, left: 44 } }, attributionControl: false,
    cooperativeGestures: matchMedia("(pointer: coarse)").matches,
  });
  map.addControl(new NavigationControl({ showCompass: false }), "top-right");
  map.addControl(new AttributionControl({ compact: true }), "bottom-right");
  // the map in the colours of the palette, instead of its own black or grey
  const tint = () => {
    const paint = { background: "--mantle", building: "--base", text: "--overlay2" };
    // the greys of some palettes are too close together to tell water from land
    const grey = color("--surface0");
    const water = contrast(grey, color("--mantle")) >= 1.3 ? grey : mix(color("--text"), color("--mantle"), 0.2);
    map.getStyle().layers.forEach(({ id, type, "source-layer": from }) => {
      if (type === "background") map.setPaintProperty(id, "background-color", color(paint.background));
      else if (type === "fill" && from === "water") map.setPaintProperty(id, "fill-color", water);
      else if (type === "fill") {
        map.setPaintProperty(id, "fill-color", color(from === "building" ? paint.building : "--green"));
        map.setPaintProperty(id, "fill-opacity", from === "building" ? 0.6 : 0.05);
      } else if (type === "line") {
        map.setPaintProperty(id, "line-color", from === "waterway" ? water : color(id.includes("casing") ? paint.background : "--surface1"));
        map.setPaintProperty(id, "line-opacity", 0.7);
      } else if (type === "symbol") {
        map.setPaintProperty(id, "text-color", color(paint.text));
        map.setPaintProperty(id, "text-halo-color", color(paint.background));
      }
    });
  };
  const addRoute = () => {
    if (map.getSource("route")) return;
    map.addSource("route", {
      type: "geojson",
      data: {
        type: "FeatureCollection",
        features: lines.map((l) => ({
          type: "Feature", properties: { walk: l.type !== "RUN" }, geometry: { type: "LineString", coordinates: l.coords },
        })),
      },
    });
    const line = (id, paint) => map.addLayer({
      id, type: "line", source: "route", layout: { "line-cap": "round", "line-join": "round" }, paint,
    });
    line("route-edge", { "line-color": color("--base"), "line-width": 8 });
    line("route", { "line-color": ["case", ["get", "walk"], color("--peach"), color("--blue")], "line-width": 4 });
  };
  holder.querySelector(".maplibregl-ctrl-attrib")?.removeAttribute("open");
  holder.querySelector(".maplibregl-ctrl-attrib")?.classList.remove("maplibregl-compact-show");
  map.on("style.load", () => { tint(); addRoute(); holder.classList.add("is-ready"); });
  const pin = (name, at) => {
    const el = document.createElement("div");
    el.className = `pin ${name}`;
    return new Marker({ element: el }).setLngLat(at).addTo(map);
  };
  const last = data.t.length - 1;
  pin("is-end", [route.lon[last], route.lat[last]]);
  pin("is-start", [route.lon[0], route.lat[0]]);
  marker = pin("is-here", [route.lon[0], route.lat[0]]);
  document.addEventListener("palette", () => map.setStyle(style()));
  showAll(moment);
}
