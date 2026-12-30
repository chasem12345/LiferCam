-- The database just before heard birds kept their sound (commit 7c505e0, 26 Dec).
-- The clip columns were added to it by ALTER TABLE, as that version did.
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
  verdict TEXT NOT NULL,       -- right | renamed | notbird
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
-- What each answer on the Check page changed, so it can be undone (changes.go).
CREATE TABLE IF NOT EXISTS changes (
  id INTEGER PRIMARY KEY AUTOINCREMENT,
  at_ms INTEGER NOT NULL,
  detail TEXT NOT NULL         -- JSON
);
ALTER TABLE visits ADD COLUMN clip_file TEXT NOT NULL DEFAULT '';
ALTER TABLE visits ADD COLUMN clip_bytes INTEGER NOT NULL DEFAULT 0;

INSERT INTO runs (id, started_ms, ended_ms, mode, source, settings) VALUES
  ('20261223-150000-live', 1798038000000, 1798041600000, 'live', 'Feeder (rtsp://viewer:***@192.0.2.10/sub)', '{"nameMin":0.5}'),
  ('20261223-170000-live', 1798045200000, NULL, 'live', 'Feeder (rtsp://viewer:***@192.0.2.10/sub)', '{"nameMin":0.5}'),
  ('20261223-180000-replay', 1798048800000, 1798048900000, 'replay', 'Feeder: 1 recordings, first clip.mkv', '');

INSERT INTO tracks (run, camera, id, visit_id, start_ms, end_ms, hits, max_score, species, p, candidates, note) VALUES
  ('20261223-150000-live', 'Feeder', 1, 'v-card', 1798038060000, 1798038069000, 40, 0.93, 'card', 0.91, '[{"id":"card","p":0.91}]', ''),
  ('20261223-150000-live', 'Feeder', 2, 'v-unknown', 1798038600000, 1798038604000, 18, 0.61, '', 0, '[{"id":"wren","p":0.31}]', ''),
  ('20261223-150000-live', 'Feeder', 3, NULL, 1798039000000, 1798039001000, 3, 0.42, '', 0, '[]', 'too brief'),
  ('20261223-170000-live', 'Feeder', 1, 'v-wren', 1798045260000, 1798045290000, 120, 0.88, 'wren', 0.77, '[{"id":"wren","p":0.77}]', '');

INSERT INTO shots (run, camera, track_id, n, time_ms, x0, y0, x1, y1, frame_w, frame_h, score, sharp, quality, file) VALUES
  ('20261223-150000-live', 'Feeder', 1, 0, 1798038064000, 10, 20, 110, 220, 1920, 1080, 0.93, 3.1, 0.9, '20261223-150000-live/Feeder/t000001-0.jpg'),
  ('20261223-150000-live', 'Feeder', 1, 1, 1798038062000, 12, 22, 112, 222, 1920, 1080, 0.82, 2.2, 0.6, '20261223-150000-live/Feeder/t000001-1.jpg'),
  ('20261223-150000-live', 'Feeder', 2, 0, 1798038602000, 30, 40, 90, 120, 1920, 1080, 0.61, 1.4, 0.4, '20261223-150000-live/Feeder/t000002-0.jpg'),
  ('20261223-150000-live', 'Feeder', 3, 0, 1798039000500, 30, 40, 60, 80, 1920, 1080, 0.42, 0.7, 0.1, '20261223-150000-live/Feeder/t000003-0.jpg'),
  ('20261223-170000-live', 'Feeder', 1, 0, 1798045270000, 50, 60, 250, 300, 1920, 1080, 0.88, 2.9, 0.8, '20261223-170000-live/Feeder/t000001-0.jpg');

INSERT INTO visits (run, id, camera, species, p, start_ms, end_ms, count, closed, best_file, tracks_n) VALUES
  ('20261223-150000-live', 'v-card', 'Feeder', 'card', 0.91, 1798038060000, 1798038069000, 1, 1, '20261223-150000-live/Feeder/t000001-0.jpg', 1),
  ('20261223-150000-live', 'v-unknown', 'Feeder', '', 0, 1798038600000, 1798038604000, 1, 1, '20261223-150000-live/Feeder/t000002-0.jpg', 1),
  ('20261223-170000-live', 'v-wren', 'Feeder', 'wren', 0.77, 1798045260000, 1798045290000, 2, 0, '20261223-170000-live/Feeder/t000001-0.jpg', 1);

INSERT INTO perf (run, camera, t_ms, data) VALUES
  ('20261223-150000-live', 'Feeder', 1798038060000, '{"camera":"Feeder","line":"5.0 pictures a second"}');

INSERT INTO marks (run, visit_id, verdict, species, at_ms) VALUES
  ('20261223-150000-live', 'v-card', 'right', 'card', 1798042000000),
  ('20261223-150000-live', 'v-unknown', 'notbird', '', 1798042001000);
INSERT INTO feeder (species, answer, at_ms) VALUES
  ('card', 'yes', 1798042000000),
  ('house', 'never', 1798042002000);

UPDATE visits SET clip_file='20261223-150000-live/Feeder/clip-v-card.mp4', clip_bytes=4000000 WHERE id='v-card';
INSERT INTO kept (run, visit_id, at_ms) VALUES ('20261223-150000-live', 'v-card', 1798042003000);
INSERT INTO heard (run, camera, species, start_ms, end_ms, p, windows) VALUES
  ('20261223-150000-live', 'Feeder', 'card', 1798038100000, 1798038110000, 0.83, 3),
  ('20261223-170000-live', 'Feeder', 'jay', 1798045300000, 1798045305000, 0.71, 1);
INSERT INTO changes (id, at_ms, detail) VALUES
  (1, 1798042000000, '{"op":{"kind":"yes","from":"card","to":"","never":false},"marks":[],"feeders":[{"species":"card","hadBefore":false,"before":"","beforeAt":0,"hasAfter":true,"after":"yes","afterAt":1798042000000}]}');
