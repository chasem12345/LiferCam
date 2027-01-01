# Where to look: a window on a camera's picture

The bird finder looks at a picture 640 pixels on its longer side. How well it
finds a bird depends mostly on how many of those pixels the bird covers. A
camera zoomed out far enough to see hawks on the feeder pole gives each small
bird few of them.

A window is one box on the camera's picture. LiferCam cuts it out, scales it to
fill the finder's picture and looks for birds only there. The pictures that are
kept, the live view and the areas still work on the whole picture.

## Setting it

Adding a camera asks for it as step 2: draw a box around the feeders and press
**Save**, or press **Skip: look at the whole picture**.

Later, on a camera's page under **Settings**, **Where to look**: the boxes lie over the
camera's picture, each with its number. **Add a box** puts down one more, or
drag on the picture to draw one. Drag a box to move it, or a corner or a side to
change its size. **Delete box** takes one away. Then press **Save**. **Look at
the whole picture** takes all the boxes away, and so does saving with none left.
A camera can have up to four.

A camera with no box shows one that is the whole picture. Draw on it, or press
**Add a box**, and the new box takes its place.

Settings and Today point out a camera with no box, with **Draw a box** and
**Don't show again**. The notice also stays away after **Skip** or **Look at the
whole picture**, or when the last box is deleted and saved. That is kept with the
camera as `"wholePicture": true`, and drawing a box takes it out.

With a keyboard, Tab to a box: the arrows move it, Shift and the arrows change
its size, Delete removes it. The four percentages of each box can also be typed,
which works without JavaScript too: fill in the empty four to add a box, and
empty a box's four to delete it.

Saving a change starts that camera again, as the program reads the boxes when it
starts a camera. Saving a page you did not change does not.

In the settings file one box is kept with the camera, as shares of the picture
(0 at the left and top, 1 at the right and bottom):

```json
"window": {"x0": 0.2, "y0": 0.25, "x1": 0.8, "y1": 0.85}
```

The rule: `0 <= x0 < x1 <= 1`, the same for `y`, and the window is at least a
quarter of the picture's width and a quarter of its height. No `window`, or one
that is the whole picture, means the whole picture, and then nothing differs
from a program without this setting.

### Cut from the large stream

A camera with a large stream can have the boxes cut from that stream: tick **Cut
the boxes from the large stream** (ticked already while the camera has no box;
a camera with no large stream has no such tick box), or write `"fromLarge": true` inside
`"window"`. The program then reads the large stream to look for birds, in place
of the small one, and shrinks its frames to 640 wide for everything after the
finder. The finder sees the box in the camera's real detail, not in enlarged
pixels. The cost is decoding the large stream all the time: about 0.4 of a
processor core for a 4K stream on the bench PC (docs/load.md), and more work
after the finder because more birds are found. It does nothing without a box or
without a large stream. The small stream is then only used by the live view.

On the bench a replay takes it as `-window x0,y0,x1,y1`; without the flag it
uses the window of the camera named with `-camera`, when the settings have one.

## How it works

- The window is cut from the camera's own picture, before it is shrunk to
  `maxWidth`. A camera watched by its 4K stream with `maxWidth` 640 therefore
  gives the finder real detail inside the window.
- The window's edges are moved to even pixel numbers. Its longer side is scaled
  to 640: with bicubic when that enlarges it, by area when it shrinks it.
- A box the finder gives is divided by the scale and moved by the window's top
  left (`core.Frame.InFrame`). Everything after that works in the pixels of the
  whole frame.
- The still picture on the live and Settings pages is made from the whole frame,
  not from the finder's picture.

## Several boxes

A camera can have up to four boxes at once, for example one for each feeder and
one for the top of the pole. The finder looks once at each, and each box fills
the finder's picture by itself. Two small boxes, one on the left feeders and one
on the right, give each bird more finder pixels than one large box around both.
Boxes may overlap. Each follows the rule above: at least a quarter of the width
and a quarter of the height.

Draw them on the camera's Settings page, as said under **Setting it**. In the
settings file two or more are a list:

```json
"windows": [
  {"x0": 0.25, "y0": 0.34, "x1": 0.52, "y1": 0.86},
  {"x0": 0.47, "y0": 0.34, "x1": 0.72, "y1": 0.86}
]
```

- A camera with one box is saved under `window`, as before, so such a file does
  not change and an older copy of the program still reads it. Two or more are
  saved under `windows`. An older copy of the program does not know that key: it
  looks at the whole picture, and would drop the boxes if it saved the file.
- A file may not hold both keys. The program says so and does not start, since
  guessing which was meant could lose a box.
- If any box has `"fromLarge": true` and the camera has a large stream, all the
  boxes are cut from the large stream.
- On the bench, `-window` takes several boxes separated by `;`.
- `status.json` lists each camera's boxes under `windows`, also when there is
  only one.

One ffmpeg still does all the cutting. It stacks the finder pictures into one,
640 wide and 640 high for each box. Each box has its own motion check, and the
finder runs only on the boxes that need it: one where something moves, or where
a bird being followed is in or near it.

### One bird in two boxes

A bird where boxes overlap is found once in each. Before the birds are followed,
two boxes from different windows are made one when they overlap by half
(intersection over union 0.5) or one covers 70% of the other. The one that does
not touch the edge of its own window is kept, since an edge can cut a bird in
two; then the one with the higher score. Two boxes from the same window are
never joined. One thing can go wrong: a small bird right in front of a large one
can be taken for the large one, when another window shows the large one.

## What is lost

Birds outside the window are not seen at all: not counted, not named, no
picture. A bird partly outside it may be found smaller than it is, or not at
all. The smallest bird that is kept (24 pixels of the full frame on its longer
side) is the same with and without a window.

The measurements behind this page are kept by the maintainers and are not
part of the public repository.
