# syntax=docker/dockerfile:1
#
# LiferCam as one container: the program, ffmpeg and ONNX Runtime.
# The model files are NOT in the image or the repo: they are in the folder
# mounted at /models, where the program downloads the ones that are missing
# (see docs/docker.md). x86-64 only for now.

ARG GO_VERSION=1.27.4
# Which ffmpeg goes in: lgpl (built here; may be given to others) or debian
# (Debian's package, GPL; for a box of your own).
ARG FFMPEG=lgpl

FROM golang:${GO_VERSION}-trixie AS build

# ONNX Runtime's official Linux build, pinned by checksum. The same file the
# bench uses.
ARG ORT_VERSION=1.30.0
ARG ORT_SHA256=a5ed5a3cac51fbb2e90da632ae43d19212faaa20e76484e62bcb7c23ddb3b3fd
RUN curl -fsSL -o /tmp/ort.tgz \
      "https://github.com/microsoft/onnxruntime/releases/download/v${ORT_VERSION}/onnxruntime-linux-x64-${ORT_VERSION}.tgz" \
 && echo "${ORT_SHA256}  /tmp/ort.tgz" | sha256sum -c - \
 && mkdir -p /opt/onnxruntime \
 && tar -xzf /tmp/ort.tgz -C /opt/onnxruntime --strip-components=1 \
 && rm /tmp/ort.tgz

# Nothing is reported to Microsoft: the program sets this itself as well.
ENV ORT_DISABLE_TELEMETRY=1

ENV CGO_ENABLED=1 \
    CGO_CFLAGS="-I/opt/onnxruntime/include" \
    CGO_LDFLAGS="-L/opt/onnxruntime/lib -lonnxruntime -Wl,-rpath,/opt/onnxruntime/lib"

WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY cmd ./cmd
COPY internal ./internal
# Which commit this is built from, for the foot of Settings and status.json.
# Only the id and time are read; .git stays in this build stage. Built from a
# folder that is not a git clone, the program just says its version.
COPY .gi[t] ./.git/
RUN commit="$(git rev-parse HEAD 2>/dev/null || true)" \
 && when="$(git log -1 --format=%cI 2>/dev/null || true)" \
 && stamp="-X main.commit=${commit} -X main.committed=${when}" \
 && go build -buildvcs=false -trimpath -ldflags="-s -w ${stamp}" -o /out/lifercam ./cmd/lifercam \
 && go build -buildvcs=false -trimpath -ldflags="-s -w" -o /out/lcplaces ./cmd/lcplaces

# ffmpeg and ffprobe, built here from FFmpeg's own release, so that the image
# may be given to other people: LGPL version 2.1 or later, with no GPL and no
# nonfree part. See docs/licences.md.
#
# The source is pinned by checksum. Its PGP signature was checked by hand with
# FFmpeg's release key (FCF9 86EA 15E6 E293 A564 4F10 B432 2F04 D676 58D8,
# https://ffmpeg.org/download.html). For another version, check the signature
# again and take the new checksum.
FROM debian:trixie-slim AS ffmpeg-build
ARG FFMPEG_VERSION=7.1.6
ARG FFMPEG_SHA256=d1406dea139dba8b99409d78222272fe25fe30cc5dad7e11c70874f45e4ed17f
RUN apt-get update \
 && apt-get install -y --no-install-recommends \
      ca-certificates curl gcc libasound2-dev libc6-dev libssl-dev make nasm pkg-config xz-utils zlib1g-dev
RUN curl -fsSL -o /tmp/ffmpeg.tar.xz "https://ffmpeg.org/releases/ffmpeg-${FFMPEG_VERSION}.tar.xz" \
 && echo "${FFMPEG_SHA256}  /tmp/ffmpeg.tar.xz" | sha256sum -c - \
 && mkdir /tmp/ffmpeg && tar -xJf /tmp/ffmpeg.tar.xz -C /tmp/ffmpeg --strip-components=1
