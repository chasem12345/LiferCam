"""An independent reference for internal/sound: python ONNX Runtime and numpy, no LiferCam code.

Run (WSL; needs ffmpeg, and onnxruntime + numpy, for example in a venv):
    ORT_DISABLE_TELEMETRY=1 python3 tools/soundref/soundref.py MODELS_DIR SOUND_FILE > ref.json
Then compare:
    LIFERCAM_SOUND_MODELS=MODELS_DIR LIFERCAM_SOUND_REF=$PWD/ref.json go test ./cmd/lcsound -run Reference -v
"""
import json, os, subprocess, sys
os.environ["ORT_DISABLE_TELEMETRY"] = "1"  # before the import: nothing is sent to Microsoft
import numpy as np
import onnxruntime as ort

models, path = sys.argv[1], os.path.abspath(sys.argv[2])
WIN, HOP, SR = 160000, 80000, 32000
pcm = subprocess.run(["ffmpeg", "-v", "error", "-nostdin", "-i", "file:" + path, "-vn", "-af",
    "aresample=32000,aformat=sample_fmts=s16:channel_layouts=mono", "-c:a", "pcm_s16le", "-f", "s16le", "-"],
    check=True, capture_output=True).stdout
x = np.frombuffer(pcm, "<i2").astype(np.float32) / np.float32(32768)

starts, start = [], 0
while start + WIN <= len(x):
    starts.append(start)
    start += HOP
if not starts or (start < len(x) and len(x) - (start - HOP + WIN) > SR):
    starts.append(max(len(x) - WIN, 0))

opts = ort.SessionOptions()
opts.intra_op_num_threads, opts.inter_op_num_threads = 1, 1
load = lambda f: ort.InferenceSession(os.path.join(models, f), opts, providers=["CPUExecutionProvider"])
backbone, head = load("perch_v2_backbone_f32.onnx"), load("head_birds_f16.onnx")
labels = json.load(open(os.path.join(models, "perch-avilist.json")))["labels"]

windows = []
for s in starts:
    w = np.zeros(WIN, np.float32)
    part = x[s:s + WIN]
    w[:len(part)] = part
    peak = np.max(np.abs(w))
    if peak > 0:
        w *= np.float32(0.25 / max(float(peak), 1e-12))
    spatial = backbone.run(["spatial_embedding"], {"inputs": w[None]})[0]
    logits = head.run(["label"], {"spatial_embedding": spatial})[0][0].astype(np.float64)
    p = 1 / (1 + np.exp(-(0.97 * logits - 10)))
    best = {}
    for label, v in zip(labels, p):
        for i in ([label["id"]] + label.get("also", []) if label["id"] else []):
            best[i] = max(best.get(i, 0.0), float(v))
    windows.append({"start": s, "top": sorted(best.items(), key=lambda kv: (-kv[1], kv[0]))[:5]})
json.dump({"file": path, "samples": len(x), "onnxruntime": ort.__version__, "windows": windows}, sys.stdout)
