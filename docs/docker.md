# LiferCam in Docker

One container holds the program, ffmpeg and ONNX Runtime. It needs a 64-bit
Intel or AMD machine with Docker and Docker Compose. No graphics card is used.

It can run beside Frigate: both read the camera at the same time.

To open the page from Home Assistant's sidebar, see
[home-assistant-app.md](home-assistant-app.md). It says which address to name in
LiferCam, and what Docker does to it.

## What you need

- Git, Docker and Docker Compose on the machine.
- The internet for the first start, to build the image and to download the
  model files (about 310 MB, or about 480 MB with the sound files; about 400
  or 560 MB on the disk). They are not in the repo or the image.

## First start

```sh
git clone https://github.com/chasem12345/LiferCam.git lifercam && cd lifercam
cp compose.example.yaml compose.yaml
cp .env.example .env
mkdir -p config data models
docker compose up -d --build
```

Then open `http://<the machine's address>:8090`. On the first start the page
says that the model files are being downloaded, and how far it is; LiferCam
goes on by itself when they are there. Then go to **Settings**, choose where
the feeder is and add the camera. Nothing else needs a file edited. The sound
files follow in the background while the cameras are already watched.

`compose.yaml` and `.env` are yours. Git ignores them, so `git pull` never
overwrites them. When `compose.example.yaml` changes in a later version, compare
it with yours by hand.

Make the three folders yourself, as above: a folder that Docker has to make
belongs to root, and then the program cannot write to it.

## The model files

The models folder holds:

- `yolox_s.onnx`, the bird finder
- `bioclip2_vision_int8.onnx`, `bioclip2_text_v2026.f32` and
  `bioclip2_labels_v2026.json`, the bird namer
- `bird_names_v2026.json`, the names shown on the page
- `places.pack`, the bird lists by country, state and month
- the licence and notice files that go with them
- in `sound/`: `perch_v2_backbone_f32.onnx`, `head_birds_f16.onnx` and
  `perch-avilist.json` (about 170 MB), with their notices. With them LiferCam
  also names birds from the cameras' sound and takes about 0.6 GB more memory
  ([sound.md](sound.md))

### How they are downloaded

On a start, LiferCam looks whether the files it reads are there with the right
sizes. If they are, nothing is downloaded and nothing is asked of anyone. If
some are missing or differ, it downloads them:

- `yolox_s.onnx` from its publisher, YOLOX's release on GitHub;
- everything else from LiferCam's own release on GitHub (`models-<edition>`),
  as one file for the pictures and one for sound. The sound file is fetched
  only while **Listen for birds** is on.

Each file is checked against a size and SHA-256 built into the program, and is
put in the folder only when everything has checked out. A needed file that was
there with another size is kept beside the new one, with `.old` on its name.

**What is contacted:** `github.com`, which redirects to GitHub's download host
(`release-assets.githubusercontent.com` when this was written). GitHub sees
the machine's internet address and that it is LiferCam asking
(`LiferCam/<version>`); nothing else is sent.

**To turn it off:** `LIFERCAM_FETCH_MODELS=off` in `.env`, or
`"fetchModels": false` in `config/lifercam.json`, and start again. A
`compose.yaml` copied from an older example does not pass the `.env` line on;
use the setting there.

A download that is slow or breaks off goes on from where it was, over a new
connection. What has arrived is kept in the models folder as a `.fetch-` file,
also when LiferCam is stopped, and the next start goes on from it. One that has
not been touched for 6 hours is removed.

If a file is missing and cannot be downloaded, the page says which and why,
and LiferCam tries again every 10 minutes. It also notices files copied in
while it waits.

### Downloading by hand

To download and check everything without starting LiferCam (every file there
is read and checked too, so this also repairs a damaged one):

```sh
docker compose run --rm lifercam -config /config/lifercam.json -models /models -fetch-models
```

### Copying them by hand

For a machine that should not download, make the folder elsewhere and copy it.
`tools/bundle/bundle.sh` makes it as one file, `lifercam-models.tar`:

```sh
tar -xf /path/to/lifercam-models.tar      # makes ./models and SHA256SUMS.txt
(cd models && sha256sum -c ../SHA256SUMS.txt)
```

The two files of a models release can be used the same way: put
`yolox_s.onnx` in `models/` and unpack both with `tar -xf <file> -C models`.

