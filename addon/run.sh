#!/bin/sh
# Starts LiferCam as a Home Assistant app: Home Assistant's folders are given
# to the program's -config, -data and -models. The settings and pictures are in
# /data, which Home Assistant keeps for this app and puts in its backups; the
# model files are in the share folder, where you copied them.
set -eu

# The LIFERCAM_ variables are for trying this script outside Home Assistant.
models=${LIFERCAM_MODELS:-/share/lifercam/models}
data=${LIFERCAM_APP_DATA:-/data}

for f in yolox_s.onnx bioclip2_vision_int8.onnx bioclip2_text_v2026.f32 \
         bioclip2_labels_v2026.json bird_names_v2026.json places.pack; do
	if [ ! -r "$models/$f" ]; then
		echo "LiferCam cannot start because the model files are missing: copy the models folder to share/lifercam/models (there is no $f there), then start LiferCam again."
		exit 1
	fi
done

mkdir -p "$data/config" "$data/lifercam"

# 172.30.32.2 is Home Assistant's ingress: the only address the page answers.
exec lifercam \
	-config "$data/config/lifercam.json" \
	-data "$data/lifercam" \
	-models "$models" \
	-listen 0.0.0.0:8090 \
	-ingress 172.30.32.2
