package live

import (
	"encoding/binary"
	"fmt"
	"math/bits"
	"strings"
)

// Codecs is the codecs string ("hvc1.1.6.L150.B0,mp4a.40.2") of an fMP4 init
// segment, which a browser must be given before it can be fed the segments. It
// is read from the file itself, so it is right for whatever the camera sends.
// "" when the file holds no picture it knows.
//
// The spellings are those of MDN's "codecs" parameter page
// (developer.mozilla.org/en-US/docs/Web/Media/Guides/Formats/codecs_parameter)
// and of ISO/IEC 14496-15 for what it leaves open.
func Codecs(init []byte) string {
	var video, audio string
	walk(init, func(kind string, body []byte) {
		if kind != "stsd" || len(body) < 8 {
			return
		}
		boxes(body[8:], func(entry string, e []byte) {
			switch entry {
			case "avc1", "avc3", "hvc1", "hev1": // 78 bytes of a picture's entry come first
				if len(e) < 78 {
					return
				}
				boxes(e[78:], func(k string, c []byte) {
					switch {
					case k == "avcC" && len(c) >= 4:
						video = fmt.Sprintf("%s.%02x%02x%02x", entry, c[1], c[2], c[3])
					case k == "hvcC" && len(c) >= 13:
						video = hevcString(entry, c)
					}
				})
			case "mp4a": // 28 bytes of a sound's entry come first
				if len(e) < 28 {
					return
				}
				boxes(e[28:], func(k string, c []byte) {
					if k == "esds" && len(c) > 4 {
						audio = aacString(c[4:])
					}
				})
			case "Opus":
				audio = "opus"
			}
		})
	})
	switch {
	case video == "":
		return ""
	case audio == "":
		return video
	}
	return video + "," + audio
}

// boxes calls fn for each MP4 box that follows the last in b.
func boxes(b []byte, fn func(kind string, body []byte)) {
	for len(b) >= 8 {
		n := int(binary.BigEndian.Uint32(b))
		if n < 8 || n > len(b) {
			return
		}
		fn(string(b[4:8]), b[8:n])
		b = b[n:]
	}
}

// walk goes down the boxes that lead to the sample descriptions.
func walk(b []byte, fn func(kind string, body []byte)) {
	boxes(b, func(kind string, body []byte) {
		switch kind {
		case "moov", "trak", "mdia", "minf", "stbl":
			walk(body, fn)
		default:
			fn(kind, body)
		}
	})
}

// hevcString reads the general profile, tier and level of an hvcC box.
func hevcString(entry string, c []byte) string {
	space := []string{"", "A", "B", "C"}[c[1]>>6]
	tier := "L"
	if c[1]&0x20 != 0 {
		tier = "H"
	}
	// The compatibility flags are written with their bits in reverse order.
	compat := bits.Reverse32(binary.BigEndian.Uint32(c[2:6]))
	s := fmt.Sprintf("%s.%s%d.%X.%s%d", entry, space, c[1]&0x1f, compat, tier, c[12])
	constraints := c[6:12]
	n := len(constraints)
	for n > 0 && constraints[n-1] == 0 {
		n--
	}
	var b strings.Builder
	for _, v := range constraints[:n] {
		fmt.Fprintf(&b, ".%X", v)
	}
	return s + b.String()
}

// aacString reads the object type out of an elementary stream descriptor.
func aacString(d []byte) string {
	// descriptor returns the body of the descriptor that starts d.
	descriptor := func(d []byte, tag byte) []byte {
		if len(d) < 2 || d[0] != tag {
			return nil
		}
		n, i := 0, 1
		for ; i < len(d) && i <= 4; i++ {
			n = n<<7 | int(d[i]&0x7f)
			if d[i]&0x80 == 0 {
				break
			}
		}
		i++
		if i > len(d) {
			return nil
		}
		return d[i:min(len(d), i+n)]
	}
	es := descriptor(d, 3)
	if len(es) < 3 {
		return ""
	}
	skip := 3
	if es[2]&0x80 != 0 {
		skip += 2
	}
	if es[2]&0x40 != 0 && len(es) > skip {
		skip += 1 + int(es[skip])
	}
	if es[2]&0x20 != 0 {
		skip += 2
	}
	if len(es) < skip {
		return ""
	}
	config := descriptor(es[skip:], 4)
	if len(config) < 13 {
		return ""
	}
	s := fmt.Sprintf("mp4a.%x", config[0])
	if info := descriptor(config[13:], 5); config[0] == 0x40 && len(info) >= 2 {
		kind := int(info[0] >> 3)
		if kind == 31 {
			kind = 32 + int(info[0]&7)<<3 + int(info[1]>>5)
		}
		s += fmt.Sprintf(".%d", kind)
	}
	return s
}
