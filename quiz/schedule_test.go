package quiz

import (
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

var tuesday = Defaults{Weekday: time.Tuesday, Start: "20:00", Room: "upstairs, in the Grand Café"}

func TestOccurrences(t *testing.T) {
	overrides := map[string]Override{
		"2026-12-08": {Room: new("Tuinzaal")},
		"2026-12-22": {Cancelled: true},
		"2026-12-29": {Start: new("19:30"), Note: new("Christmas special")},
	}

	got, err := Occurrences(tuesday, overrides, "2026-12-02", 5)
	require.NoError(t, err)
	require.Equal(t, []Occurrence{
		{Date: "2026-12-08", Start: "20:00", Room: "Tuinzaal"},
		{Date: "2026-12-15", Start: "20:00", Room: "upstairs, in the Grand Café"},
		{Date: "2026-12-22", Start: "20:00", Room: "upstairs, in the Grand Café", Cancelled: true},
		{Date: "2026-12-29", Start: "19:30", Room: "upstairs, in the Grand Café", Note: "Christmas special"},
		{Date: "2027-01-05", Start: "20:00", Room: "upstairs, in the Grand Café"},
	}, got)

	onTheDay, err := Occurrences(tuesday, nil, "2026-12-01", 1)
	require.NoError(t, err)
	require.Equal(t, "2026-12-01", onTheDay[0].Date, "today's quiz is still next")

	_, err = Occurrences(tuesday, nil, "1 Dec", 1)
	require.Error(t, err)
}

func TestNext(t *testing.T) {
	next, ok, err := Next(tuesday, map[string]Override{"2026-12-01": {Cancelled: true}}, "2026-12-01", 53)
	require.NoError(t, err)
	require.True(t, ok)
	require.Equal(t, "2026-12-08", next.Date)

	_, ok, err = Next(tuesday, map[string]Override{"2026-12-01": {Cancelled: true}}, "2026-12-01", 1)
	require.NoError(t, err)
	require.False(t, ok, "only cancelled nights in range")
}

func TestTodayIsAmsterdam(t *testing.T) {
	// 23:30 UTC on 1 Dec is already 2 Dec in Leiden.
	require.Equal(t, "2026-12-02", Today(time.Date(2026, 12, 1, 23, 30, 0, 0, time.UTC)))
}

func TestSeason(t *testing.T) {
	require.Equal(t, 2026, Season("2026-12-29"))
	require.Equal(t, 2027, Season("2027-01-05"))
}
