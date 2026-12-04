-- One row: the defaults every Tuesday inherits unless a night overrides them.
CREATE TABLE settings (
  id INTEGER PRIMARY KEY CHECK (id = 1),
  weekday INTEGER NOT NULL CHECK (weekday BETWEEN 0 AND 6),
  start_time TEXT NOT NULL CHECK (start_time GLOB '[0-2][0-9]:[0-5][0-9]'),
  fee_cents INTEGER NOT NULL CHECK (fee_cents >= 0),
  arrive_note TEXT NOT NULL,
  venue_name TEXT NOT NULL,
  venue_address TEXT NOT NULL,
  map_url TEXT NOT NULL,
  booking_url TEXT NOT NULL,
  default_room TEXT NOT NULL,
  upload_prompt TEXT NOT NULL DEFAULT ''
) STRICT;

CREATE TABLE teams (
  -- AUTOINCREMENT: a deleted team's id is never reused, so a pending import
  -- review cannot land on a different team.
  id INTEGER PRIMARY KEY AUTOINCREMENT,
  name TEXT NOT NULL,
  -- cases.Fold(norm.NFC(trim(name))): two teams never differ only by case.
  name_key TEXT NOT NULL UNIQUE
) STRICT;

-- A night is a date. Nullable schedule fields inherit from settings.
CREATE TABLE nights (
  date TEXT PRIMARY KEY NOT NULL CHECK (date GLOB '[0-9][0-9][0-9][0-9]-[01][0-9]-[0-3][0-9]'),
  start_time TEXT CHECK (start_time IS NULL OR start_time GLOB '[0-2][0-9]:[0-5][0-9]'),
  room TEXT,
  note TEXT,
  cancelled INTEGER NOT NULL DEFAULT 0 CHECK (cancelled IN (0, 1)),
  quizmaster TEXT,
  -- Where and when it was played, written once so a later venue move keeps
  -- history right.
  played_venue TEXT,
  played_room TEXT,
  played_time TEXT CHECK (played_time IS NULL OR played_time GLOB '[0-2][0-9]:[0-5][0-9]'),
  released INTEGER NOT NULL DEFAULT 0 CHECK (released IN (0, 1)),
  -- Random; new on create and on every results write, so a stale import
  -- review is refused.
  version TEXT NOT NULL,
  tiebreak_team_id INTEGER REFERENCES teams (id),
  music_theme TEXT,
  playlist_url TEXT,
  -- JSON array of caps in tenths, with null for an unknown round.
  round_caps TEXT
) STRICT;

CREATE TABLE team_aliases (
  -- cases.Fold(norm.NFC(trim(raw))): exact spellings only, never fuzzy.
  spelling TEXT PRIMARY KEY NOT NULL,
  team_id INTEGER NOT NULL REFERENCES teams (id) ON DELETE CASCADE
) STRICT;

CREATE TABLE results (
  date TEXT NOT NULL REFERENCES nights (date) ON DELETE CASCADE,
  team_id INTEGER NOT NULL REFERENCES teams (id),
  -- Tenths keep sums, ties and ranking exact.
  score_tenths INTEGER NOT NULL CHECK (score_tenths >= 0),
  -- JSON array of tenths per round, when the source had rounds.
  rounds TEXT,
  big_team INTEGER NOT NULL DEFAULT 0 CHECK (big_team IN (0, 1)),
  raw_name TEXT NOT NULL,
  players INTEGER CHECK (players > 0),
  entry_order INTEGER NOT NULL DEFAULT 0,
  PRIMARY KEY (date, team_id)
) STRICT;

CREATE INDEX results_team ON results (team_id);

CREATE TABLE music_tracks (
  date TEXT NOT NULL REFERENCES nights (date) ON DELETE CASCADE,
  pos INTEGER NOT NULL CHECK (pos BETWEEN 1 AND 10),
  title TEXT NOT NULL,
  artist TEXT NOT NULL,
  PRIMARY KEY (date, pos)
) STRICT;

CREATE TABLE pictures (
  date TEXT NOT NULL REFERENCES nights (date) ON DELETE CASCADE,
  pos INTEGER NOT NULL CHECK (pos BETWEEN 1 AND 10),
  sha TEXT NOT NULL,
  jpeg BLOB NOT NULL,
  answer TEXT NOT NULL DEFAULT '',
  PRIMARY KEY (date, pos)
) STRICT;

CREATE INDEX pictures_sha ON pictures (sha);

CREATE TABLE seasons (
  year INTEGER PRIMARY KEY,
  note TEXT NOT NULL
) STRICT;
