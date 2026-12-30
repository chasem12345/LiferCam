# Checking the Home Assistant link

Discovery mistakes are silent: Home Assistant just shows nothing. These run the
link against the real programs. Everything listens on 127.0.0.1 only, and the
containers are removed afterwards. Docker is needed.

## Against Mosquitto

```sh
. ~/lifercam/env.sh
bash tools/hacheck/mosquitto.sh      # ports 18831 and 18832
```

Runs `TestAgainstARealBroker`: open to anyone, then with a password file; the
Test button, a wrong password, the birth message, and the broker stopped and
started again.

## Against Home Assistant

Also needs Python 3, ffmpeg, a MediaMTX binary, the models, and a recording
with birds in it, and a recording of a Carolina Wren for the camera's sound
(`--sound`; the sound model is in `<models>/sound`). Ports 18123 (Home Assistant), 18833 (Mosquitto), 18554 (RTSP)
and 8100 (the LiferCam page). It takes about five minutes.

```sh
. ~/lifercam/env.sh
go build -o ~/lifercam/tmp/hacheck/lifercam ./cmd/lifercam
flock ~/ll-logs/heavy.lock python3 tools/hacheck/hacheck.py \
    --lifercam ~/lifercam/tmp/hacheck/lifercam \
    --data ~/lifercam/live/data \
    --work ~/lifercam/tmp/hacheck/run \
    --video ~/lifercam/footage/day-1224/bird_sub/bird_sub-20261224-080949.mkv \
    --from 170 --seconds 42
```

The data folder is copied into `--work` first and never written to. The script
prints one line a check, with the states it read back, and ends with the number
that failed. It sets Home Assistant up through `/api/onboarding/...`, the auth
API and `/api/config/config_entries/flow`, loads the two automations from
`docs/home-assistant.md`, puts `docs/blueprints/lifercam_alert.yaml` in the
container, makes four automations from it through
`/api/config/automation/config/<id>` and turns the link on through the
Settings page. Over the WebSocket API (`alerts.py`) it reads every notify action
they ran (`notify.persistent_notification`) and compares that with every event
there was. It presses the test alert button, waits for real visits and for the
wren, and reads Home Assistant's log.
