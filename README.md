# LiferCam

Watches bird-feeder cameras over RTSP, finds and names the birds on the box
itself, and groups them into visits. This is the bench prototype: one program,
a local page and no LiferList link. It also listens: birds are named from each
camera's sound and listed apart from those seen (`docs/sound.md`). A
species page shows a text with a few of its sections from Wikipedia and
reference photos from iNaturalist, fetched once and kept; it is the one time the program asks the internet about
birds, and it can be turned off (`docs/species-info.md`).

Free software under the GNU Affero General Public License, version 3
([LICENSE](LICENSE); see "Licences" below). Code from outside contributors is
not accepted yet; bug reports and ideas are welcome as issues.

## How it works

For each camera:

1. `internal/capture`: one ffmpeg process decodes the stream and hands out a
   few frames a second, each as the full picture and as a 640x640 picture for
   the bird finder. It reconnects by itself. It can also replay a recording.
2. `internal/motion`: a cheap check, so the finder only runs when something
   moves (and for a short while after, and while a bird is being followed).
3. `internal/birdid`: YOLOX-S finds birds; BioCLIP 2 names a bird from its
   best pictures, among the species allowed for the place. Ported from
   LiferCull and checked against LiferList's reference answers.
   `internal/ort` runs the models through ONNX Runtime (cgo).
4. `internal/track`: follows each bird from frame to frame.
5. `internal/pick`: keeps each bird's best three pictures.
6. `internal/visit`: a visit is one species' stay at one camera; sightings
   less than 30 seconds apart join, and the count is the most seen at once.
7. `internal/store`: SQLite and JPEG files. `internal/web`: the local page,
   with `internal/setup` behind its Settings pages.

`internal/pipeline` ties 2 to 6 together for one camera; `cmd/lifercam` is the
program.

Beside this, `internal/listen` listens to each camera's sound, which the same
ffmpeg that watches it decodes, and to microphones that have no picture (a
network sound stream or a USB microphone), and one machine learning model
(`internal/sound`) names the birds heard, for all cameras in turn. It never
holds up the pictures.

## The bench (WSL)

Everything that is not code lives outside the repo, in `~/lifercam`:

| Folder | Holds |
|---|---|
| `sdk/`, `ort/` | Go and ONNX Runtime 1.30.0 |
| `models/` | `yolox_s.onnx`, `bioclip2_vision_int8.onnx`, the species text and labels files |
| `config/` | `lifercam.json` (camera addresses and passwords), the names file, the species list |
| `footage/` | recordings made with `lcrecord` |
| `data/` | the database and pictures |
| `bin/` | built programs |

```sh
. ~/lifercam/env.sh
cd /mnt/c/Git/LiferCam
go build -o ~/lifercam/bin/ ./cmd/...

lcrecord -camera feeder -minutes 60          # save footage to replay
lifercam -replay ~/lifercam/footage/a.mkv    # work through a recording, fast
lifercam -camera feeder                      # watch live; page on 127.0.0.1:8090
lifercam -serve-only                         # only show earlier runs
lcname -models ~/lifercam/models -species ~/lifercam/config/species-us.json \
       -names ~/lifercam/config/bird_names_v2026.json photo.jpg
lcmotion -map where.pgm ~/lifercam/footage/a.mkv   # only the motion check: how often it fires, and where
lcfinders -a yolox_s.onnx -asize 640 -b other.onnx -bsize 416 a.mkv   # compare two bird finders on the same footage
```

## Setting up from the page

A live run needs no settings file: start `lifercam`, open the page and go to
**Settings**. The first save makes the file (at `-config`, or the default path).
Model files that are missing from the models folder are downloaded first
(about 480 MB from GitHub, checked against checksums built into the program;
[docs/docker.md](docs/docker.md), "The model files"), also by
`lifercam -fetch-models`.

- **Cameras:** pick the brand and type the camera's address, user name and
  password; **Test the camera** looks at both streams and takes one picture.
  The larger stream, by measured size, is the one pictures are kept from.
  "Other" takes whole `rtsp://` addresses. Removing a camera deletes nothing.
