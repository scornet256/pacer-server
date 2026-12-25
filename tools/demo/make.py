#!/usr/bin/env python3
"""Makes the demo runs that the website and the app both show: a year of running, all of it made up.

usage: make.py [output]   (internal/demo/runs.json.gz)

The routes are in routes.json: public roads and paths from OpenStreetMap, with the height along them. Every run belongs
to a day of an ISO week, so that the site and the app can move it to the last time that day came around. The weather is
what it really was there in YEAR; it is looked up at Open-Meteo once and kept in weather.json.
"""

import datetime as dt
import gzip
import hashlib
import json
import math
import pathlib
import random
import sys
import time
import urllib.request
from zoneinfo import ZoneInfo

HERE = pathlib.Path(__file__).parent
YEAR = 2026
STEP = 5  # seconds between two points
AMS = "Europe/Amsterdam"

# week, weekday (1 is Monday), time there, time zone, route, km (0: the whole route), pace in s/km, name
RUNS = [
    (1, 4, "11:00", AMS, "vondelpark", 5.0, 405, None),
    (1, 7, "10:15", AMS, "westerpark", 6.2, 402, None),
    (2, 3, "18:40", AMS, "vondelpark", (7, 210, 90), 360, None),
    (2, 7, "10:30", AMS, "sloterplas", 8.1, 404, None),
    (3, 7, "07:40", "Asia/Kolkata", "mumbai", 5.9, 408, "Mumbai Marathon, Dream Run"),
    (4, 3, "18:50", AMS, "vondelpark", 5.4, 398, None),
    (4, 7, "09:10", "Africa/Casablanca", "marrakech", 0, 401, "Marrakech"),
    (5, 4, "07:05", "Asia/Singapore", "singapore", 5.0, 410, "Singapore, Marina Bay"),
    (6, 2, "18:35", AMS, "vondelpark", (6, 240, 90), 355, None),
    (6, 6, "09:00", AMS, "amsterdamse-bos", 5.0, 372, "Amsterdamse Bos parkrun"),
    # weeks 7 and 8: winter holiday
    (9, 7, "08:20", "Asia/Tokyo", "tokyo", 0, 408, "Tokyo, around the Imperial Palace"),
    (10, 3, "07:15", "Asia/Seoul", "seoul", 5.0, 403, "Seoul, along the Han river"),
    (10, 7, "07:30", "Asia/Shanghai", "shanghai", 0, 402, "Shanghai, the Bund"),
    (11, 3, "18:45", AMS, "westerpark", (7, 210, 90), 354, None),
    (11, 7, "10:00", AMS, "amstel", 11.2, 398, None),
    (12, 7, "09:30", "Europe/Madrid", "barcelona", 7.2, 396, "Barcelona, along the beach"),
    (13, 2, "19:00", AMS, "vondelpark", (6, 240, 90), 351, None),
    (13, 6, "09:00", AMS, "amsterdamse-bos", 5.0, 368, "Amsterdamse Bos parkrun"),
    (14, 7, "09:45", "Europe/Paris", "paris", 0, 396, "Paris, along the Seine"),
    (15, 3, "19:10", AMS, "vondelpark", 7.3, 391, None),
    (15, 7, "10:20", AMS, "sloterplas", 12.6, 395, None),
    (16, 1, "13:30", "America/New_York", "boston", 0, 385, "Boston Marathon, last 4 miles"),
    (17, 7, "12:30", "Europe/London", "london-finish", 0, 382, "London Marathon, last 6 km"),
    (18, 3, "19:20", AMS, "westerpark", (8, 180, 60), 346, None),
    (18, 7, "10:00", AMS, "zandvoort", 0, 392, "Zandvoort, over the boulevard"),
    (19, 7, "08:30", "Europe/Istanbul", "istanbul", 0, 390, "Istanbul, along the Sea of Marmara"),
    (20, 7, "08:00", "America/Los_Angeles", "bay-to-breakers", 12.0, 369, "Bay to Breakers, San Francisco"),
    (21, 3, "07:30", "America/Los_Angeles", "san-francisco", 0, 398, "San Francisco, Golden Gate Bridge"),
    (22, 3, "19:30", AMS, "vondelpark", 5.0, 384, None),
    (22, 7, "08:00", "Europe/Athens", "athens", 0, 380, "Athens, to the Olympic stadium"),
    (23, 7, "09:30", "Europe/Copenhagen", "copenhagen", 0, 386, "Copenhagen, around the lakes"),
    (24, 7, "09:00", "Europe/Lisbon", "lisbon", 0, 388, "Lisbon, along the Tagus"),
    (25, 2, "19:45", AMS, "vondelpark", (6, 240, 90), 343, None),
    (25, 6, "09:00", AMS, "amsterdamse-bos", 5.0, 362, "Amsterdamse Bos parkrun"),
    (26, 3, "23:10", "Atlantic/Reykjavik", "reykjavik", 0, 388, "Reykjavík, midnight sun"),
    (27, 7, "09:15", AMS, "amstel", 11.2, 389, None),
    # weeks 28 to 30: summer holiday
    (31, 3, "19:30", AMS, "vondelpark", 5.1, 394, None),
    (31, 7, "09:00", AMS, "sloterplas", 9.4, 392, None),
    (32, 7, "09:05", "Australia/Sydney", "city2surf", 14.0, 360, "City2Surf, Sydney"),
    (33, 3, "07:20", "Pacific/Auckland", "auckland", 0, 390, "Auckland, Tamaki Drive"),
    (34, 3, "19:15", AMS, "westerpark", (7, 210, 90), 342, None),
    (34, 7, "09:30", AMS, "waterland", 0, 397, None),
    (35, 4, "07:45", "America/Vancouver", "vancouver", 0, 387, "Vancouver, Stanley Park"),
    (36, 3, "19:10", AMS, "vondelpark", 7.0, 382, None),
    (36, 7, "09:00", AMS, "amsterdamse-bos", 25.0, 400, None),
    (37, 2, "18:55", AMS, "vondelpark", (8, 180, 60), 338, None),
    (37, 6, "09:00", AMS, "amsterdamse-bos", 5.0, 356, "Amsterdamse Bos parkrun"),
    (38, 7, "12:10", AMS, "dam-tot-dam", 16.1, 354, "Dam tot Damloop"),
    (39, 7, "12:45", "Europe/Berlin", "berlin-finish", 0, 379, "Berlin Marathon, last 9 km"),
    (40, 3, "18:50", AMS, "westerpark", 6.0, 380, None),
    (40, 7, "09:00", AMS, "gein", 0, 402, None),
    (41, 4, "07:00", "America/Mexico_City", "mexico-city", 0, 412, "Mexico City, Chapultepec"),
    (42, 7, "13:20", AMS, "amsterdam-half", 21.1, 358, "Amsterdam Half Marathon"),
    (43, 3, "18:45", AMS, "vondelpark", 7.6, 384, None),
    (44, 5, "08:00", "America/New_York", "central-park", 5.0, 390, "New York, a lap before the big day"),
    (44, 7, "10:20", "America/New_York", "ny-marathon", 42.2, 383, "New York City Marathon"),
    # week 45: sore legs
    (46, 3, "18:30", AMS, "vondelpark", 5.0, 392, None),
    (46, 7, "13:00", AMS, "zevenheuvelen", 15.0, 350, "Zevenheuvelenloop, Nijmegen"),
    (47, 4, "07:30", "Africa/Johannesburg", "cape-town", 0, 386, "Cape Town, Sea Point"),
    (48, 7, "08:00", "Africa/Nairobi", "nairobi", 0, 404, "Nairobi, Karura Forest"),
    (49, 3, "07:00", "America/Sao_Paulo", "rio", 0, 396, "Rio de Janeiro, to Leblon"),
    (49, 6, "08:30", "America/Argentina/Buenos_Aires", "buenos-aires", 0, 392, "Buenos Aires, Palermo"),
    (50, 7, "07:00", "Pacific/Honolulu", "honolulu", 0, 398, "Honolulu, around Diamond Head"),
    (51, 4, "18:40", AMS, "westerpark", (6, 240, 90), 348, None),
    (51, 7, "10:30", AMS, "sloterplas", 6.4, 393, None),
    (52, 3, "10:45", AMS, "vondelpark", 5.0, 390, None),
]

