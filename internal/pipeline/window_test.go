package pipeline

import (
	"context"
	"encoding/binary"
	"testing"
	"time"

	"lifercam/internal/core"
)

// The finder gives places in its own picture; with a window they are moved to
// where they are in the camera's frame before anything else sees them.
func TestABirdFoundInAWindowIsSavedWhereItIsInTheFrame(t *testing.T) {
	const offX, offY = 100, 40
	start := time.Date(2026, 12, 23, 9, 0, 0, 0, time.UTC)
	b := bird{from: 0, to: 40, x: 50, y: 60, size: 60, rgb: red} // as the window has it
	frames := make(chan *core.Frame)
	go func() {
		defer close(frames)
		for i := 0; i < 80; i++ {
			f := &core.Frame{Camera: "cam", Index: int64(i), Time: start.Add(time.Duration(i) * time.Second / fps),
				W: fw, H: fh, RGB: make([]byte, fw*fh*3), Det: make([]byte, core.DetSize*core.DetSize*3),
				Scale: 1, OffX: offX, OffY: offY, ViewW: fw - offX, ViewH: fh - offY}
			if i <= b.to {
				bx := f.InFrame(b.box(i))
				for y := int(bx[1]); y < int(bx[3]) && y < fh; y++ {
					for x := int(bx[0]); x < int(bx[2]) && x < fw; x++ {
						copy(f.RGB[(y*fw+x)*3:], b.rgb[:])
					}
				}
			}
			binary.LittleEndian.PutUint32(f.Det, uint32(i))
			frames <- f
		}
	}()
	sink := newSink()
	cam := New(Options{Camera: "cam", AlwaysFind: true}, &scriptFinder{birds: []bird{b}}, colourNamer{}, sink, nil)
	if err := cam.Run(context.Background(), frames); err != nil {
		t.Fatal(err)
	}
	if len(sink.tracks) != 1 || len(sink.tracks[0].Shots) == 0 || sink.tracks[0].Species != "red" {
		t.Fatalf("sightings: %+v", sink.tracks)
	}
	s := sink.tracks[0].Shots[0]
	moved := b.box(0)
	want := core.Box{moved[0] + offX, moved[1] + offY, moved[2] + offX, moved[3] + offY}
	if s.Box.W() != want.W() || s.Box[1] != want[1] || s.Box[0] < want[0] || s.Box[0] > want[0]+3*float64(b.to) || s.FrameW != fw {
		t.Fatalf("saved at %v in a %d wide frame, want the size and height of %v", s.Box, s.FrameW, want)
	}
}
