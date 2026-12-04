-- name: GetSettings :one
SELECT * FROM settings WHERE id = 1;

-- name: SeedSettings :exec
-- First run only: an existing row is never overwritten, but a bad seed
-- still fails its CHECKs.
INSERT INTO settings (
  id, weekday, start_time, fee_cents, arrive_note, venue_name,
  venue_address, map_url, booking_url, default_room
) VALUES (1, ?, ?, ?, ?, ?, ?, ?, ?, ?)
ON CONFLICT (id) DO NOTHING;

-- name: ListNightsBetween :many
-- Every stored night in [from, to): schedule overrides and played nights.
SELECT * FROM nights WHERE date >= sqlc.arg(from_date) AND date < sqlc.arg(to_date) ORDER BY date;

-- name: GetNight :one
SELECT * FROM nights WHERE date = ?;

-- name: ListReleasedResults :many
-- Results of published nights in [from, to), for standings.
SELECT r.date, r.team_id, t.name AS team_name, r.score_tenths, r.big_team, n.tiebreak_team_id
FROM results r
JOIN nights n ON n.date = r.date
JOIN teams t ON t.id = r.team_id
WHERE n.released = 1 AND n.cancelled = 0 AND r.date >= sqlc.arg(from_date) AND r.date < sqlc.arg(to_date)
ORDER BY r.date, r.team_id;

-- name: ListResultYears :many
-- Calendar years that have published results, newest first.
SELECT DISTINCT CAST(substr(n.date, 1, 4) AS INTEGER) AS year
FROM nights n
WHERE n.released = 1 AND n.cancelled = 0 AND EXISTS (SELECT 1 FROM results r WHERE r.date = n.date)
ORDER BY year DESC;

-- name: GetSeasonNote :one
SELECT note FROM seasons WHERE year = ?;

-- name: ListReleasedNights :many
-- Public nights in [from, to), newest first, with their team count.
SELECT n.*, (SELECT count(*) FROM results r WHERE r.date = n.date) AS teams
FROM nights n
WHERE n.released = 1 AND n.cancelled = 0 AND n.date >= sqlc.arg(from_date) AND n.date < sqlc.arg(to_date)
ORDER BY n.date DESC;

-- name: ListTracks :many
SELECT * FROM music_tracks WHERE date = ? ORDER BY pos;

-- name: ListAllTracks :many
-- Every track of every published night, for the music archive.
SELECT m.* FROM music_tracks m
JOIN nights n ON n.date = m.date
WHERE n.released = 1 AND n.cancelled = 0
ORDER BY m.date DESC, m.pos;

-- name: ListPictureMeta :many
-- Picture rows without the image bytes.
SELECT date, pos, sha, answer FROM pictures WHERE date = ? ORDER BY pos;

-- name: SeedSeasonNote :exec
INSERT INTO seasons (year, note) VALUES (?, ?) ON CONFLICT (year) DO NOTHING;

-- name: LatestResultDate :one
SELECT date FROM nights n
WHERE n.released = 1 AND n.cancelled = 0 AND EXISTS (SELECT 1 FROM results r WHERE r.date = n.date)
ORDER BY date DESC LIMIT 1;
