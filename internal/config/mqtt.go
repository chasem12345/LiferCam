package config

import (
	"errors"
	"net/netip"
	"net/url"
	"strings"
	"unicode"
	"unicode/utf8"
)

// MQTT is how LiferCam shows itself in Home Assistant: the broker it publishes
// to. Nothing is sent anywhere unless On is set.
type MQTT struct {
	On   bool   `json:"on"`
	Host string `json:"host"`
	Port int    `json:"port"` // default 1883
	TLS  bool   `json:"tls"`
	User string `json:"user"`
	// Password is written only to the settings file. It is never shown, logged
	// or put in an error.
	Password string `json:"password"`
	Prefix   string `json:"prefix"` // Home Assistant's discovery prefix
	// PageURL is the address of the LiferCam page as Home Assistant's users
	// open it, for the links; "" leaves the links out. It is never guessed.
	PageURL string `json:"pageUrl"`
}

// The defaults of the MQTT settings.
const (
	DefaultMQTTPort   = 1883
	DefaultMQTTPrefix = "homeassistant"
)

// Fill gives the settings left out their defaults and tidies the rest.
func (m *MQTT) Fill() {
	m.Host = strings.TrimSpace(m.Host)
	if m.Port == 0 {
		m.Port = DefaultMQTTPort
	}
	m.Prefix = strings.TrimSpace(m.Prefix)
	if m.Prefix == "" {
		m.Prefix = DefaultMQTTPrefix
	}
	m.PageURL = strings.TrimRight(strings.TrimSpace(m.PageURL), "/")
}

// Check says what is wrong with the settings, in words fit for the page. The
// words never quote what was typed: a password can land in the wrong box.
func (m MQTT) Check() error {
	switch {
	case m.On && m.Host == "":
		return errors.New("Type the address of the MQTT broker.")
	case m.Host != "" && !plainHost(m.Host):
		return errors.New("The broker's address must be a name or an IP address only, with no port and nothing in front of it.")
	case m.Port < 1 || m.Port > 65535:
		return errors.New("The port must be a number from 1 to 65535.")
	case !plainText(m.User, 256) || !plainText(m.Password, 1024):
		return errors.New("The user name or password is too long, or holds characters that cannot be sent.")
	case m.Password != "" && m.User == "":
		return errors.New("A password needs a user name.")
	case !topicPrefix(m.Prefix):
		return errors.New("The discovery prefix must be a simple word such as homeassistant, without + or # and not starting or ending with /.")
	case m.PageURL != "" && !pageAddress(m.PageURL):
		return errors.New("The address of the LiferCam page must look like http://192.168.1.20:8090.")
	}
	return nil
}

func plainText(s string, most int) bool {
	return len(s) <= most && utf8.ValidString(s) && !strings.ContainsFunc(s, unicode.IsControl)
}

func plainHost(h string) bool {
	if _, err := netip.ParseAddr(h); err == nil {
		return true
	}
	if len(h) > 253 {
		return false
	}
	for _, r := range h {
		if !(r == '.' || r == '-' || r == '_' || unicode.IsLetter(r) || unicode.IsDigit(r)) {
			return false
		}
	}
	return true
}

func topicPrefix(p string) bool {
	return p != "" && plainText(p, 64) && !strings.ContainsAny(p, "+#$ ") &&
		!strings.HasPrefix(p, "/") && !strings.HasSuffix(p, "/")
}

func pageAddress(a string) bool {
	if len(a) > 200 || strings.ContainsAny(a, " \"'<>\\") {
		return false
	}
	u, err := url.Parse(a)
	return err == nil && (u.Scheme == "http" || u.Scheme == "https") && u.Hostname() != "" &&
		u.User == nil && u.RawQuery == "" && u.Fragment == ""
}
