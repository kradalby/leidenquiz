package ui

import (
	"testing"

	"github.com/stretchr/testify/require"
)

func TestPoints(t *testing.T) {
	for tenths, want := range map[int64]string{
		0: "0", 5: "0.5", 546: "54.6", 680: "68", 700: "70", 715: "71.5", 28415: "2,841.5", 10_000_000: "1,000,000",
	} {
		require.Equal(t, want, Points(tenths))
	}
}

func TestDates(t *testing.T) {
	require.Equal(t, "Tuesday 1 December", LongDate("2026-12-01"))
	require.Equal(t, "Tuesday 1 December 2026", FullDate("2026-12-01"))
	require.Equal(t, "Tue 24 Nov", ShortDate("2026-11-24"))
	require.Equal(t, "nope", ShortDate("nope"))
	require.Equal(t, "€3.50", Fee(350))
	require.Equal(t, "34.0", Avg(340))
	require.Equal(t, "68.3", Avg(682.5), "68.25 rounds up")
	require.Equal(t, "54.7", Avg(546.66))
	require.Equal(t, "Tue 24 Nov 2026", DayMonth("2026-11-24"))
}
