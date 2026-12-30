# The live view

**Live** on the page plays each camera as it is now, with its sound.

Nothing is converted. While somebody watches, one ffmpeg process per camera
copies the stream into short HLS files under `<data>/live/`. It stops about 30
seconds after the last viewer leaves and its files are removed. It uses one
more connection to the camera.

Without a viewer a camera has two connections from LiferCam: one for the small
stream, which gives both the pictures and the sound ([sound.md](sound.md)), and
one for the large stream, when it has one.

**Sharp** plays the camera's large stream, when it has one. It takes much more
of the network and of the viewer's device. The browser remembers the choice.

Sound starts off, because browsers ask for a press first. **Sound on** turns it
on. Only AAC, MP3 and Opus sound can be played; other sound (G.711) is left
out.

The page plays it with a small player of its own in Edge, Chrome, Firefox and
Safari on a computer (it starts sooner and stays closer to live there), and
with the browser's own HLS player on an iPhone. An
H.264 camera plays in any current browser. An H.265 camera needs a browser and
a device that can decode H.265: Safari does; Edge, Chrome and Firefox only on
some devices. Where the video cannot be played, the page says so and shows a
still picture that is refreshed about once a second, without sound.

The picture is a few seconds behind. The page says how far when it is more
than about four.

When something is wrong, add `?state=1` to the page's address to see what each
player knows. `?how=native`, `?how=mse` or `?how=still` keeps to one way of
playing.
