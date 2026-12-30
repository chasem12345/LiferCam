#!/usr/bin/env bash
# Runs the tests that need a real broker against Mosquitto 2 in Docker, first
# open to anyone and then with a password file. Run it from the repository, with
# Go on the PATH. It listens on 127.0.0.1 only and removes its containers.
set -euo pipefail
cd "$(dirname "$0")/../.."
work=$(mktemp -d)
open=lifercam-mosq-open
locked=lifercam-mosq-locked
cleanup() {
	docker rm -f "$open" "$locked" >/dev/null 2>&1 || true
	rm -rf "$work"
}
trap cleanup EXIT

printf 'listener 1883\nallow_anonymous true\n' >"$work/open.conf"
printf 'listener 1883\nallow_anonymous false\npassword_file /mosquitto/config/passwords\n' >"$work/locked.conf"
pass=$(head -c 12 /dev/urandom | od -An -tx1 | tr -d ' \n')
docker run --rm -v "$work:/w" eclipse-mosquitto:2 sh -c "mosquitto_passwd -c -b /w/passwords lifercam $pass && chmod 644 /w/passwords"
chmod 755 "$work"

docker run -d --name "$open" -p 127.0.0.1:18831:1883 \
	-v "$work/open.conf:/mosquitto/config/mosquitto.conf:ro" eclipse-mosquitto:2 >/dev/null
docker run -d --name "$locked" -p 127.0.0.1:18832:1883 \
	-v "$work/locked.conf:/mosquitto/config/mosquitto.conf:ro" \
	-v "$work/passwords:/mosquitto/config/passwords:ro" eclipse-mosquitto:2 >/dev/null

echo "== open to anyone"
LIFERCAM_MQTT_BROKER=127.0.0.1:18831 LIFERCAM_MQTT_CONTAINER=$open \
	go test -count=1 -v -run AgainstARealBroker ./internal/homeassistant
echo "== with a password"
LIFERCAM_MQTT_BROKER=127.0.0.1:18832 LIFERCAM_MQTT_CONTAINER=$locked \
	LIFERCAM_MQTT_USER=lifercam LIFERCAM_MQTT_PASSWORD=$pass \
	go test -count=1 -v -run AgainstARealBroker ./internal/homeassistant
