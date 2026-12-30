# LiferCam as a Home Assistant app (add-on)

Home Assistant now calls add-ons **apps** (in its menus and its developer
pages). This page says "app".

The app is a thin wrapper: the same program and the same `Dockerfile` as
[docker.md](docker.md), with a `config.yaml`, a start script and a few added
lines. It is built on the Home Assistant machine as a **local app**. Nothing is
published to any registry. 64-bit Intel or AMD only.

**Not tested yet:** installing and running it on a real Home Assistant. See the
hand check below. What was tried (2026-12-26): the image built from the made
folder with plain Docker, and run with a stand-in proxy at `172.30.32.2` that
serves it under a long path.

## Make the app folder

On the computer with this repo (Linux or WSL):

```sh
tools/addon/make.sh /somewhere/empty
```

This makes `/somewhere/empty/lifercam` (the app folder) and
`/somewhere/empty/lifercam-app.tar` (the same as one file). It holds the
source, the Dockerfile, `config.yaml`, `run.sh` and `DOCS.md`. It holds no
model files, settings or passwords. The version in `config.yaml` is stamped
with the date and time, so Home Assistant can tell a newer copy.

## Hand check: install it

You need Home Assistant OS on a 64-bit Intel or AMD machine, Home Assistant
2026.12 or newer (**Settings**, **About**), the Samba app or the Terminal & SSH
app, and the models bundle `lifercam-models.tar` (`tools/bundle/bundle.sh`).

1. Unpack `lifercam-models.tar` on your computer. Copy its `models` folder to
   `share/lifercam/models` on the Home Assistant machine.
2. Run `tools/addon/make.sh` and copy the `lifercam` folder into the
   `local_apps` folder (the Samba share or `/local_apps` in the terminal; older
   releases call it `addons`).
3. In Home Assistant: **Settings**, **Apps**, **Install app**. In the
   top-right menu choose **Check for updates**, and reload the page if needed.
4. Under **Local apps** open **LiferCam** and press **Install**. The build
   downloads Go, Debian, ffmpeg and ONNX Runtime, so it takes a while and needs
   the internet.
5. Press **Start** and open the **Log** tab. It should say the page is up.
6. Open LiferCam from the sidebar. Check, in this order:
   - the page has its colours and layout, and the tabs work;
   - **Settings**: choose the place and save (this tries a form), then add the
     camera and press **Test the camera**;
   - **Live** shows moving video;
   - after a bird: the visit's pictures show, **Save** downloads one, and
     **Keep for good** works.
7. Try it once from the Home Assistant phone app and, if you use one, through
   your remote address.
8. Check that `http://<the machine's address>:8090` does **not** open. The app
   publishes no port.

If a button answers "LiferCam refused this: it did not come from its own
page", note how you reached Home Assistant and report it.

To try the missing-models message, start the app before step 1: the Log tab
should say that the model files are missing.

### Updating

Make the folder again, replace `local_apps/lifercam`, choose **Check for
updates**, then update the app. If Home Assistant offers no update, use
**Rebuild** on the app's page, or uninstall and install again (make a backup
first: uninstalling may delete the app's data).

## How it fits together

| What | In the app |
|---|---|
| Settings, with the camera's password | `/data/config/lifercam.json` |
| Database and pictures | `/data/lifercam` |
| Model files | `/share/lifercam/models`, read only |
| Page | port 8090 inside the app, shown by ingress; no port published |
| Time zone | the `TZ` Home Assistant sets |

The program is started with `-ingress 172.30.32.2`. Then:

- only that address may open the page; anything else gets a plain refusal. The
  one exception is the health check asking `/status.json` from inside the app;
- the path prefix is read from `X-Forwarded-Prefix`, or `X-Ingress-Path`;
- the `hosts` rule is not applied: you reach Home Assistant by whatever name
  you use, and Home Assistant has already signed you in. A form is still only
  accepted from the page's own site.

Without `-ingress` (Docker, or the program by itself) the headers are ignored
and nothing changes.

The app runs as root inside its container, unlike the Docker image (user
1000): the app's `/data` belongs to root.

## What Home Assistant's pages say, and what was not confirmed

Read on 2026-12-26. `developers.home-assistant.io/docs/apps/...` now redirects
to `contributors.home-assistant.io/apps/...`.

| Fact used | Page |
|---|---|
| `config.yaml` needs `name`, `version`, `slug`, `description`, `arch` (`aarch64`, `amd64`); `map` types, with `share` at `/share` and `read_only` true unless said; `data` at `/data`; `ingress`, `ingress_port` (default 8099), `panel_icon`, `panel_title`, `homeassistant`, `backup_exclude`, `boot`, `startup`, `timeout` | <https://contributors.home-assistant.io/apps/reference/configuration/> |
| Ingress: accept only `172.30.32.2`; `X-Forwarded-Prefix` is added to every request, `X-Ingress-Path` has the same value and is deprecated; never apply both; releases before 2026.12 pass on a browser's `X-Forwarded-Prefix`, so require 2026.12.0 | <https://contributors.home-assistant.io/apps/guides/ingress/> |
| `X-Ingress-Path` is removed in 2027.12 | <https://contributors.home-assistant.io/blog/2026/12/09/ingress-path-deprecation/> |
| The `Dockerfile` carries its own base image; `BUILD_FROM` is no longer passed; `build.yaml` is deprecated | <https://contributors.home-assistant.io/apps/guides/dockerfile/> |
| Without `image`, the app is built on the machine from its `Dockerfile`; `DOCS.md` is the Documentation tab | <https://contributors.home-assistant.io/apps/reference/files/> |
| Local apps go in `local_apps`; **Settings**, **Apps**, **Install app**, **Check for updates**, **Local apps** | <https://contributors.home-assistant.io/apps/first-app/> |

From Home Assistant's source (not its documentation):

- The proxy passes the browser's `Host` and `Origin` through and sets
  `X-Forwarded-Host`
  (<https://github.com/home-assistant/core/blob/dev/homeassistant/components/hassio/ingress.py>,
  <https://github.com/home-assistant/supervisor/blob/main/supervisor/api/ingress.py>).
- The Supervisor sets `TZ` and mounts `share` at `/share`
  (<https://github.com/home-assistant/supervisor/blob/main/supervisor/docker/app.py>,
  <https://github.com/home-assistant/supervisor/blob/main/supervisor/docker/const.py>).

Not confirmed:

- Everything that only a real install can show: the build on the machine, the
  page inside Home Assistant's frame, live video through ingress.
- That the two `backup_exclude` patterns match the video folders.
- That **Check for updates** offers the newer version of a local app, and what
  **Rebuild** picks up. No official page was found for either.
- That the app may read model files copied through Samba (it runs as root, so
  it should).
