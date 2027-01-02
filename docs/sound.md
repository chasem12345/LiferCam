# Bird names from sound

`internal/sound` names birds from sound with Perch 2.0 (Google, Apache 2.0, in
the converted and split form LiferList made; the notice to ship beside the
files is `internal/notices/texts/perch-NOTICE.txt`). The live program listens with it
(`internal/listen`), and `cmd/lcsound` runs it on files. A second model can be
chosen instead (below); Perch is the default.

## Listening in the live program

While `lifercam` watches its cameras it also listens to them. A replay does not
listen.

- **Which model:** **Name the sounds with** on the Settings page (`soundModel`
  in `lifercam.json`): `perch` (the default) or `birdnet3`, the BirdNET+ V3.0
  model (below). It applies at once: the runs open on the old model are ended
  and saved, and the other model is loaded when there is next sound to score.
  `-sound-model` sets it from the command line for that start; saving the
  Sound settings on the page replaces it.
- **Files:** for Perch the three below, in `<models>/sound/`; for `birdnet3` the
  two under "A second model", in `<models>/sound-birdnet3/`. Perch's are
  downloaded when they are missing and listening is on
  ([docker.md](docker.md), "The model files"); those of `birdnet3` are not.
  Without them the program
  works as before and the Settings page says it is not listening because they
  are missing. Files added later are noticed within a minute.
- **Switch:** **Listen for birds** on the Settings page (`sound` in
  `lifercam.json`, on unless set to false). It applies at once. Off stops the
  listening and unloads the model.
- **Sound:** the ffmpeg that watches the (small) stream decodes its first sound
  track too and hands it to the listener, so the camera is asked for that
  stream once, not twice. A listener that is behind never holds up the
  pictures: at most 10 seconds of sound wait, then the oldest is let go. A
  camera with no sound track is said to send none. It is asked again after 30
  minutes, or at once when its settings or the switch change, or when the
  watching ffmpeg is started again and finds a track.
- **Switching it on** while a camera is watched starts that camera's watching
  ffmpeg again, once, to add the sound. There are no pictures for a few
  seconds. Switching it off restarts nothing: the sound is still decoded and
  thrown away until ffmpeg is next started, and then it is left out.
- **When the sound stops the pictures:** if two starts in a row with sound give
  no picture and a start without it does, the watching goes on without sound
  and the listener opens a connection of its own. The log says so. The next
  time the watching ffmpeg is started it tries the sound once more, and if the
  sound comes the listener lets its own connection go.
- **Sound that stops by itself** while the pictures go on: the camera's state
  says the sound stopped. It comes back when the camera sends it again on the
  same connection, or when the watching ffmpeg is next started.
- **One model** at a time, for all cameras, on one thread. It is loaded when there is
  first sound to score, and unloaded when listening is off or no camera is
  left.
- **Falling behind:** at most 10 seconds of a camera's sound waits (4 windows
  of Perch, 6 of the other model). Past that the oldest
  is dropped, the runs open on that camera end, and the drop is counted. The
  window that would have joined the dropped sound to the next is lost with it.
- **Gaps:** a stream that stops, or a pause of more than 4 seconds, ends the
  runs, so no run spans it. Each window is timed by the clock when its sound
  was read, which is later than when the bird sang by the camera's delay.
- **Place:** a species with no record in the state is dropped, with no asking.
  With a country and no state, the country's list decides. With no place
  nothing is dropped. The `species` setting's list does not apply to sound.
- **Rare this month:** a bird that is rare in the state in this month has to
  be heard more clearly (below). Settings counts the sounds left out by these
  two rules.
- **An unlikely bird** has to be heard twice (below).
- **Stored:** table `heard`: run, camera, species, start, end, best p, number
  of windows, and whether it is held. A run is written when it ends (so a bird singing now is not on
  the page yet), and at shutdown. Nothing clears these rows. Each run also
  keeps a short recording (below).
- **A detection:** each run of a live run is one detection of a bird heard,
  as a visit is one of a bird seen. A held run (the rare-bird rule), a run
  taken out (Not this bird), a replay's run and a species answered Never are
  not detections.
- **Counting:** a species heard waits for your yes on the Check page, as a
  species first seen does. Until then its detections are shown (in the day's
  feed, on its tile marked "Waiting for your yes", on its species page) but
  count nowhere. After the yes they count everywhere visits count: the day's
  detections, species and heard numbers, the Feeder list, summaries (times
  heard, species, new species first heard, rows), how regular a species is and
  "back after N days" (a day counts when it was seen or heard). The first start
  of this version answered yes once for every species already heard, so an
  update does not fill the Check page.