# Bridges, which the height of the ground knows nothing of: from km, to km, metres above the water in the middle.
BRIDGES = {
    "ny-marathon": [(0.1, 2.35, 65), (23.6, 25.67, 40)],
    "san-francisco": [(3.1, 5.2, 68), (6.45, 8.5, 68)],
}


def metres(a, b):
    rad = math.pi / 180
    h = math.sin((b[0] - a[0]) * rad / 2) ** 2
    h += math.cos(a[0] * rad) * math.cos(b[0] * rad) * math.sin((b[1] - a[1]) * rad / 2) ** 2
    return 12742000 * math.asin(math.sqrt(h))


class Route:
    def __init__(self, name, data):
        self.line, self.step = [p for i, p in enumerate(data["line"]) if not i or p != data["line"][i - 1]], data["step"]
        self.at = [0.0]
        for a, b in zip(self.line, self.line[1:]):
            self.at.append(self.at[-1] + metres(a, b))
        self.length = self.at[-1]
        self.loop = metres(self.line[0], self.line[-1]) < 80
        # The heights are of a coarse grid that includes buildings, so only the long waves are worth anything.
        rough, reach = data["ele"], max(1, round(350 / self.step))
        smooth = rough
        for _ in range(2):
            smooth = [sum(part) / len(part) for i in range(len(rough))
                      for part in [smooth[max(0, i - reach):i + reach + 1]]]
        self.ele = smooth
        self.bridges = BRIDGES.get(name, [])

    def height(self, d):
        d = d % self.length if self.loop else min(d, self.length)
        i, f = divmod(d / self.step, 1)
        a, b = (self.ele[min(int(i) + k, len(self.ele) - 1)] for k in (0, 1))
        h = a + (b - a) * f
        for start, end, top in self.bridges:
            f = (d / 1000 - start) / (end - start)
            if 0 < f < 1:
                h += (top - h) * math.sin(math.pi * f) ** 1.5
        return h

    def position(self, d):
        """Where that is, and which way is right of the way there (in metres north and east)."""
        d = d % self.length if self.loop else min(d, self.length)
        lo, hi = 0, len(self.at) - 2
        while lo < hi:
            mid = (lo + hi + 1) // 2
            lo, hi = (mid, hi) if self.at[mid] <= d else (lo, mid - 1)
        a, b, span = self.line[lo], self.line[lo + 1], self.at[lo + 1] - self.at[lo]
        f = (d - self.at[lo]) / span
        north, east = b[0] - a[0], (b[1] - a[1]) * math.cos(a[0] * math.pi / 180)
        size = math.hypot(north, east) or 1
        return a[0] + (b[0] - a[0]) * f, a[1] + (b[1] - a[1]) * f, -east / size, north / size


