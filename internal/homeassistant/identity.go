package homeassistant

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
)

// identityFile is in the data folder, so the box stays the same device in Home
// Assistant across restarts and a container made again around the same data.
const identityFile = "homeassistant.json"

// identity is what the box remembers between runs.
type identity struct {
	// BoxID names the device, its entities and its topics. It is made once.
	BoxID string `json:"boxId"`
	// Components are those last announced, key to platform, so that one that
	// has gone since (also while the program was off) is taken away.
	Components map[string]string `json:"components,omitempty"`
	// Removed are those taken away. Home Assistant may have been off when one
	// was, so they are said again after each connect.
	Removed map[string]string `json:"removed,omitempty"`
}

var boxIDShape = regexp.MustCompile(`^lifercam_[0-9a-f]{8}$`)

var errIdentity = errors.New("the file " + identityFile + " in the data folder cannot be used; remove it to make a new device")

func randomHex() string {
	var b [4]byte
	rand.Read(b[:]) // never fails
	return hex.EncodeToString(b[:])
}

// loadIdentity reads the box's identity, making and saving one the first time.
func loadIdentity(dir string) (*identity, error) {
	path := filepath.Join(dir, identityFile)
	raw, err := os.ReadFile(path)
	id := &identity{}
	switch {
	case errors.Is(err, fs.ErrNotExist):
		id.BoxID = "lifercam_" + randomHex()
		if err := id.save(dir); err != nil {
			return nil, err
		}
	case err != nil:
		return nil, errIdentity
	default:
		if json.Unmarshal(raw, id) != nil || !boxIDShape.MatchString(id.BoxID) {
			return nil, errIdentity
		}
	}
	if id.Components == nil {
		id.Components = map[string]string{}
	}
	if id.Removed == nil {
		id.Removed = map[string]string{}
	}
	return id, nil
}

// save writes the file whole and renames it into place.
func (id *identity) save(dir string) error {
	raw, err := json.MarshalIndent(id, "", "  ")
	if err != nil {
		return errIdentity
	}
	tmp, err := os.CreateTemp(dir, ".homeassistant-*.tmp")
	if err != nil {
		return errIdentity
	}
	defer os.Remove(tmp.Name()) // gone already when the rename worked
	_, err = tmp.Write(raw)
	if serr := tmp.Sync(); err == nil {
		err = serr
	}
	if cerr := tmp.Close(); err == nil {
		err = cerr
	}
	if err == nil {
		err = os.Rename(tmp.Name(), filepath.Join(dir, identityFile))
	}
	if err != nil {
		return errIdentity
	}
	return nil
}
