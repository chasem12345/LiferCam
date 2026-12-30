# LiferCam in Docker

One container holds the program, ffmpeg and ONNX Runtime. It needs a 64-bit
Intel or AMD machine with Docker and Docker Compose. No graphics card is used.

It can run beside Frigate: both read the camera at the same time.

To run it inside Home Assistant instead, see [addon.md](addon.md).

## What you need

- This repo, cloned on the machine.
- The **models folder** (about 390 MB, or about 560 MB with the sound
  files). It is not in the repo. It holds:
  - `yolox_s.onnx`, the bird finder
  - `bioclip2_vision_int8.onnx`, `bioclip2_text_v2026.f32` and
    `bioclip2_labels_v2026.json`, the bird namer
  - `bird_names_v2026.json`, the names shown on the page
  - `places.pack`, the bird lists by country, state and month
  - the licence files that came with them
  - optional, in `models/sound/`: `perch_v2_backbone_f32.onnx`,
    `head_birds_f16.onnx` and `perch-avilist.json` (about 170 MB), with their
    notices. With them LiferCam also names birds from the cameras' sound and
    takes about 0.6 GB more memory; without them it does not listen
    (`docs/sound.md`)

The licence notices of the program and the image are on the page itself
(**Settings**, **Open-source notices**) and in the image under
`/usr/share/doc/lifercam/`. A models folder that is given to someone else must
carry the model and data notices from `internal/notices/texts/` (`yolox-`,
`bioclip2-`, `avilist-`, `place-lists-`, `perch-` and `apache-2.0.txt`); see
[licences.md](licences.md).

The folder comes as one file, `lifercam-models.tar`, made with
`tools/bundle/bundle.sh`. Its notices are LiferCam's own.

## First start

```sh
git clone <this repo> lifercam && cd lifercam
cp compose.example.yaml compose.yaml
cp .env.example .env

mkdir -p config data
tar -xf /path/to/lifercam-models.tar      # makes ./models and SHA256SUMS.txt
(cd models && sha256sum -c ../SHA256SUMS.txt)

docker compose up -d --build
```

Then open `http://<the machine's address>:8090`, go to **Settings**, choose
where the feeder is and add the camera. Nothing else needs a file edited.

`compose.yaml` and `.env` are yours. Git ignores them, so `git pull` never
overwrites them. When `compose.example.yaml` changes in a later version, compare
it with yours by hand.

## What goes where

| Folder | In the container | Holds |
|---|---|---|
| `./config` | `/config` | `lifercam.json`: the settings, with the camera's password. Made by the Settings page, readable only by the program's user. |
| `./data` | `/data` | The database (`lifercam.db`), the pictures (`media/`) and a few minutes of the camera's large stream (`ring/`). |
| `./models` | `/models` | The model files. Read only. |

The folders must belong to the user in `.env` (`LIFERCAM_UID`, `LIFERCAM_GID`;
`id -u` and `id -g` print yours). If the container says it cannot write, run
`sudo chown -R 1000:1000 config data` with your numbers.

Back up `config` and `data`. `models` can always be copied again.

Where pictures and the database are kept is chosen when the program is started:
`-data`, or the volume in the Compose file. The Settings page shows the folder
as the program sees it (`/data` in the container) and how much room it takes,
but cannot change it.

## Updating

```sh
git pull
docker compose up -d --build
```

Settings, visits and pictures stay. [updating.md](updating.md) says how to make
a copy first and how to go back.

## The ffmpeg in the image

The image builds its own `ffmpeg` and `ffprobe` from FFmpeg's release, under
the LGPL, so that the image may be given to other people
([licences.md](licences.md) says what else that takes). The first build takes a
few minutes longer for it; later builds reuse it. It has every decoder and
stream reader FFmpeg has of its own, and only the writers LiferCam uses.
`docker compose exec lifercam cat /usr/share/doc/lifercam/ffmpeg/BUILD.txt`
shows how it was built.

To use Debian's ffmpeg instead (GPL, so for a box of your own only), set
`LIFERCAM_FFMPEG=debian` in `.env`, have this under `services`, `lifercam` in
your `compose.yaml`, and run `docker compose up -d --build`:

```yaml
    build:
      context: .
      args:
        FFMPEG: "${LIFERCAM_FFMPEG:-lgpl}"
```

(A `compose.yaml` copied from the example before this change has `build: .`.
It keeps working and builds the LGPL one.)

## Everyday commands

```sh
docker compose logs -f lifercam     # what it is doing; a status line a minute
docker compose ps                   # running, and healthy
docker compose restart lifercam
docker compose down                 # stop; nothing is deleted
```

The logs never hold the camera's address or password. How much is written is
chosen on **Settings**, under **This box**, and changes at once: Normal,
Everything (for finding a fault) or Only problems. It is `logLevel` in
`lifercam.json` (`info`, `debug` or `warn`).

Docker itself keeps a container's log for ever unless told otherwise. The
example Compose file keeps the newest 30 MB (three files of 10 MB); change
`max-size` and `max-file` under `logging` in your `compose.yaml` for more or
less. (Docker's page on this:
https://docs.docker.com/engine/logging/drivers/json-file/, read 2026-12-26.)

Tools that watch your machines can ask `/status.json` how LiferCam is doing
([status.md](status.md)).

`docker compose ps` says `healthy` when the page answers. A camera that is down
does not make it unhealthy: the page says which camera, and LiferCam keeps
trying. If you change the port inside the container, change the health check's
`-listen` in the Dockerfile too.

## Opening the page by a name

The page answers when it is opened by an IP address, by `localhost`, or by the
machine's own name. For any other name (a DNS name on your network, a reverse
proxy), add it to the command in `compose.yaml`:

```yaml
    command: ["-config", "/config/lifercam.json", "-data", "/data", "-models", "/models",
              "-listen", "0.0.0.0:8090", "-hosts", "birds.home.example"]
```

The page has no sign-in. Keep it on the home network; do not forward the port
to the internet.

## If Frigate already reads the camera

LiferCam needs no Frigate. But where Frigate runs anyway, LiferCam can read
Frigate's copy of the camera's streams, so the camera gets no new connections.
Some cameras allow few of them. LiferCam by itself holds two for each camera
(the small stream and the large one), and a third while somebody watches the
live video.

Frigate's page says its copy is at `rtsp://<frigate_host>:8554/<camera_name>`
for each stream named under `go2rtc: streams:` in Frigate's settings, that
"Port 8554 must be open", and that a user name and password can be set for it:
<https://docs.frigate.video/configuration/restream>

1. In Frigate's settings, see that both streams of the camera are under
   `go2rtc: streams:`, for example `feeder` and `feeder_sub`.
2. See that port 8554 of the Frigate container can be reached from LiferCam's
   container (published on the machine, or both on one Docker network).
3. In LiferCam: Settings, Add a camera, brand **Other: I'll paste the addresses**. Small stream
   `rtsp://<frigate_host>:8554/feeder_sub`, large stream
   `rtsp://<frigate_host>:8554/feeder`. Press Test: it shows a picture from
   each stream and says whether the camera's sound comes through.

Frigate copies the video as the camera sends it. Whether the sound comes
through depends on how the stream is written in Frigate's settings; Test tells.
This way has not been tried with a real Frigate yet.

## Sparing the disk

The program keeps a few minutes of the camera's large stream so it can cut a
sharp picture of each bird. That writes about 1 MB a second. To keep it in
memory, uncomment the `tmpfs` lines in `compose.yaml`.

## How much disk it uses

Pictures are almost all of it. On one real day there were 5,875 pictures,
462 MB. The best pictures of the 500 visits were 38 MB of that.

Everything is kept until you choose otherwise. Under **Settings**, **Keeping**,
pick how long to keep pictures. Within an hour, and then every hour, older
pictures are cleared. These are kept:

- each visit's best picture,
- the pictures of a visit that is still going on,
- every picture of a bird left unnamed because it was never recorded in your
  state, until you answer on **Check**,
- every picture and the clip of a visit you chose **Keep for good** for on its
  page,
- every picture and the clip of each species' first and newest visit. Only
  visits that count on the Feeder list are looked at. When a newer one arrives,
  the one before is cleared like any other.

**Keep pictures of birds that were not named for** is a second choice, "Same as
other pictures" unless you change it. With a number of days, older than that a
visit with no name and no mark from you, and a sighting that did not become a
visit, lose every picture, the best one too, and the clip. A visit you keep for
good or one still waiting on **Check** is left alone.

Cleared pictures cannot be brought back. Visits, names and your answers stay.
The same page shows how much the pictures use and how much disk is free. The
settings are `keepPictureDays` and `keepUnnamedDays` in `lifercam.json`; 0 in
both keeps everything. A new install starts with 14 days for the other
pictures and 7 days for birds that were not named. A settings file that
already exists and leaves them out keeps everything, as before.

### Video clips

A new install saves a clip of each visit (**Save a video clip of each visit**
in Settings turns it off). With a settings file from before that leaves
`clips` out, they stay off until you turn them on. Each is
copied from the camera's large stream, so it is as large as that stream: at
0.35 to 0.9 MB a second, a 10 second clip is about 4 to 9 MB and a 30 second
one about 10 to 27 MB. On a day of 500 visits that can be several GB.

All clips together may take up to 20 GB unless you choose otherwise (5 to 200
GB on the page, 1 to 2000 as `clipMaxGB` in `lifercam.json`). When they need
more, the oldest go first. You can also keep clips for a number of days
(`keepClipDays`). Both are applied once an hour, so the room used can go a
little over in between. Kept clips, and those of each species' first and newest
visit, are never removed, but they count towards the room. If they alone take
more than the limit, every other clip is cleared and the log says so. A clip that is cleared cannot be brought back; its
visit and pictures stay. Clips are in `data/media` beside the pictures, and the
Settings page shows how much room they use.

## Not there yet

- No graphics card or Hailo support: the processor does all the work.
- The image's ffmpeg decodes on the processor only; no graphics card decoding
  is built in ([licences.md](licences.md) says what it would take). A camera
  with `hwaccel` written into `lifercam.json` by hand asks for one: with no
  card it does not start, and with an NVIDIA card passed to the container it
  would have worked with Debian's ffmpeg but not with this one. Take the line
  out, or build with `FFMPEG=debian` on a box of your own.

## Nothing leaves the box

LiferCam makes no network connection except to the cameras. ONNX Runtime, the
library that runs the models, would by default report usage to Microsoft; that
is switched off before the library starts (`ORT_DISABLE_TELEMETRY=1`, set by the
program itself and again in the image), and a test checks that it leaves
nothing behind.
