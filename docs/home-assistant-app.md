# LiferCam in Home Assistant's sidebar

**LiferCam Proxy** is a Home Assistant app (Home Assistant used to call apps
add-ons). LiferCam itself keeps running where it is, for example in Docker on
another machine ([docker.md](docker.md)). The app does three things:

- shows LiferCam's page in Home Assistant's sidebar, behind Home Assistant's
  own sign-in;
- puts LiferCam's [alert blueprint](home-assistant.md#a-ready-made-alert) into
  Home Assistant;
- makes [a tap on an alert](#a-tap-on-an-alert) open LiferCam there.

It makes no automations. It is separate from the MQTT link that gives Home
Assistant the birds ([home-assistant.md](home-assistant.md)); you can use
either one or both.

You need Home Assistant 2026.12 or newer, installed in a way that has apps,
on a 64-bit Intel, AMD or ARM machine.

## Setting it up

1. In Home Assistant, go to **Settings**, **Apps**, and select **Install app**.
2. In the menu at the top right, select **Repositories**. Enter
   `https://github.com/chasem12345/LiferCam` and select **Add**.
3. Open **LiferCam Proxy** and install it. Home Assistant builds it on its own
   machine.
4. On the app's **Configuration** tab, set **LiferCam page address**, for
   example `http://192.168.1.20:8090`. Use `http` or `https`, a name or an IP
   address, and a port if it needs one. No path after the port. Save, and
   start the app.
5. Open LiferCam's page the usual way (not through Home Assistant). Go to
   **Settings**, **Home Assistant**. Under **Address of the Home Assistant
   machine**, type Home Assistant's IP address, for example `192.168.1.5`.
   Press **Save Home Assistant**. It counts at once.
6. In Home Assistant, turn on **Show in sidebar** on the app's page, and open
   **LiferCam**. Only administrators see it.

The setting in step 5 is `proxyFrom` in `lifercam.json`. It can also be given
as `-proxy-from` when the program is started; the page then cannot change it.

## What the address in step 5 does

LiferCam treats requests from that one address differently:

- it accepts any name the page was opened by (the `hosts` rule is not applied);
- it puts Home Assistant's path in front of its links;
- it accepts a form sent from the name Home Assistant says the browser used.

Every other address is treated as before. The page still has no sign-in of its
own: opening it directly works as it always did.

Everything on the Home Assistant machine shares its address, other apps
included. Name only a machine you trust.

## If the sidebar does not work

- **"LiferCam does not answer to this name"**, or links that open Home
  Assistant pages: the address in step 5 is not the one LiferCam sees.
- **502 Bad Gateway:** the app cannot reach LiferCam. Check the address in step
  4, and that LiferCam's port is open to the network (`listen` in the README).
- **The app stops at once:** its **Log** tab says why. A name that cannot be
  looked up stops it; use the IP address. A `.local` name may not work.
- **An `https` address:** the app checks the certificate. One that it does not
  trust is refused.
- A proxy of your own between Home Assistant and LiferCam changes the address
  LiferCam sees. This has not been tried.

## LiferCam in Docker: which address does it see?

The app's requests leave the Home Assistant machine under that machine's
address on your network.

With Docker Engine on Linux, as in [docker.md](docker.md), a published port
keeps the sender's address when the sender is another machine. So put Home
Assistant's own address in step 5. In our test (Docker Engine 29.10, port
published with `-p`):

| Request from | LiferCam saw |
|---|---|
| another machine | that machine's address |
| the Docker machine, by `127.0.0.1` | the Docker network's gateway address |

**Do not type a Docker gateway address** (such as `172.18.0.1`) in step 5. Some
setups show every sender under that one address. LiferCam would then treat
everyone as Home Assistant and stop checking the name the page is opened by.
This is to be expected with Docker Desktop (Windows and Mac) and with rootless
Docker, which by default does not keep the sender's address. Neither was tried.

## The alert blueprint

Every time the app starts it writes
`blueprints/automation/lifercam/lifercam_alert.yaml` in Home Assistant's
configuration folder. **A change you made to that file is overwritten.** To keep
your own version, copy it under another file name.

- If the file changed, the app asks Home Assistant to reload automations, so
  automations made from the blueprint use the new one.
- If it did not change, the app does nothing.
- Either way the app's log has one line about it. If the reload fails, the line
  says so; reload automations yourself.

