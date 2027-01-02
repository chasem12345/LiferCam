// Package store keeps what LiferCam saw: runs, tracks, their pictures and
// visits, in one SQLite file with the pictures as JPEG files beside it.
//
// Everything is filed under a run (one start of the program, live or a replay
// of a recording), so replaying the same footage twice never mixes with, or
// overwrites, an earlier run.
package store

import (
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"image/jpeg"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	_ "modernc.org/sqlite" // the SQLite driver, pure Go

	"lifercam/internal/core"
)

// Store is the database and the picture folder. It is safe to use from
// several goroutines.
type Store struct {
	db  *sql.DB
	dir string
	mu  sync.Mutex // one writer at a time; SQLite would only make the others wait
	// folders is held by those writing pictures, and alone by whoever removes
	// empty picture folders.
	folders sync.RWMutex
	// clipFolders is the same for the clip folders (clipfolder.go).
	clipFolders sync.RWMutex

	clipMu     sync.Mutex // guards what follows
	clipFolder string     // where new clips go, "" for the media folder
	down       map[string]bool
	stuck      map[string]bool // folders that have not answered (clipfolder.go)
	log        *slog.Logger
}

const schema = `
CREATE TABLE IF NOT EXISTS runs (
  id TEXT PRIMARY KEY,
  started_ms INTEGER NOT NULL,
  ended_ms INTEGER,
  mode TEXT NOT NULL,          -- live | replay
  source TEXT NOT NULL,        -- what was watched; never holds a password
  settings TEXT NOT NULL DEFAULT ''
);
CREATE TABLE IF NOT EXISTS tracks (
  run TEXT NOT NULL, camera TEXT NOT NULL, id INTEGER NOT NULL,
  visit_id TEXT,
  start_ms INTEGER NOT NULL, end_ms INTEGER NOT NULL,
  hits INTEGER NOT NULL, max_score REAL NOT NULL,
  species TEXT NOT NULL DEFAULT '', p REAL NOT NULL DEFAULT 0,
  candidates TEXT NOT NULL DEFAULT '[]',
  note TEXT NOT NULL DEFAULT '',
  PRIMARY KEY (run, camera, id)
);
CREATE INDEX IF NOT EXISTS tracks_visit ON tracks (run, visit_id);
CREATE TABLE IF NOT EXISTS shots (
  run TEXT NOT NULL, camera TEXT NOT NULL, track_id INTEGER NOT NULL, n INTEGER NOT NULL,
  time_ms INTEGER NOT NULL,
  x0 REAL, y0 REAL, x1 REAL, y1 REAL, frame_w INTEGER, frame_h INTEGER,
  score REAL, sharp REAL, quality REAL,
  file TEXT NOT NULL,
  PRIMARY KEY (run, camera, track_id, n)
);
CREATE TABLE IF NOT EXISTS visits (
  run TEXT NOT NULL, id TEXT NOT NULL,
  camera TEXT NOT NULL, species TEXT NOT NULL DEFAULT '', p REAL NOT NULL DEFAULT 0,
  start_ms INTEGER NOT NULL, end_ms INTEGER NOT NULL,
  count INTEGER NOT NULL, closed INTEGER NOT NULL DEFAULT 0,
  best_file TEXT NOT NULL DEFAULT '', tracks_n INTEGER NOT NULL DEFAULT 0,
  PRIMARY KEY (run, id)
);
CREATE INDEX IF NOT EXISTS visits_time ON visits (run, start_ms);
CREATE INDEX IF NOT EXISTS visits_best ON visits (best_file);
CREATE INDEX IF NOT EXISTS visits_species ON visits (species, start_ms);
CREATE TABLE IF NOT EXISTS perf (
  run TEXT NOT NULL, camera TEXT NOT NULL, t_ms INTEGER NOT NULL, data TEXT NOT NULL
);
CREATE INDEX IF NOT EXISTS perf_time ON perf (run, camera, t_ms);
-- The owner's marks (see marks.go). Both are made only when missing, so a
-- database from before them opens unchanged.
CREATE TABLE IF NOT EXISTS marks (
  run TEXT NOT NULL, visit_id TEXT NOT NULL,
  verdict TEXT NOT NULL,       -- right | renamed | notbird | unclear
  species TEXT NOT NULL DEFAULT '',
  at_ms INTEGER NOT NULL,
  PRIMARY KEY (run, visit_id)
);
CREATE INDEX IF NOT EXISTS marks_species ON marks (species);
CREATE TABLE IF NOT EXISTS feeder (
  species TEXT PRIMARY KEY,
  answer TEXT NOT NULL,        -- yes | never
  at_ms INTEGER NOT NULL
);
-- The visits the owner keeps for good (kept.go).
CREATE TABLE IF NOT EXISTS kept (
  run TEXT NOT NULL, visit_id TEXT NOT NULL,
  at_ms INTEGER NOT NULL,
  PRIMARY KEY (run, visit_id)
);
-- What was done on the Label page (label.go). The answer itself is the mark;
-- this remembers that the visit was drawn there, and how to undo it.
CREATE TABLE IF NOT EXISTS labels (
  run TEXT NOT NULL, visit_id TEXT NOT NULL,
  at_ms INTEGER NOT NULL,      -- an answer's mark carries the same time
  skipped INTEGER NOT NULL,    -- 1: passed over, with no mark
  unsure INTEGER NOT NULL,     -- 1: drawn from the visits whose name was unsure
  undo TEXT NOT NULL DEFAULT '',  -- JSON
  PRIMARY KEY (run, visit_id)
);
-- Birds heard (heard.go): one run of sound in which a species was heard.
CREATE TABLE IF NOT EXISTS heard (
  run TEXT NOT NULL, camera TEXT NOT NULL, species TEXT NOT NULL,
  start_ms INTEGER NOT NULL, end_ms INTEGER NOT NULL,
  p REAL NOT NULL, windows INTEGER NOT NULL,
  PRIMARY KEY (run, camera, species, start_ms)
);
CREATE INDEX IF NOT EXISTS heard_time ON heard (start_ms);
CREATE INDEX IF NOT EXISTS heard_camera ON heard (camera, start_ms);
CREATE INDEX IF NOT EXISTS heard_species ON heard (species, start_ms);
-- One-time steps of an update that have been done, by name (AnswerHeardOnce).
CREATE TABLE IF NOT EXISTS once (
  name TEXT PRIMARY KEY,
  at_ms INTEGER NOT NULL
);
-- What each answer on the Check page changed, so it can be undone (changes.go).
CREATE TABLE IF NOT EXISTS changes (
  id INTEGER PRIMARY KEY AUTOINCREMENT,
  at_ms INTEGER NOT NULL,
  detail TEXT NOT NULL         -- JSON
);
`

