# pacer-server

Keeps a copy of the runs of [Pacer](https://git.simoncor.net/simon/pacer) and shows them on a website. One small
program with one SQLite file; no accounts, no passwords.

## Running it

Download a [release](https://git.simoncor.net/golang/pacer-server/releases) for Linux, unpack it and start it. The
program needs nothing else on the system.

```sh
PACER_URL=https://pacer.example.com ./pacer-server
```

| variable        | what                                 | default                 |
| --------------- | ------------------------------------ | ----------------------- |
| `PACER_URL`     | address that browsers and phones use | `http://localhost:8080` |
| `PACER_LISTEN`  | address to listen on                 | `:8080`                 |
| `PACER_DATA`    | folder of the database               | `./data`                |
| `PACER_WEATHER` | `off` stops looking up the weather   | on                      |
| `TZ`            | time zone for dates                  | `Europe/Amsterdam`      |

Put a proxy that does HTTPS in front of it.

## Pairing and logging in

1. The log of a new server has a one-time setup code. Enter it at `/setup`.
2. The site shows a QR code. Scan it in Pacer, then type the 6 digits that appear on the site into the app.
3. From then on, log in anywhere by scanning the QR code on the login page with that phone.

Lost the phone? `pacer-server setup-code` gives a new code; run it as the user of the
server, with the same `PACER_DATA`. Phones and browsers are listed in
*settings*, where each can be removed.

## Files

*Settings* exports all runs, and the chosen units, to one file and imports such a file, from here or from the app.
That also works without a phone, after logging in with a setup code; the page for that code takes a backup along at
once.

## API

The app sends `Authorization: Bearer <key>`, with the key it got when pairing. Runs are `pacer.run/v1` documents,
described in `docs/sync.md` of the app, and come back exactly as they were sent.

| request                        | what                                                               |
| ------------------------------ | ------------------------------------------------------------------ |
| `POST /api/v1/link/scan`       | `{token}` from the QR code gives `{ticket, kind, browser, server}` |
| `POST /api/v1/link/confirm`    | `{ticket, code, name}` gives `{key}` when pairing                  |
| `GET /api/v1/status`           | whether the key still works                                        |
| `GET /api/v1/runs`             | id, start and distance of every run                                |
| `GET /api/v1/runs/{id}`        | one run                                                            |
| `PUT /api/v1/runs/{id}`        | store a run, may be gzipped; `410` when it was deleted on the site |
| `GET`, `PUT /api/v1/schedules` | the interval schedules, a JSON list                                |
| `DELETE /api/v1/device`        | unpair this phone                                                  |

## Working on it

```sh
go run . import pacer-export.json   # an export from the app
go run .                            # http://localhost:8080
go test ./... && golangci-lint run
```

The look comes from [simoncor.net](https://simoncor.net). Bundled: MapLibre GL JS (BSD-3-Clause), Maven Pro and
JetBrains Mono (OFL). Map tiles come from [OpenFreeMap](https://openfreemap.org), so a browser that opens a run asks
them for the map around it. The weather of a run comes from [Open-Meteo](https://open-meteo.com) (CC BY 4.0); the
server asks for it once per run, with the date and the place rounded to some 10 km.