- **Areas on the picture:** on a camera's page, draw up to 8 boxes on its
  picture and name them (Feeder, Bath, Ground). Each new visit is told which
  one the bird was in: the box holding the centre of the bird on most of the
  pictures of its longest sighting, the smaller box where two overlap. Saving
  areas does not start the camera again. Earlier visits are not filled in.
  Drawing needs JavaScript.
- **Where to look:** step 2 of adding a camera, and later on the camera's page:
  up to four boxes that birds are looked for in, drawn on its picture
  ([docs/window.md](docs/window.md)). A smaller box makes small birds easier to
  find; birds outside every box are not seen. Saving a change starts the camera
  again. A tick box cuts the boxes from the large stream, for more detail at
  more cost; it starts ticked when the camera has one. A camera with no box is
  pointed out on Settings and Today until you draw one or say not to.
- **Microphones:** add a microphone with no camera, and choose which cameras
  and microphones are listened to ([docs/sound.md](docs/sound.md)).
- **Sound:** listen for birds or not, and which model names what is heard
  (`soundModel`: `perch`, the default, or `birdnet3`;
  [docs/sound.md](docs/sound.md)). **Listen and tune** plays a source with its
  spectrogram and sets its filters, which start off.
- **Where the feeder is:** country and state or province from `places.pack`,
  or somewhere else. Saving it clears a `counts` setting.
- **Where exactly:** latitude and longitude, optional, for sunrise and sunset
  only. It stays on the box.
- **Naming:** how sure a name must be, and how long a bird is gone before the
  visit ends.
- **Home Assistant:** off until turned on; latest bird, picture, events and
  numbers over your MQTT broker ([docs/home-assistant.md](docs/home-assistant.md)).
- **Keeping:** how long pictures are kept (`keepPictureDays`, 0 to 3650; 0
  keeps everything; a new install starts with 14). Older pictures are cleared once an hour by a live
  run. A visit's best picture is kept (unless the next setting clears it), and
  so are the pictures of a visit still open, and of a bird left unnamed because
  it was never recorded in the state, until it is answered on Check. A replay's
  pictures and clips are never cleared.
- **Birds that were not named:** `keepUnnamedDays` (0 to 3650; 0
  is no rule of its own; a new install starts with 7). Older than this, a visit with no name and no mark, and
  a sighting that did not become a visit, lose every picture, the best one too,
  and the clip.
- **Kept without limit:** a visit marked **Keep for good** on its page, and each
  species' first and newest counted visit, never lose a picture or their clip.
- **Video clips:** **Save a video clip of each visit** (`clips`, on for a new
  install, off when an existing settings file leaves it out), the most room clips may take (`clipMaxGB`, 1 to 2000, default 20)
  and how long they are kept (`keepClipDays`, 0 to 3650; 0, the default, is no
  limit by age). See "Video clips" below. Saving these does not start the
  cameras again; turning clips on or off restarts only the copy of each large
  stream, to add or leave out the sound.
