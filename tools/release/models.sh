#!/usr/bin/env bash
# Makes the two files of a models release, and writes the manifest the program
# is built with, so that the two always agree.
#
#   tools/release/models.sh <models folder> <names file> <edition> <out folder>
#
# <models folder> and <names file> are as for tools/bundle/bundle.sh, and the
# folder must hold sound/. <edition> is a word such as 2026.12; the release is
# then tagged models-<edition>. The out folder gets
#
#   lifercam-models-images-<edition>.tar.gz
#   lifercam-models-sound-<edition>.tar
#
# and internal/models/manifest.json is written (or the file named by MANIFEST).
# yolox_s.onnx is checked against its publisher's and left out: it is fetched
# from there and never re-hosted. Nothing is uploaded. Needs bash, GNU tar,
# gzip, sha256sum and python3.
set -euo pipefail
[ $# -eq 4 ] || { sed -n '2,19p' "$0" | sed 's/^# \{0,1\}//'; exit 2; }
src=$1; names=$2; edition=$3
mkdir -p "$4"; out=$(cd "$4" && pwd)
here=$(cd "$(dirname "$0")" && pwd)
manifest=${MANIFEST:-$here/../../internal/models/manifest.json}
[[ $edition =~ ^[A-Za-z0-9._-]+$ ]] || { echo "the edition may hold letters, digits, . _ and - only" >&2; exit 2; }
[ -f "$src/sound/perch_v2_backbone_f32.onnx" ] || { echo "$src/sound has no sound model: the release has both parts" >&2; exit 1; }

yolox_url=https://github.com/Megvii-BaseDetection/YOLOX/releases/download/0.1.1rc0/yolox_s.onnx
yolox_sum=c5c2d13e59ae883e6af3b45daea64af4833a4951c92d116ec270d9ddbe998063
echo "$yolox_sum  $src/yolox_s.onnx" | sha256sum -c - >/dev/null || {
  echo "yolox_s.onnx is not the file YOLOX published; a release cannot be made with it" >&2; exit 1; }

work=$(mktemp -d); trap 'rm -rf "$work"' EXIT
# The bundle is made as for a copy by hand, so the notices are made in one place.
"$here/../bundle/bundle.sh" "$src" "$names" "$work/bundle.tar" >/dev/null
tar -C "$work" -xf "$work/bundle.tar"

# The same input gives the same files: fixed order, times and owners.
pack() { tar -C "$work/models" --format=ustar --mtime=@0 --owner=0 --group=0 --numeric-owner -cf "$1" -T "$2"; }
( cd "$work/models" && find . -type f ! -path './sound/*' ! -name yolox_s.onnx | sed 's#^\./##' | LC_ALL=C sort ) > "$work/images.list"
( cd "$work/models" && find sound -type f | LC_ALL=C sort ) > "$work/sound.list"
images="lifercam-models-images-$edition.tar.gz"
sound="lifercam-models-sound-$edition.tar"
pack "$work/images.tar" "$work/images.list"
gzip -n -6 -c "$work/images.tar" > "$out/$images"
pack "$out/$sound" "$work/sound.list"

python3 - "$work" "$out" "$edition" "$images" "$sound" "$yolox_url" "$manifest" <<'PY'
import hashlib, json, os, sys
work, out, edition, images, sound, yolox_url, manifest = sys.argv[1:]
top = os.path.join(work, "models")
# What the program reads. The rest are licences and notices.
needed = {"yolox_s.onnx", "bioclip2_vision_int8.onnx", "bioclip2_text_v2026.f32",
          "bioclip2_labels_v2026.json", "bird_names_v2026.json", "places.pack",
          "sound/perch_v2_backbone_f32.onnx", "sound/head_birds_f16.onnx", "sound/perch-avilist.json"}

def measure(p):
    h = hashlib.sha256()
    with open(p, "rb") as f:
        while block := f.read(1 << 20):
            h.update(block)
    return {"bytes": os.path.getsize(p), "sha256": h.hexdigest()}

def lines(name):
    return open(os.path.join(work, name), encoding="utf-8").read().split()

release = "https://github.com/chasem12345/LiferCam/releases/download/models-%s/" % edition
downloads = [{"name": "yolox_s.onnx", "kind": "file", "from": "upstream", "url": yolox_url,
              **measure(os.path.join(top, "yolox_s.onnx"))}]
files = [{"path": "yolox_s.onnx", "part": "images", **measure(os.path.join(top, "yolox_s.onnx")),
          "download": "yolox_s.onnx", "needed": True}]
for name, kind, part, listing in ((images, "tar.gz", "images", "images.list"), (sound, "tar", "sound", "sound.list")):
    downloads.append({"name": name, "kind": kind, "from": "release", "url": release + name,
                      **measure(os.path.join(out, name))})
    for p in lines(listing):
        files.append({"path": p, "part": part, **measure(os.path.join(top, p)), "download": name, "needed": p in needed})
missing = needed - {f["path"] for f in files}
if missing:
    sys.exit("the models folder lacks: " + ", ".join(sorted(missing)))
with open(manifest, "w", encoding="utf-8", newline="\n") as f:
    json.dump({"edition": edition, "downloads": downloads, "files": files}, f, indent=1)
    f.write("\n")
for d in downloads:
    if d["from"] == "release":
        print("%s  %d bytes  sha256 %s" % (d["name"], d["bytes"], d["sha256"]))
PY
echo "manifest written: $(cd "$(dirname "$manifest")" && pwd)/$(basename "$manifest")"
echo "Nothing was uploaded. See docs/docker.md, \"Making a models release\"."