- **Pages:** seen and heard are shown side by side, in two colours (blue for
  seen, amber for heard). Today has a Heard card, one line a species, with
  **Listen**, and counts detections, species seen or heard, seen and heard. Its
  feed puts every visit and every bird heard in one list, newest first, each
  sound a card with its picture, a player, **Save**, **Not this bird** and
  **Never name this here**; **All**, **Seen** and **Heard** narrow it. While
  the feed has a sound, the page reloads itself only when none is playing.
  `/heard?day=` opens each species to its runs, with the picture of the sound,
  a player, **Raw sound** and **Save**; that page does not reload itself. A
  visit page says what its camera heard from 30 seconds before the visit to 30
  seconds after, and links to the day's sounds; a species page gives times
  heard and last heard beside its visits, draws them on its charts, and plays
  the 5 newest; the Feeder list has a tile for every species answered yes,
  seen or heard, and a **Heard** filter. The Check page shows a species heard
  with its best sounds: Yes counts them, No takes them all out (with Never if
  ticked), and either can be undone. Settings and `status.json` say per camera
  whether it is listening, with windows scored and dropped.
- **A wrong one:** **Not this bird** takes one run out of every list and number.
  The row and recording stay, marked (`heard.not_bird_ms`); Undo on the line
  at the top, or **Put back** at the foot of the day's page, restores it.
  **Never name this here** is the Check page's "never" answer for the species,
  so it applies to sound and pictures alike, and is undone the same way or on
  the Feeder list. No recording is made for a species while it is ruled out.
- **Not done, on purpose for now:** what is heard does not help name pictures
  (it changed as many names for the worse as for the better when tried).

## Microphones

A microphone can be added without a camera: **Add a microphone** on the
Settings page, under **Sound**. It has no picture. What it hears is saved under
its name, so every camera and microphone needs a name of its own. There are two
kinds:

- **Network address:** any sound stream on the network, for example
  `rtsp://192.168.1.50:8554/yard` or `http://192.168.1.50:8000/audio.mp3`. A
  camera used only for its sound can be added this way. A user name and
  password go in their own boxes.
- **USB microphone on this computer:** choose it from the list. In Docker the
  container has to be given the sound devices first
  ([docker.md](docker.md), "A USB microphone"). Without Docker, the program's
  user has to be in the `audio` group.

**What is listened to:** each camera's page has **Listen to this camera's
sound**, and each microphone has **Listen to this microphone**. Both are on
unless you turn them off. Saving a camera's switch starts that camera again.
**Listen for birds** still turns all listening off.

In `lifercam.json`:

```json
"cameras": [{ "name": "feeder", "url": "rtsp://...", "listen": false }],
"mics": [
  { "name": "yard", "url": "rtsp://192.168.1.50:8554/yard" },
  { "name": "porch", "url": "alsa:plughw:CARD=Device,DEV=0" }
]
```

`alsa:` is followed by an ALSA device; `alsa:default` can be written by hand. A
copy started with `-camera` listens to that camera only, and to no microphone.
A visit's page shows what its own camera heard; what a microphone hears is on
Today and the Heard page.

## The Sound page: listen and tune

**Listen and tune** on the Settings page, under **Sound** (`/sound`), plays one
camera or microphone and draws its spectrogram (0 to 16 kHz, linear, the last 20
seconds), with its level, its background level and the birds heard while the
page is open (a name appears once that stretch of song has ended). **As it
arrives** and **As the model hears it** switch between the sound with and
without the filter. Press **Start** first: a browser plays nothing without it.
Two people may listen to one source at a time.

The page hears what the program already reads. A source that is not being
listened to (switched off, or the model files are missing) is opened for as long
as the page plays it.

Each source has three settings, `soundFilter` in `lifercam.json`:

```json
"mics": [{ "name": "yard", "url": "rtsp://...", "soundFilter": { "highpassHz": 200, "lowpassHz": 10000, "denoise": 1 } }]
```

- `highpassHz` cuts what is lower (100, 150, 200, 300, 500 or 800 on the page),
- `lowpassHz` cuts what is higher (8000, 10000 or 12000),
- `denoise` takes away steady noise by spectral subtraction (1 light, 2
  medium, 3 strong). The sound comes out 32 ms late and it needs a few seconds
  to learn the noise.

