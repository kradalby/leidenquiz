package ui

import (
	"testing"

	"github.com/stretchr/testify/require"
)

func TestPoints(t *testing.T) {
	for half, want := range map[int64]string{0: "0", 1: "0.5", 136: "68", 143: "71.5", 5683: "2,841.5", 2_000_000: "1,000,000"} {
		require.Equal(t, want, Points(half))
	}
}

func TestDates(t *testing.T) {
	require.Equal(t, "Tuesday 1 December", LongDate("2026-12-01"))
	require.Equal(t, "Tuesday 1 December 2026", FullDate("2026-12-01"))
	require.Equal(t, "Tue 24 Nov", ShortDate("2026-11-24"))
	require.Equal(t, "nope", ShortDate("nope"))
	require.Equal(t, "€3.50", Fee(350))
	require.Equal(t, "34.0", Avg(68))
	require.Equal(t, "68.3", Avg(136.5), "68.25 rounds up")
	require.Equal(t, "Tue 24 Nov 2026", DayMonth("2026-11-24"))
}
