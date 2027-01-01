# Third-party notices

What LiferCam is made with that is not its own. The licence and notice texts are
in `texts/` beside this file (in the Docker image, in `/usr/share/doc/lifercam/`)
and on the program's own **Open-source notices** page (`/notices`).

Written by `go test ./internal/notices -update`. Do not edit by hand.

## In the program

Built into LiferCam itself.

| Part | Version | Used for | Licence | Credit | Texts |
|---|---|---|---|---|---|
| [Go](https://go.dev/LICENSE) | 1.27.4 | The language's runtime and standard library | BSD-3-Clause | The copyright lines are in the licence text. | `go/Go.txt` |
| [github.com/dustin/go-humanize](https://pkg.go.dev/github.com/dustin/go-humanize@v1.1.0) | v1.1.0 | Used by the database | MIT | The copyright lines are in the licence text. | `go/github.com_dustin_go-humanize.txt` |
| [github.com/google/uuid](https://pkg.go.dev/github.com/google/uuid@v1.6.0) | v1.6.0 | Used by the database | BSD-3-Clause | The copyright lines are in the licence text. | `go/github.com_google_uuid.txt` |
| [github.com/remyoudompheng/bigfft](https://pkg.go.dev/github.com/remyoudompheng/bigfft@v0.0.0-20230129092748-24d4a6f8daec) | v0.0.0-20230129092748-24d4a6f8daec | Used by the database | BSD-3-Clause | The copyright lines are in the licence text. | `go/github.com_remyoudompheng_bigfft.txt` |
| [golang.org/x/image](https://pkg.go.dev/golang.org/x/image@v0.48.0) | v0.48.0 | Resizing pictures | BSD-3-Clause | The copyright lines are in the licence text. | `go/golang.org_x_image.txt` |
| [golang.org/x/sys](https://pkg.go.dev/golang.org/x/sys@v0.50.0) | v0.50.0 | System calls, for the database | BSD-3-Clause | The copyright lines are in the licence text. | `go/golang.org_x_sys.txt` |
| [modernc.org/libc](https://pkg.go.dev/modernc.org/libc@v1.80.1) | v1.80.1 | The C library the database is translated against | BSD-3-Clause | The copyright lines are in the licence text. | `go/modernc.org_libc.txt` |
| [modernc.org/mathutil](https://pkg.go.dev/modernc.org/mathutil@v1.7.1) | v1.7.1 | Used by the database | BSD-3-Clause | The copyright lines are in the licence text. | `go/modernc.org_mathutil.txt` |
| [modernc.org/memory](https://pkg.go.dev/modernc.org/memory@v1.12.1) | v1.12.1 | Used by the database | BSD-3-Clause | The copyright lines are in the licence text. | `go/modernc.org_memory.txt` |
| [modernc.org/sqlite](https://pkg.go.dev/modernc.org/sqlite@v1.64.0) | v1.64.0 | The database: SQLite, translated to Go | BSD-3-Clause | The copyright lines are in the licence text. | `go/modernc.org_sqlite.txt` |
| [SQLite](https://sqlite.org/copyright.html) | 3.54.1 | The database itself, inside modernc.org/sqlite | Public domain | No credit is required. Its statement is with modernc.org/sqlite above. |  |
| [musl libc, go-netdb and nixpkgs material](https://musl.libc.org/) |  | Code carried inside modernc.org/libc | MIT | Rich Felker and others (musl), and the authors named in the text with modernc.org/libc above. |  |
| [AVONET](https://doi.org/10.6084/m9.figshare.16586228.v7) | v7 | Diet, habitat and migration on a bird's page | CC-BY-4.0 | Tobias et al. (2022). Modified: three columns, as letters. | `avonet-NOTICE.txt` |
| [Natural Earth](https://www.naturalearthdata.com/about/terms-of-use/) | 5.1.2 | The middle of each country and state, for sunrise and sunset | Public domain | No credit is required. Modified: one point for each area. | `natural-earth-NOTICE.txt` |
| [NOAA Solar Calculator equations](https://gml.noaa.gov/grad/solcalc/calcdetails.html) |  | Sunrise and sunset | Public domain (United States government) | NOAA Global Monitoring Laboratory. NOAA does not endorse LiferCam. |  |

## In the models folder

Model and data files that LiferCam reads. They are not inside the program.

| Part | Version | Used for | Licence | Credit | Texts |
|---|---|---|---|---|---|
| [YOLOX-S](https://github.com/Megvii-BaseDetection/YOLOX) | 0.1.1rc0 | Finds birds in the picture | Apache-2.0 | Megvii, Base Detection. Not modified. Trained on COCO. | `yolox-NOTICE.txt`, `apache-2.0.txt` |
| [BioCLIP 2](https://huggingface.co/imageomics/bioclip-2) | 2957b322 | Names a bird from its picture | MIT | Imageomics Institute and others. Modified: converted to ONNX and to 8 bits. | `bioclip2-NOTICE.txt`, `bioclip2-LICENSE.txt` |
| [Perch 2.0](https://www.kaggle.com/models/google/bird-vocalization-classifier) | perch_v2_cpu 1 | Names a bird from its sound (optional) | Apache-2.0 | Copyright 2025 Google, LLC. Modified: converted to ONNX, split and pruned. | `perch-NOTICE.txt`, `apache-2.0.txt` |
| [AviList](https://doi.org/10.2173/avilist.v2026) | v2026 | Bird names and species ids | CC-BY-4.0 | AviList Core Team (2026). Modified: a few columns, in another format. | `avilist-NOTICE.txt` |
| [eBird Observation Dataset, through GBIF](https://doi.org/10.15468/aomfnb) | accessed 2026-11-27 | Which birds are likely in your state this month | CC-BY-4.0 | Cornell Lab of Ornithology and the authors named in the notice. Modified: species counts only. | `place-lists-NOTICE.txt` |

## In the Docker image

Added when LiferCam is run as a container.

| Part | Version | Used for | Licence | Credit | Texts |
|---|---|---|---|---|---|
| [ONNX Runtime](https://github.com/microsoft/onnxruntime) | 1.30.0 | Runs the models | MIT | Copyright (c) Microsoft Corporation. Not modified. Its own third-party notices are included. | `onnxruntime-NOTICE.txt`, `onnxruntime-LICENSE.txt`, `onnxruntime-ThirdPartyNotices.txt` |
| [FFmpeg](https://ffmpeg.org/releases/ffmpeg-7.1.6.tar.xz) | 7.1.6 | Reads the cameras and makes clips, as a separate program | LGPL-2.1-or-later | The FFmpeg developers. Not modified. Based in part on the work of the Independent JPEG Group. | `ffmpeg-NOTICE.txt`, `ffmpeg-LGPL-2.1.txt` |
| [ALSA library (alsa-lib)](https://sources.debian.org/src/alsa-lib/) |  | Lets FFmpeg record from a USB microphone | LGPL-2.1-or-later | Jaroslav Kysela, Abramo Bagnara and the ALSA developers. Not modified; Debian's package. | `ffmpeg-LGPL-2.1.txt` |
| [Debian](https://www.debian.org/) | trixie | The system under the container | Each package's own | The Debian project and the authors of each package. | `debian-NOTICE.txt` |

## Fetched while it runs

Not shipped. A box fetches these from the sites when a bird's page is opened, unless that is turned off.

| Part | Version | Used for | Licence | Credit | Texts |
|---|---|---|---|---|---|
| [Wikipedia text](https://www.wikipedia.org/) |  | A short text about a bird | CC-BY-SA-4.0 | Wikipedia's contributors, linked under each text. | `species-info-NOTICE.txt` |
| [iNaturalist photos](https://www.inaturalist.org/) |  | Reference photos of a bird | CC0-1.0, CC-BY-4.0 or CC-BY-SA-4.0 | Each photographer, credited under the photo. | `species-info-NOTICE.txt` |

## Used to test LiferCam

Not part of LiferCam and not shipped with it.

| Part | Version | Used for | Licence | Credit | Texts |
|---|---|---|---|---|---|
| [MediaMTX](https://github.com/bluenviron/mediamtx) |  | A test camera stream | MIT |  |  |
| [Eclipse Mosquitto](https://github.com/eclipse-mosquitto/mosquitto) |  | A test MQTT broker | EPL-2.0 OR BSD-3-Clause |  |  |
| [Home Assistant](https://github.com/home-assistant/core) |  | Tests of the Home Assistant link | Apache-2.0 |  |  |
