package setup

// Microphones of their own, and which sources are listened to. A microphone's
// address is handled as a camera's is: its password goes one way only.

import (
	"bufio"
	"errors"
	"io/fs"
	"net"
	"net/url"
	"os"
	"path"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	"lifercam/internal/config"
	"lifercam/internal/web"
)

// Mics are the microphones this copy is to listen to. A copy started to watch
// only one camera has none.
func (s *Setup) Mics() []config.Mic {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.only != "" {
		return nil
	}
	return slices.Clone(s.cfg.Mics)
}

// SetCameraListen saves whether a camera's sound is listened to, and starts
// that camera again so it holds.
func (s *Setup) SetCameraListen(name string, on bool) error {
	s.writer.Lock()
	defer s.writer.Unlock()
	c, err := s.change(func(c *config.Config) error {
		i := indexOf(c.Cameras, name)
		if i < 0 {
			return errors.New("That camera is not in the settings any more.")
		}
		c.Cameras[i].Deaf = config.Deaf(!on)
		return nil
	})
	if err != nil {
		return err
	}
	s.use(c)
	s.o.Log.Info("whether to listen to a camera was saved", "camera", name, "listen", on)
	s.o.Box.Apply(s.Cameras())
	return nil
}

func indexOfMic(mics []config.Mic, name string) int {
	return slices.IndexFunc(mics, func(m config.Mic) bool { return m.Name == name })
}

// MicForm is the microphone page for adding (name "") or changing one.
func (s *Setup) MicForm(name string) (web.MicForm, error) {
	f := web.MicForm{Kind: web.MicNetwork, Listen: true, Devices: s.o.SoundDevices()}
	if name == "" {
		return f, nil
	}
	s.mu.Lock()
	i := indexOfMic(s.cfg.Mics, name)
	var m config.Mic
	if i >= 0 {
		m = s.cfg.Mics[i]
	}
	s.mu.Unlock()
	if i < 0 {
		return web.MicForm{}, web.ErrNoMic
	}
	f.Original, f.Name, f.Listen = m.Name, m.Name, m.Listens()
	if device, usb := m.Device(); usb {
		f.Kind, f.Device = web.MicUSB, device
		// One that is not plugged in, or was written by hand, stays a choice.
		if !slices.ContainsFunc(f.Devices, func(d web.SoundDevice) bool { return d.Device == device }) {
			f.Devices = append(f.Devices, web.SoundDevice{Device: device, Name: "The one set now (not found on this computer)"})
		}
		return f, nil
	}
	f.Address, f.KeepAddress = shown(m.URL)
	f.HasPassword = passwordOf(m.URL) != ""
	if u, err := url.Parse(m.URL); err == nil && u.User != nil {
		f.User = u.User.Username()
	}
	return f, nil
}

func checkMicName(name string) error {
	switch {
	case name == "":
		return errors.New("Give the microphone a name.")
	case !utf8.ValidString(name) || strings.ContainsFunc(name, func(r rune) bool { return !unicode.IsGraphic(r) }):
		return errors.New("A microphone's name cannot hold line breaks or other hidden characters.")
	case utf8.RuneCountInString(name) > nameMax:
		return errors.New("A microphone's name can be at most 40 characters.")
	}
	return nil
}

var errNameTaken = errors.New("A camera or microphone has that name already. Choose a different one.")

// SaveMic adds or changes a microphone.
func (s *Setup) SaveMic(in web.MicInput) error {
	name := strings.TrimSpace(in.Name)
	if err := checkMicName(name); err != nil {
		return err
	}
	devices := s.o.SoundDevices()
	s.writer.Lock()
	defer s.writer.Unlock()
	c, err := s.change(func(c *config.Config) error {
		at := -1
		var mic config.Mic
		if in.Original != "" {
			if at = indexOfMic(c.Mics, in.Original); at < 0 {
				return errors.New("That microphone is not in the settings any more.")
			}
			mic = c.Mics[at]
		}
		if slices.ContainsFunc(c.Cameras, func(cam config.Camera) bool { return strings.EqualFold(cam.Name, name) }) {
			return errNameTaken
		}
		for i, m := range c.Mics {
			if i != at && strings.EqualFold(m.Name, name) {
				return errNameTaken
			}
		}
		switch in.Kind {
		case web.MicUSB:
			// Only a device the page offered: an ALSA name can say much more
			// than which microphone, so none is taken from the form as typed.
			held, _ := mic.Device()
			found := slices.ContainsFunc(devices, func(d web.SoundDevice) bool { return d.Device == in.Device })
			if in.Device == "" || (!found && in.Device != held) {
				return errors.New("Choose a USB microphone from the list. If the list is empty, this computer has none that LiferCam can see.")
			}
			mic.URL, mic.Transport = config.ALSAPrefix+in.Device, ""
		case web.MicNetwork:
			address, err := micAddress(in, mic.URL)
			if err != nil {
				return err
			}
			mic.URL = address
		default:
			return errors.New("That is not a choice LiferCam knows.")
		}
		mic.Name, mic.Deaf = name, config.Deaf(!in.Listen)
		if at >= 0 {
			c.Mics[at] = mic
		} else {
			c.Mics = append(c.Mics, mic)
		}
		return nil
	})
	if err != nil {
		return err
	}
	s.use(c)
	s.o.Log.Info("a microphone was saved", "microphone", name)
	s.o.Box.ApplyMics(s.Mics())
	return nil
}