def blocks(rng, km, pace, plan):
    """The parts of a run: (kind, seconds)."""
    if plan:
        repeats, run, walk = plan
        return [part for i in range(repeats) for part in [("RUN", run), ("WALK", walk)]][:-1]
    total = round(km * pace / STEP) * STEP
    if km > 40:  # walks at the drink stations, more of them when it gets hard
        stops = [(km_at, "WALK", rng.choice((25, 30, 40, 45))) for km_at in (8, 13, 18, 23, 27, 30.5, 33, 35.5, 38, 40)]
    elif km > 13:
        stops = [(km * f, "WALK", rng.choice((20, 25, 30))) for f in (0.36, 0.7)]
    else:  # a crossing, a shoelace, a photo
        stops = [(km * rng.uniform(0.25, 0.8), rng.choice(("STAND", "STAND", "WALK")), rng.choice((20, 25, 35, 50)))
                 for _ in range(rng.choice((0, 0, 1, 1, 2)))]
    parts, done = [], 0
    for at, kind, seconds in sorted(stops):
        until = round(total * at / km / STEP) * STEP
        if until - done >= 180:
            parts += [("RUN", until - done), (kind, seconds)]
            done = until
    return parts + [("RUN", total - done)]


def make(run, routes):
    week, day, clock, zone, name, km, pace, title = run
    rng = random.Random(f"{week}-{day}")
    route = routes[name]
    plan, km = (km, 0) if isinstance(km, tuple) else (None, km or route.length / 1000)
    parts = blocks(rng, km, pace, plan)
    running = sum(s for kind, s in parts if kind == "RUN")
    total = sum(s for _, s in parts)
    goal = running / pace * 1000 if plan else km * 1000 - sum(1.5 * s for kind, s in parts if kind == "WALK")
    if km > 40:
        goal = 42200 - sum(1.5 * s for kind, s in parts if kind == "WALK")
    whole = goal + sum(1.5 * s for kind, s in parts if kind == "WALK")
    if not route.loop and whole > route.length * 1.04:
        sys.exit(f"{name} is too short for {whole:.0f} m")
    # A race is always a bit longer than the line on the map: nobody keeps to it.
    extra = 1 if route.loop else max(1, whole / route.length)
    weave, wave = 2 * math.sqrt(extra - 1), 90
    a, b, c = (rng.uniform(0, 6.28) for _ in range(3))
    fade = 0.17 if km > 40 else 0.05 if km > 13 else 0.02
    noise, wobble = 0.0, []
    for _ in range(total):
        noise = noise * 0.97 + rng.gauss(0, 0.008)
        wobble.append(noise)

    def walk_through(scale, points):
        d, t, ran, segments = 0.0, 0, 0.0, []
        for index, (kind, seconds) in enumerate(parts):
            start, from_d = t, d
            for s in range(seconds):
                if points is not None and t % STEP == 0:
                    points.append((t, d, index, kind))
                f = t / total
                if kind == "RUN":
                    slope = (route.height(d / extra + 25) - route.height(d / extra)) / 25
                    v = 1 + 0.025 * math.sin(t / 95 + a) + 0.015 * math.sin(t / 31 + b) + wobble[t]
                    v *= 1 - max(-0.12, min(0.2, 2.2 * slope))
                    v *= 1 + fade / 2 - fade * max(0.0, f - 0.45) / 0.55 * (1.4 if km > 40 else 1)
                    v *= min(1, 0.8 + 0.02 * s) * scale
                    ran += v
                elif kind == "WALK":
                    v = 1.5 + 0.06 * math.sin(t / 7 + c)
                else:
                    v = 0
                d += v
                t += 1
            segments.append((kind, start, t, d - from_d))
        if points is not None:
            points.append((t, d, len(parts) - 1, parts[-1][0]))
        return ran, segments

    scale = goal / running
    for _ in range(6):
        ran, _ = walk_through(scale, None)
        scale *= goal / ran
    raw = []
    _, segments = walk_through(scale, raw)

    monday = dt.date.fromisocalendar(YEAR, week, day)
    hour, minute = map(int, clock.split(":"))
    # The clock there, but in the time zone of the site: nobody wants to see a race that starts at 1:05 at night.
    start = dt.datetime(monday.year, monday.month, monday.day, hour, minute, rng.randrange(60), tzinfo=ZoneInfo(AMS))
    really = start.replace(tzinfo=ZoneInfo(zone)).astimezone(dt.timezone.utc)
    start = start.astimezone(dt.timezone.utc)

    def iso(seconds):
        return (start + dt.timedelta(seconds=seconds)).strftime("%Y-%m-%dT%H:%M:%SZ")

    track = {k: [] for k in ("t", "lat", "lon", "accuracyM", "speedMps", "segment", "altitudeM", "cadenceSpm")}
    north = east = drift = 0.0
    for i, (t, d, index, kind) in enumerate(raw):
        near = raw[i + 1] if i + 1 < len(raw) else None
        speed = (near[1] - d) / (near[0] - t) if near else track["speedMps"][-1]
        north, east = (max(-2.5, min(2.5, x * 0.97 + rng.gauss(0, 0.35))) for x in (north, east))
        drift = drift * 0.98 + rng.gauss(0, 0.05)
        lat, lon, right_n, right_e = route.position(d / extra)
        side = weave * wave / 6.283 * math.sin(6.283 * d / extra / wave)
        lat += (north + right_n * side) / 111195
        lon += (east + right_e * side) / 111195 / math.cos(lat * math.pi / 180)
        cadence = {"RUN": 146 + 8 * speed, "WALK": 104 + 4 * speed, "STAND": 0}[kind]
        track["t"].append(t * 1000)
        track["lat"].append(round(lat, 6))
        track["lon"].append(round(lon, 6))
        track["accuracyM"].append(round(rng.uniform(3.4, 6.5) * 2) / 2)
        track["speedMps"].append(round(speed, 2))
        track["segment"].append(index)
        track["altitudeM"].append(round(route.height(d / extra) + drift, 1))
        track["cadenceSpm"].append(round(cadence + rng.gauss(0, 1.5)) if cadence else 0)

    sums = {kind: sum(x[3] for x in segments if x[0] == kind) for kind in ("RUN", "WALK")}
    off = [] if plan else [x for x in segments if x[0] != "RUN"]
    code = hashlib.md5(f"pacer-demo-{week}-{day}".encode()).hexdigest()
    doc = {
        "schema": "pacer.run/v1",
        "id": f"{code[:8]}-{YEAR}-4{code[13:16]}-a{code[17:20]}-{code[20:]}",
        "startTime": iso(0), "endTime": iso(total),
        "name": title, "demo": True, "schedule": None, "plan": None, "barometer": True, "weather": None,
        "summary": {
            "distanceM": round(sums["RUN"] + sums["WALK"], 1), "runDistanceM": round(sums["RUN"], 1),
            "walkDistanceM": round(sums["WALK"], 1), "durationS": total, "movingS": running,
            "breakS": sum(x[2] - x[1] for x in off), "breaks": len(off),
        },
        "segments": [
            {"index": i, "type": kind, "startTime": iso(s), "endTime": iso(e), "distanceM": round(m, 1), "auto": True}
            for i, (kind, s, e, m) in enumerate(segments)
        ],
        "track": track,
    }
    if plan:
        repeats, run_s, walk_s = plan
        doc["schedule"] = f"{repeats} × {run_s // 60}:{run_s % 60:02} / {walk_s // 60}:{walk_s % 60:02}"
        doc["plan"] = {"id": f"demo-{repeats}x{run_s}", "repeats": repeats, "runSeconds": run_s, "walkSeconds": walk_s,
                       "warmupSeconds": 0, "cooldownSeconds": 0}
    return {k: v for k, v in doc.items() if v is not None}, really


