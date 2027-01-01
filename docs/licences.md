# Licences: what LiferCam is made with

Every third-party part, its licence, and where that was read. Read on
26 December 2026. This is a record of what the licence texts say. It is not
legal advice.

The notice texts, and the list the program shows on `/notices`, are in
`internal/notices` (see "Keeping this right" at the end).

**Read** says how much to trust a row:

- **verbatim**: the file or page was fetched from its owner and the words
  quoted are in it.
- **second-hand**: the owner's page refused the fetch. The words come from a
  search summary or another site. Check by hand in a browser before relying on
  them.

## LiferCam's own licence

LiferCam is free software under the GNU Affero General Public License,
version 3 (`AGPL-3.0-only`); the text is in `LICENSE`. In short: anyone may
use, study, change and share it. Whoever hands out a copy, changed or not,
must hand out its source under the same licence. Whoever changes it and lets
other people use the changed copy over a network (its web page) must offer
those people the changed source (section 13). The program's own page links to
its source for that reason.

Every part the program is built from is under a licence that may be combined
with AGPL-3.0: BSD, MIT, Apache 2.0 (compatible with version 3 of the GPL
family) and public domain. FFmpeg and ONNX Runtime run beside it and keep
their own licences.

**Models under non-commercial or AGPL terms.** The owner's counsel advised
(December 2026) that, while LiferCam is free and open source and LiferList is
only an optional link, models released for non-commercial use may be used.
Nothing of LiferCam is sold: LiferList charges for access to its API as a
whole, not for anything in LiferCam. No such model is in use yet. Each one,
when tried, gets a row below with its licence read from its own page, and
the program tells the user which models it runs and under which terms.

## Open points, most serious first

1. **Handing out the image: ffmpeg is LGPL now, Debian's own packages are
   not settled.** Since 26 December 2026 the image holds an ffmpeg built from
   FFmpeg's release with no GPL and no nonfree part (see "ffmpeg in the image"
   below). The rest of the image is still Debian, which holds GPL and LGPL
   programs (bash, coreutils and many more). Handing someone the built image
   hands them those too, and GPL v2 section 3 asks for their source with it,
   or a written offer of it valid for three years. *Settles it:* gather the
   Debian source packages for each release that is handed out and offer them
   from the same place, or counsel. A person who builds the image from our
   Dockerfile downloads Debian and FFmpeg themselves.
   Counsel should also see the OpenSSL point under "ffmpeg in the image".
2. **BioCLIP 2 and Perch 2.0 learned partly from non-commercial material.**
   Their weights are MIT and Apache 2.0. BioCLIP 2's training set holds
   pictures under many Creative Commons licences, NC ones among them (the GBIF
   snapshot is CC BY-NC, FathomNet CC BY-NC-ND), and it starts from LAION-2B
   CLIP weights (MIT), whose card calls any deployed use "out of scope" (advice,
   not a licence term). Perch 2.0 was trained on Xeno-canto, iNaturalist, the
   Animal Sound Archive and FSD50k, many of whose recordings are NC. While
   LiferCam is free and nothing of it is sold, counsel's advice above covers
   this.
