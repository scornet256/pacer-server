# Encryption

How Pacer keeps routes to the people who ran them, since version 0.8.0 of the server and 0.36.0 of the app.

## Goal

Only the phones and browsers of a profile can see where its runs were. The server keeps the routes, but cannot open
them, and neither can someone with a copy of its disk. There is still no account and no password.

Sealed is everything that tells a place: the route, the height, the country, the weather and the name of a run. Time,
distance, pace and steps stay readable, so the server keeps making the lists, graphs, weeks and totals. The app and the
website therefore say that *routes* are encrypted, not that everything is.

## The key

Every profile gets one random key of 256 bits. The phone makes it when it first connects, and the browser makes it when
someone starts from a backup file. A phone that was connected before there were keys makes one at its next sync. It is
stored on the phone, next to the key for the server, and in the browser until it logs out. The server never gets it.

## The recovery code

The key is calculated from a random code of 28 letters and digits: 128 bits, and a check that notices typing errors. So
the code is all it takes to get the key back. The app and the website show it when asked, to write down or to keep in a
password manager.

Typing it on the login page opens the profile, without a phone. For that the server keeps a check that is calculated
from the code as well, but from which neither the code nor the key can be found. Nobody can guess the code, but whoever
has it can read everything, so it is never shown without asking, and never sent anywhere.

## How the key travels

Pairing and logging in is simple: scan the QR code, type the 6 digits. The rest happens out of sight:

1. The browser makes a secret and draws the QR code itself, with the secret in it. It is in the part after the `#`,
   which a browser never sends to a server.
2. The phone scans it. Now both have the secret, and the server does not.
3. Phone and browser each make a temporary key pair and exchange the public halves through the server. Together with the
   secret from the QR code that gives them a lock only they can open.
4. The side that has the key of the profile sends the recovery code through that lock to the other side. A browser does
   that right after the scan, and the server passes it on once the 6 digits are right. A phone sends it along with the
   digits.

That covers every case:

| Case | Who gives the key |
| --- | --- |
| First phone, or logging in a browser | the phone |
| Second phone, with the QR code in the settings | the browser |
| Starting from a backup file | the browser makes a new one |

The pairs are thrown away afterwards, so a photo of the QR code is no use to who gets hold of the traffic later.

The server remembers a hash of the check from the recovery code. With that a profile keeps the key it has: nobody can
put another one in its place, and a phone or browser can tell whether it has the right one.

## What the server can still see

| Hidden | Visible |
| --- | --- |
| the route and its outline | when each run was, and how long |
| height | distance, pace, steps, breaks |
| country and weather | the schedule that was used |
| name of the run | units and schedules, what is in the trash |
| | names of phones and browsers, and their IP addresses |

So it can tell when someone usually runs, but not where. The distance and speed at every moment stay readable too. That
is a pattern without a direction or a place, but someone who already suspects a route could compare it with that. Who
wants to hide that as well needs everything sealed, which can be added later with the same key.

## How it is stored

- **Every run has two sealed parts** next to its readable document. A small one with what the lists show of the place
  (name, flag, weather and the outline of the route), and a large one with the positions, their accuracy and the
  heights.
- **The readable document has the distance at every point.** The server calculates the splits from that, as it does not
  have the positions.
- **The browser opens them** and fills in the name, the flag, the weather, the outline, the map and the height graph.
  The rest of the page comes from the server.
- **Weather and flags come from the phone**, which looks them up. The server asks nobody anything.
- **Export and import on the website** open and seal in the browser. The files are readable, and work in the app and on
  the website.
- **Renaming** lets the last choice win: the time of the choice stays readable, the name does not.
- **The demo** works the same, with a key that is in the page. Its runs are no secret.
- **On the command line**, `login-link` gives access to a profile, but not to its routes.

## Losing things

| What happens | What then |
| --- | --- |
| You lose the phone, a browser is still logged in | pair the new phone from the settings, then Restore |
| The browser forgets the key | scan the QR code again |
| You lose all phones and browsers | type the recovery code on the login page |
| You lose the code as well | the copy on the server stays closed; start again from a backup file |

Some browsers, such as Safari, clear a site that was not visited for a week. That only means scanning again.

A phone or browser that is removed cannot fetch anything any more. It may still know the key, so a later version can
make a new key and seal everything again.

## What it does not protect against

- **A server that is taken over and sends other pages.** The browser runs what the server sends, and such a page could
  pass the key on. The app does not have this problem, as it does not come from the server.
- **Files you export**, such as the backup in Nextcloud. Who can open that folder can read them.
- **A phone or computer that someone else can use.**

## The building blocks

AES-256-GCM for the sealing, P-256 and HKDF for the lock: these are part of Android and of every browser, so no extra
library. Data is compressed before it is sealed. Every part is tied to its run and its kind, so the server cannot swap
two of them without being noticed. Sizes are rounded up to whole kilobytes, so that they tell little. Fixed examples,
tested on both sides, keep the app and the website in step.

Browsers only offer this over HTTPS and on `localhost`, so the website needs HTTPS, also at home.

## Moving over

Runs from before version 0.8.0 of the server are readable. Until they are sealed, the website shows them without a name
and a map, and says what to do:

1. The new app makes the key at its next sync, and shows the recovery code once.
2. It fetches every run that the server can still read, also those in the trash, and brings it back sealed. The server
   then throws the readable one away.
3. Browsers log out and in again, to get the key.

An app from before version 0.36.0 cannot send runs to such a server: it keeps them until it is updated. Copies of the
old database are still readable and have to be deleted by hand, also in backups of the server.

## Decided

- HTTPS only: the server does not start with a `PACER_URL` on plain `http`, except `localhost`, and the app does
  not accept one.
- There is a recovery code.
- The names of phones and browsers stay visible to the server.
- Only what tells a place is sealed, to begin with.
