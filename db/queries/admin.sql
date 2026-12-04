-- name: UpdateSettings :exec
UPDATE settings SET weekday = ?, start_time = ?, fee_cents = ?, arrive_note = ?, venue_name = ?,
  venue_address = ?, map_url = ?, booking_url = ?, default_room = ?
WHERE id = 1;

-- name: EnsureNight :exec
-- A new night gets its random version; an existing one is left alone.
INSERT OR IGNORE INTO nights (date, version) VALUES (?, ?);

-- name: SetSchedule :exec
UPDATE nights SET start_time = ?, room = ?, note = ?, cancelled = ? WHERE date = ?;

-- name: SetNightInfo :exec
UPDATE nights SET quizmaster = ?, music_theme = ?, playlist_url = ? WHERE date = ?;

-- name: SetReleased :exec
UPDATE nights SET released = ? WHERE date = ?;

-- name: CountResults :one
SELECT count(*) FROM results WHERE date = ?;

-- name: DeleteTracks :exec
DELETE FROM music_tracks WHERE date = ?;

-- name: InsertTrack :exec
INSERT INTO music_tracks (date, pos, title, artist) VALUES (?, ?, ?, ?);

-- name: ListNightsBefore :many
-- The latest stored nights before a date, with their team count.
SELECT n.date, n.cancelled, n.released, n.quizmaster,
  (SELECT count(*) FROM results r WHERE r.date = n.date) AS teams
FROM nights n
WHERE n.date < ?
ORDER BY n.date DESC
LIMIT ?;

-- name: CreateTeam :one
INSERT INTO teams (name, name_key) VALUES (?, ?) RETURNING id;

-- name: InsertResult :exec
INSERT INTO results (date, team_id, score_tenths, rounds, big_team, raw_name, players, entry_order) VALUES (?, ?, ?, ?, ?, ?, ?, ?)
ON CONFLICT (date, team_id) DO UPDATE SET
  score_tenths = excluded.score_tenths, rounds = excluded.rounds, big_team = excluded.big_team,
  raw_name = excluded.raw_name, players = excluded.players;

-- name: SetSeasonNote :exec
INSERT INTO seasons (year, note) VALUES (?, ?) ON CONFLICT (year) DO UPDATE SET note = excluded.note;

-- name: GetTeamByKey :one
SELECT * FROM teams WHERE name_key = ?;

-- name: SetTiebreak :exec
UPDATE nights SET tiebreak_team_id = ? WHERE date = ?;

-- name: SetPlayed :exec
UPDATE nights SET played_venue = ?, played_room = ?, played_time = ? WHERE date = ?;

-- name: DeleteResults :exec
DELETE FROM results WHERE date = ?;

-- name: DeleteNight :exec
DELETE FROM nights WHERE date = ?;

-- name: ListNightResults :many
-- Every result of one night, published or not, for admin checks.
SELECT r.team_id, t.name AS team_name, r.score_tenths, r.big_team, r.raw_name, r.rounds, r.players
FROM results r JOIN teams t ON t.id = r.team_id
WHERE r.date = ?
ORDER BY r.entry_order, r.score_tenths DESC, t.name;

-- name: ListTeams :many
SELECT * FROM teams ORDER BY name_key;

-- name: ListAliases :many
SELECT * FROM team_aliases;

-- name: CreateAlias :exec
INSERT INTO team_aliases (spelling, team_id) VALUES (?, ?);

-- name: SetScoreReviewState :exec
UPDATE nights SET version = ?, round_caps = ?, tiebreak_team_id = ? WHERE date = ?;

-- name: BumpNightVersion :exec
UPDATE nights SET version = ? WHERE date = ?;

-- name: RenameTeam :execrows
UPDATE teams SET name = ?, name_key = ? WHERE id = ?;

-- name: DeleteAlias :execrows
DELETE FROM team_aliases WHERE team_id = ? AND spelling = ?;

-- name: DeleteTeam :execrows
DELETE FROM teams WHERE id = sqlc.arg(id) AND NOT EXISTS (
  SELECT 1 FROM results WHERE team_id = sqlc.arg(id)
);

-- name: SetUploadPrompt :exec
UPDATE settings SET upload_prompt = ? WHERE id = 1;

-- name: DeleteTeamResult :exec
DELETE FROM results WHERE date = ? AND team_id = ?;
