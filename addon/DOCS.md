# LiferCam

LiferCam watches your bird-feeder cameras, finds and names the birds on this
machine, and shows them on a page you open from Home Assistant's sidebar.

It needs a 64-bit Intel or AMD machine. No graphics card is used.

## Before you start: the model files

The model files are not part of the app. You have them as one file,
`lifercam-models.tar`.

1. Unpack that file on your computer. You get a folder called `models`.
2. Open Home Assistant's `share` folder (the Samba app shows it as a network
   folder).
3. Make a folder there called `lifercam`, and copy `models` into it. You should
   end up with `share/lifercam/models/yolox_s.onnx` and the other files.

If they are missing, LiferCam does not start and its **Log** tab says so.

## First start

1. Press **Start**, and wait for the Log tab to say the page is up.
2. Turn on **Show in sidebar** if it is not on, and open **LiferCam** there.
3. Go to **Settings** on the LiferCam page. Choose where the feeder is and add
   your camera.

There is nothing to set on the app's Configuration tab.

## Home Assistant sensors and alerts

On the LiferCam page, under **Settings**, **Home Assistant**, give the address
of your MQTT broker. With the Mosquitto broker app that is `core-mosquitto`,
with the user name and password of a Home Assistant user.

Leave **Address of the LiferCam page** empty. As an app the page is reached
only through Home Assistant, so direct links to pictures do not work.

## What is kept, and backups

Your settings (with the camera's password), the database and the pictures are
in the app's own storage. They are part of Home Assistant's backups, so backups
grow with the pictures. Under **Settings**, **Keeping**, you can choose how
long pictures are kept.

Uninstalling the app may delete all of it. Make a backup first.