// Open opens (and if needed makes) the store in dir.
func Open(dir string) (*Store, error) {
	if err := os.MkdirAll(filepath.Join(dir, "media"), 0o755); err != nil {
		return nil, fmt.Errorf("the data folder %s cannot be made: %w", dir, err)
	}
	dsn := "file:" + filepath.Join(dir, "lifercam.db") + "?_pragma=journal_mode(WAL)&_pragma=busy_timeout(5000)&_pragma=synchronous(NORMAL)"
	db, err := sql.Open("sqlite", dsn)
	if err != nil {
		return nil, err
	}
	if _, err := db.Exec(schema); err != nil {
		db.Close()
		return nil, fmt.Errorf("the database in %s cannot be set up: %w", dir, err)
	}
	if err := addColumns(db); err != nil {
		db.Close()
		return nil, fmt.Errorf("the database in %s cannot be brought up to date: %w", dir, err)
	}
	return &Store{db: db, dir: dir}, nil
}

// OpenReadOnly opens the store in dir for reading alone: it makes nothing,
// changes no table, and every write fails.
func OpenReadOnly(dir string) (*Store, error) {
	file := filepath.Join(dir, "lifercam.db")
	if _, err := os.Stat(file); err != nil {
		return nil, fmt.Errorf("there is no database to read in %s: %w", dir, err)
	}
	db, err := sql.Open("sqlite", "file:"+file+"?mode=ro&_pragma=busy_timeout(5000)&_pragma=query_only(1)")
	if err != nil {
		return nil, err
	}
	return &Store{db: db, dir: dir}, nil
}

