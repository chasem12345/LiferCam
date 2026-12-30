package store

// The single runs of sound behind the heard species (heard.go): each one's
// short recording and picture, and the owner's "Not this bird" mark.
//
// A recording is an .m4a file in the picture folder with its picture beside it
// under the same name, ending .png. The row keeps the recording's path and the
// size of both files; they are cleared with the video clips (clips.go) and the
// row stays.
//
// A run is named by its row number. Rows of heard are never deleted and the
// database is never vacuumed, so the number stays the run's.

import (
	"database/sql"
	"errors"
	"fmt"
	"os"
	"path"
	"path/filepath"
	"strings"
	"time"
)

// ErrNoHeard says there is no such run of sound.
var ErrNoHeard = errors.New("store: there is no such sound")

// HeardRun is one run of sound in which a species was heard.
type HeardRun struct {
	ID  int64
	Run string
	Heard
	// SoundFile is the recording in the picture folder, "" for none.
	SoundFile string
	// NotBird is set when the owner said this was not that bird: the run then
	// counts nowhere.
	NotBird bool
}

// SoundPicture is where the picture of a recording is.
func SoundPicture(soundFile string) string {
	if soundFile == "" {
		return ""
	}
	return strings.TrimSuffix(soundFile, ".m4a") + ".png"
}

const heardCols = `v.rowid, v.run, v.camera, v.species, v.start_ms, v.end_ms, v.p, v.windows, v.sound_file, v.not_bird_ms, v.held`

func (s *Store) heardRuns(rest string, args ...any) ([]HeardRun, error) {
	rows, err := s.db.Query(`SELECT `+heardCols+` FROM heard v WHERE `+rest, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []HeardRun
	for rows.Next() {
		var h HeardRun
		var start, end, not int64
		if err := rows.Scan(&h.ID, &h.Run, &h.Camera, &h.Species, &start, &end, &h.P, &h.Windows, &h.SoundFile, &not, &h.Held); err != nil {
			return nil, err
		}
		h.Start, h.End, h.NotBird = fromMS(start), fromMS(end), not != 0
		out = append(out, h)
	}
	return out, rows.Err()
}

// HeardRuns lists the runs of sound that started in [from, to), newest first:
// of one run of the program, or with run "" of every live one. Those the owner
// took out are listed too; held ones are not.
func (s *Store) HeardRuns(run string, from, to time.Time) ([]HeardRun, error) {
	where, args := visitScope("v.run", run, from, to)
	return s.heardRuns(where+` AND v.held=0 ORDER BY v.start_ms DESC, v.rowid DESC`, args...)
}

// NewestSounds lists up to n of a species' newest runs that still have their
// recording and were not taken out.
func (s *Store) NewestSounds(species string, n int) ([]HeardRun, error) {
	return s.heardRuns(`v.species=? AND v.sound_file<>'' AND v.not_bird_ms=0 AND v.held=0 AND v.run IN `+liveRuns+`
		ORDER BY v.start_ms DESC, v.rowid DESC LIMIT ?`, species, n)
}

// HeardByID returns one run of sound; ok is false when there is none.
func (s *Store) HeardByID(id int64) (HeardRun, bool, error) {
	out, err := s.heardRuns(`v.rowid=?`, id)
	if err != nil || len(out) == 0 {
		return HeardRun{}, false, err
	}
	return out[0], true, nil
}

// SetNotBird takes a run of sound out of every list and number, or puts it
// back.
func (s *Store) SetNotBird(id int64, not bool) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	var at int64
	if not {
		at = ms(now())
	}
	res, err := s.db.Exec(`UPDATE heard SET not_bird_ms=? WHERE rowid=?`, at, id)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNoHeard
	}
	return nil
}

// SaveSound moves a run's recording and its picture ("" for none) into the
// picture folder and records them. ErrNoHeard means there is no such run.
func (s *Store) SaveSound(run, camera, species string, start time.Time, sound, picture string) error {
	var id int64
	err := s.db.QueryRow(`SELECT rowid FROM heard WHERE run=? AND camera=? AND species=? AND start_ms=?`,
		run, camera, species, ms(start)).Scan(&id)
	if errors.Is(err, sql.ErrNoRows) {
		return ErrNoHeard
	}
	if err != nil {
		return err
	}
	rel := path.Join(FolderName(run), FolderName(camera), fmt.Sprintf("heard-%d-%s.m4a", ms(start), FolderName(species)))
	full := func(rel string) string { return filepath.Join(s.MediaDir(), filepath.FromSlash(rel)) }
	size, err := s.takeFile(sound, full(rel))
	if err != nil {
		return fmt.Errorf("the sound could not be kept: %w", err)
	}
	if picture != "" {
		n, err := s.takeFile(picture, full(SoundPicture(rel)))
		if err != nil {
			os.Remove(full(rel))
			return fmt.Errorf("the picture of the sound could not be kept: %w", err)
		}
		size += n
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, err := s.db.Exec(`UPDATE heard SET sound_file=?, sound_bytes=? WHERE rowid=?`, rel, size, id); err != nil {
		os.Remove(full(rel))
		os.Remove(full(SoundPicture(rel)))
		return err
	}
	return nil
}

// soundClips lists the recordings of heard birds, oldest first, for the
// clearing of clips. The first and the newest recording of each species are
// marked to be kept, as the clips of a species' first and newest visit are. A
// recording the owner said is not that bird, or a held one, holds no such place.
func (s *Store) soundClips() ([]clip, error) {
	rows, err := s.db.Query(`SELECT v.rowid, v.run, v.sound_file, v.sound_bytes, v.start_ms, v.end_ms, v.species, v.not_bird_ms + v.held FROM heard v
		WHERE v.sound_file<>'' AND v.run IN ` + liveRuns + ` ORDER BY v.start_ms, v.rowid`)
	if err != nil {
		return nil, err
	}
	var out []clip
	first, newest := map[string]int{}, map[string]int{}
	for rows.Next() {
		var c clip
		var species string
		var notBird int64
		if err := rows.Scan(&c.heard, &c.run, &c.file, &c.bytes, &c.start, &c.end, &species, &notBird); err != nil {
			rows.Close()
			return nil, err
		}
		if notBird == 0 {
			if _, ok := first[species]; !ok {
				first[species] = len(out)
			}
			newest[species] = len(out)
		}
		out = append(out, c)
	}
	for _, i := range first {
		out[i].keep = true
	}
	for _, i := range newest {
		out[i].keep = true
	}
	return out, errors.Join(rows.Err(), rows.Close())
}
