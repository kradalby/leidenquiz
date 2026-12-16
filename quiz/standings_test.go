package quiz

import (
	"math"
	"testing"

	"github.com/stretchr/testify/require"
)

func res(date string, id int64, name string, points float64, big bool) Result {
	return Result{Date: date, TeamID: id, Team: name, Tenths: int64(math.Round(points * 10)), Big: big}
}

func TestPlaces(t *testing.T) {
	got := Places([]Result{
		res("d", 1, "A", 70, false),
		res("d", 2, "B", 65.5, false),
		res("d", 3, "C", 65.5, true),
		res("d", 4, "D", 60, false),
	})
	require.Equal(t, map[int64]int{1: 1, 2: 2, 3: 2, 4: 4}, got)
}

func TestWinners(t *testing.T) {
	tests := []struct {
		name  string
		night Night
		want  []int64
	}{
		{
			name: "single leader",
			night: Night{Results: []Result{
				res("d", 1, "A", 70, false), res("d", 2, "B", 60, false),
			}},
			want: []int64{1},
		},
		{
			name: "7+ team on top does not win",
			night: Night{Results: []Result{
				res("d", 1, "Big", 75, true), res("d", 2, "B", 60, false),
			}},
			want: []int64{2},
		},
		{
			name: "tie broken by admin",
			night: Night{Tiebreak: 2, Results: []Result{
				res("d", 1, "A", 70, false), res("d", 2, "B", 70, false),
			}},
			want: []int64{2},
		},
		{
			name: "unbroken tie is a shared win",
			night: Night{Results: []Result{
				res("d", 1, "A", 70, false), res("d", 2, "B", 70, false), res("d", 3, "C", 50, false),
			}},
			want: []int64{1, 2},
		},
		{
			name: "tie-break outside the tied set is ignored",
			night: Night{Tiebreak: 3, Results: []Result{
				res("d", 1, "A", 70, false), res("d", 2, "B", 70, false), res("d", 3, "C", 50, false),
			}},
			want: []int64{1, 2},
		},
		{
			name:  "no eligible team",
			night: Night{Results: []Result{res("d", 1, "Big", 70, true)}},
			want:  []int64{},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			require.Equal(t, tt.want, Winners(tt.night))
		})
	}
}

func TestStandings(t *testing.T) {
	nights := []Night{
		{Date: "2026-11-17", Results: []Result{
			res("2026-11-17", 1, "Quizzly Bears", 68, false),
			res("2026-11-17", 2, "Conquistadors", 66.5, false),
			res("2026-11-17", 3, "The Know-It-Ales", 70, true),
		}},
		{Date: "2026-11-24", Results: []Result{
			res("2026-11-24", 1, "Quizzly Bears", 60, false),
			res("2026-11-24", 2, "Conquistadors", 71.5, false),
			res("2026-11-24", 3, "The Know-It-Ales", 60, false),
		}},
	}

	byPoints := Standings(nights, false)
	require.Equal(t, []Row{
		{Rank: 1, TeamID: 2, Name: "Conquistadors", Tenths: 1380, Wins: 1, Played: 2, Last: []int{3, 1}},
		{Rank: 2, TeamID: 3, Name: "The Know-It-Ales", Tenths: 1300, Wins: 0, Played: 2, Last: []int{1, 2}},
		{Rank: 3, TeamID: 1, Name: "Quizzly Bears", Tenths: 1280, Wins: 1, Played: 2, Last: []int{2, 2}},
	}, byPoints)

	byWins := Standings(nights, true)
	require.Equal(t, []string{"Conquistadors", "Quizzly Bears", "The Know-It-Ales"}, []string{byWins[0].Name, byWins[1].Name, byWins[2].Name})
	require.Equal(t, []int{1, 2, 3}, []int{byWins[0].Rank, byWins[1].Rank, byWins[2].Rank}, "equal wins: points decide")
}

func TestStandingsWinsTiesNeedEqualPoints(t *testing.T) {
	rows := Standings([]Night{
		{Date: "2026-01-06", Results: []Result{res("2026-01-06", 1, "B", 60, false), res("2026-01-06", 2, "A", 60, false)}},
	}, true)
	require.Equal(t, []int{1, 1}, []int{rows[0].Rank, rows[1].Rank})
	require.Equal(t, []int{1, 1}, []int{rows[0].Wins, rows[1].Wins}, "an unbroken tie is a win each")
	require.Equal(t, "A", rows[0].Name, "same wins and points: name order")
}

func TestStandingsLastFive(t *testing.T) {
	nights := make([]Night, 0, 6)
	for i, date := range []string{"2026-01-06", "2026-01-13", "2026-01-20", "2026-01-27", "2026-02-03", "2026-02-10"} {
		nights = append(nights, Night{Date: date, Results: []Result{
			res(date, 1, "A", float64(i), false),
			res(date, 2, "B", 2.5, false),
		}})
	}

	rows := Standings(nights, false)
	require.Equal(t, "A", rows[0].Name, "15 points beat 15 by name")
	require.Equal(t, []int{2, 2, 1, 1, 1}, rows[0].Last, "oldest night dropped, oldest first")
}

func TestStandingsBigFollowsLatestNight(t *testing.T) {
	rows := Standings([]Night{
		{Date: "2026-01-06", Results: []Result{res("2026-01-06", 1, "A", 50, true)}},
		{Date: "2026-01-13", Results: []Result{res("2026-01-13", 1, "A", 50, false)}},
	}, false)
	require.False(t, rows[0].Big)
}

func TestPodium(t *testing.T) {
	rows := []Row{{Rank: 1}, {Rank: 2}, {Rank: 3}, {Rank: 4}, {Rank: 5}, {Rank: 5}, {Rank: 7}}
	require.Len(t, Podium(rows), 6, "a tie at fifth shows every tied team")
	require.Empty(t, Podium(nil))
}
