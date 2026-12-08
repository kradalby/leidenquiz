package quiz

import (
	"cmp"
	"encoding/json"
	"maps"
	"math"
	"slices"
	"strconv"
	"strings"

	"golang.org/x/text/cases"
	"golang.org/x/text/unicode/norm"
)

// Key is the form team names are matched on: whitespace runs collapsed to
// one space and trimmed, then case-folded, then NFC.
func Key(name string) string {
	return norm.NFC.String(cases.Fold().String(strings.Join(strings.Fields(name), " ")))
}

// Config is qlimaster's quiz config.
type Config struct {
	Rounds            int            `json:"rounds"`
	QuestionsPerRound int            `json:"questions_per_round"`
	MaxPoints         int            `json:"max_points"`
	RoundMaxPoints    map[string]int `json:"round_max_points"`
}

// Match is the uploader's decision for a name that is not a known key.
type Match struct {
	TeamID   int64 `json:"team_id"`
	Remember bool  `json:"remember"`
	New      bool  `json:"new"`
}

// UploadTeam is one qlimaster team row, plus an optional match.
type UploadTeam struct {
	Name    string             `json:"name"`
	Players Players            `json:"players"`
	Scores  map[string]float64 `json:"scores"`
	Total   *float64           `json:"total"`
	Match   *Match             `json:"match"`
}

// Players is a headcount as sent: qlimaster writes "4", or "" when unknown;
// 4 is accepted too. Plan refuses anything not a whole number.
type Players string

func (p *Players) UnmarshalJSON(b []byte) error {
	var s string
	if err := json.Unmarshal(b, &s); err == nil {
		*p = Players(s)

		return nil
	}

	var n json.Number

	err := json.Unmarshal(b, &n)
	*p = Players(n)

	return err
}

// Upload is one night of scores as sent.
type Upload struct {
	Version  string       `json:"version"`
	Config   *Config      `json:"config"`
	Teams    []UploadTeam `json:"teams"`
	Tiebreak int64        `json:"tiebreak_team_id"`
}

// KnownTeam is a stored team and every key it answers to: its name key and
// its aliases.
type KnownTeam struct {
	ID   int64
	Name string
	Keys []string
}

// Line is one upload row resolved to a team, with its scores in tenths.
type Line struct {
	Name   string  `json:"name"`    // as sent
	TeamID int64   `json:"team_id"` // 0 = new
	Team   string  `json:"team"`    // canonical
	How    string  `json:"how"`     // "name" | "alias" | "match" | "new"
	Tenths int64   `json:"-"`
	Total  float64 `json:"total"`
	// Rounds is tenths per round, nil = unrecorded; a nil slice is a
	// totals-only row.
	Rounds   []*int64 `json:"-"`
	Players  *int64   `json:"players"`
	Big      bool     `json:"big_team"`
	Perfect  []int    `json:"perfect_rounds"` // 1-based
	Remember bool     `json:"-"`
}

// Problem is why an upload is refused.
type Problem struct {
	Row   int    `json:"row"` // 1-based; 0 = whole upload
	Code  string `json:"code"`
	Name  string `json:"name,omitempty"`
	Round int    `json:"round,omitempty"`
}

// Bounds on what an upload may hold, so a forged or broken file cannot
// allocate without end or overflow the standings key.
const (
	MaxRounds = 30
	MaxPoints = 1000 // per round, and per round cap
)

// Caps is each round's maximum in tenths, the way qlimaster picks it:
// round_max_points, then max_points, then questions_per_round, then 10.
// Zero or less is unset, as qlimaster writes 0 for unset.
func Caps(c *Config, rounds int) []int64 {
	caps := make([]int64, rounds)
	for i := range caps {
		points := 10
		if c != nil {
			points = cmp.Or(max(c.RoundMaxPoints[strconv.Itoa(i+1)], 0), max(c.MaxPoints, 0), max(c.QuestionsPerRound, 0), 10)
		}
		caps[i] = int64(points) * 10
	}
	return caps
}

