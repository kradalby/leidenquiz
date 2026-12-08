-- name: UpdateSettings :exec
UPDATE settings SET weekday = ?, start_time = ?, fee_cents = ?, arrive_note = ?, venue_name = ?,
  venue_address = ?, map_url = ?, booking_url = ?, default_room = ?, upload_prompt = ?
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
INSERT INTO results (date, team_id, tenths, rounds, players, big_team, raw_name) VALUES (?, ?, ?, ?, ?, ?, ?);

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
SELECT r.team_id, t.name AS team_name, r.tenths, r.big_team
FROM results r JOIN teams t ON t.id = r.team_id
WHERE r.date = ?
ORDER BY r.tenths DESC, t.name;

-- name: ListNightResultsFull :many
-- One night's results as stored, for the upload API.
SELECT r.team_id, t.name AS team_name, r.raw_name, r.tenths, r.rounds, r.players, r.big_team
FROM results r JOIN teams t ON t.id = r.team_id
WHERE r.date = ?
ORDER BY r.tenths DESC, t.name;

-- name: ListTeams :many
SELECT id, name, name_key FROM teams ORDER BY name;

-- name: ListAliases :many
SELECT spelling, team_id FROM team_aliases ORDER BY spelling;

-- name: TeamStats :many
SELECT team_id, count(*) AS nights, CAST(max(date) AS TEXT) AS last_played FROM results GROUP BY team_id;

-- name: InsertAlias :exec
INSERT OR IGNORE INTO team_aliases (spelling, team_id) VALUES (?, ?);

-- name: SetRoundCaps :exec
UPDATE nights SET round_caps = ? WHERE date = ?;

-- name: SetVersion :exec
UPDATE nights SET version = ? WHERE date = ?;

-- name: GetTeam :one
SELECT * FROM teams WHERE id = ?;

-- name: GetAlias :one
SELECT * FROM team_aliases WHERE spelling = ?;

-- name: RenameTeam :exec
UPDATE teams SET name = ?, name_key = ? WHERE id = ?;

-- name: DeleteAlias :exec
DELETE FROM team_aliases WHERE spelling = ? AND team_id = ?;

-- name: MoveResults :exec
UPDATE results SET team_id = sqlc.arg(into) WHERE team_id = sqlc.arg(from);

-- name: MoveAliases :exec
UPDATE team_aliases SET team_id = sqlc.arg(into) WHERE team_id = sqlc.arg(from);

-- name: ClearTiebreakTeam :exec
UPDATE nights SET tiebreak_team_id = sqlc.arg(into) WHERE tiebreak_team_id = sqlc.arg(from);

-- name: DeleteTeam :exec
DELETE FROM teams WHERE id = ?;

-- name: SharedNights :many
-- Dates both teams have results on: merging them would put one team on a
-- night twice.
SELECT a.date FROM results a JOIN results b ON b.date = a.date
WHERE a.team_id = sqlc.arg(one) AND b.team_id = sqlc.arg(other)
ORDER BY a.date;

-- name: TeamNights :many
-- Every night that names the team, by result or by tie-break.
SELECT date FROM results WHERE team_id = sqlc.arg(id)
UNION
SELECT date FROM nights WHERE tiebreak_team_id = sqlc.arg(id);

-- name: RenewVersions :exec
-- A team edit can change how any pending upload's names match, so every
-- night's dry run goes stale; team edits are rare.
UPDATE nights SET version = lower(hex(randomblob(16)));