// Close closes the database.
func (s *Store) Close() error { return s.db.Close() }

// MediaDir is the folder the picture paths in the database are relative to.
func (s *Store) MediaDir() string { return filepath.Join(s.dir, "media") }

func ms(t time.Time) int64 { return t.UnixMilli() }

func fromMS(v int64) time.Time { return time.UnixMilli(v) }

// Run is one start of the program.
type Run struct {
	ID       string
	Started  time.Time
	Ended    time.Time // zero while it is going
	Mode     string    // "live" or "replay"
	Source   string    // cameras or files watched, passwords removed
	Settings string    // the settings in force, as JSON, for later comparison
}

// NewRunID makes a run id from its start time and mode, for example
// "20261223-153012-live".
func NewRunID(start time.Time, mode string) string {
	return start.Format("20060102-150405") + "-" + mode
}

// BeginRun records a new run.
func (s *Store) BeginRun(r Run) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	_, err := s.db.Exec(`INSERT INTO runs (id, started_ms, mode, source, settings) VALUES (?,?,?,?,?)`,
		r.ID, ms(r.Started), r.Mode, r.Source, r.Settings)
	return err
}

// EndRun stamps a run as finished.
func (s *Store) EndRun(id string, t time.Time) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	_, err := s.db.Exec(`UPDATE runs SET ended_ms=? WHERE id=?`, ms(t), id)
	return err
}

// FolderName makes a camera or run name usable as a folder name. A name of
// plain letters, digits, "-" and "_" is kept as it is. Any other gets a short
// mark of the whole name on the end, so that two names that differ only in
// other characters ("Été" and "Àtà") never share a folder and overwrite each
// other's pictures.
func FolderName(name string) string {
	var b strings.Builder
	for _, r := range name {
		switch {
		case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r >= '0' && r <= '9', r == '-', r == '_':
			b.WriteRune(r)
		default:
			b.WriteByte('_')
		}
	}
	if name != "" && b.String() == name {
		return name
	}
	sum := sha256.Sum256([]byte(name))
	return b.String() + "-" + hex.EncodeToString(sum[:4])
}

// writePictures writes a track's pictures and returns their paths, "" for a
// shot with none.
func (s *Store) writePictures(run string, tr core.Track) ([]string, error) {
	s.folders.RLock()
	defer s.folders.RUnlock()
	relDir := filepath.Join(FolderName(run), FolderName(tr.Camera))
	if err := os.MkdirAll(filepath.Join(s.MediaDir(), relDir), 0o755); err != nil {
		return nil, err
	}
	files := make([]string, len(tr.Shots))
	for i, sh := range tr.Shots {
		if sh.Crop == nil {
			continue
		}
		rel := filepath.Join(relDir, fmt.Sprintf("t%06d-%d.jpg", tr.ID, i))
		f, err := os.Create(filepath.Join(s.MediaDir(), rel))
		if err != nil {
			return nil, err
		}
		err = jpeg.Encode(f, sh.Crop, &jpeg.Options{Quality: 90})
		if cerr := f.Close(); err == nil {
			err = cerr
		}
		if err != nil {
			return nil, fmt.Errorf("a picture of track %d could not be written: %w", tr.ID, err)
		}
		files[i] = filepath.ToSlash(rel)
	}
	return files, nil
}

