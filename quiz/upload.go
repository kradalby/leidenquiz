package quiz

import (
	"cmp"
	"encoding/json"
	"maps"
	"math"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	"golang.org/x/text/cases"
	"golang.org/x/text/unicode/norm"
)

// Key is the form team names are matched on: whitespace runs collapsed to
// one space and trimmed, then NFC, case-folded and NFC again. The first NFC
// orders combining marks before folding turns some into letters.
func Key(name string) string {
	return norm.NFC.String(cases.Fold().String(norm.NFC.String(Spaced(name))))
}

// Spaced is a name as a team is called: no space around it, one between
// words.
func Spaced(name string) string { return strings.Join(strings.Fields(name), " ") }

// MaxName bounds a team name.
const MaxName = 200

// NameOK is a name that can be stored and shown as sent: valid UTF-8, at
// most MaxName characters, one that shows (not only spaces, joiners, marks
// and fillers), no control or bidi control characters, and no
// replacement character, which is what a decoder leaves of broken bytes.
func NameOK(name string) bool {
	return utf8.ValidString(name) && !strings.ContainsRune(name, utf8.RuneError) && utf8.RuneCountInString(name) <= MaxName &&
		strings.ContainsFunc(name, shows) &&
		!strings.ContainsFunc(name, func(c rune) bool { return unicode.IsControl(c) || unicode.Is(unicode.Bidi_Control, c) })
}

// Number is a JSON number. Anything else, or one out of range, becomes NaN
// for Plan to refuse: a decode error would not say which team.
type Number float64

func (n *Number) UnmarshalJSON(b []byte) error {
	if err := json.Unmarshal(b, (*float64)(n)); err != nil {
		*n = Number(math.NaN())
	}

	return nil
}

// shows is a character that leaves ink: Unicode counts the Hangul fillers as
// letters and the blank Braille pattern as a symbol.
func shows(c rune) bool {
	return unicode.In(c, unicode.L, unicode.N, unicode.P, unicode.S) &&
		!unicode.Is(unicode.Other_Default_Ignorable_Code_Point, c) && c != '\u2800'
}

// Config is qlimaster's quiz config.
type Config struct {
	Rounds            int `json:"rounds"`
	QuestionsPerRound int `json:"questions_per_round"`
	// Caps take one decimal, as scores do.
	MaxPoints      Number            `json:"max_points"`
	RoundMaxPoints map[string]Number `json:"round_max_points"`
}

// Match is the uploader's decision for a name that is not a known key.
type Match struct {
	TeamID   int64 `json:"team_id"`
	Remember bool  `json:"remember"`
	New      bool  `json:"new"`
	// Name is a new team's display name, when not the spelling as sent.
	Name string `json:"name"`
}

// UploadTeam is one qlimaster team row, plus an optional match.
type UploadTeam struct {
	Name    string  `json:"name"`
	Players Players `json:"players"`
	Scores  Scores  `json:"scores"`
	Total   *Number `json:"total"`
	Match   *Match  `json:"match"`
}

// Players is a headcount as sent: qlimaster writes "4", or "" when unknown;
// 4 is accepted too. Plan refuses anything not a whole number.
type Players string

func (p *Players) UnmarshalJSON(b []byte) error {
	var v any
	if err := json.Unmarshal(b, &v); err != nil {
		v = err // a number out of range
	}

	// Anything else is kept as written, for Plan to refuse with its row: a
	// decode error would not say which team.
	switch v := v.(type) {
	case string:
		*p = Players(v)
	case nil:
		*p = ""
	case float64: // 4.0 is what pandas writes for a column with a blank
		*p = Players(strconv.FormatFloat(v, 'f', -1, 64))
	default:
		*p = Players(b)
	}

	return nil
}

// Scores is points by round number. A null is unrecorded, as a missing key
// is: a blank spreadsheet cell must not become a zero.
type Scores map[string]float64

// badScores is the key for scores that are not an object. It is no round,
// and a value that is not a number, or a null under a key that is no round,
// becomes NaN, so Plan refuses each with its row: a decode error would not say which team.
const badScores = "scores"

func (s *Scores) UnmarshalJSON(b []byte) error {
	var m map[string]*Number
	if err := json.Unmarshal(b, &m); err != nil {
		*s = Scores{badScores: math.NaN()}

		return nil //nolint:nilerr // Plan refuses it with its row.
	}

	*s = make(Scores, len(m))

	for k, p := range m {
		r, isRound := roundNumber(k)

		switch {
		case p != nil:
			(*s)[k] = float64(*p)
		case !isRound || r > MaxRounds:
			(*s)[k] = math.NaN()
		}
	}

	return nil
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
	// totals-only row. Points is the same in points, for the uploader.
	Rounds   []*int64   `json:"-"`
	Points   []*float64 `json:"rounds"`
	Players  *int64     `json:"players"`
	Big      bool       `json:"big_team"`
	Perfect  []int      `json:"perfect_rounds"` // 1-based
	Remember bool       `json:"-"`
}