All three start off: filters like these were measured to lose birds on a test
feeder, and can make the model name birds that are not there. On three and a
half hours of feeder sound every setting lost birds; a low-pass at 10 kHz lost
the fewest, and taking away steady noise, at every strength, brought species
the unfiltered sound never had. **Try** changes
only what the page plays; **Save for this source** also changes what the model
hears, within a few seconds and without starting the camera again. The
recordings kept of heard birds stay as the sound arrived. The list of birds
heard over the following days is the real test.

## A bird that is unlikely here has to be heard twice

LiferCam's own rule, for both models (`sound.OneOff`). Each gives a passing
score now and then to a bird that is seldom recorded in the place, in one
window and never again.

- **Unlikely:** under 0.002 of the state's records for the month (one record in
  500), by the same `share` as the rule above (`sound.UnlikelyShare`). With no
  table for the state and month nothing is unlikely and the rule does nothing.
  A species with no record in the state is never heard at all, as before.
- **It counts** once it has been heard in at least 2 windows
  (`sound.ConfirmWindows`) that share no sound, within 10 minutes
  (`sound.ConfirmWithin`) on one camera. Two windows side by side overlap by
  half and are one hearing. Both may be in one run when it has 3 or more
  windows; two separate runs never share sound.
- **Until then it is held:** saved with `heard.held = 1`, with its recording,
  and logged ("held until heard again"). It is on no page, in no number, is not
  sent to Home Assistant, and its recording is not one of those kept back from
  clearing. A second hearing in time releases both, and Home Assistant is then
  told. Held rows are never deleted, so they can be looked over:
  `SELECT * FROM heard WHERE held=1`.
- What was held before a restart is not released by a hearing after it.
- Likely species are not touched.

The line is twice the rare-bird rule's 0.001 on purpose. Of four one-off birds
seen on the bench on 26 Dec in Oklahoma, only the Lapland Longspur (share
0.0008) is under 0.001; Mountain Bluebird is 0.0010, Sandhill Crane 0.0016 and
Least Sandpiper 0.0018. It was chosen with those four in hand and nobody has
checked the recordings by ear, so it is a first setting. A bird that really
calls once (a flyover) is lost to the lists, though its row and recording stay.

One call on a window's edge is in two windows, which is why those do not
count twice: on the bench a Least Sandpiper passed that way. A call longer
than a window can still pass, as can a mistake the model makes twice.

## The sound of a heard bird

- **What is kept:** from 1 s before the run to 1 s after, at most 20 s; of a
  longer run, the 20 s around its best-scoring window. Less where the stream
  starts, stops or has a gap. Recordings are made whether or not video clips
  are on.
- **How:** each ear holds its newest 40 s of sound (about 2.5 MB). Sound is
  found in it by counting samples, not by the clock. A long run's best part is
  set aside before it is written over. When a run has been saved its sound is
  cut and queued (at most 8 waiting) for one goroutine that writes the files;
  if that is behind, the sound is skipped, never the scoring.
- **File:** AAC in `.m4a`, 16 kHz mono, 48 kb/s, made by ffmpeg with its own
  `aac` encoder (the image's ffmpeg and Debian trixie's, on the bench, both
  have `aac`; neither has libfdk). On a test recording it was within 0.3 to 0.45 dB of
  its source between 1 and 8 kHz, against about 0.9 dB at 32 kb/s. About 6 KB
  a second.
- **Picture:** a `.png` beside it, 640 x 160, 0 to 8 kHz from the bottom, made
  in Go when the recording is (the samples are in hand then). Its dark-to-light
  scale is each clip's own.
- **Cleaned up, and raw:** only the raw sound is stored. The cleaned version is
  made when it is played: ffmpeg's `highpass` at 1 kHz (2 poles, so 12 dB an
  octave; a low voice such as a dove's is quieter, not gone), then one gain for
  the whole clip, at most 40 dB, so nothing pumps (`dynaudnorm` and `loudnorm`
  moved their gain by 9 to 28 dB on test recordings). It is sent as a 16 kHz
  WAV, about 32 KB a second; the last 8 are held in memory.
- **Clearing:** recordings go with the video clips: older than
  `keepClipDays`, and oldest first of both kinds while they are over
  `clipMaxGB`. The first and the newest recording of each heard species are
  kept back, as the video clips of each species' first and newest visit are; a
  recording marked "Not this bird" holds no such place. They still count
  towards the room. The row stays.

