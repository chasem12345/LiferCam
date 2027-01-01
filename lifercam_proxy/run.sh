#!/bin/sh
# LiferCam Proxy: install the alert blueprint, then pass Home Assistant's
# ingress on to the LiferCam page.
set -u

say() { echo "lifercam-proxy: $*"; }

# The one option. The Supervisor checks it too; it is written into nginx's
# settings below, so it is checked here as well.
url=$(jq -r '.lifercam_url // empty' /data/options.json)
url=${url%/} # an address pasted from the browser ends in one slash
case $url in
  *[!]A-Za-z0-9._:/[-]*) url= ;;
esac
if ! printf '%s\n' "$url" | grep -Eq '^https?://([A-Za-z0-9]([A-Za-z0-9._-]*[A-Za-z0-9])?|\[[0-9A-Fa-f:.]+\])(:[0-9]{1,5})?$'; then
  say "set \"LiferCam page address\" on the Configuration tab, such as http://192.168.1.20:8090 (no path after the port)"
  exit 1
fi

# The blueprint is the app's own copy, written over what is there on every
# start. Nothing here may stop the proxy.
install_blueprint() {
  src=/app/lifercam_alert.yaml
  config=/homeassistant
  dir=$config/blueprints/automation/lifercam
  dst=$dir/lifercam_alert.yaml
  if [ ! -d "$config" ]; then
    say "alert blueprint not installed: Home Assistant's configuration folder is not there"
    return
  fi
  if cmp -s "$src" "$dst"; then
    say "alert blueprint unchanged"
    return
  fi
  if ! { mkdir -p "$dir" && cp "$src" "$dst.tmp" && mv "$dst.tmp" "$dst"; }; then
    say "alert blueprint could not be written to blueprints/automation/lifercam"
    return
  fi
  # The token goes in on standard input, not on the command line.
  if printf 'Authorization: Bearer %s\n' "${SUPERVISOR_TOKEN:-}" |
    curl -sS -f -o /dev/null -H @- -H "Content-Type: application/json" -X POST -d '{}' \
      --max-time 60 --retry 3 --retry-delay 5 --retry-all-errors \
      http://supervisor/core/api/services/automation/reload; then
    say "alert blueprint written and automations reloaded"
  else
    say "alert blueprint written, but automations could not be reloaded: reload them in Home Assistant"
  fi
}

# Only Home Assistant's ingress (172.30.32.2) may connect. Request headers,
# the ingress ones among them, go to LiferCam as they came. Nothing is held
# back or stored on the way, so live video plays.
cat > /tmp/nginx.conf <<CONF
worker_processes 1;
pid /tmp/nginx.pid;
error_log /dev/stderr warn;
events { worker_connections 256; }
http {
  access_log off;
  server {
    listen 8099;
    allow 172.30.32.2;
    deny all;
    location / {
      proxy_pass $url;
      proxy_http_version 1.1;
      proxy_set_header Connection "";
      proxy_buffering off;
      proxy_read_timeout 1h;
      proxy_send_timeout 1h;
      proxy_redirect off;
      # An https address must have a certificate this app trusts.
      proxy_ssl_server_name on;
      proxy_ssl_verify on;
      proxy_ssl_verify_depth 5;
      proxy_ssl_trusted_certificate /etc/ssl/certs/ca-certificates.crt;
    }
  }
}
CONF

install_blueprint &

say "passing Home Assistant's sidebar on to $url"
exec nginx -c /tmp/nginx.conf -g "daemon off;"
