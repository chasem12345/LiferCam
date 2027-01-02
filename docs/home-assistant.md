# Home Assistant

LiferCam can show itself in Home Assistant through an MQTT broker. It is off
until you turn it on. It sends to the broker you type in and nowhere else.

To open LiferCam's own page in Home Assistant's sidebar, see
[home-assistant-app.md](home-assistant-app.md).

## Turning it on

You need Home Assistant with its MQTT integration set up and a broker it uses
(the Mosquitto broker add-on is the usual one).

1. Open the LiferCam page, then **Settings**, then **Home Assistant**.
2. Type the broker's address (a name or an IP address), the port (1883, or 8883
   with TLS), and a user name and password if the broker wants them.
3. Press **Test**. It says whether the broker took the sign-in.
4. Tick **Show LiferCam in Home Assistant** and press **Save Home Assistant**.

A device called **LiferCam** appears under Settings, Devices and services,
MQTT. No restart is needed, here or there.

Optional: **Address of the LiferCam page**, for example
`http://192.168.1.20:8090`. With it, the device gets a link to the page and each
visit gets links to itself and its picture. The page must be reachable at that
address (see `listen` and `hosts` in the README). LiferCam never guesses it.

The password is kept in the settings file only. If you change the broker's
address, port, TLS or user name, type the password again.

With TLS on, the broker's certificate must be one this computer trusts. There
is no way to skip that check.

## What appears

| Entity | What it is |
|---|---|
| `sensor.lifercam_last_bird` | The common name of the newest named visit. Attributes: `species_id`, `scientific_name`, `camera`, `when`, `seconds`, `on_list`, and `visit_url` and `picture_url` when the page's address is set. |
| `image.lifercam_last_bird_picture` | The best picture of that visit. |
| `event.lifercam_bird_visit` | Fires when a named visit ends. `event_type` is `visit`, `new_species` (not yet on the feeder list), `back` (the first visit after 7 days or more away, with `away_days`) or `test` (the test alert button). Same attributes as Last bird, and `earlier` (see below). |
| `event.lifercam_bird_heard` | Fires when a stretch of a bird's sound has ended: at most once in 10 minutes for a species on one camera. `event_type` is `heard`, `first_heard` (the first time ever at this box), `heard_back` (after 7 days or more without it) or `new_species` (not yet on the feeder list: it waits for your yes on Check). Attributes: `species_id`, `common_name`, `scientific_name`, `camera`, `when`, `sure` (0 to 1), `on_list` (answered yes, or seen and counted) and `earlier`. |
| `sensor.lifercam_last_heard` | The common name of the newest bird heard. Attributes: `species_id`, `scientific_name`, `camera`, `when`, `sure`, `on_list`. |
| `sensor.lifercam_species_heard_today` | Species heard today. |
| `sensor.lifercam_visits_today` | Counted visits today. |
| `sensor.lifercam_species_today` | Species counted today. |
| `sensor.lifercam_species_on_the_list` | Species on the feeder list. |
| `sensor.lifercam_<species>` | One for each species on the feeder list: its counted visits today. Attributes: `common_name`, `scientific_name`, `first_seen`, `last_seen`, `visits_7d`, `visits_30d`, `days_30d`, `regularity`, and `heard_today`, `heard_7d`, `heard_30d` (stretches of sound), `last_heard`. |
| `binary_sensor.lifercam_<camera>_camera` | On while that camera is being watched. |

The numbers are the ones the LiferCam page shows. A visit counts when its
species has your yes on the Check page. A correction on the page reaches Home
Assistant within about a minute. A species sensor goes away when the species
leaves the list.

A species you have not said yes to fires `new_species` at its first visit, and
at most once a day after that until you answer on the Check page. Its other
visits fire `visit` with `on_list` false. A species first heard waits for your
yes in the same way: Bird heard fires `new_species` for it, at most once a day
and shared with its visits, so a species seen and heard the same day is new
once.

Birds are heard only while LiferCam listens (see [sound.md](sound.md)). A
species heard joins the feeder list once you say yes to it on Check, but a
species sensor is made only for a species that has been seen; `heard_today` on
a species sensor is its stretches of sound today. Species heard today counts
every species heard, waiting or not. A species you ruled out at the feeder is
left out.

