# What a camera costs

On the bench PC (a desktop processor), one camera with clips and listening on
took about one and a half processor cores by day and 1.8 GB of memory; a
second camera a little more than doubles that. At night, with no bird for 20
seconds, the finder looks once a second and one camera costs about half a core.
A small box has not been measured.

## What the cost is made of

- **The finder** looks at every picture of the small stream, five a second. It
  is the steady part.
- **The namer** runs only when there is a bird: a few pictures of each
  sighting, about 0.4 s each. A busy feeder costs more than a quiet one.
- **The look at the large stream** finds the bird again in the 4K picture
  before it is named, about 1.5 s a bird.
- **Listening** takes about 0.15 s for each 2.5 s of sound.
- **ffmpeg** decodes the small stream and copies the large one; copying costs
  almost nothing.

## Settings

`threads` in `lifercam.json` sets the threads of one model run, for the finder
and the namer alike. Left out, the namer uses up to six and the finder two or
three. The start of the log says what was chosen ("models loaded").

## Graphics card

The card is off unless the settings ask for it. `finder` is the setting worth
using: on the bench PC's card it took about one processor core off one camera,
with the same birds found. `all` also moves the namer, which on the card gives
slightly different names (ONNX Runtime has no card version of its int8 steps)
and is no faster.

### What it takes

- The settings key `gpu`: `"off"` (the default), `"finder"` or `"all"` (the
  finder, the namer and the sound model). It takes effect at the next start.
  The Settings page has no control for it.
- ONNX Runtime 1.30.0, the GPU build for CUDA 12
  (`onnxruntime-linux-x64-gpu_cuda12-1.30.0.tgz`), built against and run with.
- NVIDIA's libraries, found through `LD_LIBRARY_PATH`. These are the versions
  measured, from NVIDIA's packages on PyPI: `nvidia-cuda-runtime-cu12`
  12.9.79, `nvidia-cublas-cu12` 12.9.3.13, `nvidia-curand-cu12` 10.3.10.19,
  `nvidia-cudnn-cu12` 9.10.2.21 (which brings `nvidia-cuda-nvrtc-cu12`).
  About 2 GB installed.
- An NVIDIA driver on the machine. In WSL its `libcuda.so` is in
  `/usr/lib/wsl/lib`. The driver keeps a small cache of compiled programs in
  `~/.nv`.
- ONNX Runtime's telemetry is switched off for the GPU build the same way as
  for the other.

**A GTX 1070 needs these older versions.** It is a Pascal card. CUDA 13 no
longer supports Pascal, so the CUDA 13 build of ONNX Runtime is the wrong one.
cuDNN dropped Pascal in 9.11.0, so cuDNN must be 9.10.2 or earlier. ONNX
Runtime's CUDA 12 build still includes code for that generation.

When the card is asked for and cannot be used (the processor-only library, no
card, a library missing), the model runs on the processor and the log says why
in one warning. ONNX Runtime may write an error line of its own before it. A
model on the card is run once as it loads, so that a fault that only shows on
running is found then.

A fault can also begin later, for instance when another program fills the card's
memory. When a run of the finder on the card fails, the finder moves to the
processor, looks at that picture again there, and carries on. One warning in the
log gives the reason. The card is not tried again until the next start. If the
processor cannot load the finder either, the run fails. This covers the finder
only: with `all`, a later fault of the namer or the sound model on the card
still fails their runs.

### NVIDIA's licences

NVIDIA's libraries are not part of LiferCam. LiferCam does not ship them, and
the repo and the Docker image hold none of them. Whoever turns the card on
installs them and accepts NVIDIA's terms. Shipping them would be a separate
decision: the CUDA EULA and the cuDNN licence allow some files to be
redistributed inside an application, with conditions.

- CUDA: <https://docs.nvidia.com/cuda/eula/index.html>
- cuDNN: <https://docs.nvidia.com/cudnn/reference/eula>

The measurements behind this page are kept by the maintainers and are not
part of the public repository.
