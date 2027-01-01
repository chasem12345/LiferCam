package config

// Microphones of their own, and which sources are listened to.

import (
	"encoding/json"
	"strings"
)

// ALSAPrefix starts the address of a microphone on this computer:
// "alsa:<device>", as in "alsa:plughw:CARD=Device,DEV=0".
const ALSAPrefix = "alsa:"

// Mic is a microphone without a picture: a sound stream on the network, or a
// USB microphone on this computer.
type Mic struct {
	Name string `json:"name"`
	// URL is an address ffmpeg opens (rtsp://, http://, https://), which may
	// hold a password and is never logged, or ALSAPrefix and an ALSA device.
	URL string `json:"url"`
	// Transport is "tcp" (default) or "udp", for an rtsp address.
	Transport string `json:"transport,omitempty"`
	// Deaf says the microphone is not listened to ("listen": false).
	Deaf Deaf `json:"listen,omitempty"`
	// Filter cleans up its sound before it is listened to (soundfilter.go).
	Filter SoundFilter `json:"soundFilter,omitzero"`
}

// Listens says whether the microphone is listened to.
func (m Mic) Listens() bool { return !bool(m.Deaf) }

// Device is the ALSA device of a microphone on this computer; ok is false for
// one on the network.
func (m Mic) Device() (device string, ok bool) { return strings.CutPrefix(m.URL, ALSAPrefix) }

// Listens says whether the camera's sound is listened to.
func (c Camera) Listens() bool { return !bool(c.Deaf) }

// Deaf is the "listen" key of a camera or microphone, turned round: a file
// that leaves the key out means listen, and so does the zero value. It is a
// plain bool, so that two cameras can still be compared with ==.
type Deaf bool

// MarshalJSON writes the "listen" value.
func (d Deaf) MarshalJSON() ([]byte, error) { return json.Marshal(!bool(d)) }

// UnmarshalJSON reads the "listen" value; null is as if it were left out.
func (d *Deaf) UnmarshalJSON(b []byte) error {
	listen := true
	if err := json.Unmarshal(b, &listen); err != nil {
		return err
	}
	*d = Deaf(!listen)
	return nil
}