// Plan resolves every upload row to a team and checks it. stored is the
// night's caps, used when the upload has no config. Lines are index-aligned
// with u.Teams; any problem means nothing may be saved.
func Plan(u Upload, known []KnownTeam, stored []int64) ([]Line, []int64, []Problem) {
	var problems []Problem
	if len(u.Teams) == 0 {
		return nil, nil, []Problem{{Code: "no_teams"}}
	}

	if badConfig(u.Config) {
		return nil, nil, []Problem{{Code: "bad_config"}}
	}

	byID := make(map[int64]KnownTeam, len(known))
	byKey := make(map[string]KnownTeam)
	for _, k := range known {
		byID[k.ID] = k
		for _, key := range k.Keys {
			if _, ok := byKey[key]; !ok {
				byKey[key] = k
			}
		}
	}

	n := roundCount(u)
	caps := roundCaps(u.Config, stored, n)
	lines := make([]Line, len(u.Teams))
	seenID := map[int64]bool{}
	seenKey := map[string]bool{}
	for i, t := range u.Teams {
		row := i + 1
		add := func(p Problem) { p.Row = row; problems = append(problems, p) }
		l, scoreProblems := score(t, n, caps)
		l.Name = t.Name
		key := Key(t.Name)

		switch {
		case key == "":
			add(Problem{Code: "empty_name", Name: t.Name})
		case t.Match != nil && t.Match.TeamID != 0:
			k, ok := byID[t.Match.TeamID]
			if !ok {
				add(Problem{Code: "unknown_team", Name: t.Name})
				break
			}
			l.TeamID, l.Team, l.How, l.Remember = k.ID, k.Name, "match", t.Match.Remember
		case t.Match != nil && t.Match.New:
			l.Team, l.How = strings.TrimSpace(t.Name), "new"
		default:
			k, ok := byKey[key]
			if !ok {
				add(Problem{Code: "unmatched_name", Name: t.Name})
				break
			}
			l.TeamID, l.Team, l.How = k.ID, k.Name, "alias"
			if key == Key(k.Name) {
				l.How = "name"
			}
		}
		// A new team or a remembered spelling must not take a key another
		// team or row holds: name keys are unique and an alias must answer
		// to one team.
		owner, taken := byKey[key]
		if l.Remember && taken && owner.ID == l.TeamID {
			l.Remember = false
		}
		if l.How != "" && (seenKey[key] || seenID[l.TeamID] || taken && (l.How == "new" || l.Remember)) {
			add(Problem{Code: "duplicate_team", Name: t.Name})
		}
		if l.How != "" {
			seenKey[key] = true
		}
		if l.TeamID != 0 {
			seenID[l.TeamID] = true
		}

		for _, p := range scoreProblems {
			add(p)
		}
		lines[i] = l
	}

	return lines, caps, problems
}

// roundCount is the config's rounds, or the last round any team scored if
// later. A round past MaxRounds is refused per row, so it does not count.
func roundCount(u Upload) int {
	n := 0
	if u.Config != nil {
		n = u.Config.Rounds
	}
	for _, t := range u.Teams {
		for k := range t.Scores {
			if r, ok := roundNumber(k); ok && r <= MaxRounds {
				n = max(n, r)
			}
		}
	}
	return n
}

// badConfig is a config with more rounds or bigger caps than allowed.
func badConfig(c *Config) bool {
	if c == nil {
		return false
	}

	big := c.Rounds < 0 || c.Rounds > MaxRounds || c.MaxPoints > MaxPoints || c.QuestionsPerRound > MaxPoints
	for _, p := range c.RoundMaxPoints {
		big = big || p > MaxPoints
	}

	return big
}

// roundCaps is the upload's config, else the stored caps widened to n
// rounds, else 10 per round.
func roundCaps(c *Config, stored []int64, n int) []int64 {
	if c != nil || stored == nil {
		return Caps(c, n)
	}

	caps := slices.Clone(stored)
	for len(caps) < n {
		caps = append(caps, 100)
	}

	return caps
}

// score checks a row's players and scores and fills them in, n rounds wide.
func score(t UploadTeam, n int, caps []int64) (Line, []Problem) {
	var l Line
	var problems []Problem
	add := func(p Problem) { problems = append(problems, p) }

	if t.Players != "" {
		p, err := strconv.ParseInt(string(t.Players), 10, 64)
		if err != nil || p < 1 {
			add(Problem{Code: "bad_players"})
		} else {
			l.Players = &p
			l.Big = p > MaxEligiblePlayers
		}
	}

	switch {
	case t.Total != nil && len(t.Scores) > 0:
		add(Problem{Code: "total_with_scores"})
	case t.Total != nil:
		// A night with no round count may still have had every round.
		tenths, ok := toTenths(*t.Total, float64(MaxPoints*cmp.Or(n, MaxRounds)))
		if !ok {
			add(Problem{Code: "bad_score"})
		}
		l.Tenths = tenths
	case len(t.Scores) == 0:
		add(Problem{Code: "no_scores"})
	default:
		l.Rounds = make([]*int64, n)
		for _, k := range slices.Sorted(maps.Keys(t.Scores)) {
			r, ok := roundNumber(k)
			if !ok {
				add(Problem{Code: "bad_score"})
				continue
			}
			tenths, ok := toTenths(t.Scores[k], MaxPoints)
			if r > MaxRounds {
				ok = false
			}
			if !ok {
				add(Problem{Code: "bad_score", Round: r})
				continue
			}
			l.Rounds[r-1] = &tenths
			l.Tenths += tenths
		}
		for r, v := range l.Rounds {
			if v != nil && *v >= caps[r] {
				l.Perfect = append(l.Perfect, r+1)
			}
		}
	}
	l.Total = float64(l.Tenths) / 10
	return l, problems
}

// roundNumber parses a scores key: a positive integer written plainly.
func roundNumber(k string) (int, bool) {
	r, err := strconv.Atoi(k)
	return r, err == nil && r >= 1 && strconv.Itoa(r) == k
}

// toTenths refuses negatives, more than most and anything finer than one
// decimal.
func toTenths(f, most float64) (int64, bool) {
	t := math.Round(f * 10)
	if !(f >= 0 && f <= most) || math.Abs(f*10-t) > 1e-6 {
		return 0, false
	}
	return int64(t), true
}
