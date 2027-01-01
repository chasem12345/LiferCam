# LiferCam Proxy

Shows a LiferCam that runs on another machine in Home Assistant's sidebar, lets
a tap on a phone alert open it there, and
installs LiferCam's alert blueprint. It does not run LiferCam itself, and it
makes no automations.

## Setting it up

1. On the **Configuration** tab, set **LiferCam page address**, for example
   `http://192.168.1.20:8090`. No path after the port. An IP address is
   safest. Save, and start the app.
2. Open LiferCam's page directly (not through Home Assistant). Go to
   **Settings**, **Home Assistant**, type Home Assistant's IP address under
   **Address of the Home Assistant machine**, and press **Save Home
   Assistant**.
3. Back on this app's page, turn on **Show in sidebar** and open **LiferCam**.
   Only administrators see it.

## The alert blueprint

Every start writes `blueprints/automation/lifercam/lifercam_alert.yaml` in Home
Assistant's configuration folder, **over any change you made to it**. When the
file changed, automations are reloaded. The **Log** tab says what happened. Make
your alert under **Settings**, **Automations & scenes**, **Blueprints**.

## A tap on an alert

A tap on an alert made from the blueprint opens LiferCam in Home Assistant: the
visit, **Check** for a new species, or **Heard**. The app fills this in, as the
blueprint's **Tap opens**, so there is nothing to type. An automation you saved
with that field empty keeps it empty: open it and put in the address that the
blueprint now shows as its default.

Only administrators can open the app's page.

## If it does not work

- "LiferCam does not answer to this name", or links that open Home Assistant
  pages: the address in step 2 is not the one LiferCam sees.
- 502 Bad Gateway: the app cannot reach LiferCam at the address in step 1.
- The app stops at once: the **Log** tab says why.

## Why it asks for access

- Home Assistant's configuration folder, to write the blueprint.
- The Home Assistant API, to reload automations. Home Assistant gives that
  access as an administrator's; the app uses it for the reload only.

Asking the Supervisor for its own id, for "Tap opens", needs no extra access.

More, and what has not been tried yet:
<https://github.com/chasem12345/LiferCam/blob/main/docs/home-assistant-app.md>

Free software under the GNU Affero General Public License, version 3.
Questions and bug reports: <https://github.com/chasem12345/LiferCam/issues>
