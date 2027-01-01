# LiferCam Proxy: nginx that passes Home Assistant's ingress on to LiferCam.
# Home Assistant builds this on its own machine; nothing is published.
# alpine is published for amd64 and arm64 (aarch64) under one name.
FROM alpine:3.24

RUN apk add --no-cache nginx curl jq

COPY run.sh lifercam_alert.yaml /app/

CMD ["/bin/sh", "/app/run.sh"]
