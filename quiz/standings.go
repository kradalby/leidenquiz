package quiz

import (
	"cmp"
	"slices"
	"strings"
)

// Result is one team's score on one night.
type Result struct {
	Date   string
	TeamID int64
	Team   string
	// Tenths is points times ten.
	Tenths int64
	// Big is a team of more than MaxEligiblePlayers: it scores, never wins.
	Big bool
	// Rounds is tenths per round, nil = unrecorded; a nil slice is a
	// totals-only row.
	Rounds []*int64
}

// Night is the results of one date and the admin's tie-break pick, if any.
type Night struct {
	Date     string
	Results  []Result
	Tiebreak int64 // team id; 0 is none
}

// Places ranks a night's teams by score, "1224" style: tied teams share a
// place and the next place skips. Every team counts, 7+ or not.
func Places(results []Result) map[int64]int {
	sorted := slices.SortedFunc(slices.Values(results), func(a, b Result) int { return cmp.Compare(b.Tenths, a.Tenths) })

	out := make(map[int64]int, len(sorted))
	for i, r := range sorted {
		if i > 0 && r.Tenths == sorted[i-1].Tenths {
			out[r.TeamID] = out[sorted[i-1].TeamID]
		} else {
			out[r.TeamID] = i + 1
		}
	}

	return out
}

// Leaders is every eligible team on the top eligible score.
func Leaders(results []Result) []int64 {
	var top int64 = -1

	ids := make([]int64, 0, 1)

	for _, r := range results {
		switch {
		case r.Big:
		case r.Tenths > top:
			top, ids = r.Tenths, append(ids[:0], r.TeamID)
		case r.Tenths == top:
			ids = append(ids, r.TeamID)
		}
	}

	return ids
}

// Winner is the night's one winner: the single eligible leader, or the
// tie-break pick when it is one of several tied leaders. A tie nobody broke
// and a night without eligible teams have no winner.
func Winner(n Night) (int64, bool) {
	leaders := Leaders(n.Results)

	switch {
	case len(leaders) == 1:
		return leaders[0], true
	case len(leaders) > 1 && slices.Contains(leaders, n.Tiebreak):
		return n.Tiebreak, true
	default:
		return 0, false
	}
}

// Row is one team's season.
type Row struct {
	Rank   int
	TeamID int64
	Name   string
	Tenths int64
	Wins   int
	Played int
	// Last is the team's places on its last five nights, oldest first.
	Last []int
	// Big is whether the team was 7+ on its latest night.
	Big bool
}

// AvgTenths is the average score per night, in tenths.
func (r Row) AvgTenths() float64 {
	if r.Played == 0 {
		return 0
	}

	return float64(r.Tenths) / float64(r.Played)
}

// Standings adds up a season, ranked by points or by wins then points.
// Ranks are "1224" on that key; tied teams show in name order. Points break
// wins ties because early in a season most teams have none.
func Standings(nights []Night, byWins bool) []Row {
	nights = slices.SortedFunc(slices.Values(nights), func(a, b Night) int { return strings.Compare(a.Date, b.Date) })

	rows := map[int64]*Row{}

	for _, n := range nights {
		places := Places(n.Results)
		winner, won := Winner(n)

		for _, r := range n.Results {
			row, ok := rows[r.TeamID]
			if !ok {
				row = &Row{TeamID: r.TeamID}
				rows[r.TeamID] = row
			}

			// The name as it is now: results carry the team's current name.
			row.Name = r.Team
			row.Tenths += r.Tenths
			row.Played++
			row.Big = r.Big
			row.Last = append(row.Last, places[r.TeamID])

			if won && winner == r.TeamID {
				row.Wins++
			}
		}
	}

	// Points fit far below 1<<32 tenths, so wins in the high bits order
	// by wins then points.
	key := func(r *Row) int64 {
		if byWins {
			return int64(r.Wins)<<32 | r.Tenths
		}

		return r.Tenths
	}

	out := make([]Row, 0, len(rows))
	for _, r := range rows {
		r.Last = r.Last[max(0, len(r.Last)-5):]
		out = append(out, *r)
	}

	slices.SortFunc(out, func(a, b Row) int {
		return cmp.Or(cmp.Compare(key(&b), key(&a)), strings.Compare(strings.ToLower(a.Name), strings.ToLower(b.Name)), cmp.Compare(a.TeamID, b.TeamID))
	})

	for i := range out {
		if i > 0 && key(&out[i]) == key(&out[i-1]) {
			out[i].Rank = out[i-1].Rank
		} else {
			out[i].Rank = i + 1
		}
	}

	return out
}

// Podium is the top five, and every team tied with fifth.
func Podium(rows []Row) []Row {
	i := 0
	for i < len(rows) && rows[i].Rank <= 5 {
		i++
	}

	return rows[:i]
}