// Problem is why an upload is refused.
type Problem struct {
	Row   int    `json:"row"` // 1-based; 0 = whole upload
	Code  string `json:"code"`
	Name  string `json:"name,omitempty"`
	Round int    `json:"round,omitempty"`
}

// Bounds on what an upload may hold, so a forged or broken file cannot
// allocate without end, make teams without end or overflow the standings
// key.
const (
	MaxRounds  = 30
	MaxPoints  = 1000 // per round, and per round cap
	MaxTeams   = 200
	MaxPlayers = 100
)

// Caps is each round's maximum in tenths, the way qlimaster picks it:
// round_max_points, then max_points, then questions_per_round, then 10.
// Zero or less is unset, as qlimaster writes 0 for unset.
func Caps(c *Config, rounds int) []int64 {
	caps := make([]int64, rounds)
	for i := range caps {
		points := 10.0
		if c != nil {
			points = float64(cmp.Or(max(c.RoundMaxPoints[strconv.Itoa(i+1)], 0), max(c.MaxPoints, 0), Number(max(c.QuestionsPerRound, 0)), 10))
		}
		caps[i] = int64(math.Round(points * 10))
	}
	return caps
}

// Plan resolves every upload row to a team and checks it. stored is the
// night's caps, used when the upload has no config. Lines are index-aligned
// with u.Teams; any problem means nothing may be saved.
func Plan(u Upload, known []KnownTeam, stored []int64) ([]Line, []int64, []Problem) {
	var problems []Problem
	switch {
	case len(u.Teams) == 0:
		return nil, nil, []Problem{{Code: "no_teams"}}
	case len(u.Teams) > MaxTeams:
		return nil, nil, []Problem{{Code: "too_many_teams"}}
	case badConfig(u.Config):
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

	n := roundCount(u, stored)
	if r := capPast(u.Config, n); r > 0 {
		return nil, nil, []Problem{{Code: "bad_config", Round: r}}
	}
	caps := roundCaps(u.Config, stored, n)
	lines := make([]Line, len(u.Teams))
	seenID := map[int64]bool{}
	claimed := map[string]bool{}
	for i, t := range u.Teams {
		row := i + 1
		add := func(p Problem) { p.Row = row; problems = append(problems, p) }
		l, scoreProblems := score(t, n, caps)
		l.Name = t.Name
		key := Key(t.Name)

		switch {
		case key == "":
			add(Problem{Code: "empty_name", Name: t.Name})
		case !NameOK(t.Name):
			add(Problem{Code: "bad_name", Name: t.Name})
		case t.Match != nil && t.Match.TeamID != 0:
			k, ok := byID[t.Match.TeamID]
			if !ok {
				add(Problem{Code: "unknown_team", Name: t.Name})
				break
			}
			l.TeamID, l.Team, l.How, l.Remember = k.ID, k.Name, "match", t.Match.Remember
		case t.Match != nil && t.Match.New:
			if p := newTeam(&l, *t.Match, key); p != nil {
				add(*p)
			}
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
		// A new team or a remembered spelling claims its key, which no other
		// team or row may hold: name keys are unique and an alias answers to
		// one team. Rows that only use a key may share it.
		owner, taken := byKey[key]
		if l.Remember && taken && owner.ID == l.TeamID {
			l.Remember = false
		}
		dup := l.TeamID != 0 && seenID[l.TeamID]
		for _, c := range claims(l, key) {
			_, taken := byKey[c]
			dup = dup || taken || claimed[c]
			claimed[c] = true
		}
		if dup {
			add(Problem{Code: "duplicate_team", Name: t.Name})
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

// roundCount is the config's rounds when it gives any (qlimaster writes 0
// for unset), else the stored caps', or the last round any team scored if
// later. A round past MaxRounds is refused per row, so it does not count.
func roundCount(u Upload, stored []int64) int {
	n := len(stored)
	if u.Config != nil && u.Config.Rounds > 0 {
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

// badConfig is a config with more rounds than allowed, or a cap that is not
// a valid score or sits under a key that is not a round.
func badConfig(c *Config) bool {
	if c == nil {
		return false
	}

	// Zero or less is unset.
	badCap := func(p Number) bool {
		_, ok := Tenths(float64(p), MaxPoints)
		return !(p <= 0) && !ok // NaN is bad too
	}

	bad := c.Rounds < 0 || c.Rounds > MaxRounds || c.QuestionsPerRound > MaxPoints || badCap(c.MaxPoints)
	for k, p := range c.RoundMaxPoints {
		r, ok := roundNumber(k)
		bad = bad || !ok || r > MaxRounds || badCap(p)
	}

	return bad
}

// newTeam makes l a new team named m.Name, else the name as sent (key is
// its key), or says why it cannot be.
func newTeam(l *Line, m Match, key string) *Problem {
	display := cmp.Or(m.Name, l.Name)
	switch {
	case Key(display) == "":
		return &Problem{Code: "empty_name", Name: display}
	case !NameOK(display):
		return &Problem{Code: "bad_name", Name: display}
	}

	// The spelling as sent answers to the new team only when asked: a typo
	// must not become an alias.
	l.Team, l.How, l.Remember = Spaced(display), "new", m.Remember && Key(display) != key

	return nil
}

// capPast is the first round past n with a cap, 0 if none: a cap with no
// round to cap is likely a misnumbering. Zero or less is unset, as
// qlimaster writes 0 for unset.
func capPast(c *Config, n int) int {
	first := 0
	if c == nil {
		return first
	}

	for k, p := range c.RoundMaxPoints {
		if r, _ := roundNumber(k); r > n && p > 0 && (first == 0 || r < first) {
			first = r
		}
	}

	return first
}

// claims is the keys a line takes for its team: a new team's name key and
// a remembered spelling.
func claims(l Line, key string) []string {
	var out []string
	if l.Remember {
		out = append(out, key)
	}

	// A new team remembers only a spelling with another key than its name.
	if l.How == "new" {
		out = append(out, Key(l.Team))
	}

	return out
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
	l := Line{Perfect: []int{}}
	var problems []Problem
	add := func(p Problem) { problems = append(problems, p) }

	if t.Players != "" {
		p, err := strconv.ParseInt(string(t.Players), 10, 64)
		if err != nil || p < 1 || p > MaxPlayers {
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
		tenths, ok := totalTenths(float64(*t.Total), float64(MaxPoints*cmp.Or(n, MaxRounds)))
		if !ok {
			add(Problem{Code: "bad_score"})
		}
		l.Tenths = tenths
	case len(t.Scores) == 0:
		add(Problem{Code: "no_scores"})
	default:
		l.Rounds, l.Points = make([]*int64, n), make([]*float64, n)
		for _, k := range slices.Sorted(maps.Keys(t.Scores)) {
			r, ok := roundNumber(k)
			if !ok {
				add(Problem{Code: "bad_score"})
				continue
			}
			tenths, ok := Tenths(t.Scores[k], MaxPoints)
			if r > MaxRounds {
				ok = false
			}
			if !ok {
				add(Problem{Code: "bad_score", Round: r})
				continue
			}
			points := float64(tenths) / 10
			l.Rounds[r-1], l.Points[r-1] = &tenths, &points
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

// roundNumber parses a round key: a positive integer written plainly.
func roundNumber(k string) (int, bool) {
	r, err := strconv.Atoi(k)
	return r, err == nil && r >= 1 && strconv.Itoa(r) == k
}

// Tenths is points in tenths. It refuses negatives, more than most and
// anything finer than one decimal, never rounding.
func Tenths(f, most float64) (int64, bool) {
	t := math.Round(f * 10)
	if !(f >= 0 && f <= most) || f != t/10 {
		return 0, false
	}

	return int64(t), true
}

// totalTenths is Tenths for a sender's own total: a float sum of a night's
// rounds may be some float steps off, which is no extra decimal.
func totalTenths(f, most float64) (int64, bool) {
	near := math.Round(f*10) / 10
	if step := math.Nextafter(near, math.Inf(1)) - near; near > 0 && math.Abs(f-near) <= MaxRounds*step {
		f = near
	}

	return Tenths(f, most)
}

var typedPoints = regexp.MustCompile(`^[0-9]{1,5}([.,][0-9]0?)?$`)

// ParsePoints reads a score as a person types it: comma or point, and at
// most one decimal, as 7.5 or 7,50. 1,000 is refused: it may be a thousand.
// It looks at the text, since a float may round the rest away.
func ParsePoints(s string) (float64, bool) {
	s = strings.TrimSpace(s)
	if !typedPoints.MatchString(s) {
		return 0, false
	}

	p, err := strconv.ParseFloat(strings.Replace(s, ",", ".", 1), 64)

	return p, err == nil
}
