package web

// The times of an MP4 file's video frames, read from its index (the moov box,
// ISO/IEC 14496-12). Only what ffmpeg writes for a clip is understood.

import (
	"encoding/binary"
	"io"
	"slices"
)

// Bounds for a damaged file.
const (
	maxMoov   = 16 << 20
	maxFrames = 20000
)

var be = binary.BigEndian

// boxes calls fn with the type and contents of each box in data.
func boxes(data []byte, fn func(kind string, body []byte)) {
	for len(data) >= 8 {
		n, head := uint64(be.Uint32(data)), uint64(8)
		switch {
		case n == 1 && len(data) >= 16:
			n, head = be.Uint64(data[8:]), 16
		case n == 0:
			n = uint64(len(data))
		}
		if n < head || n > uint64(len(data)) {
			return
		}
		fn(string(data[4:8]), data[head:n])
		data = data[n:]
	}
}

// box is the contents of the first box at the path inside data, or nil.
func box(data []byte, path ...string) []byte {
	for _, want := range path {
		var found []byte
		boxes(data, func(kind string, body []byte) {
			if kind == want && found == nil {
				found = body
			}
		})
		data = found
	}
	return data
}

// moovOf reads the moov box of a file, nil when there is none.
func moovOf(f io.ReaderAt, size int64) []byte {
	head := make([]byte, 16)
	for at := int64(0); at+8 <= size; {
		got, _ := f.ReadAt(head, at)
		if got < 8 {
			return nil
		}
		n, skip := int64(be.Uint32(head)), int64(8)
		switch {
		case n == 1 && got == 16:
			n, skip = int64(be.Uint64(head[8:])), 16
		case n == 0:
			n = size - at
		}
		if n < skip || n > size-at {
			return nil
		}
		if string(head[4:8]) == "moov" {
			if n-skip > maxMoov {
				return nil
			}
			body := make([]byte, n-skip)
			if _, err := f.ReadAt(body, at+skip); err != nil {
				return nil
			}
			return body
		}
		at += n
	}
	return nil
}

// timescale reads the units a second of an mvhd or mdhd box.
func timescale(b []byte) uint32 {
	switch {
	case len(b) >= 24 && b[0] == 1:
		return be.Uint32(b[20:])
	case len(b) >= 16 && b[0] == 0:
		return be.Uint32(b[12:])
	}
	return 0
}

// runs calls fn with each entry of a table of (count, value) pairs: stts, ctts.
func runs(b []byte, fn func(count, value uint32) bool) {
	if len(b) < 8 {
		return
	}
	n := int(be.Uint32(b[4:]))
	for b = b[8:]; n > 0 && len(b) >= 8; n, b = n-1, b[8:] {
		if !fn(be.Uint32(b), be.Uint32(b[4:])) {
			return
		}
	}
}

// editShift reads an elst box: how long the video waits before it starts (in
// the movie's units) and where in the track it starts (in the track's).
func editShift(b []byte) (wait, from int64) {
	if len(b) < 8 {
		return 0, 0
	}
	version, n := b[0], int(be.Uint32(b[4:]))
	for b = b[8:]; n > 0; n-- {
		var length, at int64
		switch {
		case version == 1 && len(b) >= 20:
			length, at, b = int64(be.Uint64(b)), int64(be.Uint64(b[8:])), b[20:]
		case version == 0 && len(b) >= 12:
			length, at, b = int64(be.Uint32(b)), int64(int32(be.Uint32(b[4:]))), b[12:]
		default:
			return wait, 0
		}
		if at >= 0 {
			return wait, at
		}
		wait += length
	}
	return wait, 0
}

// mp4FrameTimes returns when each video frame of an MP4 file is shown, in
// seconds, in order; nil when the file does not say.
func mp4FrameTimes(f io.ReaderAt, size int64) []float64 {
	moov := moovOf(f, size)
	var times []float64
	boxes(moov, func(kind string, trak []byte) {
		if kind != "trak" || times != nil {
			return
		}
		mdia := box(trak, "mdia")
		if h := box(mdia, "hdlr"); len(h) < 12 || string(h[8:12]) != "vide" {
			return
		}
		scale, movie := timescale(box(mdia, "mdhd")), timescale(box(moov, "mvhd"))
		if scale == 0 || movie == 0 {
			return
		}
		stbl := box(mdia, "minf", "stbl")
		var at []int64
		var now int64
		runs(box(stbl, "stts"), func(count, delta uint32) bool {
			for ; count > 0 && len(at) < maxFrames; count-- {
				at = append(at, now)
				now += int64(delta)
			}
			return len(at) < maxFrames
		})
		// Where frames are shown in another order than they are stored.
		i := 0
		runs(box(stbl, "ctts"), func(count, offset uint32) bool {
			for ; count > 0 && i < len(at); count-- {
				at[i] += int64(int32(offset))
				i++
			}
			return i < len(at)
		})
		wait, from := editShift(box(trak, "edts", "elst"))
		for _, t := range at {
			if t >= from {
				times = append(times, float64(t-from)/float64(scale)+float64(wait)/float64(movie))
			}
		}
		slices.Sort(times)
	})
	return times
}