The licence notices of the program and the image are on the page itself
(**Settings**, **Open-source notices**) and in the image under
`/usr/share/doc/lifercam/`. A models folder that is given to someone else must
carry the model and data notices from `internal/notices/texts/` (`yolox-`,
`bioclip2-`, `avilist-`, `place-lists-`, `perch-` and `apache-2.0.txt`); see
[licences.md](licences.md).

## What goes where

| Folder | In the container | Holds |
|---|---|---|
| `./config` | `/config` | `lifercam.json`: the settings, with the camera's password. Made by the Settings page, readable only by the program's user. |
| `./data` | `/data` | The database (`lifercam.db`), the pictures (`media/`) and a few minutes of the camera's large stream (`ring/`). |
| `./models` | `/models` | The model files. LiferCam downloads the missing ones into it. |

The folders must belong to the user in `.env` (`LIFERCAM_UID`, `LIFERCAM_GID`;
`id -u` and `id -g` print yours). If the container says it cannot write, run
`sudo chown -R 1000:1000 config data models` with your numbers.

Back up `config` and `data`. `models` can always be downloaded again.

Where pictures and the database are kept is chosen when the program is started:
`-data`, or the volume in the Compose file. The Settings page shows the folder
as the program sees it (`/data` in the container) and how much room it takes,
but cannot change it.

## A USB microphone

LiferCam can listen to a USB microphone plugged into the machine
([sound.md](sound.md), "Microphones"). The container has to be given the sound
devices. In your `compose.yaml`, under `services`, `lifercam`:

```yaml
    devices: ["/dev/snd:/dev/snd"]
    group_add: ["29"]
```

`group_add` is the number of the machine's `audio` group, which may open the
sound devices. Print it with `getent group audio | cut -d: -f3` and use that
number. Then run `docker compose up -d` and add the microphone on the Settings
page.

Plug the microphone in before the container starts. After plugging it in again,
run `docker compose restart lifercam`.

(Docker's page on these two lines, under `devices` and `group_add`:
https://docs.docker.com/reference/compose-file/container-spec/. This has not
been tried with a real USB microphone yet.)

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
4. Press **Add this camera**, then draw a box around the feeders as step 2 asks
   ([window.md](window.md)).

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
visit and pictures stay. Clips are in `data/media` beside the pictures, unless
you give them a folder of their own (below), and the Settings page shows how
much room they use.

## Keeping clips on another drive or a network share

Video clips are the large files. They can go to a folder of their own, on
another drive or on a NAS, while the database, the pictures and the sounds of
heard birds stay in `/data`.

First give the container the folder, at a path such as `/clips`, in one of the
ways below. Then run `docker compose up -d`, open **Settings**, **Keeping**,
type `/clips` under **Folder for clips** and save. LiferCam checks that the
folder is there and can be written. (The same setting is `clipFolder` in
`lifercam.json`, or `-clip-folder` on the command line; with the flag the page
cannot change it.) The folder must be writable by the user in `.env`.

### A folder on another drive (bind mount)

Mount the drive on the machine first, make a folder on it, then add one line in
your `compose.yaml`:

```yaml
services:
  lifercam:
    volumes:
      # keep the lines that are there, and add:
      - "/mnt/bigdrive/lifercam-clips:/clips"
```