## The files

In a folder such as `~/lifercam/models/sound`:

| File | In | Out |
|---|---|---|
| `perch_v2_backbone_f32.onnx` | `inputs` float32 [1,160000] | `spatial_embedding` [1,16,4,1536] (`embedding` is not used) |
| `head_birds_f16.onnx` | `spatial_embedding` | `label` float32 [1,10298] logits |
| `perch-avilist.json` | | which AviList species each output means |

Loading checks the tensor names, the map's hash and that the head is as wide as
the map.

## A bird that is rare here this month

LiferCam's own rule, not LiferList's. LiferList scores a recording somebody
uploaded and will look at. A box listens all day with nobody watching, and the
model now and then gives a passing score to a bird that does not belong: in the
first night and morning at an Oklahoma feeder in December it stored a Bobolink
five times (best p 0.75), a Red Crossbill, a Snow Bunting, a Barn Swallow, a
Common Nighthawk and a Mississippi Kite.

The rule (`sound.RareFloor`, wired in `cmd/lifercam/place.go`):

- `share` = (the species' records in the state in this month + 1) / all records
  in the state in this month, from the place's tables.
- From a share of 0.001 (one record in a thousand) the floor is the usual 0.5.
- Below that the floor is `0.001 / (0.001 + share)`: the p at which the model's
  odds make up for how much rarer the bird is. Ten times rarer needs 0.91, a
  hundred times rarer 0.99.
- The one added record keeps a small table from ruling a bird out: with no
  record among 3,000 the floor is 0.75, among a million it is 0.999.
- It applies to each window. With no table for the state and month (no state,
  or an area outside the pack) every species has the usual floor.

Measured on the live run's first 120 stored runs (25 and 26 Dec 2026, Oklahoma,
December table of 1,093,314 records): 14 runs of 8 species dropped, all of them
birds with under 600 December records in the state; 106 runs of 18 species
kept, every one a bird with over 800. Every species the camera also saw kept
its usual floor: the rarest of them has a share of 0.0012.

The camera's sound of the whole morning of 26 Dec (6:45 to 10:15 am, 4,905
windows) scored afterwards with `lcsound`: 547 windows had a species at 0.5 or
more, 32 species. The rule drops 23 windows of 8 species (Red Crossbill 6
windows up to 0.83, Bobolink 5, Redpoll 5, Black-capped Chickadee 3, and one
each of Marsh Wren, Pectoral Sandpiper, Snow Bunting and Common Raven) and
keeps 524. What it cannot catch is a bird that is common in the state and
unlikely in a garden: a Least Sandpiper and a Greater Yellowlegs each passed
once at 0.6 to 0.7. Those are for **Not this bird** and **Never name this
here**.

Nobody had listened to these recordings when the rule was set, so it rests on
what is likely in the place, not on a check by ear.

## The contract

LiferList's rules, so both give the same answer for the same sound.

- Sound is 32 kHz mono, int16 / 32768. Files and streams are decoded by ffmpeg
  with `aresample=32000,aformat=sample_fmts=s16:channel_layouts=mono`.
- A window is 5 s; a new one starts every 2.5 s. (The other model: 3 s, every
  1.5 s. A run's window count and length come from the model's shape.)
- Each window is scaled **after cutting** so its peak is 0.25 (float32
  arithmetic). A window of zeros is left alone. The graph does not normalise.
- `p = sigmoid(0.97 * logit - 10)`. A species takes the best of its labels; a
  label with `also` gives its score to both species.
- A species is heard in a window at `p >= 0.5` (the floor).
- Consecutive windows with a species are one run; one window without it ends
  the run. A run goes from its first window's start to its last window's end,
  and its `p` is the best of them.
- A **file**: every full window, plus one taken from the end when more than 1 s
  is left over; a file under 5 s is one window padded with zeros, and its run
  ends with the file.
- A **stream**: every 2.5 s of new sound gives the newest 5 s; there is no tail
  window. A run is reported when the first window without it has been scored,
  or at `Break` (the stream stopped or has a gap).
- LiferList keeps at most 60 runs per recording (`sound.Cap`); LiferCam applies
  no cap by itself.

Two extras, both off unless asked for:

- **Species filter:** a hard keep or drop, applied before the floor.
- **Quiet gate** (`-quiet`), for measuring only: skips a window whose peak
  before scaling is below a number. Scaling brings near-silence to full level
  and the model has no "nothing" class, so this is worth measuring on real
  feeder sound. A skipped window ends runs like any window without a hit.

