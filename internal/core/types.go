// Package core holds the few types every stage of LiferCam shares, so the
// stages (capture, motion, bird finding, tracking, picking, naming, storing)
// depend on this package and not on each other.
package core

import (
	"image"
	"math"
	"time"
)

// DetSize is the side of the square picture the bird finder looks at.
const DetSize = 640

// DetPad is the grey value that fills the part of the finder picture the
// camera frame does not cover (right and bottom).
const DetPad = 114

// Box is x0, y0, x1, y1 in pixels of the full camera frame.
type Box [4]float64

// W is the box width, never below zero.
func (b Box) W() float64 {
	if b[2] > b[0] {
		return b[2] - b[0]
	}
	return 0
}

// H is the box height, never below zero.
func (b Box) H() float64 {
	if b[3] > b[1] {
		return b[3] - b[1]
	}
	return 0
}

// Area is the box area in square pixels.
func (b Box) Area() float64 { return b.W() * b.H() }

// Centre is the middle of the box.
func (b Box) Centre() (x, y float64) { return (b[0] + b[2]) / 2, (b[1] + b[3]) / 2 }

// IoU is the overlap of two boxes: intersection over union, 0 when they do
// not touch.
func IoU(a, b Box) float64 {
	iw := min(a[2], b[2]) - max(a[0], b[0])
	ih := min(a[3], b[3]) - max(a[1], b[1])
	if iw <= 0 || ih <= 0 {
		return 0
	}
	inter := iw * ih
	union := a.Area() + b.Area() - inter
	if !(union > 0) {
		return 0
	}
	return inter / union
}

// Detection is one bird the finder saw in one frame.
type Detection struct {
	Box   Box
	Score float64 // 0..1
}

// Frame is one picture from a camera, in two sizes.
//
// A Frame's buffers belong to whoever received it until Release is called;
// after Release they may be reused for a later frame and must not be read.
type Frame struct {
	Camera string
	// Index counts frames from 0 since the source was opened.
	Index int64
	// Time is the wall clock when a live frame was read. For a replayed file
	// it is the replay's start time plus Index / frames-a-second, so a replay
	// gives the same times however fast it runs.
	Time time.Time

	// W and H are the full frame's size. RGB is its pixels, 3 bytes each
	// (red, green, blue), row by row: len(RGB) == W*H*3.
	W, H int
	RGB  []byte

	// Det is what the finder looks at: the whole picture, or the camera's
	// Window of it, scaled so that its longer side is DetSize, placed at the
	// top left, the rest filled with DetPad. 3 bytes a pixel in the order
	// blue, green, red (what the finder wants): len(Det) == DetSize*DetSize*3.
	//
	// A finder pixel maps to the full frame by
	//
	//	full = finder / Scale + (OffX, OffY)
	//
	// Scale is below 1 when the full frame was shrunk for the finder and above 1
	// when a window of it was enlarged (or cut from a camera whose frames are
	// shrunk to a MaxWidth, which has more pixels than the frame). OffX and OffY are the window's top left in full-frame
	// pixels, and ViewW and ViewH the part of Det the window covers, in finder
	// pixels. All four are 0 when Det holds the whole picture.
	Det          []byte
	Scale        float64
	OffX, OffY   float64
	ViewW, ViewH int
	// More holds the finder pictures of the camera's further windows, when it
	// has more than one. The fields above are then the first window's. View
	// reads them all the same way.
	More []View

	release func()
}

// Shot is one picture of one bird, cut from a frame while the bird was being
// followed.
type Shot struct {
	Time           time.Time
	Box            Box // where the bird was in the full frame
	FrameW, FrameH int
	Score          float64 // the finder's score for this box
	Sharp          float64 // sharpness of the crop; larger is sharper
	Quality        float64 // the picker's overall mark; larger is better
	// Crop is the square around the bird (the box's longer side plus 12.5% on
	// each side), at the frame's own resolution unless it was shrunk to a cap.
	Crop *image.RGBA
	// Second is what a second look at the same moment in the camera's large
	// stream showed (package hires). SecondNone when no such look was taken.
	Second Second
}

// Second is the answer of a second look at a picture's moment in the large
// stream.
type Second uint8

const (
	SecondNone   Second = iota // no second look was taken
	SecondBird                 // the large picture shows a bird there
	SecondNoBird               // the large picture was looked at and shows no bird there
)

// Candidate is one species the namer considers, with its probability 0..1.
type Candidate struct {
	ID string // AviList taxon id, for example "avibase-00124D98"
	P  float64
}

// Track is one bird followed from the frame it was first seen to the frame it
// was lost.
type Track struct {
	ID         int64
	Camera     string
	Start, End time.Time
	Hits       int     // frames the bird was found in
	MaxScore   float64 // best finder score along the way
	Shots      []Shot  // the best pictures of it, best first

	// Species is the AviList id the namer settled on, "" when it could not
	// name the bird. P is that species' probability; Candidates the top few.
	Species    string
	P          float64
	Candidates []Candidate
	// Area is the named area of the picture the bird was in, "" for none.
	Area string
}

// Visit is one species' stay at one camera: every track of that species with
// no gap longer than the visit gap between them.
type Visit struct {
	ID         string
	Camera     string
	Species    string // "" for birds that could not be named
	P          float64
	Start, End time.Time
	Count      int     // the most birds of this species seen at the same time
	Tracks     []int64 // ids of the tracks in it, oldest first
	Best       Shot
	Area       string // where its longest sighting was, "" for no named area
}

// View is one finder picture of a frame and how it maps onto it. Its fields
// mean what Frame's of the same names do.
type View struct {
	Det          []byte
	Scale        float64
	OffX, OffY   float64
	ViewW, ViewH int
}

// Views is how many finder pictures the frame has.
func (f *Frame) Views() int { return 1 + len(f.More) }

// View is the frame's finder picture number i, from 0.
func (f *Frame) View(i int) View {
	if i == 0 {
		return View{Det: f.Det, Scale: f.Scale, OffX: f.OffX, OffY: f.OffY, ViewW: f.ViewW, ViewH: f.ViewH}
	}
	return f.More[i-1]
}

// Covered is the size of the part of Det that holds picture, in finder pixels,
// in a frame frameW by frameH.
func (v View) Covered(frameW, frameH int) (w, h int) {
	if v.ViewW > 0 && v.ViewH > 0 {
		return v.ViewW, v.ViewH
	}
	w = min(max(int(math.Round(float64(frameW)*v.Scale)), 1), DetSize)
	h = min(max(int(math.Round(float64(frameH)*v.Scale)), 1), DetSize)
	return w, h
}

// InFrame moves a box that was found in Det, and already divided by Scale, to
// its place in the full frame.
func (v View) InFrame(b Box) Box {
	return Box{b[0] + v.OffX, b[1] + v.OffY, b[2] + v.OffX, b[3] + v.OffY}
}

// Covered is View.Covered of the frame's first finder picture.
func (f *Frame) Covered() (w, h int) { return f.View(0).Covered(f.W, f.H) }

// InFrame is View.InFrame of the frame's first finder picture.
func (f *Frame) InFrame(b Box) Box { return f.View(0).InFrame(b) }

// SetRelease sets what Release does. It is for the frame's maker.
func (f *Frame) SetRelease(fn func()) { f.release = fn }

// Release gives the frame's buffers back to its maker. It is safe to call
// more than once and on a frame that has nothing to give back.
func (f *Frame) Release() {
	if f != nil && f.release != nil {
		fn := f.release
		f.release = nil
		fn()
	}
}