Docker makes a host folder that is missing when it is written this way, so
check that the drive is mounted before starting. A drive mounted (or mounted
again) while the container is running is not seen inside it, because Docker's
default for this is `rprivate`
(<https://docs.docker.com/engine/storage/bind-mounts/>): run
`docker compose restart lifercam` after plugging it back in.

### An NFS share

Docker can mount the share itself, as a named volume of the `local` driver:

```yaml
services:
  lifercam:
    volumes:
      # keep the lines that are there, and add:
      - "clips:/clips"

volumes:
  clips:
    driver_opts:
      type: "nfs"
      o: "addr=10.0.0.10,nolock,soft,rw"
      device: ":/export/lifercam-clips"
```

Docker's page: "The `type`, `o`, and `device` keys are passed through to the
local driver." (<https://docs.docker.com/reference/compose-file/volumes/>).
About `soft`: by default (`hard`) "NFS requests are retried indefinitely", so a
server that is down leaves the program waiting for it. With `soft` the request
fails after a few tries and LiferCam saves the clip in `/data` instead. The
trade-off, from the same page: "A so-called "soft" timeout can cause silent
data corruption in certain cases"; NFS over TCP or a higher `retrans` lessens
the risk (<https://man7.org/linux/man-pages/man5/nfs.5.html>). For clips,
`soft` is the better choice; leave it out if a clip that may on rare occasions
be damaged matters more to you than a program that keeps working.

### An SMB (CIFS, Windows) share

```yaml
volumes:
  clips:
    driver_opts:
      type: "cifs"
      device: "//nas.example/lifercam-clips"
      o: "addr=nas.example,username=lifercam,password=CHANGE-ME,uid=1000,gid=1000"
```

with the same `- "clips:/clips"` line under the service. `uid` and `gid` are
the numbers in `.env`, so that the program may write. The `addr` option is
needed when the share is named by a host name
(<https://docs.docker.com/engine/storage/volumes/>: "The `addr` option is
required if you specify a hostname instead of an IP.").

**The password in the Compose file can be read by anyone who can read that
file**, and by anyone who may run `docker volume inspect` on the machine. Give
LiferCam an account of its own that can reach only this share, and keep
`compose.yaml` private.

A share that Docker mounts must be reachable when the container starts: if it
is not, the container does not start and `docker compose up` shows "failed to
mount local volume" with the reason. Once LiferCam is running, a share that
goes away is handled as below.

### When the drive or share is away

- A new clip is saved in `/data/media` with the pictures instead, and the log
  says so once. A folder that does not answer at all is given a minute first. It stays there. New clips go to the folder again when it is
  back.
- Clips already in the folder do not play until it is back. They are not
  cleared and do not count towards the room clips may use meanwhile, and a
  visit that has one cannot be deleted.
- LiferCam puts a small file, `.lifercam-clips`, in the folder. It tells the
  folder apart from the empty one left behind when a drive is not mounted.
  Leave it there. If the clips are gone for good (a dead drive), make an empty
  folder at the same path with an empty file of that name in it, and they are
  treated as deleted.

Changing the folder later moves nothing: each clip is remembered where it was
saved, so keep the old folder mounted as long as you want those clips. The
size limit counts the clips in every folder together. Back the folder up too if
the clips matter to you.

## Making a models release

For maintainers. The program trusts only the files named in
`internal/models/manifest.json`, which is built into it. The script writes that
file and the two release files together:

```sh
tools/release/models.sh <models folder> <names file> <edition> <out folder>
```

The models folder and names file are those of `tools/bundle/bundle.sh`, with
`sound/`. It gives `lifercam-models-images-<edition>.tar.gz` and
`lifercam-models-sound-<edition>.tar`, each well under GitHub's limit of 2 GiB
for one file of a release. The same input gives the same files and manifest.

Then:

1. Run `go test ./internal/models` and commit the manifest.
2. Create the GitHub release tagged `models-<edition>` on the LiferCam
   repository with exactly those two files. Do this before people get the
   commit with the new manifest, or their downloads answer 404.
3. Never re-host `yolox_s.onnx`: it is fetched from YOLOX's own release.

Leave older releases in place: an older LiferCam downloads from its own.

To try a release before it is published, serve the out folder and set
`LIFERCAM_MODELS_URL` to its address.

## Not there yet

- No graphics card or Hailo support: the processor does all the work.
- The image's ffmpeg decodes on the processor only; no graphics card decoding
  is built in ([licences.md](licences.md) says what it would take). A camera
  with `hwaccel` written into `lifercam.json` by hand asks for one: with no
  card it does not start, and with an NVIDIA card passed to the container it
  would have worked with Debian's ffmpeg but not with this one. Take the line
  out, or build with `FFMPEG=debian` on a box of your own.

## What leaves the box

Nothing about your feeder. LiferCam connects to the cameras, and besides them:

- to GitHub, to download model files that are missing (above);
- to Wikipedia and iNaturalist when a bird's page is first opened, unless that
  is turned off ([species-info.md](species-info.md));
- to your own MQTT broker, if Home Assistant is turned on.

ONNX Runtime, the
library that runs the models, would by default report usage to Microsoft; that
is switched off before the library starts (`ORT_DISABLE_TELEMETRY=1`, set by the
program itself and again in the image), and a test checks that it leaves
nothing behind.