// micAddress is the network address to save from what the form sent, with was
// the address saved before ("" for none). The errors never repeat it.
func micAddress(in web.MicInput, was string) (string, error) {
	if strings.HasPrefix(was, config.ALSAPrefix) {
		was = ""
	}
	typed := strings.TrimSpace(in.Address)
	if typed == "" {
		// An empty box keeps an address that is not shown.
		if _, keep := shown(was); keep {
			typed = was
		}
	}
	if typed == "" {
		return "", errors.New("Type the address of the sound stream. It starts with rtsp://, http:// or https://.")
	}
	unreadable := errors.New("That address could not be read. Take the user name and password out of it and type them in their own boxes.")
	u, err := url.Parse(typed)
	if err != nil {
		return "", unreadable
	}
	if !slices.Contains([]string{"rtsp", "rtsps", "http", "https"}, u.Scheme) {
		return "", errors.New("A sound stream's address must start with rtsp://, rtsps://, http:// or https://.")
	}
	// As for a camera's: a "#", "/" or "?" in a password cuts the address short.
	if u.Host == "" || u.Fragment != "" || strings.Contains(u.EscapedPath(), "@") || strings.Contains(u.RawQuery, "@") {
		return "", unreadable
	}
	// The saved password goes only to the place and user it was typed for, the
	// same way (http or rtsp). With the user name taken out it is dropped.
	user := strings.TrimSpace(in.User)
	var h held
	if old, err := url.Parse(was); err == nil && passwordOf(was) != "" && (user != "" || old.User.Username() == "") {
		h = held{password: passwordOf(was), hosts: []string{micHost(old)}}
	}
	if h.password != "" && len(h.hosts) > 0 && h.hosts[0] != micHost(u) {
		h.hosts = []string{""} // somewhere else: ask for it again
	} else if h.password != "" {
		h.hosts = []string{hostKey(u)}
	}
	if _, err := signIn(u, user, in.Password, h); err != nil {
		if errors.Is(err, errRetype) {
			err = errors.New("The microphone's address changed, so type the password again.")
		}
		return "", err
	}
	return u.String(), nil
}

// micHost is where an address leads and how, for a kept password.
func micHost(u *url.URL) string {
	port := u.Port()
	if port == "" {
		port = map[string]string{"rtsp": "554", "rtsps": "322", "http": "80", "https": "443"}[u.Scheme]
	}
	return u.Scheme + "://" + net.JoinHostPort(strings.ToLower(u.Hostname()), port)
}

// RemoveMic takes a microphone out of the settings. Nothing it heard is
// deleted.
func (s *Setup) RemoveMic(name string) error {
	s.writer.Lock()
	defer s.writer.Unlock()
	c, err := s.change(func(c *config.Config) error {
		i := indexOfMic(c.Mics, name)
		if i < 0 {
			return errors.New("That microphone is not in the settings any more.")
		}
		c.Mics = slices.Delete(c.Mics, i, i+1)
		return nil
	})
	if err != nil {
		return err
	}
	s.use(c)
	s.o.Log.Info("a microphone was taken out of the settings", "microphone", name)
	s.o.Box.ApplyMics(s.Mics())
	return nil
}

// ---- the sound devices of this computer ----

// soundDevices lists the USB microphones and other capture devices of this
// computer.
func soundDevices() []web.SoundDevice { return devicesIn(os.DirFS("/")) }

var cardLine = regexp.MustCompile(`^\s*(\d+)\s+\[(\S+)\s*\]:\s*(.*)$`)

// devicesIn reads the sound cards below root and keeps those that can record
// (they have a /dev/snd/pcmC<card>D<device>c). Cards come from
// /proc/asound/cards; Docker hides that from a container, and then from
// /sys/class/sound.
func devicesIn(root fs.FS) []web.SoundDevice {
	type card struct {
		n        int
		id, name string
	}
	var cards []card
	if f, err := root.Open("proc/asound/cards"); err == nil {
		for lines := bufio.NewScanner(f); lines.Scan(); {
			if m := cardLine.FindStringSubmatch(lines.Text()); m != nil {
				n, _ := strconv.Atoi(m[1])
				_, name, found := strings.Cut(m[3], " - ")
				if !found {
					name = m[3]
				}
				cards = append(cards, card{n, m[2], strings.TrimSpace(name)})
			}
		}
		f.Close()
	}
	if len(cards) == 0 {
		ids, _ := fs.Glob(root, "sys/class/sound/card*/id")
		for _, p := range ids {
			n, err := strconv.Atoi(strings.TrimPrefix(path.Base(path.Dir(p)), "card"))
			raw, err2 := fs.ReadFile(root, p)
			if id := strings.TrimSpace(string(raw)); err == nil && err2 == nil && id != "" {
				cards = append(cards, card{n, id, id})
			}
		}
		slices.SortFunc(cards, func(a, b card) int { return a.n - b.n })
	}
	var out []web.SoundDevice
	for _, c := range cards {
		prefix := "pcmC" + strconv.Itoa(c.n) + "D"
		nodes, _ := fs.Glob(root, "dev/snd/"+prefix+"*c")
		first := -1
		for _, node := range nodes {
			d, err := strconv.Atoi(strings.TrimSuffix(strings.TrimPrefix(path.Base(node), prefix), "c"))
			if err == nil && (first < 0 || d < first) {
				first = d
			}
		}
		if first >= 0 {
			out = append(out, web.SoundDevice{Device: "plughw:CARD=" + c.id + ",DEV=" + strconv.Itoa(first), Name: c.name})
		}
	}
	return out
}