Last bird, Last heard and both events also have `path`: the page of LiferCam
an alert about it opens, such as `/heard`, or `/check` for a `new_species`
event. It is counted from LiferCam's first page.

`earlier` lists the events already sent today for the same species, each as
`[seconds ago, event type, camera]`. The alert blueprint uses it for its quiet
time.

While LiferCam is off, or cannot reach the broker, the entities show as
unavailable. Events are not saved up for later.

## A ready-made alert

[blueprints/lifercam_alert.yaml](blueprints/lifercam_alert.yaml) is an
automation blueprint: import it once, fill in a form and you have alerts. It
needs Home Assistant 2026.7 or newer.

The messages read like this: "Northern Cardinal at the feeder", "New at your
feeder: Pine Siskin", "Back at your feeder: Pine Siskin", "Heard: Carolina
Wren", "Heard for the first time: Carolina Wren", "Heard again: Carolina Wren",
"Heard, new at your feeder: Carolina Wren".

### Putting it into Home Assistant

The [LiferCam Proxy app](home-assistant-app.md) puts it in for you and keeps it
up to date. Without the app:

On the Blueprints page (**Settings**, **Automations & scenes**, **Blueprints**)
select **Import blueprint**, enter

```
https://github.com/chasem12345/LiferCam/blob/main/docs/blueprints/lifercam_alert.yaml
```

select **Preview**, then **Import blueprint**. Home Assistant asks you to
continue only if you trust the source. Or copy the file by hand:

1. In Home Assistant's configuration folder (where `configuration.yaml` is),
   make the folder `blueprints/automation/lifercam/`. The File editor or Samba
   add-on can do this.
2. Copy `lifercam_alert.yaml` into it.
3. Go to **Settings**, **Tools**, **YAML** and reload the automations.
4. Go to **Settings**, **Automations & scenes**, **Blueprints**. Select
   **LiferCam bird alert**, fill in the form and select **Save**. Give the
   automation a name.

