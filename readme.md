# pacer-server

Keeps a copy of the runs of [Pacer](https://git.simoncor.net/simon/pacer) and shows them on a website. One small
program with one SQLite file; no accounts, no passwords: your phone is what tells who you are.

Routes are encrypted: only your phones and browsers can see where a run was, the server and whoever runs it cannot.
[How that works](docs/encryption.md), and what the server does see, is written down.

Development happens at [git.simoncor.net/golang/pacer-server](https://git.simoncor.net/golang/pacer-server). The
[repository on GitHub](https://github.com/scornet256/pacer-server) is a mirror of it, with the same releases.

## Running it

Download a release for Linux from [git.simoncor.net](https://git.simoncor.net/golang/pacer-server/releases) or
[GitHub](https://github.com/scornet256/pacer-server/releases), unpack it and start it. The program needs nothing else on
the system.

Every release has a list of what is in it (SBOM, as CycloneDX and SPDX). A release is only made when
[Grype](https://github.com/anchore/grype) finds no known vulnerability in that list. To check a release again later:
`grype sbom:pacer-server_X.Y.Z_sbom.cyclonedx.json`.

```sh
PACER_URL=https://pacer.example.com ./pacer-server
```

| variable          | what                                     | default                 |
| ----------------- | ---------------------------------------- | ----------------------- |
| `PACER_URL`       | address that browsers and phones use     | `http://localhost:8080` |
| `PACER_LISTEN`    | address to listen on                     | `:8080`                 |
| `PACER_DATA`      | folder of the database                   | `./data`                |
| `PACER_NEWCOMERS` | `off` keeps out phones that are new here | on                      |
| `PACER_STORAGE`   | size in GB that the database may grow to | `5`                     |
| `TZ`              | time zone for dates                      | `Europe/Amsterdam`      |

### HTTPS

HTTPS is required, also at home: browsers only seal and open routes over HTTPS. The server does not do it itself: put a
proxy in front of it, with a certificate that phones trust, such as one from Let's Encrypt. With
[Caddy](https://caddyserver.com), which also gets the certificate:

```sh
caddy reverse-proxy --from pacer.example.com --to localhost:8080
```

`PACER_URL` is then the address of the proxy, with `https://`. The only exception is `http://localhost`, for trying it
out on one computer. A server that cannot be reached from outside can get a certificate too, with a DNS challenge.

## Logging in

The login page shows a QR code. Scan it in Pacer, then type the 6 digits that appear on the site into the app.

- A phone that is new here gets a profile of its own, with only its own runs, and the browser is logged in to it.
- A phone that is known logs the browser in to its profile.
- A second phone for the same runs: log in, and scan the code under *settings*, *pair a phone*, with it.
- A phone of another profile that scans that code can move: it asks first, and then sends its runs to the new profile.
  What was in the old one stays there, for browsers that are logged in to it.
- A phone that disconnects can come back to its profile by scanning again. One that is removed in *settings* cannot.

Anyone who can reach the server can get a profile. There is room for 250 MB of packed runs in each, up to 10,000,
and for 20 new profiles a day. `PACER_NEWCOMERS=off` lets nobody new in after the first.

The database grows to `PACER_STORAGE` at most, and lets newcomers in until it is half full. A profile without runs and
phones goes away when nobody opened it for a month. The server does not count requests per address, as it only sees
the address of the proxy: set a rate limit there when the server is open to the internet.

Lost the phone, and no browser is logged in any more? *Use your recovery code* on the login page brings you back. The
app and the website show that code in the settings, so write it down in time: without it nobody can open the routes.

On the server, as its user and with the same `PACER_DATA` and `PACER_URL`, `pacer-server profiles` lists the profiles,
and `pacer-server login-link <profile>` gives a link that logs in once. That shows times and distances, but no names and
routes.

## Looking around

The login page also opens a demo: a year of made-up runs all over the world, the same ones as in the app. Every visitor
gets a copy to change, delete and export; it goes a day after the last visit. These copies are no profiles and do not
count as newcomers.

## Names and flags

A run is called after its schedule, until you give it a name on its page or in the app. The name that was chosen last
counts, wherever that was. The flag is of the country where the run started. That, the name and the
weather come from the phone, sealed.

## Backup and restore

*Settings* exports all runs, and the chosen units, to one file and imports such a file, from here or from the app.
Without a phone, *start from a backup file* on the login page makes a new profile with the runs in it. These files are
not encrypted: the browser opens and makes them, and the server never sees one.

## Deleting

Deleted runs go to the trash first, one or many at a time. They can be put back from there for 30 days; after that, or
with *empty trash*, they are gone. For the phone a run in the trash is deleted already: it keeps its copy, and does not
send it again. *Delete my profile*, in *settings*, removes everything the server has of someone at once. Nothing here
ever deletes a run on a phone.

## API

The app sends `Authorization: Bearer <key>`, with the key it got when pairing, and sees only its own profile. Runs are
`pacer.sealed/v1` documents: `{schema, open, place, route}`, an open part and two boxes that the server cannot open. The
app describes them in `docs/sync.md`. They come back as they were sent, apart from a newer name.

| request                        | what                                                                     |
| ------------------------------ | ------------------------------------------------------------------------ |
| `POST /api/v1/link/scan`       | `{token, publicKey}`, from the QR code and the phone; gives a ticket     |
| `POST /api/v1/link/confirm`    | `{ticket, code, name}` gives `{key}` when pairing                        |
| `GET /api/v1/status`           | whether the key still works, and which key opens the routes              |
| `PUT /api/v1/key`              | `{proof}`, for a profile that has no key for its routes yet              |
| `GET /api/v1/runs`             | id, start and distance of every run, and the box with a chosen name      |
| `GET /api/v1/runs/{id}`        | one run                                                                  |
| `PUT /api/v1/runs/{id}`        | store a run, may be gzipped; `410` when it was deleted on the site       |
| `GET /api/v1/readable`         | ids of runs from before routes were sealed                               |
| `GET`, `PUT …/readable/{id}`   | such a run with its country, and the sealed one that replaces it         |
| `GET`, `PUT /api/v1/schedules` | the interval schedules, a JSON list                                      |
| `DELETE /api/v1/device`        | disconnect; the key then only serves to come back by scanning            |

## Working on it

`tools/demo/make.py` makes the demo runs, `tools/country/make.py` packs the borders of countries.

```sh
go run .   # http://localhost:8080, where the login page takes a backup file from the app
go test ./... && golangci-lint run
node --test internal/web/testjs/*.test.js
```

Bundled: MapLibre GL JS (BSD-3-Clause), Maven Pro and
JetBrains Mono (OFL). Map tiles come from [OpenFreeMap](https://openfreemap.org), so a browser that opens a run asks
them for the map around it. The weather of a run comes from [Open-Meteo](https://open-meteo.com) (CC BY 4.0); the
app looks it up.

## Thanks

![Thanks to the projects below](docs/thanks.svg)

Pacer stands on the work of others. If you like it, have a look at them too:

- [Open-Meteo](https://open-meteo.com): free weather data for everyone (CC BY 4.0)
- [OpenStreetMap](https://www.openstreetmap.org/copyright): the map itself, and the routes of the demo runs in
  `tools/demo/routes.json`, made by its contributors (ODbL)
- [Natural Earth](https://www.naturalearthdata.com): the borders of countries, for the flags (public domain)
- [OpenFreeMap](https://openfreemap.org): hosts the map tiles, free and without a key
- [MapLibre](https://maplibre.org): draws the maps (BSD)
- [modernc.org/sqlite](https://gitlab.com/cznic/sqlite): the database, in pure Go
- [Maven Pro](https://fonts.google.com/specimen/Maven+Pro) and
  [JetBrains Mono](https://www.jetbrains.com/lp/mono/): the letters (OFL)
- [Catppuccin](https://catppuccin.com), [Gruvbox](https://github.com/morhetz/gruvbox),
  [Noctalia](https://github.com/noctalia-dev/noctalia-shell), [Nord](https://www.nordtheme.com),
  [Rosé Pine](https://rosepinetheme.com) (MIT) and [Tokyo Night](https://github.com/folke/tokyonight.nvim)
  (Apache-2.0): the colours to choose from, see the [notices](internal/web/static/palettes-LICENSE.txt)

The look follows a [design guide](https://git.simoncor.net/simon/design) of its own, free to use for your projects too.

## Licence

Copyright © 2026 Simon Cornet. Free software under the [GNU AGPL](LICENSE), version 3 or later: use it, change it, host
it and share it. Whoever shares it, or lets others use a changed version over a network, has to give those people the
source code under the same licence.

The licence is for the code, not for the name Pacer or its logo: please give a fork a name and logo of its own.
Contributions are welcome, and fall under the same licence.