// SaveTrack records a finished track and writes its pictures. Saving the same
// track again replaces it. note is a free word about the track ("still",
// "ignored", ...), "" for an ordinary one.
func (s *Store) SaveTrack(run string, tr core.Track, note string) error {
	files, err := s.writePictures(run, tr)
	if err != nil {
		return err
	}
	cands, _ := json.Marshal(tr.Candidates)
	if tr.Candidates == nil {
		cands = []byte("[]")
	}

	s.mu.Lock()
	defer s.mu.Unlock()
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback() //nolint:errcheck // a no-op after Commit
	if _, err := tx.Exec(`INSERT INTO tracks (run, camera, id, start_ms, end_ms, hits, max_score, species, p, candidates, note)
		VALUES (?,?,?,?,?,?,?,?,?,?,?)
		ON CONFLICT (run, camera, id) DO UPDATE SET start_ms=excluded.start_ms, end_ms=excluded.end_ms, hits=excluded.hits,
		  max_score=excluded.max_score, species=excluded.species, p=excluded.p, candidates=excluded.candidates, note=excluded.note`,
		run, tr.Camera, tr.ID, ms(tr.Start), ms(tr.End), tr.Hits, tr.MaxScore, tr.Species, tr.P, string(cands), note); err != nil {
		return err
	}
	if _, err := tx.Exec(`DELETE FROM shots WHERE run=? AND camera=? AND track_id=?`, run, tr.Camera, tr.ID); err != nil {
		return err
	}
	for i, sh := range tr.Shots {
		if files[i] == "" {
			continue
		}
		if _, err := tx.Exec(`INSERT INTO shots (run, camera, track_id, n, time_ms, x0, y0, x1, y1, frame_w, frame_h, score, sharp, quality, file)
			VALUES (?,?,?,?,?,?,?,?,?,?,?,?,?,?,?)`,
			run, tr.Camera, tr.ID, i, ms(sh.Time), sh.Box[0], sh.Box[1], sh.Box[2], sh.Box[3], sh.FrameW, sh.FrameH,
			sh.Score, sh.Sharp, sh.Quality, files[i]); err != nil {
			return err
		}
	}
	return tx.Commit()
}

// SaveVisit records a visit as it stands now (closed says whether it can
// still change) and ties its tracks to it. When two open visits were joined
// into this one, the other is left with no tracks and is removed here.
func (s *Store) SaveVisit(run string, v core.Visit, closed bool) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback() //nolint:errcheck // a no-op after Commit
	for _, id := range v.Tracks {
		if _, err := tx.Exec(`UPDATE tracks SET visit_id=? WHERE run=? AND camera=? AND id=?`, v.ID, run, v.Camera, id); err != nil {
			return err
		}
	}
	// The visit's picture: the saved shot taken at the Best shot's moment, or
	// failing that the best shot any of its tracks has.
	var best string
	err = tx.QueryRow(`SELECT file FROM shots WHERE run=? AND camera=? AND time_ms=?
		AND track_id IN (SELECT id FROM tracks WHERE run=? AND camera=? AND visit_id=?)
		ORDER BY quality DESC LIMIT 1`, run, v.Camera, ms(v.Best.Time), run, v.Camera, v.ID).Scan(&best)
	if errors.Is(err, sql.ErrNoRows) || (err == nil && best == "") {
		err = tx.QueryRow(`SELECT s.file FROM shots s JOIN tracks t ON t.run=s.run AND t.camera=s.camera AND t.id=s.track_id
			WHERE t.run=? AND t.camera=? AND t.visit_id=? ORDER BY (t.species<>'') DESC, s.quality DESC LIMIT 1`,
			run, v.Camera, v.ID).Scan(&best)
	}
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return err
	}
	c := 0
	if closed {
		c = 1
	}
	if _, err := tx.Exec(`INSERT INTO visits (run, id, camera, species, p, start_ms, end_ms, count, closed, best_file, tracks_n, area)
		VALUES (?,?,?,?,?,?,?,?,?,?,?,?)
		ON CONFLICT (run, id) DO UPDATE SET species=excluded.species, p=excluded.p, start_ms=excluded.start_ms, end_ms=excluded.end_ms,
		  count=excluded.count, closed=excluded.closed, best_file=excluded.best_file, tracks_n=excluded.tracks_n, area=excluded.area`,
		run, v.ID, v.Camera, v.Species, v.P, ms(v.Start), ms(v.End), v.Count, c, best, len(v.Tracks), v.Area); err != nil {
		return err
	}
	const joined = `FROM visits WHERE run=? AND camera=? AND closed=0 AND id<>?
		AND NOT EXISTS (SELECT 1 FROM tracks t WHERE t.run=visits.run AND t.camera=visits.camera AND t.visit_id=visits.id)`
	// A visit kept for good that is joined into this one stays kept.
	if _, err := tx.Exec(`INSERT OR IGNORE INTO kept (run, visit_id, at_ms)
		SELECT run, ?, at_ms FROM kept WHERE run=? AND visit_id IN (SELECT id `+joined+`)`,
		v.ID, run, run, v.Camera, v.ID); err != nil {
		return err
	}
	if _, err := tx.Exec(`DELETE `+joined, run, v.Camera, v.ID); err != nil {
		return err
	}
	return tx.Commit()
}

