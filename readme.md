# pacer-server

Keeps a copy of the runs of [Pacer](https://git.simoncor.net/simon/pacer) and shows them on a website. One small
program with one SQLite file; no accounts, no passwords.

## Running it

```sh
docker run -d --name pacer -p 8080:8080 -v pacer-data:/data \
  -e PACER_URL=https://pacer.example.com cr.simoncor.net/pacer-server:<version>
docker logs pacer
```

| variable       | what                                     | default                 |
|----------------|------------------------------------------|-------------------------|
| `PACER_URL`    | address that browsers and phones use     | `http://localhost:8080` |
| `PACER_LISTEN` | address to listen on                     | `:8080`                 |
| `PACER_DATA`   | folder of the database                   | `/data`                 |
| `TZ`           | time zone for dates                      | `Europe/Amsterdam`      |

Put a proxy that does HTTPS in front of it. A mounted folder has to be writable for user 1000.

## Pairing and logging in

1. The log of a new server has a one-time setup code. Enter it at `/setup`.
2. The site shows a QR code. Scan it in Pacer, then type the 6 digits that appear on the site into the app.
3. From then on, log in anywhere by scanning the QR code on the login page with that phone.

Lost the phone? `docker exec pacer /pacer-server setup-code` gives a new code. Phones and browsers are listed under
*devices*, where each can be removed.

## API

The app sends `Authorization: Bearer <key>`, with the key it got when pairing. Runs are `pacer.run/v1` documents,
described in `docs/sync.md` of the app, and come back exactly as they were sent.

| request                      | what                                                             |
|------------------------------|------------------------------------------------------------------|
| `POST /api/v1/link/scan`     | `{token}` from the QR code gives `{ticket, kind, browser, server}` |
| `POST /api/v1/link/confirm`  | `{ticket, code, name}` gives `{key}` when pairing                |
| `GET /api/v1/status`         | whether the key still works                                      |
| `GET /api/v1/runs`           | id, start and distance of every run                              |
| `GET /api/v1/runs/{id}`      | one run                                                          |
| `PUT /api/v1/runs/{id}`      | store a run, may be gzipped; `410` when it was deleted on the site |
| `GET`, `PUT /api/v1/schedules` | the interval schedules, a JSON list                            |
| `DELETE /api/v1/device`      | unpair this phone                                                |

## Working on it

```sh
go run . import pacer-export.json   # an export from the app
go run .                            # http://localhost:8080
go test ./... && golangci-lint run
```

The look comes from [simoncor.net](https://simoncor.net). Bundled: MapLibre GL JS (BSD-3-Clause), Maven Pro and
JetBrains Mono (OFL). Map tiles come from [OpenFreeMap](https://openfreemap.org), so a browser that opens a run asks
them for the map around it.