Make your alert under **Settings**, **Automations & scenes**, **Blueprints**
([home-assistant.md](home-assistant.md#the-form) explains the form). If you
imported the blueprint from a web address before, Home Assistant may list it
twice; the app only updates its own copy.

Removing the app leaves the file and your automations.

## A tap on an alert

Home Assistant shows the app's page at `/app/<the app's id>`. The id begins
with a part made from the repository's address, so the app asks the Supervisor
for it at each start (`/addons/self/info`, which needs no extra permission) and
writes `/app/<id>` into the installed blueprint as the default of **Tap
opens**. If the Supervisor does not answer, the blueprint is installed with the
field empty, the log says so, and the next start tries again.

The phone then opens `/app/<id>` and the event's `path`, for example
`/app/<id>/check`. Home Assistant loads LiferCam's first page and tells it the
rest of the path; the page then goes there. It does so only from its first page,
and once for each path in a browser tab, so that **Today** is never sent away.
This has two limits, neither tried on a phone:

- if LiferCam is already open on the phone, a tap may change Home Assistant's
  address and leave the page where it is;
- a second tap on an alert with the same address (**Check**, **Heard**) in the
  same tab may stay on the first page.

## For maintainers

The app is `lifercam_proxy/`, and `repository.yaml` makes this repository an app
repository. The app's folder is all Home Assistant builds from, so it holds a
copy of `docs/blueprints/lifercam_alert.yaml`. A Go test fails when the two
differ.

**Raise `version` in `lifercam_proxy/config.yaml` with every change in that
folder, the blueprint included.** Otherwise Home Assistant does not rebuild the
app and keeps the old blueprint.

No image is published. Do not add an `image` key without publishing one.

## Where each Home Assistant fact comes from

Read 2026-12-31.

| Fact | Source |
|---|---|
| `repository.yaml` at the root with `name`, `url`, `maintainer` (only `name` required); how a user adds a repository; the Supervisor clones it with Git | <https://contributors.home-assistant.io/apps/guides/repository/> |
| `config.yaml` keys `name`, `version`, `slug`, `description`, `url`, `arch`, `homeassistant`, `init`, `ingress`, `ingress_port`, `panel_icon`, `panel_title`, `panel_admin`, `homeassistant_api`, `map`, `options`, `schema`, `image`; `homeassistant_config` is mounted at `/homeassistant`; without `image` the app is built on the device | <https://contributors.home-assistant.io/apps/reference/configuration/> |
| `match(regex)`, an option that must be filled in (`null`), options in `/data/options.json` | <https://contributors.home-assistant.io/apps/guides/options/> |
| `DOCS.md`, `translations/` | <https://contributors.home-assistant.io/apps/reference/files/> |
| Any base image may be used (keep `init` on without S6); `BUILD_FROM` is no longer passed | <https://contributors.home-assistant.io/apps/guides/dockerfile/> |
| Accept only `172.30.32.2`; `X-Forwarded-Prefix` (trust it from 2026.12), `X-Ingress-Path` deprecated | <https://contributors.home-assistant.io/apps/guides/ingress/> |
| Apps are on `172.30.32.0/23`; `supervisor` is `172.30.32.2`; `SUPERVISOR_TOKEN` | <https://contributors.home-assistant.io/apps/reference/environment/> |
| `homeassistant_api`, `http://supervisor/core/api/`, the `Authorization: Bearer` header | <https://contributors.home-assistant.io/apps/guides/communication/> |
| `/addons/self/<endpoint>` (`info` among them) needs no `hassio_api` or role | <https://contributors.home-assistant.io/apps/supervisor-api/>, source: <https://github.com/home-assistant/supervisor/blob/main/supervisor/api/middleware/security.py> (read 2027-01-01) |
| `info` gives the app's `slug` | source: <https://github.com/home-assistant/supervisor/blob/main/supervisor/api/apps.py> (read 2027-01-01) |
| The app panel at `/app/<slug>` gives the frame the rest of the path: `home-assistant/subscribe-properties`, `home-assistant/properties` | source: <https://github.com/home-assistant/frontend/blob/dev/src/panels/app/ha-panel-app.ts> (read 2027-01-01) |
| `clickAction` (Android) and `url` (iOS) open a page; a relative address is of Home Assistant | <https://companion.home-assistant.io/docs/notifications/notifications-basic> (read 2027-01-01) |
| `POST /api/services/<domain>/<service>` | <https://contributors.home-assistant.io/core/internals/rest-api/> |
| Blueprints live in `<config>/blueprints/automation/`; reload automations after changing one | <https://www.home-assistant.io/docs/blueprint/tutorial/> |
| Reloading automations reads blueprints again (`automation.reload`) | source: <https://github.com/home-assistant/core/blob/dev/homeassistant/components/automation/services.py> |
| `X-Forwarded-Host` carries the name the browser used, and reaches the app | source: <https://github.com/home-assistant/core/blob/dev/homeassistant/components/hassio/ingress.py>, <https://github.com/home-assistant/supervisor/blob/main/supervisor/api/ingress.py> |

About Docker and nginx:

| Fact | Source |
|---|---|
| Other machines see only the Docker machine's address for what containers send | <https://docs.docker.com/engine/network/drivers/bridge/> |
| Rootless Docker does not keep the sender's address by default | <https://docs.docker.com/engine/security/rootless/troubleshoot/> |
| Docker Desktop receives connections in a process of its own | <https://docs.docker.com/desktop/features/networking/> |
| nginx changes only `Host` and `Connection` of the request headers it passes on | <https://nginx.org/en/docs/http/ngx_http_proxy_module.html> |

## Not confirmed

Tried only with Docker standing in for Home Assistant, never with a real one:

- a tap on an alert on a phone, and the app's page following the path;
- installing the app from the repository, and building it there;
- whether Home Assistant can add a **private** GitHub repository. The official
  page says any Git URL the device can reach works and says nothing about
  signing in, so expect the repository to need to be public;
- the page, and live video, inside Home Assistant's frame;
- the reload of automations against a real Home Assistant;
- the ARM (`aarch64`) build;
- an `https` LiferCam address.
