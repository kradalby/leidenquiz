package db

import (
	"context"
	"fmt"

	"github.com/tailscale/squibble"
)

// updates take a database from each older schema.sql to the next. The
// statements are frozen: they describe the schema as it was then.
var updates = []squibble.UpdateRule{
	{
		Source: "a9e56419db876e020fa43347802085222ebf265c193620b5c98ad61c24f887e7",
		Target: "3bfbb6633ee579a00071dfd6b628138379dbc270dad7b3b269ae0c9937f64c07",
		Apply:  tenthsAndUploads,
	},
}

// tenthsAndUploads moves scores from half points to tenths, and the version
// from each night to the settings row.
//
// settings and results are rebuilt: ADD COLUMN refuses a random default, and
// the scores change unit. Nothing references either table. teams.name_key is
// left alone: no release before this one could store a team.
func tenthsAndUploads(ctx context.Context, conn squibble.DBConn) error {
	err := squibble.Exec(`
CREATE TABLE settings_new (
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
  upload_prompt TEXT NOT NULL DEFAULT '',
  version TEXT NOT NULL DEFAULT (lower(hex(randomblob(16))))
) STRICT`, `
INSERT INTO settings_new (
  id, weekday, start_time, fee_cents, arrive_note, venue_name,
  venue_address, map_url, booking_url, default_room
) SELECT
  id, weekday, start_time, fee_cents, arrive_note, venue_name,
  venue_address, map_url, booking_url, default_room
FROM settings`,
		`DROP TABLE settings`,
		`ALTER TABLE settings_new RENAME TO settings`,

		`ALTER TABLE nights DROP COLUMN version`,
		`ALTER TABLE nights ADD COLUMN round_caps TEXT`, `
CREATE TABLE results_new (
  date TEXT NOT NULL REFERENCES nights (date) ON DELETE CASCADE,
  team_id INTEGER NOT NULL REFERENCES teams (id),
  tenths INTEGER NOT NULL CHECK (tenths >= 0),
  rounds TEXT,
  players INTEGER,
  big_team INTEGER NOT NULL DEFAULT 0 CHECK (big_team IN (0, 1)),
  raw_name TEXT NOT NULL,
  PRIMARY KEY (date, team_id)
) STRICT`, `
INSERT INTO results_new (date, team_id, tenths, rounds, big_team, raw_name)
SELECT date, team_id, halfpoints * 5,
  CASE WHEN rounds IS NOT NULL THEN
    (SELECT json_group_array(value * 5 ORDER BY key) FROM json_each(rounds))
  END,
  big_team, raw_name
FROM results`,
		`DROP TABLE results`,
		`ALTER TABLE results_new RENAME TO results`,
		`CREATE INDEX results_team ON results (team_id)`,
	)(ctx, conn)
	if err != nil {
		return fmt.Errorf("tenths and uploads: %w", err)
	}

	// The seed never touches an existing row, so it cannot fill this in.
	if _, err := conn.ExecContext(ctx, `UPDATE settings SET upload_prompt = ?`, DefaultPrompt); err != nil {
		return fmt.Errorf("seed upload prompt: %w", err)
	}

	return nil
}
