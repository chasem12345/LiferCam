#!/usr/bin/env bash
# Puts together everything Home Assistant needs to build LiferCam as a local
# app (formerly "add-on"): the source, the Dockerfile and the app's own files.
# Nothing is published anywhere.
#
#   tools/addon/make.sh <out folder>
#
# makes <out folder>/lifercam (copy that folder into Home Assistant's
# local_apps folder) and <out folder>/lifercam-app.tar (the same, as one file).
# The Dockerfile is the repo's own, with the few lines of addon/Dockerfile.addon
# after it. The model files are not included (docs/addon.md).
set -euo pipefail
[ $# -eq 1 ] || { sed -n '2,12p' "$0" | sed 's/^# \{0,1\}//'; exit 2; }
repo=$(cd "$(dirname "$0")/../.." && pwd)
mkdir -p "$1"
out=$(cd "$1" && pwd)
app="$out/lifercam"
if [ -e "$app" ]; then
	echo "$app is there already: remove it, or give another folder." >&2
	exit 1
fi
mkdir "$app"

cp -R "$repo/go.mod" "$repo/go.sum" "$repo/cmd" "$repo/internal" "$app/"
# A new number each time, so that Home Assistant sees there is something new.
sed 's/\r$//' "$repo/addon/config.yaml" \
	| sed "s/^version: .*/version: \"0.1.$(date -u +%Y%m%d%H%M)\"/" > "$app/config.yaml"
cat "$repo/Dockerfile" "$repo/addon/Dockerfile.addon" | sed 's/\r$//' > "$app/Dockerfile"
# The start script must have Unix line ends, whatever this copy of the repo has.
sed 's/\r$//' "$repo/addon/run.sh" > "$app/run.sh"
sed 's/\r$//' "$repo/addon/DOCS.md" > "$app/DOCS.md"

tar -C "$out" -cf "$out/lifercam-app.tar" lifercam
echo "made $app and $out/lifercam-app.tar"