def weather(doc, start, known):
    middle = start + dt.timedelta(seconds=doc["summary"]["durationS"] / 2)
    middle = (middle + dt.timedelta(minutes=30)).replace(minute=0, second=0)
    where = f"latitude={doc['track']['lat'][0]:.1f}&longitude={doc['track']['lon'][0]:.1f}"
    key = f"{where}&start_date={middle:%Y-%m-%d}&end_date={middle:%Y-%m-%d}"
    if f"{key} {middle:%H}" not in known:
        url = ("https://historical-forecast-api.open-meteo.com/v1/forecast?" + key + "&timezone=GMT&hourly="
               "temperature_2m,weather_code,wind_speed_10m,wind_direction_10m,is_day")
        with urllib.request.urlopen(url, timeout=30) as answer:
            hourly = json.load(answer)["hourly"]
        known[f"{key} {middle:%H}"] = [hourly[k][middle.hour] for k in (
            "weather_code", "temperature_2m", "wind_speed_10m", "wind_direction_10m", "is_day")]
        time.sleep(0.4)
    code, temp, wind, origin, day = known[f"{key} {middle:%H}"]
    return {"code": code, "tempC": temp, "windKmh": wind, "windFrom": origin, "day": bool(day)}


def main():
    target = pathlib.Path(sys.argv[1] if len(sys.argv) > 1 else HERE / "../../internal/demo/runs.json.gz")
    routes = {name: Route(name, data) for name, data in json.loads((HERE / "routes.json").read_text()).items()}
    kept = HERE / "weather.json"
    known = json.loads(kept.read_text()) if kept.exists() else {}
    runs = []
    try:
        for run in RUNS:
            doc, start = make(run, routes)
            doc["weather"] = weather(doc, start, known)
            runs.append(doc)
            s = doc["summary"]
            print(f"w{run[0]:<2} {doc['startTime'][:10]} {s['distanceM'] / 1000:5.2f} km {s['durationS'] // 60:3} min "
                  f"{s['breaks']} breaks {doc['weather']['tempC']:5.1f}° {run[4]:16} {run[7] or doc.get('schedule', '')}")
    finally:
        kept.write_text(json.dumps(known, indent=0, sort_keys=True) + "\n")
    file = {"schema": "pacer.export/v1", "exportedAt": f"{YEAR}-12-25T00:00:00Z", "year": YEAR,
            "routes": "© OpenStreetMap contributors, ODbL", "runs": runs}
    raw = json.dumps(file, ensure_ascii=False, separators=(",", ":")).encode()
    target.write_bytes(gzip.compress(raw, 9, mtime=0))
    print(len(runs), "runs,", round(sum(r["summary"]["distanceM"] for r in runs) / 1000), "km,",
          target.stat().st_size // 1024, "kB")


if __name__ == "__main__":
    main()
