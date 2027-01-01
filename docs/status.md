# The status address

`http://<the machine's address>:8090/status.json` says how LiferCam is doing,
for tools that watch it. It only reads, and like the page it has no sign-in.

It never holds a camera's address, a user name, a password or the feeder's
latitude and longitude. It does hold the names you gave your cameras.

## Example

```json
{
  "run": "20261225-060000-live",
  "version": "0.1",
  "build": {"commit": "5657f8c2988c", "committed": "2026-12-26T08:53:28-06:00"},
  "started": "2026-12-25T06:00:00-06:00",
  "cameras": [
    {"name": "Feeder", "connected": true, "state": "connected", "picturesPerSecond": 5,
     "lastPicture": "2026-12-25T09:14:59-06:00", "framesDropped": 3, "reconnects": 2},
    {"name": "Yard", "connected": false, "state": "not connected", "picturesPerSecond": 0,
     "framesDropped": 0, "reconnects": 14}
  ],
  "listening": {"on": true, "working": true},
  "today": {"date": "2026-12-25", "visits": 42, "species": 7, "speciesHeard": 5},
  "room": {
    "pictureBytes": 462000000,
    "clipBytes": 3100000000,
    "soundBytes": 41000000,
    "databaseBytes": 9800000,
    "freeBytes": 210000000000,
    "clipFreeBytes": 1800000000000,
    "limits": {"clipAndSoundBytes": 20000000000, "clipDays": 0, "pictureDays": 30, "unnamedPictureDays": 0}
  },
  "homeAssistant": {"connected": true, "since": "2026-12-25T06:00:04-06:00"},
  "status": [],
  "health": []
}
```

`status` and `health` are shown empty here to keep the example short.

## What each part means

| Part | Meaning |
|---|---|
| `version`, `started` | The program's version, and when it started. |
| `build` | Which state of the code this copy was built from: the start of the commit's id and when that commit was made. `changed` is true when the code had changes that were in no commit. Left out when the build does not know (built outside a git clone). The foot of Settings says the same in words. |
| `cameras` | Each camera in the settings. `state` is `connected`, `connecting`, `not connected` or `not watched`. `picturesPerSecond` is what has been arriving lately. `framesDropped` and `reconnects` count since the program started. `lastPicture` is left out when there has been none. |
| `listening` | `on` is the setting. `working` is true when at least one camera is being listened to. `problem` says in words why not. |
| `today` | Today by the feeder's clock. `visits` and `species` count visits that count for a species, as Home Assistant's "today" sensors do. |
| `room` | Bytes used and free. `pictureBytes` is measured now and then, so it can be up to about 10 minutes old, and is left out until the first measurement. `clipBytes` and `soundBytes` share one limit, `clipAndSoundBytes`. A limit of 0 days means no limit by age. `freeBytes` is the room left on the pictures' disk; `clipFreeBytes` that of the folder for clips, there only when one is set and can be reached. |
| `homeAssistant` | There only when Home Assistant is turned on. |
| `run`, `status`, `health` | Each camera's detailed figures, for finding a fault. Their contents may change between versions. |

While the model files are being downloaded, or are missing, the answer is only
`version`, `started` and `models`: `state` (`downloading`, `missing` or
`loading`), `downloadedBytes`, `totalBytes` and `problem`.

A part that cannot be read is left out. A copy that only shows earlier days
(`-serve-only`) has no `cameras`, `listening`, `homeAssistant` or `limits`.

Docker's health check (`lifercam -health`) only looks at whether this address
answers. A camera that is down does not make it unhealthy.
