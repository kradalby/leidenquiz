package db_test

import (
	"database/sql"
	"os"
	"path/filepath"
	"syscall"
	"testing"

	"github.com/stretchr/testify/require"
	"github.com/tailscale/squibble"

	"github.com/kradalby/leidenquiz/db"
	"github.com/kradalby/leidenquiz/db/dbsqlc"
	"github.com/kradalby/leidenquiz/db/dbtest"
)

func TestSeedOnlyOnFirstRun(t *testing.T) {
	path := filepath.Join(t.TempDir(), "q.db")

	d, err := db.Open(t.Context(), path, dbtest.Seed)
	require.NoError(t, err)

	require.NoError(t, d.SetSeasonNote(t.Context(), dbsqlc.SetSeasonNoteParams{Year: 2026, Note: "The first season."}))

	edited := dbsqlc.UpdateSettingsParams{
		Weekday: 3, StartTime: "19:30", FeeCents: 400, VenueName: "De Waag", VenueAddress: "Aalmarkt 21, Leiden", DefaultRoom: "downstairs",
	}
	require.NoError(t, d.UpdateSettings(t.Context(), edited))
	require.NoError(t, d.Close())

	d, err = db.Open(t.Context(), path, dbtest.Seed)
	require.NoError(t, err)
	t.Cleanup(func() { _ = d.Close() })

	st, err := d.GetSettings(t.Context())
	require.NoError(t, err)
	require.Equal(t, "De Waag", st.VenueName, "a restart keeps the admin's settings")

	for _, year := range []int64{2023, 2026} {
		note, err := d.GetSeasonNote(t.Context(), year)
		require.NoError(t, err)
		require.Contains(t, note, "Not every quiz", "a restart replaces an older note")
	}
}

// Litestream runs as another user in the owner's group and writes to the
// database files; -wal and -shm copy the main file's mode.
func TestDatabaseFilesAreGroupWritable(t *testing.T) {
	old := syscall.Umask(0o007)
	defer syscall.Umask(old)

	path := filepath.Join(t.TempDir(), "q.db")
	d, err := db.Open(t.Context(), path, dbtest.Seed)
	require.NoError(t, err)
	t.Cleanup(func() { _ = d.Close() })

	for _, suffix := range []string{"", "-wal", "-shm"} {
		info, err := os.Stat(path + suffix)
		require.NoError(t, err)
		require.Equal(t, os.FileMode(0o660), info.Mode().Perm(), "q.db%s", suffix)
	}
}

// A database of the first release keeps its settings, nights and scores.
func TestUpgradeFromV1(t *testing.T) {
	path := filepath.Join(t.TempDir(), "q.db")

	v1, err := os.ReadFile("testdata/schema-v1.sql")
	require.NoError(t, err)

	old, err := sql.Open("sqlite", path)
	require.NoError(t, err)
	require.NoError(t, (&squibble.Schema{Current: string(v1)}).Apply(t.Context(), old))

	_, err = old.ExecContext(t.Context(), `
INSERT INTO settings VALUES (1, 3, '19:30', 400, 'Be early.', 'De Waag', 'Aalmarkt 21, Leiden', 'https://map.example', 'https://book.example', 'downstairs');
INSERT INTO teams (id, name, name_key) VALUES (7, 'Quizzards', 'quizzards'), (8, 'Totals', 'totals');
INSERT INTO nights (date, version, note, released, tiebreak_team_id) VALUES ('2026-12-15', 'old', 'Finale', 1, 7);
INSERT INTO results (date, team_id, halfpoints, rounds, raw_name) VALUES
  ('2026-12-15', 7, 33, '[13,null,20]', 'Quizzards'), ('2026-12-15', 8, 20, NULL, 'Totals');
INSERT INTO music_tracks VALUES ('2026-12-15', 1, 'Song', 'Artist');
INSERT INTO pictures (date, pos, sha, jpeg) VALUES ('2026-12-15', 1, 'abc', x'00');`)
	require.NoError(t, err)
	require.NoError(t, old.Close())

	d, err := db.Open(t.Context(), path, dbtest.Seed)
	require.NoError(t, err)
	t.Cleanup(func() { _ = d.Close() })

	st, err := d.GetSettings(t.Context())
	require.NoError(t, err)
	require.Len(t, st.Version, 32)

	st.Version = ""
	require.Equal(t, dbsqlc.Setting{
		ID: 1, Weekday: 3, StartTime: "19:30", FeeCents: 400, ArriveNote: "Be early.", VenueName: "De Waag",
		VenueAddress: "Aalmarkt 21, Leiden", MapUrl: "https://map.example", BookingUrl: "https://book.example",
		DefaultRoom: "downstairs", UploadPrompt: db.DefaultPrompt,
	}, st)

	n, err := d.GetNight(t.Context(), "2026-12-15")
	require.NoError(t, err)
	require.Equal(t, "Finale", n.Note.String)
	require.Equal(t, int64(1), n.Released)
	require.Equal(t, int64(7), n.TiebreakTeamID.Int64)

	rs, err := d.ListNightResultsFull(t.Context(), "2026-12-15")
	require.NoError(t, err)
	require.Len(t, rs, 2)
	require.Equal(t, int64(165), rs[0].Tenths)
	require.JSONEq(t, `[65,null,100]`, rs[0].Rounds.String)
	require.Equal(t, int64(100), rs[1].Tenths)
	require.False(t, rs[1].Rounds.Valid, "a totals-only row stays one")

	tracks, err := d.ListTracks(t.Context(), "2026-12-15")
	require.NoError(t, err)
	require.Len(t, tracks, 1)

	pics, err := d.ListPictureMeta(t.Context(), "2026-12-15")
	require.NoError(t, err)
	require.Len(t, pics, 1)
}
