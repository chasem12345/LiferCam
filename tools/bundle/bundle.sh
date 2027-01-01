#!/usr/bin/env bash
# Makes the models bundle that docs/docker.md asks for: one tar file with the
# models folder and SHA256SUMS.txt beside it.
#
#   tools/bundle/bundle.sh <models folder> <names file> <out.tar>
#
# <models folder> holds the model files as LiferCam reads them (yolox_s.onnx,
# the three bioclip2 files, places.pack, the licence files, SOURCE.json, and
# optionally sound/ with the Perch files). <names file> is bird_names_v2026.json.
#
# The notices in the bundle are LiferCam's own, taken from internal/notices/texts,
# never the ones that came with the files from elsewhere: those speak for
# another program. Needs bash, tar, sha256sum and python3.
set -euo pipefail
[ $# -eq 3 ] || { sed -n '2,13p' "$0" | sed 's/^# \{0,1\}//'; exit 2; }
src=$(cd "$1" && pwd); names=$2; out=$3
texts=$(cd "$(dirname "$0")/../../internal/notices/texts" && pwd)
work=$(mktemp -d); trap 'rm -rf "$work"' EXIT
m="$work/models"; mkdir -p "$m"

for f in yolox_s.onnx bioclip2_vision_int8.onnx bioclip2_text_v2026.f32 bioclip2_labels_v2026.json places.pack SOURCE.json; do
  cp "$src/$f" "$m/"
done
cp "$names" "$m/bird_names_v2026.json"
cp "$texts/apache-2.0.txt" "$m/LICENSE-APACHE-2.0.txt"
cp "$texts/bioclip2-LICENSE.txt" "$m/LICENSE-MIT-BIOCLIP2.txt"
{
  echo "LiferCam: the model files, the bird names and the bird lists in this folder"
  echo
  echo "These files are read by LiferCam on this machine. The licence texts named"
  echo "below are LICENSE-APACHE-2.0.txt and LICENSE-MIT-BIOCLIP2.txt in this folder."
  for t in yolox bioclip2 avilist place-lists; do
    printf '\n%s\n\n' "------------------------------------------------------------------------"
    cat "$texts/$t-NOTICE.txt"
  done
} > "$m/NOTICE.txt"

if [ -f "$src/sound/perch_v2_backbone_f32.onnx" ]; then
  mkdir -p "$m/sound"
  for f in perch_v2_backbone_f32.onnx head_birds_f16.onnx perch-avilist.json SOURCE.json; do
    cp "$src/sound/$f" "$m/sound/"
  done
  cp "$texts/apache-2.0.txt" "$m/sound/LICENSE-APACHE-2.0.txt"
  cp "$texts/perch-NOTICE.txt" "$m/sound/NOTICE.txt"
fi

# SOURCE.json says where each file came from, with its size and checksum: the
# entries for the notice and licence files are brought up to the ones put here.
python3 - "$m" <<'PY'
import hashlib, json, os, re, sys
top = sys.argv[1]
for folder in (top, os.path.join(top, "sound")):
    path = os.path.join(folder, "SOURCE.json")
    if not os.path.isfile(path):
        continue
    doc = json.load(open(path, encoding="utf-8"))
    for f in doc.get("files", []):
        # The files were made with LiferList's own scripts, which are not
        # public: say so, without naming paths inside that repo.
        src = f.get("source", "")
        src = re.sub(r"tools/[\w./-]+\.py|\bmake_release\.py\b", "a LiferList script, not public", src)
        f["source"] = src.replace("with our own ONNX", "with LiferList's own ONNX")
        name = os.path.basename(f["path"])
        if not (name.startswith("NOTICE") or name.startswith("LICENSE")):
            continue
        p = os.path.join(folder, name)
        if not os.path.isfile(p):
            continue
        data = open(p, "rb").read()
        f["bytes"], f["sha256"] = len(data), hashlib.sha256(data).hexdigest()
        if name.startswith("NOTICE"):
            f["source"] = "LiferCam (internal/notices/texts)"
    json.dump(doc, open(path, "w", encoding="utf-8", newline="\n"), indent=2, ensure_ascii=False)
PY

chmod -R u=rwX,go=rX "$m"
( cd "$m" && find . -type f | sed 's#^\./##' | LC_ALL=C sort | xargs sha256sum > "$work/SHA256SUMS.txt" )
tar -C "$work" -cf "$out" models SHA256SUMS.txt
echo "made $out: $(du -h "$out" | cut -f1), $(wc -l < "$work/SHA256SUMS.txt") files"