To update it, import it again (an imported blueprint can be re-imported from
its menu on the Blueprints page), or copy the new file over the old one and
reload the automations. ([Home Assistant: using automation
blueprints](https://www.home-assistant.io/docs/automation/using_blueprints/))
You can make more than one automation from it, for example one for your phone
and one for another person's.

### The form

| Field | What to put |
|---|---|
| Bird visit event | `event.lifercam_bird_visit`. |
| Bird heard event | `event.lifercam_bird_heard`, or nothing for no alerts about sound. |
| Where to send it | A notify action. For a phone with the Home Assistant app: `notify.mobile_app_<phone>`. To reach several phones, make a notify group and name it here. The default, `notify.persistent_notification`, shows the alert in Home Assistant itself. |
| Title | The title of each notification. |
| What to alert on | New species, back after a week or more, every visit, first heard, every heard bird. The heard choices do nothing without the Bird heard event. |
| Cameras | Camera names as LiferCam has them. Empty means all. |
| Species to skip | Common names or species ids, one in each box. |
| Tap opens | Where a tap on the notification goes: Home Assistant's address of the LiferCam page, `/app/<id>`. The [LiferCam Proxy app](home-assistant-app.md#a-tap-on-an-alert) fills it in. Without the app, leave it empty. |
| Quiet time per species | Minutes. No second alert for a species within it, whether it was seen or heard, except a species new at the feeder. 30 to start with. |
| Picture | The Last bird picture through Home Assistant, the picture on the LiferCam page, or none. |
| Last bird picture | `image.lifercam_last_bird_picture`, for the first choice above. |
| Also alert on test events | Whether the test button sets this automation off. |

### A tap on the alert

With **Tap opens** filled in, a tap opens LiferCam inside Home Assistant: the
visit, **Check** for a new species, **Heard** for sound. With it empty, a tap on
an alert about a visit opens the visit at **Address of the LiferCam page**, if
you set one; the phone must be able to reach that address. Otherwise the tap
does what the Home Assistant app does by itself. This has not been tried on a
phone.

### The picture

The picture needs the Home Assistant app on the phone. The first choice comes
through Home Assistant and needs nothing else. It is the picture of the newest
bird at the moment the phone fetches it. The second choice is the picture of
that very visit, but the phone must be able to reach the LiferCam page at the
address you gave LiferCam, so away from home it needs your own way in. Alerts
about sound have no picture.

### The quiet time, and where it can be off

Home Assistant gives an automation nowhere to keep a time for each species
without helpers made by hand. So LiferCam says in each event what it already
sent for that species today, and the blueprint works out from that when it
last alerted. It follows that:

- After LiferCam starts again, and after midnight, the next alert about a
  species may come early.
- An event the automation did not see (it was off, or Home Assistant was
  starting) counts as if it had alerted, so one alert may be held back for the
  length of the quiet time.
- Changing the form changes how the day so far is counted.
- A species heard and then seen within the quiet time gives one alert. The
  one exception: a species new at the feeder always alerts, also when it was
  heard a moment before.
- For a species with more than 250 events in a day the count starts later than
  midnight, and the quiet time is then less exact.

### Testing it

On LiferCam's **Settings** page, under **Home Assistant**, press **Send a test
alert**. LiferCam sends one Bird visit event of type `test`, for a bird called
"Test bird", and says so on the page. Your automation should send "Test alert
from LiferCam: Test bird", with the newest bird's picture (or a drawn one when
there is no bird yet). The quiet time, the cameras and the species to skip do
not apply to a test. No sensor changes. The button uses the saved settings,
and says so plainly when the link is off or not connected.

### Removing it

Delete the automations made from it (**Settings**, **Automations & scenes**),
then on the **Blueprints** page select the three dots on **LiferCam bird
alert** and **Delete blueprint**.

## Two automations

Both use the **Event received** trigger of current Home Assistant releases.

A note when a species that is not on the list turns up:

```yaml
alias: "New bird at the feeder"
triggers:
  - trigger: event.received
    target:
      entity_id: event.lifercam_bird_visit
    options:
      event_type:
        - new_species
actions:
  - action: persistent_notification.create
    data:
      title: "New bird at the feeder"
      message: >-
        {{ state_attr('event.lifercam_bird_visit', 'common_name') }} at
        {{ state_attr('event.lifercam_bird_visit', 'camera') }}.
        Check it on the LiferCam page.
mode: queued
```

A note when one species you like comes to the feeder:

```yaml
alias: "Cardinal at the feeder"
triggers:
  - trigger: event.received
    target:
      entity_id: event.lifercam_bird_visit
    options:
      event_type:
        - visit
        - back
conditions:
  - condition: template
    value_template: >-
      {{ state_attr('event.lifercam_bird_visit', 'common_name') == 'Northern Cardinal' }}
actions:
  - action: persistent_notification.create
    data:
      title: "Cardinal"
      message: "A Northern Cardinal was at the feeder."
mode: queued
```

## Removing LiferCam

1. In LiferCam, untick **Show LiferCam in Home Assistant** and save. The
   entities turn unavailable.
2. In Home Assistant, open the LiferCam device (Settings, Devices and services,
   MQTT) and delete it. That also clears the discovery message on the broker.

The broker still holds the last states, under `lifercam/<box id>/`. They do no
harm. To clear them, delete those retained topics with your broker's tools.

The box id is in `homeassistant.json` in the data folder. Keep that file and
the box stays the same device, also when a container is made again around the
same data. Delete it to start as a new device.

## For the curious: the topics

| Topic | Holds |
|---|---|
| `<prefix>/device/<box id>/config` | the discovery message (retained) |
| `<prefix>/status` | listened to: Home Assistant saying it has started |
| `lifercam/<box id>/status` | `online` or `offline` (retained, and the will) |
| `lifercam/<box id>/last_bird`, `/last_picture`, `/totals`, `/species_...`, `/camera_...` | states (retained) |
| `lifercam/<box id>/last_heard` | state (retained) |
| `lifercam/<box id>/bird_visit`, `/bird_heard` | events (not retained) |

All at QoS 1. `internal/mqtt` is a small MQTT 3.1.1 client and
`internal/homeassistant` does the rest; `tools/hacheck` checks both against a
real Mosquitto and a real Home Assistant.