// SavePerf keeps one sample of speed figures (any JSON) for a camera.
func (s *Store) SavePerf(run, camera string, t time.Time, data any) error {
	raw, err := json.Marshal(data)
	if err != nil {
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	_, err = s.db.Exec(`INSERT INTO perf (run, camera, t_ms, data) VALUES (?,?,?,?)`, run, camera, ms(t), string(raw))
	return err
}

// ---- reading ----

// Runs lists the newest runs first.
func (s *Store) Runs(limit int) ([]Run, error) {
	rows, err := s.db.Query(`SELECT id, started_ms, COALESCE(ended_ms,0), mode, source, settings FROM runs ORDER BY started_ms DESC LIMIT ?`, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Run
	for rows.Next() {
		var r Run
		var st, en int64
		if err := rows.Scan(&r.ID, &st, &en, &r.Mode, &r.Source, &r.Settings); err != nil {
			return nil, err
		}
		r.Started = fromMS(st)
		if en != 0 {
			r.Ended = fromMS(en)
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

// Regulars lists the species that have had a clear sighting at a camera in a
// live run: named, with probability minP or more, for minFor or longer.
// Replays are left out, so that a replay does not depend on what was replayed
// before it.
func (s *Store) Regulars(camera string, minP float64, minFor time.Duration) ([]string, error) {
	rows, err := s.db.Query(`SELECT DISTINCT t.species FROM tracks t JOIN runs r ON r.id = t.run
		WHERE r.mode = 'live' AND t.camera = ? AND t.species != '' AND t.p >= ? AND t.end_ms - t.start_ms >= ?
		ORDER BY t.species`, camera, minP, minFor.Milliseconds())
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		out = append(out, id)
	}
	return out, rows.Err()
}

// LastTrackID is the highest track number a camera has used in a run, 0 when
// it has saved none. A camera started again in the same run carries on from
// the number after it.
func (s *Store) LastTrackID(run, camera string) (int64, error) {
	var last sql.NullInt64
	if err := s.db.QueryRow(`SELECT MAX(id) FROM tracks WHERE run=? AND camera=?`, run, camera).Scan(&last); err != nil {
		return 0, err
	}
	return last.Int64, nil
}

// RunByID returns one run, or false when there is none with that id.
func (s *Store) RunByID(id string) (Run, bool, error) {
	var r Run
	var st, en int64
	err := s.db.QueryRow(`SELECT id, started_ms, COALESCE(ended_ms,0), mode, source, settings FROM runs WHERE id=?`, id).
		Scan(&r.ID, &st, &en, &r.Mode, &r.Source, &r.Settings)
	if errors.Is(err, sql.ErrNoRows) {
		return Run{}, false, nil
	}
	if err != nil {
		return Run{}, false, err
	}
	r.Started = fromMS(st)
	if en != 0 {
		r.Ended = fromMS(en)
	}
	return r, true, nil
}

// VisitRow is a visit as the page lists it.
type VisitRow struct {
	Run, ID, Camera, Species string
	P                        float64
	Start, End               time.Time
	Count                    int
	Closed                   bool
	BestFile                 string
	Tracks                   int
	// ClipFile is the visit's video clip in the picture folder or in the clip
	// folder (clipfolder.go), "" for none,
	// and ClipBytes its size.
	ClipFile  string
	ClipBytes int64
	// Area is the named area of the picture the visit was in, "" for none.
	Area string
}

const visitCols = `run, id, camera, species, p, start_ms, end_ms, count, closed, best_file, tracks_n, clip_file, clip_bytes, area`

func scanVisit(sc interface{ Scan(...any) error }) (VisitRow, error) {
	var v VisitRow
	var st, en int64
	var closed int
	err := sc.Scan(&v.Run, &v.ID, &v.Camera, &v.Species, &v.P, &st, &en, &v.Count, &closed, &v.BestFile, &v.Tracks, &v.ClipFile, &v.ClipBytes, &v.Area)
	v.Start, v.End, v.Closed = fromMS(st), fromMS(en), closed != 0
	return v, err
}

// Visits lists a run's visits that started in [from, to), newest first.
func (s *Store) Visits(run string, from, to time.Time) ([]VisitRow, error) {
	rows, err := s.db.Query(`SELECT `+visitCols+` FROM visits WHERE run=? AND start_ms>=? AND start_ms<? ORDER BY start_ms DESC, id`,
		run, ms(from), ms(to))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []VisitRow
	for rows.Next() {
		v, err := scanVisit(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, v)
	}
	return out, rows.Err()
}

// Span returns the times of the first and last visit of a run; ok is false
// when it has none.
func (s *Store) Span(run string) (first, last time.Time, ok bool, err error) {
	var a, b sql.NullInt64
	if err = s.db.QueryRow(`SELECT MIN(start_ms), MAX(start_ms) FROM visits WHERE run=?`, run).Scan(&a, &b); err != nil {
		return
	}
	if !a.Valid {
		return
	}
	return fromMS(a.Int64), fromMS(b.Int64), true, nil
}

// ShotRow is one saved picture of a track.
type ShotRow struct {
	N              int
	Time           time.Time
	Box            core.Box
	FrameW, FrameH int
	Score, Sharp   float64
	Quality        float64
	File           string
}

// TrackRow is a track as the page shows it.
type TrackRow struct {
	Run, Camera string
	ID          int64
	VisitID     string
	Start, End  time.Time
	Hits        int
	MaxScore    float64
	Species     string
	P           float64
	Candidates  []core.Candidate
	Note        string
	Shots       []ShotRow
}

func (s *Store) tracksWhere(where string, args ...any) ([]TrackRow, error) {
	rows, err := s.db.Query(`SELECT run, camera, id, COALESCE(visit_id,''), start_ms, end_ms, hits, max_score, species, p, candidates, note
		FROM tracks WHERE `+where+` ORDER BY start_ms, id`, args...)
	if err != nil {
		return nil, err
	}
	var out []TrackRow
	for rows.Next() {
		var t TrackRow
		var st, en int64
		var cands string
		if err := rows.Scan(&t.Run, &t.Camera, &t.ID, &t.VisitID, &st, &en, &t.Hits, &t.MaxScore, &t.Species, &t.P, &cands, &t.Note); err != nil {
			rows.Close()
			return nil, err
		}
		t.Start, t.End = fromMS(st), fromMS(en)
		json.Unmarshal([]byte(cands), &t.Candidates) //nolint:errcheck // a damaged list shows as none
		out = append(out, t)
	}
	if err := rows.Close(); err != nil {
		return nil, err
	}
	for i := range out {
		t := &out[i]
		srows, err := s.db.Query(`SELECT n, time_ms, x0, y0, x1, y1, frame_w, frame_h, score, sharp, quality, file FROM shots
			WHERE run=? AND camera=? AND track_id=? ORDER BY n`, t.Run, t.Camera, t.ID)
		if err != nil {
			return nil, err
		}
		for srows.Next() {
			var sh ShotRow
			var tm int64
			if err := srows.Scan(&sh.N, &tm, &sh.Box[0], &sh.Box[1], &sh.Box[2], &sh.Box[3], &sh.FrameW, &sh.FrameH, &sh.Score, &sh.Sharp, &sh.Quality, &sh.File); err != nil {
				srows.Close()
				return nil, err
			}
			sh.Time = fromMS(tm)
			t.Shots = append(t.Shots, sh)
		}
		if err := srows.Close(); err != nil {
			return nil, err
		}
	}
	return out, nil
}

// Visit returns one visit with its tracks and their pictures; ok is false
// when there is no such visit.
func (s *Store) Visit(run, id string) (v VisitRow, tracks []TrackRow, ok bool, err error) {
	v, err = scanVisit(s.db.QueryRow(`SELECT `+visitCols+` FROM visits WHERE run=? AND id=?`, run, id))
	if errors.Is(err, sql.ErrNoRows) {
		return VisitRow{}, nil, false, nil
	}
	if err != nil {
		return VisitRow{}, nil, false, err
	}
	tracks, err = s.tracksWhere(`run=? AND visit_id=?`, run, id)
	return v, tracks, err == nil, err
}

// LooseTracks lists a run's tracks that are in no visit and started in
// [from, to): the ones too weak to count, and the ones marked still.
func (s *Store) LooseTracks(run string, from, to time.Time) ([]TrackRow, error) {
	return s.tracksWhere(`run=? AND visit_id IS NULL AND start_ms>=? AND start_ms<?`, run, ms(from), ms(to))
}

// Counts is how much a run holds.
type Counts struct{ Visits, Tracks, Loose, Shots int }

// Counts counts a run's rows.
func (s *Store) Counts(run string) (c Counts, err error) {
	err = s.db.QueryRow(`SELECT (SELECT COUNT(*) FROM visits WHERE run=?1), (SELECT COUNT(*) FROM tracks WHERE run=?1),
		(SELECT COUNT(*) FROM tracks WHERE run=?1 AND visit_id IS NULL), (SELECT COUNT(*) FROM shots WHERE run=?1)`, run).
		Scan(&c.Visits, &c.Tracks, &c.Loose, &c.Shots)
	return
}

// PerfRow is one saved speed sample.
type PerfRow struct {
	Camera string
	Time   time.Time
	Data   json.RawMessage
}

// LatestPerf returns the newest speed sample of each camera of a run.
func (s *Store) LatestPerf(run string) ([]PerfRow, error) {
	rows, err := s.db.Query(`SELECT p.camera, p.t_ms, p.data FROM perf p
		JOIN (SELECT camera, MAX(t_ms) AS t FROM perf WHERE run=? GROUP BY camera) m ON m.camera=p.camera AND m.t=p.t_ms
		WHERE p.run=? ORDER BY p.camera`, run, run)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []PerfRow
	for rows.Next() {
		var p PerfRow
		var tm int64
		var data string
		if err := rows.Scan(&p.Camera, &tm, &data); err != nil {
			return nil, err
		}
		p.Time, p.Data = fromMS(tm), json.RawMessage(data)
		out = append(out, p)
	}
	return out, rows.Err()
}