## lcsound

```sh
. ~/lifercam/env.sh
go build -o ~/lifercam/bin/ ./cmd/lcsound
lcsound -models ~/lifercam/models/sound -names ~/lifercam/config/bird_names_v2026.json \
        [-threads N] [-floor 0.5] [-top 5] [-allow ids.txt] [-quiet 0.01] [-csv out.csv] file...
```

Any sound or video file ffmpeg can read; it is streamed, so length does not
change the memory used. It prints each run (time into the file, id, names, p),
a summary per file (windows, runs, window peaks, species heard with their best
p and number of windows, and the `-top` best species whether heard or not),
then the time per window, the wall time and this process's peak memory.
`-allow` is a text file of species ids, one a line. `-csv` has one row per
window and species with `p >= 0.1`.

More flags, for measuring:

- `-places <places.pack> -labels <picture models folder> -country US
  -state US-OK -month 12` filters by the place as the live program does (the
  two rules above: `sound.HeardHere`, `sound.HeardFloor`). With it a species'
  floor is never under 0.5, whatever `-floor` says.
- `-filter "highpass=f=150"` puts an ffmpeg `-af` chain before the resampling
  to 32 kHz mono. The live program uses no ffmpeg filter.
- `-highpass 200 -lowpass 10000 -denoise 1` applies the Sound page's filter
  (the same code as the live program, `internal/soundfilter`) before scoring,
  so a saved recording can be scored with and without. Takes effect with
  `-noise` too.
- `-windows out.jsonl` writes one line a window: its times, peak, the model's
  time and the best `-windows-top` species with p and the floor each needs, so
  two runs can be compared window by window.
- `-noise file...` (no model needed, takes `-filter` too) measures the quietest
  tenth of a recording, second by second: third-octave band levels, standing
  tones and mains hum at 60 Hz and its harmonics.

## A second model

The live program with `soundModel` set to `birdnet3`, and
`lcsound -model birdnet3 -models <folder>`, score with the BirdNET+ V3.0 model
(Apache-2.0, K. Lisa Yang Center / TU Chemnitz; Zenodo record 24362980, version
3.0.1). No image ships it, and it is not the default: whether to switch has not
been decided. It hears more on the bench, but nobody has checked by ear which
of the two is right more often. Its acceptable-use policy asks other programs not to use its name as if it endorsed
them, so it is credited as a model and no LiferCam feature is named after it.

The folder (`<models>/sound-birdnet3/` for the live program) holds
`BirdNET+_V3.0_Global_12K_FP32.onnx`, the publisher's licence
and use policy, and `birdnet3-avilist.json`, made from the publisher's labels:

```sh
go run ./tools/birdnet3map -labels BirdNET+_V3.0_Global_12K_Labels.csv \
    -names bird_names_v2026.json -crosswalk splits.json \
    -out birdnet3-avilist.json
```

- **In:** `input` float32 [batch, samples], 32 kHz mono in [-1, 1], any length.
  LiferCam gives it 3 s windows every 1.5 s, with no peak scaling (the
  publisher asks for none).
- **Out:** `predictions` [batch, 11725], already a sigmoid, so no calibration;
  `embeddings` [batch, 1280] is not used.
- **The floor** is the same 0.5 as Perch's. That both run from 0 to 1 does not
  make 0.5 mean the same thing in both; that is for measuring.
- **Labels:** birds are matched to our species by scientific name. Everything
  else (insects, frogs, mammals, engines and so on) is left out.

## Tests

`go test ./internal/sound ./internal/soundfilter ./internal/listen ./cmd/lcsound`
needs no model.
`./internal/soundclip` tests the picture without anything, and the recording and
cleaning when ffmpeg is installed.
With `-places`, `lcsound` also applies the one-off rule, file by file: a held
run is marked `(held)` and a summary lists what was held.

`LIFERCAM_SOUND_MODELS=<folder>` adds the tests on the real files, and
`LIFERCAM_SOUND_V3=<folder>` those on the second model's. With
`LIFERCAM_MEDIAMTX=<binary>` and `LIFERCAM_SOUND_FILE=<recording with a bird>`
as well, `internal/listen` listens to a test stream through a stop and a start.
`tools/soundref/soundref.py` does the same work with Python's ONNX Runtime and
numpy; its first lines say how to run it and compare.

The measurements behind this page are kept by the maintainers and are not
part of the public repository.
