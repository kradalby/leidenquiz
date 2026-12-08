// Package dbtest opens throwaway databases with known contents for tests.
package dbtest

import (
	"database/sql"
	"encoding/json"
	"math"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/kradalby/leidenquiz/db"
	"github.com/kradalby/leidenquiz/db/dbsqlc"
)

// Seed is the settings row every test database starts with.
var Seed = dbsqlc.SeedSettingsParams{
	Weekday:      2,
	StartTime:    "20:00",
	FeeCents:     350,
	ArriveNote:   "Please arrive 15 minutes before.",
	VenueName:    "Grand Café De Burcht",
	VenueAddress: "Burgsteeg 14, Leiden",
	MapUrl:       "https://maps.example/burcht",
	BookingUrl:   "https://book.example/burcht",
	DefaultRoom:  "upstairs, in the Grand Café",
	UploadPrompt: db.DefaultPrompt,
}

// Open is an empty, migrated database in tb's temp dir.
func Open(tb testing.TB) *db.DB {
	tb.Helper()

	d, err := db.Open(tb.Context(), filepath.Join(tb.TempDir(), "test.db"), Seed)
	require.NoError(tb, err)
	tb.Cleanup(func() { _ = d.Close() })

	return d
}

// Score is one team's result in Night.
type Score struct {
	Team   string
	Points float64
	Big    bool
	// Rounds is points per round; nil stores a totals-only row.
	Rounds []float64
}

// Night stores a night with scores, creating teams by name as needed.
func Night(tb testing.TB, d *db.DB, date string, released bool, scores ...Score) {
	tb.Helper()

	ctx := tb.Context()
	require.NoError(tb, d.EnsureNight(ctx, dbsqlc.EnsureNightParams{Date: date, Version: date}))

	if released {
		require.NoError(tb, d.SetReleased(ctx, dbsqlc.SetReleasedParams{Date: date, Released: 1}))
	}

	for _, s := range scores {
		id := Team(tb, d, s.Team)

		var big int64
		if s.Big {
			big = 1
		}

		var rounds sql.NullString
		if s.Rounds != nil {
			ts := make([]int64, len(s.Rounds))
			for i, p := range s.Rounds {
				ts[i] = int64(math.Round(p * 10))
			}

			b, err := json.Marshal(ts)
			require.NoError(tb, err)

			rounds = sql.NullString{String: string(b), Valid: true}
		}

		require.NoError(tb, d.InsertResult(ctx, dbsqlc.InsertResultParams{
			Date: date, TeamID: id, Tenths: int64(math.Round(s.Points * 10)), Rounds: rounds, BigTeam: big, RawName: s.Team,
		}))
	}
}

// Team returns the team called name, creating it.
func Team(tb testing.TB, d *db.DB, name string) int64 {
	tb.Helper()

	key := strings.ToLower(name)

	t, err := d.GetTeamByKey(tb.Context(), key)
	if err == nil {
		return t.ID
	}

	require.ErrorIs(tb, err, sql.ErrNoRows)

	id, err := d.CreateTeam(tb.Context(), dbsqlc.CreateTeamParams{Name: name, NameKey: key})
	require.NoError(tb, err)

	return id
}

// Music stores a night's theme and n songs.
func Music(tb testing.TB, d *db.DB, date, theme string, n int) {
	tb.Helper()

	ctx := tb.Context()
	require.NoError(tb, d.EnsureNight(ctx, dbsqlc.EnsureNightParams{Date: date, Version: date}))
	require.NoError(tb, d.SetNightInfo(ctx, dbsqlc.SetNightInfoParams{
		Date: date, MusicTheme: sql.NullString{String: theme, Valid: true},
	}))

	for i := 1; i <= n; i++ {
		require.NoError(tb, d.InsertTrack(ctx, dbsqlc.InsertTrackParams{
			Date: date, Pos: int64(i), Title: "Song " + string(rune('A'-1+i)), Artist: "Artist " + string(rune('A'-1+i)),
		}))
	}
}