# What is left in and why:
#  - every one of FFmpeg's own decoders, readers (demuxers), parsers and
#    bitstream filters, so that an unusual camera still works
#  - only the writers, encoders, filters and protocols LiferCam uses, and a few
#    close to them
#  - three libraries from outside: OpenSSL (rtsps addresses), zlib, and ALSA's
#    libasound (a USB microphone; of FFmpeg's devices only the ALSA input is in)
#  - nothing found by itself (--disable-autodetect): what is not named here is
#    not in
# This line is also written into the image, as it was run.
RUN cd /tmp/ffmpeg \
 && set -- \
      --prefix=/opt/ffmpeg \
      --enable-shared --disable-static \
      --extra-ldflags=-Wl,-rpath,/opt/ffmpeg/lib \
      --disable-autodetect --enable-pthreads --enable-openssl --enable-zlib \
      --disable-doc --disable-debug --disable-ffplay \
      --enable-avdevice --disable-indevs --enable-indev=alsa --disable-outdevs --enable-alsa \
      --disable-encoders --enable-encoder=aac,mjpeg,pcm_f32le,pcm_s16le,rawvideo,wrapped_avframe \
      --disable-muxers --enable-muxer=hls,image2,image2pipe,ipod,matroska,mjpeg,mov,mp4,mpegts,null,pcm_f32le,pcm_s16le,rawvideo,segment,wav \
      --disable-filters --enable-filter=aformat,anull,aresample,asetpts,atrim,crop,format,fps,highpass,hflip,null,pad,rotate,scale,setpts,split,transpose,trim,vflip,volume \
      --disable-protocols --enable-protocol=crypto,fd,file,http,httpproxy,https,pipe,rtp,srtp,tcp,tls,udp \
 && ./configure "$@" \
 && make -j"$(nproc)" \
 && make install DESTDIR=/out \
 && doc=/out/usr/share/doc/lifercam/ffmpeg && mkdir -p "$doc" \
 && cp /tmp/ffmpeg.tar.xz "$doc/ffmpeg-${FFMPEG_VERSION}.tar.xz" \
 && cp COPYING.LGPLv2.1 LICENSE.md "$doc/" \
 && { echo "FFmpeg ${FFMPEG_VERSION}, built for LiferCam's image. Not changed."; \
      echo "Licence: GNU LGPL version 2.1 or later (COPYING.LGPLv2.1 beside this file)."; \
      echo "This software is based in part on the work of the Independent JPEG Group."; \
      echo; \
      echo "Source: https://ffmpeg.org/releases/ffmpeg-${FFMPEG_VERSION}.tar.xz"; \
      echo "SHA-256: ${FFMPEG_SHA256}"; \
      echo "The same file is beside this one."; \
      echo; \
      echo "Built on Debian trixie with:"; \
      printf './configure'; printf ' %s' "$@"; echo; \
      echo "make && make install"; \
    } > "$doc/BUILD.txt" \
 && rm -rf /out/opt/ffmpeg/include /out/opt/ffmpeg/lib/pkgconfig /out/opt/ffmpeg/share \
 && mkdir -p /out/usr/local/bin \
 && ln -s /opt/ffmpeg/bin/ffmpeg /opt/ffmpeg/bin/ffprobe /out/usr/local/bin/

# The system under LiferCam, with ffmpeg in one of two ways (the FFMPEG
# argument at the top): "lgpl", built above, or "debian", Debian's own package,
# which is GPL and for a box of your own only.
# ffmpeg reads the cameras; tzdata so a day on the page is the feeder's day.
FROM debian:trixie-slim AS with-ffmpeg-lgpl
RUN apt-get update \
 && apt-get install -y --no-install-recommends libasound2t64 libssl3t64 zlib1g ca-certificates tzdata \
 && rm -rf /var/lib/apt/lists/*
COPY --from=ffmpeg-build /out/ /
RUN ffmpeg -hide_banner -version && ffprobe -hide_banner -version \
 && ffmpeg -hide_banner -devices | grep -w alsa

FROM debian:trixie-slim AS with-ffmpeg-debian
RUN apt-get update \
 && apt-get install -y --no-install-recommends ffmpeg ca-certificates tzdata \
 && rm -rf /var/lib/apt/lists/*

FROM with-ffmpeg-${FFMPEG}

COPY --from=build /opt/onnxruntime/lib/ /opt/onnxruntime/lib/
COPY --from=build /opt/onnxruntime/LICENSE /opt/onnxruntime/ThirdPartyNotices.txt /opt/onnxruntime/
COPY --from=build /out/lifercam /out/lcplaces /usr/local/bin/
# The licences and notices of what the program is made with (the program shows
# them too, on /notices).
COPY --from=build /src/internal/notices/THIRD-PARTY-NOTICES.md /src/internal/notices/texts /usr/share/doc/lifercam/

# Settings (with the camera password) in /config, the database and pictures in
# /data, the model files in /models.
RUN mkdir -p /config /data /models && chown 1000:1000 /config /data /models
# Nothing is reported to Microsoft: the program sets this itself as well.
ENV ORT_DISABLE_TELEMETRY=1
USER 1000:1000
WORKDIR /data
EXPOSE 8090

# Healthy means the page answers. A camera that is down does not make the
# container unhealthy: the page says so, and the program keeps trying.
HEALTHCHECK --interval=30s --timeout=6s --start-period=60s --retries=3 \
  CMD ["lifercam", "-health", "-listen", "127.0.0.1:8090"]

ENTRYPOINT ["lifercam"]
CMD ["-config", "/config/lifercam.json", "-data", "/data", "-models", "/models", "-listen", "0.0.0.0:8090"]