- **Folder for clips:** another drive or a mounted network share for video
  clips (`clipFolder`, a whole path, or the `-clip-folder` flag; empty keeps
  them in the data folder). The folder must already exist. While it cannot be
  used, new clips are kept with the pictures
  ([docs/docker.md](docs/docker.md), "Keeping clips on another drive or a
  network share").

Each save takes effect at once: the cameras it touches are started again. A
password is never sent back to the browser, and a kept password is only used
for the camera address it was typed for. A file edited by hand while the
program runs is read at the next save. `-serve-only` and replays have no
setup. The work is in `internal/setup`.

## Looking at the results: the local page

Every run writes to the database, and the page shows it (while a run is going
on, or afterwards with `-serve-only`). Open `http://localhost:8090` in a
browser on the same computer; from Windows this reaches the program in WSL.

- **Today** (`/`): one day across every live run of that day, so a restart does
  not split it. Big numbers for detections (visits and sounds heard that
  count), species (seen or heard), seen, heard and what is waiting for your
  yes; a Heard card with **Listen** for each species; a tile for each species
  with its best picture and how often it was seen and heard (species waiting
  for your yes come last, marked so); then the day's feed, newest first: every
  visit and every bird heard, each sound a card of its own with its picture,
  a player, Save, Not this bird and Never. **All**, **Seen** and **Heard**
  narrow the feed (`?show=seen`, `?show=heard`). Then the day's highlights,
  dawn chorus and the hour chart (seen and heard in two colours, the sun
  shaded). While the feed has a sound to play, the page reloads itself only
  when no sound is playing. `?day=2026-12-25` shows an
  earlier day, `?run=` one run or
  replay. A live run adds a status line. The list can be narrowed to one
  species or area. With more than one camera, buttons (**All cameras** and one
  each) narrow the species, counts, chart, visits and sounds to one camera
  (`?camera=`); the Heard card and the "not counted" line stay for all.
- **Several visits at once:** **Select** on Today, tick visits (or **Select all
  shown**), then Right, Not a bird, It was..., Clear my marks, Keep for good,
  Stop keeping or Delete. All but Delete can be undone from the line at the top.
  One action takes at most 1,000 visits.
- **A visit** (`/visit`): its sightings with their pictures and likeliest
  species, and the marks: Right, Wrong (give the right bird), Not a bird, and
  Clear my mark. **Keep for good** and **Stop keeping**, and a **Save** link for
  each picture. A clip plays on the page with the
  browser's own controls, and has **Save the clip** and **Scrub / still**.
- **Scrub / still** (under a visit's clip, and on each card with a clip on
  **Kept**): a full-screen player. It downloads the whole clip first and plays
  it from memory, so every seek is instant (if the download fails it plays the
  file's address directly). Play and pause, back and forward 1 s or one frame,
  a scrubber, and 1x, 1/2x or 1/4x speed. Keys: space, left and right arrows,
  `,` and `.`, Escape; the phone's back button closes it too. Zoom up to 8x
  with two fingers, a double tap or the mouse wheel, and drag to move around.
  **Save this picture** is a PNG of the frame on screen at the video's own
  size; when zoomed, **Save the zoomed part** is only what is on screen, in
  the video's own pixels. A device that cannot play the camera's video
  (HEVC) says so and offers the clip to download.
- **Delete** (one visit on its page, or several from Today) asks once, then
  removes the visit, its sightings, pictures and clip for good. A visit kept for
  good must be un-kept first, and one a running camera has not finished cannot
  be deleted yet. A species' yes on Check stays.
- **Check** (`/check`): one card per species that is waiting for a yes: a
  species new to this feeder, first seen or first heard, or one never recorded
  in the state. A species heard shows its best sounds to play, with their
  pictures. Yes makes its visits and sounds count; "No, it was..." renames the
  visits, with "Never name this here". For a species only heard, "No" takes out
  all its sounds (Not this bird), with Never too if ticked. Each answer can be
  undone from the line at the top.
- **Label** (`/label`, linked from Check and the foot of each page): one
  sighting at a time from a sample of live visits you have not marked, half
  whose name was unsure (under 90%, or none) and half the rest, to build an
  answer key for judging bird finders and namers on your own feeder. Right,
  the next two guesses, Another bird and Not a bird are the same marks as on a
  visit's page, so counts react as usual. **Can't tell** (too poor a picture
  for a person) changes no name and no count. Skip and Undo are there too.
  `go run ./cmd/lclabels -out labels.tsv` writes every label, from this page or
  any other, with its pictures' paths; it only reads the database.
- **Feeder list** (`/list`): a tile for every species said yes to, seen,
  heard or both, with its picture, how often it was seen and heard, when it was
  last seen and heard, how regular it is (a day counts when it was seen or
  heard) and its last seven days as a small line. **All**, **Seen** and
  **Heard** narrow it; it sorts by most seen, most heard, latest or name. Typing
  in the find box narrows it too.
- **Kept** (`/kept`, linked from the Feeder list and a kept visit): each
  species' first and newest counted visit side by side, then every visit kept
  for good, by species. Clips play there too.
- **Files:** `/list.csv` is the Feeder list and `/day.csv?day=2026-12-25` one
  day's visits, linked from the Feeder list and Today.
- **Settings** (`/settings`, `/settings/camera`): see above.
- **Bench pages:** `/runs` (every live run and replay in the data folder) and
  `/loose` (sightings too short or too weak to be a visit).

A named visit counts only when its species has a yes on Check or the visit was
marked by hand. A bird heard counts the same way: each run of sound of a live
run is one detection, and it counts once its species has a yes. Sounds held
back by the rare-bird rule, sounds taken out (Not this bird) and species
answered Never count nowhere. The first start of this version answers yes, once,
for every species already heard with no answer, so an update does not fill
Check; it logs how many. Marks live in the same database (`marks`, `feeder`); a write is
only taken from the page itself (same-host check).

To look at an earlier replay, point `-data` at its folder:

```sh
lifercam -serve-only -data ~/lifercam/tmp/day/sub-4k-first-counts/data
```

The page has no sign-in: it is for the home network, and listens on this
computer only unless `listen` says otherwise (`"listen": "0.0.0.0:8090"`). It
answers only when opened by an IP address, by `localhost`, by the computer's
own name, or by a name listed in `hosts` (`"hosts": ["birdbox.lan"]`), so a web
page elsewhere cannot reach it by pointing its own name at the box.

`~/lifercam/config/lifercam.json`:

```json
{
  "species": "~/lifercam/config/species-us.json",
  "cameras": [{ "name": "feeder", "url": "rtsp://user:password@host/path", "fps": 5 }]
}
```

## Place: the counts file

LiferList can say how often each species is recorded in a country (or state)
around a month. Save that answer (the `region-counts` read, or the copy
LiferCull keeps under `%LOCALAPPDATA%\LiferCull\liferlist\<env>\counts\`) and
LiferCam uses it to name birds that can be at the feeder:

- the answer's species list is a hard mask (only when it holds 50 or more ids;
  with fewer it is ignored and the `species` list alone applies);
- each species is weighted by `p x (records / n + 1e-6) ^ 0.25` from the state's
  month table, else the country's, and look-alikes of one genus are pooled using
  the all-year tables. This is LiferCull's maths (`place_score.go`, checked by
  the ported tests in `place_score_test.go`). A counts answer for month 0 only
  masks; it is not weighted.

The camera's crops are averaged first and the place is applied once to the
mean, on the global top 50 as LiferList stores it.

Two ways to turn it on:

```json
{ "species": "~/lifercam/config/species-us.json", "counts": "~/lifercam/config/counts-US-11.json" }
```

```sh
lcname -models ~/lifercam/models -names ~/lifercam/config/bird_names_v2026.json \
       -counts ~/lifercam/config/counts-US-11.json photo.jpg
```

If both `species` and `counts` are set, a species must be on both lists. With
no `counts`, naming is exactly as before. The counts' edition must match the
model's labels (v2026). A saved answer is for one month and never changes
while the program runs: it is the bench's way.

### The place pack: `country` and `state`

The way the program is meant to run: every covered area and month in one file,
read with no network and no sign-in.

```json
{ "country": "US", "state": "US-OK" }
```

- The pack is `places.pack` in the models folder (or the `places` setting).
- A live run names by the clock's month and moves to the next month's tables
  by itself. A replay keeps the month of its first recording, so the same files
  always give the same answer. `-month 5` fixes the month.
- `counts`, when set, is used instead.
- Covered: the United States, Canada, Mexico and the United Kingdom with their
  states, provinces and nations (`internal/birdid/place_areas.go`).
- The pack carries the credit for its data (`Places.Credit`); it must be shown
  wherever the lists are used.

The pack comes in the models bundle. Making or looking into one (`lcplaces`),
from a folder of saved answers (`counts-*.json`, one per area and month):

```sh
lcplaces pack -in ~/lifercam/counts-all -out ~/lifercam/models/places.pack
lcplaces show ~/lifercam/models/places.pack -country US -state US-OK -month 12
```

The packer refuses answers that disagree with each other (two sides of a
reload of LiferList's data). The tool that fetched the answers is not part of
this repo.

### A bird never recorded in the state waits for a yes

The country's list holds every bird ever recorded anywhere in the country, and
the weighting only makes a bird that was never recorded in the state less
likely. With a state in use, a sighting whose best guess has no record in the
state's all-year table is not named by the box: it is saved with the note
"never recorded in US-OK" and waits on Check.

## A species needs one clear sighting first

A bird is named from a probability of 0.50 (`nameMin`). A species that has
never been seen clearly at a camera needs more: one sighting that lasted 2
seconds or longer with a probability of 0.70 or more (`firstSeconds`,
`firstMin`). Until then its sightings stay unnamed; the page shows them as
"could be", and the status line counts them as "held back".

Why: on the first two hours of real footage (2026-12-24) every wrong species
was a single brief sighting of a blurred bird, guessed at 0.50 to 0.91, and
every right one was seen clearly within the hour. The rule gave the same 11
species from the small stream and from the 4K stream.

Until you say yes to a species on Check, a live run names it only from a
probability of 0.90 (`unconfirmedMin`), on every sighting and not only the
first. Weaker guesses stay "could be". Why: one clear sighting used to open
the way for a run of weak guesses. Of the 139 visits corrected on Check on
29 Dec 2026, the guess was under 0.90 for 132; the same bar would also have
left 16% of the other named visits unnamed. A yes counts at once.
`"unconfirmedMin": -1` turns this off; a replay leaves it off.

A live run starts with the species that cleared the bar in earlier live runs at
that camera (`store.Regulars`). A replay starts from nothing, so the same file
always gives the same answer. `"firstMin": -1` turns the rule off.

## Small stream to watch, large stream for the pictures

Most cameras send two streams. Decoding the large one all the time is the
biggest cost of the whole program (on the bench camera: three quarters of a
processor core and 790 MB for 4K, against 2% of a core and 110 MB for the small
stream), yet the bird finder shrinks every frame to 640 pixels anyway. So a
camera can be given both:

```json
{ "name": "feeder", "url": "rtsp://.../small", "largeUrl": "rtsp://.../large" }
```

- Birds are found and followed on `url`, the small stream.
- `largeUrl` is copied to disk as the camera sends it, never decoded: one small
  file per key frame, the last 5 minutes kept (`<data>/ring/<camera>`; on a
  kit this folder must be in memory, since the whole stream is written all the
  time).
- When a bird leaves, each picture kept of it is swapped for the same moment
  of the large stream: one frame is decoded (about 0.3 s of one core), the bird
  is found again in a square 4 times its size around where the small stream
  had it, and the crop is cut from that. A picture that cannot be swapped stays
  as it was.
- That second look also checks the first. The small stream is coarse: it often
  draws one box round a feeder and the bird on it, and now and then takes a
  bare feeder for a bird. So in the large picture a clear bird (finder score
  0.5 or more) whose centre lies inside the box is taken when the box as a
  whole is found only weakly or not at all. A picture in which nothing scores
  0.2 or more is marked "no bird there": it is left out of naming when another
  picture of the sighting does show a bird, and a sighting whose pictures all
  say "no bird there" is not named and not counted (note "no bird in the large
  picture", listed under "Not counted").

The two streams do not share a clock. How far apart they run is measured from
the pictures themselves (package `hires`): tiny grey copies of the small
stream's frames are matched to tiny grey copies of the large stream's, and the
middle of the differences is the gap. On one camera the gap holds to a few
hundredths of a second; a live camera has it measured again every 10 minutes.

A replay does the same from two sets of recordings, one file of the large
stream for each file of the small one, in the same order:

```sh
lifercam -replay small1.mkv,small2.mkv -replay-better large1.mkv,large2.mkv
```

The status line then ends with "N of M pictures from the large stream" and
how many sightings were dropped for showing no bird there.

## Summaries

The **Summary** tab says what a day, week, month, year or
any dates held: new species, highlights, the busiest hours, the dawn chorus,
sunrise and sunset. All from the box's own data: [docs/summaries.md](docs/summaries.md).

## Video clips

In a live run, a camera with a large stream can keep a clip of each visit: from
3 seconds before it started to 3 seconds after it ended, at most 30 seconds,
around the best picture when the visit was longer. The clip is cut out of the
large stream on disk by copying (`hires.Ring.Cut`), so nothing is decoded or
encoded and it costs almost no processor time. It starts at a key frame, so it
can be a few seconds longer. Sound is included when it is AAC, MP3 or Opus;
other sound (G.711, for one) cannot go into an MP4 file by copying, and the
clip is silent. AAC sound has its timestamps spaced evenly, since the ring
stamps packets as they arrive.

The clip is an MP4 beside the visit's pictures (or in the folder for clips,
when one is set) and the visit page plays it. An
HEVC (H.265) camera's clips do not play in every browser; the page says so and
offers the file to save. A replay makes no clips, and a camera with one stream
makes none. When more clips wait than can be cut, or a cut fails, the visit
has no clip and the log has one line. Clips are cleared once an hour: first
those older than `keepClipDays`, then the oldest until all fit in `clipMaxGB`,
also when clips have since been turned off. Clips that are kept without limit
(see "Keeping") are never removed but count towards the room; when they alone
are over it, every other clip goes and the log says so.

## The live view

**Live** on the page plays each camera as it is now, with its sound, by copying
the stream. Which browsers play it, and what **Sharp** does:
[docs/live.md](docs/live.md).

## In Home Assistant's sidebar

This repository is also a Home Assistant app repository with one app,
**LiferCam Proxy**: it shows a LiferCam running elsewhere in Home Assistant's
sidebar and installs the alert blueprint
([docs/home-assistant-app.md](docs/home-assistant-app.md)). Name Home
Assistant's address as `proxyFrom` (Settings, Home Assistant, or `-proxy-from`).

## Tests

`go test ./...` runs everything that needs no model. These switch on the rest:

| Variable | Turns on |
|---|---|
| `LIFERCAM_MODELS`, `LIFERCAM_CONFIG` | tests that load the real models |
| `LIFERCAM_SOUND_MODELS` | tests that load the sound models ([docs/sound.md](docs/sound.md)) |
| `LIFERCAM_SOUND_V3` | tests that load the second sound model ([docs/sound.md](docs/sound.md)) |
| `LIFERCAM_TEST_PHOTOS` | naming real bird pictures |
| `LIFERCAM_BIRDID_REF` | the comparison with LiferList's reference answers |
| `LIFERCAM_MEDIAMTX` | live RTSP tests against a local MediaMTX |
| `LIFERCAM_MQTT_BROKER` | tests against a real MQTT broker ([tools/hacheck](tools/hacheck/README.md)) |
| `LIFERCAM_HEVC` | with the one above, the live view against a recording of a camera's H.265 stream |
| `LIFERCAM_COUNTS_SAMPLE` | reading a real region-counts answer (a LiferCull cache file such as `.../counts/v2026/US/_/11.json`) |

## Licences

LiferCam itself: AGPL-3.0-only. If you change it and let other people use your
changed copy through its page, offer them your changed source (section 13 of
the licence).

Every part, its licence and where that was confirmed, with what is still open:
[docs/licences.md](docs/licences.md). The texts are in `internal/notices` and on
the program's **Open-source notices** page. In short:

| Part | Licence |
|---|---|
| YOLOX-S model | Apache 2.0 |
| BioCLIP 2 model | MIT |
| Perch 2.0 sound model (optional) | Apache 2.0 ([notice](internal/notices/texts/perch-NOTICE.txt)) |
| ONNX Runtime | MIT |
| ffmpeg | run as a separate program; the image builds its own, LGPL 2.1 or later (docs/licences.md) |
| State and month bird lists (eBird Observation Dataset through GBIF) | CC BY 4.0 ([notice](internal/notices/texts/place-lists-NOTICE.txt)) |
| golang.org/x/image | BSD-3-Clause |
| modernc.org/sqlite | BSD-3-Clause |
| Bird names (AviList v2026) | CC BY 4.0 |
| Diet, habitat, migration (AVONET, packed) | CC BY 4.0 ([notice](internal/notices/texts/avonet-NOTICE.txt)) |
| Middles of countries and states (Natural Earth, packed) | public domain ([notice](internal/notices/texts/natural-earth-NOTICE.txt)) |
| Species text and photos (fetched, not shipped) | CC BY-SA 4.0; photos CC0, CC BY or CC BY-SA only ([notice](internal/notices/texts/species-info-NOTICE.txt)) |

## Known limits

- The camera address, password included, is visible in the process list of the
  box while ffmpeg runs. It is never written to a log or an error.
- The page has no sign-in and listens on this computer only unless `listen`
  says otherwise. Anyone who can open it can change the settings.
- A camera that is down is tried again until it answers.