3. **YOLOX: no licence is stated for the weights.** The repository is Apache
   2.0. Its README and the 0.1.1rc0 release say nothing about the released
   weight files. The question is open as
   [issue 1915](https://github.com/Megvii-BaseDetection/YOLOX/issues/1915)
   (November 2026), with no answer from a maintainer. The weights were trained
   on COCO, whose images are Flickr users' and "Use of the images must abide by
   the Flickr Terms of Use". *Settles it:* an answer from Megvii, or counsel;
   or train our own finder on data with clear terms.
4. **Attribution of the country lists is thin.** The pack's country lists come
   from many GBIF datasets under CC0 and CC BY. CC BY asks for each creator to
   be credited. The credit names only the eBird dataset, and GBIF's guidance
   asks for a DOI of the download or a derived dataset. *Settles it:* register
   a GBIF derived dataset (or keep the download's DOI) and cite it in the
   credit.
5. **The names file's origin is not proven here.** Its edition is "v2026" and
   it has 11,172 species, as AviList v2026 does. It was made by LiferList,
   whose code was not read. If any name in it came from another list (eBird or
   Clements, for one), that list's terms apply too. *Settles it:* the owner
   confirms how `bird_names_v2026.json` is built.
6. **Read second-hand:** AviList's licence page for v2026, iNaturalist's terms,
   GBIF's citation guidance and data user agreement. All four sites refused
   automated fetches. iNaturalist's terms are reported to forbid using its data
   to train commercial models; LiferCam trains nothing. *Settles it:* open them
   in a browser.
7. **Patents on video and sound formats** (H.264, H.265, AAC) are separate
    from copyright licences. FFmpeg's legal page says owners of such patents
    may ask for licences from products. LiferCam's sound clips are encoded as
    AAC. The ffmpeg in
    the image holds FFmpeg's H.264, H.265 and AAC decoders and its AAC encoder.
    Building it LGPL does nothing about patents. *Settles it:* counsel.
8. **Code taken from LiferCull and LiferList** (naming, place weighting, the
    ONNX wrapper's shape, sound rules, the look of the page) is the same
    owner's, who publishes it here under AGPL-3.0. Those repositories were not
    read, so nothing here says they hold no third-party code.

The tracker's assignment routine (`internal/track/assign.go`) was written
again on 26 December 2026 from Munkres' published method, because the earlier
version looked like a CC BY-SA code listing. The model bundle's notices are
LiferCam's own, made from `internal/notices/texts/` by `tools/bundle`.

## In the program

Go and every module in `lifercam` and `lcplaces` (`go list -deps`, checked by a
test). Each module's licence file was compared byte for byte with the same file
at that version in its repository; all matched.

"Binary" below means: a distributed program must carry the copyright lines and
the licence text. LiferCam does, on `/notices` and in the image. The BSD
quote is "Redistributions in binary form must reproduce the above
copyright notice"; the MIT quote is "The above copyright notice and this
permission notice shall be included in all copies or substantial portions of
the Software."

| Part, version | Used for | SPDX | Read at | Read | Must carry, done? |
|---|---|---|---|---|---|
| Go runtime and standard library 1.27.4 (with its copies of `golang.org/x`) | everything | BSD-3-Clause | https://raw.githubusercontent.com/golang/go/go1.27.4/LICENSE and `PATENTS` | verbatim, BSD | Binary. Yes |
| `golang.org/x/image` v0.48.0 | resizing | BSD-3-Clause | https://raw.githubusercontent.com/golang/image/v0.48.0/LICENSE | verbatim, BSD | Binary. Yes |
| `golang.org/x/sys` v0.50.0 | system calls | BSD-3-Clause | https://raw.githubusercontent.com/golang/sys/v0.50.0/LICENSE | verbatim, BSD | Binary. Yes |
| `modernc.org/sqlite` v1.64.0 | database | BSD-3-Clause | https://gitlab.com/cznic/sqlite/-/raw/v1.64.0/LICENSE and `LICENSE-3RD-PARTY.md` | verbatim, BSD | Binary, with the third-party file. Yes |
| SQLite 3.54.1 (translated, inside the above) | database | public domain | the same repository, `LICENSE-SQLITE` | verbatim: "dedicated to the public domain by the authors" | Nothing |
| `modernc.org/libc` v1.80.1 | database | BSD-3-Clause | https://gitlab.com/cznic/libc/-/raw/v1.80.1/LICENSE | verbatim, BSD | Binary, with its third-party file. Yes |
| musl, go-netdb, nixpkgs material (inside libc) | database | MIT | `LICENSE-3RD-PARTY.md` of the module | verbatim: "musl as a whole is licensed under the following standard MIT license" | Binary. Yes |
| `modernc.org/mathutil` v1.7.1 | database | BSD-3-Clause | https://gitlab.com/cznic/mathutil/-/raw/v1.7.1/LICENSE | verbatim, BSD | Binary. Yes |
| `modernc.org/memory` v1.12.1 | database | BSD-3-Clause | https://gitlab.com/cznic/memory/-/raw/v1.12.1/LICENSE (and its `LICENSE-GO`, `LICENSE-MMAP-GO` in the module) | verbatim, BSD | Binary. Yes |
| `github.com/dustin/go-humanize` v1.1.0 | database | MIT | https://raw.githubusercontent.com/dustin/go-humanize/v1.1.0/LICENSE | verbatim, MIT | Binary. Yes |
| `github.com/google/uuid` v1.6.0 | database | BSD-3-Clause | https://raw.githubusercontent.com/google/uuid/v1.6.0/LICENSE | verbatim, BSD | Binary. Yes |
| `github.com/remyoudompheng/bigfft` 24d4a6f8daec | database | BSD-3-Clause | https://raw.githubusercontent.com/remyoudompheng/bigfft/24d4a6f8daec/LICENSE | verbatim, BSD | Binary. Yes |
| AVONET, figshare version 7 (packed `traits.tsv`) | diet, habitat, migration | CC-BY-4.0 | https://api.datacite.org/dois/10.6084/m9.figshare.16586228.v7 | verbatim: "Creative Commons Attribution 4.0 International" | Credit, licence link, say it was changed. Yes |
| Natural Earth 5.1.2 (packed `middles.tsv`) | sunrise place | public domain | https://www.naturalearthdata.com/about/terms-of-use/ | verbatim: "No permission is needed to use Natural Earth. Crediting the authors is unnecessary." | Nothing. Credited anyway |
| NOAA Solar Calculator equations (`internal/sun`) | sunrise, sunset | public domain | https://gml.noaa.gov/about/disclaimer.html | verbatim: "The information on government servers are in the public domain, unless specifically annotated otherwise" | No claim of NOAA's endorsement. Yes |

`modernc.org/sqlite` also has `sqlite-vec` (MIT); it is linked only when its
package is imported, and LiferCam does not import it. Its text is carried
anyway.

The tracker's assignment routine was written again from the published method (see above).

## In the models folder (not in the program, the repository or the image)

The program downloads these when they are missing: YOLOX from its own release,
the rest from LiferCam's models release on GitHub, each part with its notices
and licence texts in the same file.

| Part, version | Used for | SPDX | Read at | Read | Must carry, done? |
|---|---|---|---|---|---|
| YOLOX-S `yolox_s.onnx`, release 0.1.1rc0 (compared with the release asset: the same bytes) | finds birds | Apache-2.0 (code; weights not stated) | https://raw.githubusercontent.com/Megvii-BaseDetection/YOLOX/0.1.1rc0/LICENSE , the README beside it, https://api.github.com/repos/Megvii-BaseDetection/YOLOX/releases/tags/0.1.1rc0 | verbatim: "Apache License Version 2.0" | Licence text, copyright line. In `/notices`: yes. In the folder: yes, from `tools/bundle` |
| COCO (training data of YOLOX; nothing of it shipped) | | annotations CC-BY-4.0; images not the consortium's | https://github.com/cocodataset/cocodataset.github.io `dataset/termsofuse.htm` (the source of cocodataset.org) | verbatim: "The COCO Consortium does not own the copyright of the images." | Nothing shipped |
| BioCLIP 2, model revision 2957b322 (vision tower int8, text rows, labels) | names birds | MIT | https://huggingface.co/imageomics/bioclip-2/raw/2957b322090f9cb17ae72c71981c7218a28d81e0/README.md and https://raw.githubusercontent.com/Imageomics/bioclip-2/49e1cf50e0341ed41d13353d23cbf963bdb1293a/LICENSE | verbatim: "License: MIT"; the repository: "BioCLIP 2 is released under the MIT License." | Copyright lines and permission notice. Yes in `/notices`; the folder has the file |
| TreeOfLife-200M (its training data) | | compilation CC0; images mixed, some NC | https://huggingface.co/datasets/imageomics/TreeOfLife-200M/raw/main/README.md | verbatim: "The data (images and text) contain a variety of licensing restrictions mostly within the CC family." | Nothing shipped. Point 2 |
| CLIP ViT-L/14 LAION-2B (its starting weights) | | MIT | https://huggingface.co/laion/CLIP-ViT-L-14-laion2B-s32B-b82K/raw/main/README.md | verbatim: "license: mit" | Covered by the BioCLIP 2 notice. Point 2 |
| Perch 2.0, `perch_v2_cpu` version 1, converted and split (optional) | names birds by sound | Apache-2.0 (weights and code) | weights: https://www.kaggle.com/api/v1/models/google/bird-vocalization-classifier/get (and the model page's licence section); code: https://raw.githubusercontent.com/google-research/perch/main/LICENSE and `perch-hoplite` | verbatim: `"licenseName": "Apache 2.0"` for `perch_v2_cpu`; "Licensed under the Apache License, Version 2.0" | Licence text, say the files were changed. Yes. The code repositories were read at `main`, not at a release |
| AviList v2026 (names file, ids) | bird names | CC-BY-4.0 | https://www.avilist.org/checklist/v2026/ (refused); https://ebird.org/news/avilist-a-unified-global-checklist-of-the-worlds-birds-is-now-available ; https://api.crossref.org/works/10.2173/avilist.v2026 (the DOI exists; it states no licence) | second-hand for v2026. Verbatim for 2025: "AviList: The Global Avian Checklist © 2025 by AviList Core Team is licensed under CC BY 4.0" | Credit, licence link, say it was changed. Yes in `/notices`; in the folder: yes, from `tools/bundle` |
| EOD eBird Observation Dataset through GBIF (`places.pack`) | state and month lists | CC-BY-4.0 | https://api.gbif.org/v1/dataset/doi/10.15468/aomfnb | verbatim: `"license": "http://creativecommons.org/licenses/by/4.0/legalcode"` | The citation, licence link, say it was changed. Yes: on Settings, in `/notices`, inside the pack. Point 4 |

## In the Docker image

| Part, version | Used for | SPDX | Read at | Read | Must carry, done? |
|---|---|---|---|---|---|
| ONNX Runtime 1.30.0, Microsoft's Linux build | runs the models | MIT | https://raw.githubusercontent.com/microsoft/onnxruntime/v1.30.0/LICENSE (the image's file is the same) | verbatim: "MIT License" | Licence and copyright line. Yes |
| Its third parties (`ThirdPartyNotices.txt`) | | various, among them Apache-2.0, BSD, MIT, MPL-2.0 (Eigen) | https://raw.githubusercontent.com/microsoft/onnxruntime/v1.30.0/ThirdPartyNotices.txt (the image's file is the same) | verbatim: "Eigen", "MPL v2.0" | The notices; for MPL, say where the source is. Yes |
| FFmpeg 7.1.6, built from its release (`ffmpeg`, `ffprobe` and libraries) | cameras, clips, sound | LGPL-2.1-or-later | https://ffmpeg.org/legal.html ; `LICENSE.md` and `COPYING.LGPLv2.1` in the release; in the image, `ffmpeg -L` | verbatim: "Most files in FFmpeg are under the GNU Lesser General Public License version 2.1 or later" | Licence text, IJG credit, source and how it was built. Yes: `/usr/share/doc/lifercam/ffmpeg/`, `/notices` |
| OpenSSL 3, Debian's `libssl3t64` | `rtsps://` cameras | Apache-2.0 | `/usr/share/doc/libssl3t64/copyright` in the image | verbatim: "Apache-2.0" | Licence text, in the image. See below |
| zlib, Debian's `zlib1g` | used by ffmpeg | Zlib | `/usr/share/doc/zlib1g/copyright` in the image | verbatim: the file is there | Nothing for a binary |
| ALSA library (alsa-lib), Debian's `libasound2t64` | USB microphones, used by ffmpeg | LGPL-2.1-or-later | https://raw.githubusercontent.com/alsa-project/alsa-lib/v1.2.14/src/pcm/pcm.c (read 1 January 2027); `/usr/share/doc/libasound2t64/copyright` in the image | verbatim: "either version 2.1 of the License, or (at your option) any later version" | Licence text, in the image and `/notices`. Shared library, so it can be replaced. Source point 1 |
| Debian trixie-slim and its packages | the system | each package's own; GPL and LGPL among them | `/usr/share/doc/*/copyright` in the image | verbatim: the files are there | Each package's terms. The files are in the image; source point 1 |

The build stages (`golang:1.27.4-trixie`, and the one that compiles FFmpeg)
are not part of the image that is run.

An image built with `FFMPEG=debian` is different: it holds Debian's ffmpeg,
which is GPL v2 or later (`--enable-gpl`, x264, x265). It is for a box of your
own and is not to be handed out.

## ffmpeg in the image

LiferCam runs `ffmpeg` and `ffprobe` as separate programs and links to neither.
The image still hands out FFmpeg's binaries, so the LGPL's terms for handing
them out apply. FFmpeg's legal page (https://ffmpeg.org/legal.html, read 26
December 2026) has a checklist. It is written for programs that link to
FFmpeg, and says it is not the only way to comply. Each item:

| The page asks | Here |
|---|---|
| Build without `--enable-gpl` and `--enable-nonfree` | Done. Also without `--enable-version3`, and with `--disable-autodetect`, so no outside library is picked up unasked |
| Use dynamic linking | Done: shared libraries under `/opt/ffmpeg/lib`, which a person can replace. LiferCam itself links to none of them |
| Distribute the source, the exact one of the binaries, as a tarball | The release tarball is in the image, beside the notes. The same file the binaries were built from |
| A diff of changes | Nothing is changed, so there is none. `BUILD.txt` says so |
| A text file with the configure line | `/usr/share/doc/lifercam/ffmpeg/BUILD.txt`, written by the build from the line it ran |
| Host the source where the binaries are downloaded | **By hand**, if the image or a download is ever offered |
| Say on each download page that the software uses FFmpeg under the LGPLv2.1, with a link to the source | **By hand** |
| Say it in the program's about box | The Open-source notices page says it |
| Say it in the EULA; say FFmpeg is not ours; do not forbid reverse engineering; the same in every language | **By hand**: there is no EULA yet |
| Spell it FFmpeg; do not rename its libraries | Done |
| The same for any LGPL library built into FFmpeg | None is built in. The ALSA library (LGPL 2.1 or later) is linked as Debian's shared library, unchanged; its source is Debian's (point 1). OpenSSL and zlib are not LGPL |
| Use no GPL library | None |

`LICENSE.md` of the release also asks a binary that is handed out to credit the
Independent JPEG Group. The notices and `BUILD.txt` do.

**What a distributor must still do:** offer the FFmpeg source from the same
place as the image (the tarball can be taken out of the image), put the
sentence above on the download page, write the EULA lines, and see open point 1
for the rest of Debian. If FFmpeg is ever changed, ship the changes too.

**OpenSSL, for counsel.** OpenSSL 3 is under Apache 2.0. FFmpeg's `configure`
(7.1.6) asks for `--enable-version3` with OpenSSL 3 only when GPL parts are on,
so it accepts this LGPL 2.1 build. FFmpeg's `LICENSE.md` (release 7.1.6) says
two things that pull in different directions. Of OpenSSL by name, with the
Fraunhofer FDK AAC library: their licences "are incompatible with the GPLv2 and
v3. To the best of our knowledge, they are compatible with the LGPL." Of Apache
2.0 in general, naming other libraries (VMAF, mbedTLS and more): it "is
incompatible with the LGPL v2.1 and the GPL v2, but not with version 3 of those
licenses." So FFmpeg's own word on OpenSSL in an LGPL build is yes, as far as
it knows, and the doubt is only what the general sentence means for OpenSSL 3.
FFmpeg's code is "version 2.1 or later", so it may be handed out under version
3. If counsel wants that settled in the build, add
`--enable-version3` (FFmpeg then calls itself LGPL 3, which has more terms for
locked devices). The other way is to leave TLS out, and then `rtsps://` cameras
do not work.

**Checking the source.** The tarball is pinned in the Dockerfile by SHA-256.
FFmpeg publishes no checksum, only PGP signatures
(https://ffmpeg.org/download.html). The signature of 7.1.6 was checked on 26
December 2026: good, by FFmpeg's release key
`FCF9 86EA 15E6 E293 A564 4F10 B432 2F04 D676 58D8`. For another version:
check the signature again, change the two `FFMPEG_` lines in the Dockerfile and
`FFmpegVersion` in `internal/notices` (a test compares them), and copy
`COPYING.LGPLv2.1` again.

## Graphics card decoding (not built in)

Nothing for a graphics card is in the build. Adding it later:

- **VAAPI** (Intel, AMD): build with `libva-dev` and `--enable-vaapi`, and put
  `libva` and a driver in the image. libva is MIT
  (https://raw.githubusercontent.com/intel/libva/master/COPYING). The driver
  packages have their own licences, which have not been read.
- **NVDEC** (NVIDIA): build with FFmpeg's `nv-codec-headers` and
  `--enable-ffnvcodec --enable-nvdec --enable-cuvid`. The headers carry an
  MIT-style permission in each file
  (https://github.com/FFmpeg/nv-codec-headers). The driver's libraries come
  from the machine and are NVIDIA's. FFmpeg's `configure` does not list these
  as nonfree; `libnpp`, `cuda_sdk` and `cuda_nvcc` are, and must stay out.


## Fetched while the program runs (not shipped)

| Part | SPDX | Read at | Read | What the page does |
|---|---|---|---|---|
| Wikipedia text | CC-BY-SA-4.0 | https://foundation.wikimedia.org/wiki/Policy:Terms_of_Use | verbatim: "Creative Commons Attribution-ShareAlike 4.0 International License" | Credit, link and licence under the text |
| iNaturalist photos | CC0-1.0, CC-BY-4.0, CC-BY-SA-4.0 only | https://www.inaturalist.org/terms (refused) | second-hand | The photographer's credit and licence under each photo; NC and ND are never downloaded |

## Used in testing only (not shipped)

| Part | SPDX | Read at | Read |
|---|---|---|---|
| MediaMTX | MIT | https://raw.githubusercontent.com/bluenviron/mediamtx/main/LICENSE | verbatim: "MIT License" |
| Eclipse Mosquitto | EPL-2.0 OR BSD-3-Clause | https://raw.githubusercontent.com/eclipse-mosquitto/mosquitto/master/LICENSE.txt | verbatim: "SPDX-License-Identifier: EPL-2.0 OR BSD-3-Clause" |
| Home Assistant | Apache-2.0 | https://raw.githubusercontent.com/home-assistant/core/dev/LICENSE.md | verbatim: "Apache License Version 2.0" |

`tools/soundref` also uses Python's ONNX Runtime and numpy from whoever runs
it. Nothing of them is in the repository.

## Keeping this right

The texts and the list are in `internal/notices`, one copy. The program packs
them in, the Docker image copies them to `/usr/share/doc/lifercam/`.

- A Go module added or moved, or another Go version: `go run ./tools/gonotices`.
  Tests fail until it is run.
- Any other new part: a line in `internal/notices/notices.go`, its text in
  `internal/notices/texts/`, and a row here.
- After either: `go test ./internal/notices -update` writes
  `THIRD-PARTY-NOTICES.md` again.
- Another ONNX Runtime version: take its `LICENSE` and
  `ThirdPartyNotices.txt`, and check where Eigen's source is.
