package quiz

import (
	"encoding/json"
	"math"
	"strconv"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

var darkHorse = KnownTeam{ID: 1, Name: "Dark Horse", Keys: []string{"dark horse"}}

func scores(points ...float64) Scores {
	m := make(Scores, len(points))
	for i, p := range points {
		m[strconv.Itoa(i+1)] = p
	}
	return m
}

func plan(t *testing.T, known []KnownTeam, teams ...UploadTeam) ([]Line, []Problem) {
	t.Helper()
	lines, _, problems := Plan(Upload{Teams: teams}, known, nil)
	return lines, problems
}

func TestKey(t *testing.T) {
	require.Equal(t, "dark horse", Key("  Dark  Horse "))
	require.Equal(t, "dark horse", Key("Dark\t\u00a0Horse"))
	require.Equal(t, Key("dark horse"), Key("DARK HORSE"))
	require.Equal(t, Key("Café"), Key("Café"))
}

func TestCaps(t *testing.T) {
	require.Equal(t, []int64{100, 100, 100, 100, 100, 100, 100, 100}, Caps(nil, 8))
	require.Equal(t, []int64{150, 150}, Caps(&Config{MaxPoints: 15}, 2))
	got := Caps(&Config{QuestionsPerRound: 10, RoundMaxPoints: map[string]Number{"8": 11}}, 8)
	require.Equal(t, int64(100), got[0])
	require.Equal(t, int64(110), got[7])

	c := Config{RoundMaxPoints: map[string]Number{"1": 12}, MaxPoints: 15, QuestionsPerRound: 8}
	require.Equal(t, []int64{120, 150}, Caps(&c, 2))

	c.MaxPoints = 0
	require.Equal(t, []int64{120, 80}, Caps(&c, 2))
}

func TestPlanExact(t *testing.T) {
	lines, problems := plan(t, []KnownTeam{darkHorse}, UploadTeam{Name: "dark horse", Scores: scores(5)})
	require.Empty(t, problems)
	require.Equal(t, int64(1), lines[0].TeamID)
	require.Equal(t, "Dark Horse", lines[0].Team)
	require.Equal(t, "name", lines[0].How)
	require.Equal(t, "dark horse", lines[0].Name)
}

func TestPlanAliasKey(t *testing.T) {
	known := []KnownTeam{{ID: 14, Name: "Top 10 or nothing", Keys: []string{"top 10 or nothing", "top 9 or nothing"}}}
	lines, problems := plan(t, known, UploadTeam{Name: " TOP 9 or Nothing", Scores: scores(5)})
	require.Empty(t, problems)
	require.Equal(t, int64(14), lines[0].TeamID)
	require.Equal(t, "alias", lines[0].How)
}

func TestPlanMatch(t *testing.T) {
	lines, problems := plan(t, []KnownTeam{darkHorse},
		UploadTeam{Name: "Drak Hrose", Scores: scores(5), Match: &Match{TeamID: 1, New: true, Remember: true, Name: "Renamed"}})
	require.Empty(t, problems)
	require.Equal(t, "match", lines[0].How)
	require.True(t, lines[0].Remember)
	require.Equal(t, "Dark Horse", lines[0].Team, "a team_id wins over new, and match.name does not rename")

	_, problems = plan(t, []KnownTeam{darkHorse}, UploadTeam{Name: "X", Scores: scores(5), Match: &Match{TeamID: 99}})
	require.Equal(t, []Problem{{Row: 1, Code: "unknown_team", Name: "X"}}, problems)
}

// Remembering a spelling another team answers to would make it answer to two.
func TestPlanRememberTaken(t *testing.T) {
	known := []KnownTeam{darkHorse, {ID: 14, Name: "Top 10", Keys: []string{"top 10", "top 9"}}}
	for _, name := range []string{"TOP 10", "top 9"} {
		_, problems := plan(t, known, UploadTeam{Name: name, Scores: scores(5), Match: &Match{TeamID: 1, Remember: true}})
		require.Equal(t, []Problem{{Row: 1, Code: "duplicate_team", Name: name}}, problems, name)
	}

	lines, problems := plan(t, known, UploadTeam{Name: "Top 9", Scores: scores(5), Match: &Match{TeamID: 14, Remember: true}})
	require.Empty(t, problems)
	require.False(t, lines[0].Remember, "already its own spelling: nothing to remember")
}

func TestPlanNew(t *testing.T) {
	lines, problems := plan(t, nil, UploadTeam{Name: "Brand New", Scores: scores(5), Match: &Match{New: true}})
	require.Empty(t, problems)
	require.Equal(t, Line{Name: "Brand New", Team: "Brand New", How: "new", Tenths: 50, Total: 5, Rounds: lines[0].Rounds, Points: []*float64{ptr(5.0)}, Perfect: []int{}}, lines[0])

	_, problems = plan(t, nil,
		UploadTeam{Name: "Brand New", Scores: scores(5), Match: &Match{New: true}},
		UploadTeam{Name: "brand new", Scores: scores(5), Match: &Match{New: true}})
	require.Equal(t, []Problem{{Row: 2, Code: "duplicate_team", Name: "brand new"}}, problems)
}

func TestPlanNewDisplayName(t *testing.T) {
	lines, problems := plan(t, nil, UploadTeam{Name: "geen  idee", Scores: scores(5), Match: &Match{New: true, Name: "Geen Idee", Remember: true}})
	require.Empty(t, problems)
	require.Equal(t, "geen  idee", lines[0].Name, "the row keeps the spelling as sent")
	require.Equal(t, "Geen Idee", lines[0].Team)
	require.False(t, lines[0].Remember, "same key: nothing to remember")

	lines, problems = plan(t, nil, UploadTeam{Name: "Geen Iede", Scores: scores(5), Match: &Match{New: true, Name: "Geen Idee"}})
	require.Empty(t, problems)
	require.False(t, lines[0].Remember, "a typo is no alias unless asked")

	lines, problems = plan(t, nil, UploadTeam{Name: "gin listos", Scores: scores(5), Match: &Match{New: true, Name: "Dark Listos", Remember: true}})
	require.Empty(t, problems)
	require.True(t, lines[0].Remember, "remembered: the spelling as sent answers to the new team")

	_, problems = plan(t, []KnownTeam{darkHorse}, UploadTeam{Name: "Dark Horse", Scores: scores(5), Match: &Match{New: true, Name: "Dark Horses"}})
	require.Empty(t, problems, "a raw key another team owns is no collision unless remembered")

	_, problems = plan(t, []KnownTeam{darkHorse}, UploadTeam{Name: "Dark Horse", Scores: scores(5), Match: &Match{New: true, Name: "Dark Horses", Remember: true}})
	require.Equal(t, []Problem{{Row: 1, Code: "duplicate_team", Name: "Dark Horse"}}, problems)

	_, problems = plan(t, []KnownTeam{darkHorse}, UploadTeam{Name: "dh", Scores: scores(5), Match: &Match{New: true, Name: "dark horse"}})
	require.Equal(t, []Problem{{Row: 1, Code: "duplicate_team", Name: "dh"}}, problems, "the display name is taken")

	_, problems = plan(t, nil, UploadTeam{Name: "x", Scores: scores(5), Match: &Match{New: true, Name: "bad\x00"}})
	require.Equal(t, []Problem{{Row: 1, Code: "bad_name", Name: "bad\x00"}}, problems)

	_, problems = plan(t, nil, UploadTeam{Name: "x", Scores: scores(5), Match: &Match{New: true, Name: "  "}})
	require.Equal(t, []Problem{{Row: 1, Code: "empty_name", Name: "  "}}, problems)
}

func TestPlanNewCollides(t *testing.T) {
	known := []KnownTeam{{ID: 14, Name: "Top 10", Keys: []string{"top 10", "top 9"}}, darkHorse}
	tests := []struct {
		name  string
		teams []UploadTeam
	}{
		{"known name", []UploadTeam{{Name: "DARK HORSE", Scores: scores(5), Match: &Match{New: true}}}},
		{"known alias", []UploadTeam{{Name: "top 9", Scores: scores(5), Match: &Match{New: true}}}},
		{"row resolved by name", []UploadTeam{
			{Name: "Top 10", Scores: scores(5)},
			{Name: "Dark Horse", Scores: scores(5), Match: &Match{New: true}},
		}},
		{"row resolved by match", []UploadTeam{
			{Name: "Drak", Scores: scores(5), Match: &Match{TeamID: 1, Remember: true}},
			{Name: "Top 10", Scores: scores(5)},
			{Name: "drak", Scores: scores(5), Match: &Match{New: true}},
		}},
		{"new before match", []UploadTeam{
			{Name: "drak", Scores: scores(5), Match: &Match{New: true}},
			{Name: "Top 10", Scores: scores(5)},
			{Name: "Drak", Scores: scores(5), Match: &Match{TeamID: 1, Remember: true}},
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, problems := plan(t, known, tt.teams...)
			last := len(tt.teams)
			require.Equal(t, []Problem{{Row: last, Code: "duplicate_team", Name: tt.teams[last-1].Name}}, problems)
		})
	}
}

func TestPlanUnmatched(t *testing.T) {
	lines, problems := plan(t, []KnownTeam{darkHorse},
		UploadTeam{Name: "Nobody", Scores: scores(5)}, UploadTeam{Name: "Gone", Scores: scores(5), Match: &Match{TeamID: 9}})
	require.Equal(t, []Problem{{Row: 1, Code: "unmatched_name", Name: "Nobody"}, {Row: 2, Code: "unknown_team", Name: "Gone"}}, problems)
	require.Empty(t, lines[0].How+lines[1].How, "matched by nothing")
}

func TestPlanDuplicate(t *testing.T) {
	_, problems := plan(t, []KnownTeam{darkHorse},
		UploadTeam{Name: "Dark Horse", Scores: scores(5)},
		UploadTeam{Name: "Drak", Scores: scores(5), Match: &Match{TeamID: 1}})
	require.Equal(t, []Problem{{Row: 2, Code: "duplicate_team", Name: "Drak"}}, problems)
}

func TestPlanBadScore(t *testing.T) {
	tests := []struct {
		name   string
		scores map[string]float64
		round  int
	}{
		{"two decimals", map[string]float64{"1": 5, "2": 7.55}, 2},
		{"negative", map[string]float64{"3": -1}, 3},
		{"key", map[string]float64{"x": 5}, 0},
		{"zero key", map[string]float64{"0": 5}, 0},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, problems := plan(t, []KnownTeam{darkHorse}, UploadTeam{Name: "Dark Horse", Scores: tt.scores})
			require.Equal(t, []Problem{{Row: 1, Code: "bad_score", Round: tt.round}}, problems)
		})
	}
}

// TestPlanBounds keeps numbers from the API inside what the store and the
// standings key hold.
func TestPlanBounds(t *testing.T) {
	f := func(v Number) *Number { return &v }
	tests := []struct {
		name   string
		config *Config
		team   UploadTeam
		want   []Problem
		caps   []int64
	}{
		{"negative rounds", &Config{Rounds: -1}, UploadTeam{Name: "Dark Horse", Total: f(5)}, []Problem{{Code: "bad_config"}}, nil},
		{"too many rounds", &Config{Rounds: MaxRounds + 1}, UploadTeam{Name: "Dark Horse", Scores: scores(5)}, []Problem{{Code: "bad_config"}}, nil},
		{"bad rounds, good cap", &Config{Rounds: -1, RoundMaxPoints: map[string]Number{"1": 10}}, UploadTeam{Name: "Dark Horse", Scores: scores(5)}, []Problem{{Code: "bad_config"}}, nil},
		{"max rounds", &Config{Rounds: MaxRounds}, UploadTeam{Name: "Dark Horse", Scores: scores(5)}, nil, nil},
		{"most cap", &Config{MaxPoints: MaxPoints}, UploadTeam{Name: "Dark Horse", Scores: scores(5)}, nil, []int64{MaxPoints * 10}},
		{"huge cap", &Config{MaxPoints: MaxPoints + 1}, UploadTeam{Name: "Dark Horse", Scores: scores(5)}, []Problem{{Code: "bad_config"}}, nil},
		{"most questions", &Config{QuestionsPerRound: MaxPoints}, UploadTeam{Name: "Dark Horse", Scores: scores(5)}, nil, []int64{MaxPoints * 10}},
		{"huge questions", &Config{QuestionsPerRound: MaxPoints + 1}, UploadTeam{Name: "Dark Horse", Scores: scores(5)}, []Problem{{Code: "bad_config"}}, nil},
		{"huge round cap", &Config{RoundMaxPoints: map[string]Number{"1": MaxPoints + 1}}, UploadTeam{Name: "Dark Horse", Scores: scores(5)}, []Problem{{Code: "bad_config"}}, nil},
		{"negative cap is unset", &Config{MaxPoints: -5, RoundMaxPoints: map[string]Number{"1": -1}}, UploadTeam{Name: "Dark Horse", Scores: scores(5)}, nil, []int64{100}},
		{"far round", nil, UploadTeam{Name: "Dark Horse", Scores: map[string]float64{"5000000": 1}}, []Problem{{Row: 1, Code: "bad_score", Round: 5000000}}, []int64{}},
		{"huge score", nil, UploadTeam{Name: "Dark Horse", Scores: map[string]float64{"1": 1e300}}, []Problem{{Row: 1, Code: "bad_score", Round: 1}}, nil},
		{"score over max", nil, UploadTeam{Name: "Dark Horse", Scores: map[string]float64{"1": MaxPoints + 0.1}}, []Problem{{Row: 1, Code: "bad_score", Round: 1}}, nil},
		{"score at max", nil, UploadTeam{Name: "Dark Horse", Scores: map[string]float64{"1": MaxPoints}}, nil, nil},
		{"huge total", nil, UploadTeam{Name: "Dark Horse", Total: f(1e300)}, []Problem{{Row: 1, Code: "bad_score"}}, nil},
		{"total over every round", nil, UploadTeam{Name: "Dark Horse", Total: f(MaxPoints*MaxRounds + 1)}, []Problem{{Row: 1, Code: "bad_score"}}, nil},
		{"total at every round", nil, UploadTeam{Name: "Dark Horse", Total: f(MaxPoints * MaxRounds)}, nil, nil},
		{"total over its rounds", &Config{Rounds: 2}, UploadTeam{Name: "Dark Horse", Total: f(2*MaxPoints + 1)}, []Problem{{Row: 1, Code: "bad_score"}}, nil},
		{"decimal cap", &Config{MaxPoints: 10.5}, UploadTeam{Name: "Dark Horse", Scores: scores(10.5)}, nil, []int64{105}},
		{"decimal round cap", &Config{RoundMaxPoints: map[string]Number{"1": 7.5}}, UploadTeam{Name: "Dark Horse", Scores: scores(5)}, nil, []int64{75}},
		{"cap finer than a tenth", &Config{MaxPoints: 10.55}, UploadTeam{Name: "Dark Horse", Scores: scores(5)}, []Problem{{Code: "bad_config"}}, nil},
		{"padded cap key", &Config{RoundMaxPoints: map[string]Number{"03": 12}}, UploadTeam{Name: "Dark Horse", Scores: scores(5)}, []Problem{{Code: "bad_config"}}, nil},
		{"far cap key", &Config{RoundMaxPoints: map[string]Number{"31": 12}}, UploadTeam{Name: "Dark Horse", Scores: scores(5)}, []Problem{{Code: "bad_config"}}, nil},
		{"cap past the rounds", &Config{Rounds: 8, RoundMaxPoints: map[string]Number{"9": 10}}, UploadTeam{Name: "Dark Horse", Scores: scores(5)}, []Problem{{Code: "bad_config", Round: 9}}, nil},
		{"first of the caps past the rounds", &Config{RoundMaxPoints: map[string]Number{"2": 10, "3": 10, "4": 10, "5": 10, "6": 10, "7": 10, "8": 10, "9": 10}}, UploadTeam{Name: "Dark Horse", Scores: scores(5)}, []Problem{{Code: "bad_config", Round: 2}}, nil},
		{"cap on the last round there can be", &Config{RoundMaxPoints: map[string]Number{"30": 10}}, UploadTeam{Name: "Dark Horse", Scores: scores(5)}, []Problem{{Code: "bad_config", Round: MaxRounds}}, nil},
		{"cap past the scored rounds", &Config{RoundMaxPoints: map[string]Number{"2": 10}}, UploadTeam{Name: "Dark Horse", Scores: scores(5)}, []Problem{{Code: "bad_config", Round: 2}}, nil},
		{"unset cap past the rounds", &Config{Rounds: 1, RoundMaxPoints: map[string]Number{"2": 0}}, UploadTeam{Name: "Dark Horse", Scores: scores(5)}, nil, []int64{100}},
		{"almost one decimal", nil, UploadTeam{Name: "Dark Horse", Scores: scores(7.60000001)}, []Problem{{Row: 1, Code: "bad_score", Round: 1}}, nil},
		{"tenths in binary", nil, UploadTeam{Name: "Dark Horse", Scores: scores(7.6, 0.1+0.2)}, nil, nil},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, caps, problems := Plan(Upload{Config: tt.config, Teams: []UploadTeam{tt.team}}, []KnownTeam{darkHorse}, nil)
			require.Equal(t, tt.want, problems)
			if tt.caps != nil {
				require.Equal(t, tt.caps, caps)
			}
		})
	}
}

func TestPlanQuizQueens(t *testing.T) {
	lines, problems := plan(t, []KnownTeam{darkHorse},
		UploadTeam{Name: "Dark Horse", Scores: scores(7, 9, 4, 6, 4, 7.6, 8.5, 8.5)})
	require.Empty(t, problems)
	require.Equal(t, int64(546), lines[0].Tenths)
	require.InDelta(t, 54.6, lines[0].Total, 1e-9)
	require.Len(t, lines[0].Rounds, 8)
	require.Equal(t, int64(76), *lines[0].Rounds[5])
}

func TestPlanUnrecordedRound(t *testing.T) {
	lines, problems := plan(t, []KnownTeam{darkHorse, {ID: 2, Name: "B", Keys: []string{"b"}}},
		UploadTeam{Name: "Dark Horse", Scores: map[string]float64{"1": 5, "3": 0}},
		UploadTeam{Name: "B", Scores: map[string]float64{"4": 1}})
	require.Empty(t, problems)
	r := lines[0].Rounds
	require.Len(t, r, 4)
	require.Equal(t, int64(50), *r[0])
	require.Nil(t, r[1])
	require.Equal(t, int64(0), *r[2])
	require.Nil(t, r[3])
}

func TestPlanTotalsOnly(t *testing.T) {
	total := Number(54.5)
	lines, problems := plan(t, []KnownTeam{darkHorse}, UploadTeam{Name: "Dark Horse", Total: &total})
	require.Empty(t, problems)
	require.Nil(t, lines[0].Rounds)
	require.Equal(t, int64(545), lines[0].Tenths)

	_, problems = plan(t, []KnownTeam{darkHorse}, UploadTeam{Name: "Dark Horse", Total: &total, Scores: scores(5)})
	require.Equal(t, []Problem{{Row: 1, Code: "total_with_scores"}}, problems)

	_, problems = plan(t, []KnownTeam{darkHorse}, UploadTeam{Name: "Dark Horse"})
	require.Equal(t, []Problem{{Row: 1, Code: "no_scores"}}, problems)
}

func TestPlanPerfect(t *testing.T) {
	lines, problems := plan(t, []KnownTeam{darkHorse},
		UploadTeam{Name: "Dark Horse", Scores: scores(5, 5, 10, 5, 5, 5, 5, 11)})
	require.Empty(t, problems)
	require.Equal(t, []int{3, 8}, lines[0].Perfect)
}

func TestPlanCaps(t *testing.T) {
	up := Upload{Teams: []UploadTeam{{Name: "Dark Horse", Scores: scores(5, 5)}}}
	_, caps, _ := Plan(up, []KnownTeam{darkHorse}, nil)
	require.Equal(t, []int64{100, 100}, caps)

	_, caps, _ = Plan(up, []KnownTeam{darkHorse}, []int64{120, 120, 120})
	require.Equal(t, []int64{120, 120, 120}, caps)

	// A round more than is stored gets the usual maximum.
	_, caps, _ = Plan(up, []KnownTeam{darkHorse}, []int64{120})
	require.Equal(t, []int64{120, 100}, caps)

	up.Config = &Config{Rounds: 3, MaxPoints: 15}
	for _, stored := range [][]int64{{120}, {120, 120, 120, 120}} {
		_, caps, _ = Plan(up, []KnownTeam{darkHorse}, stored)
		require.Equal(t, []int64{150, 150, 150}, caps, "the config's rounds, more or fewer")
	}

	up.Config.Rounds = 1
	lines, caps, problems := Plan(up, []KnownTeam{darkHorse}, []int64{120, 120, 120})
	require.Empty(t, problems)
	require.Equal(t, []int64{150, 150}, caps, "a later round that was scored counts")
	require.Equal(t, int64(100), lines[0].Tenths)
}

func TestPlanPlayers(t *testing.T) {
	tests := []struct {
		players Players
		big     bool
		bad     bool
	}{
		{"6", false, false},
		{"7", true, false},
		{"4", false, false},
		{"", false, false},
		{"four", false, true},
		{"0", false, true},
		{"1", false, false},
		{"4.5", false, true},
		{"100", true, false},
		{"101", false, true},
	}
	for _, tt := range tests {
		t.Run(string(tt.players), func(t *testing.T) {
			lines, problems := plan(t, []KnownTeam{darkHorse}, UploadTeam{Name: "Dark Horse", Players: tt.players, Scores: scores(5)})
			require.Equal(t, tt.big, lines[0].Big)
			if tt.bad {
				require.Equal(t, []Problem{{Row: 1, Code: "bad_players"}}, problems)
			} else {
				require.Empty(t, problems)
			}
		})
	}
}

func TestPlanEmpty(t *testing.T) {
	_, problems := plan(t, nil)
	require.Equal(t, []Problem{{Code: "no_teams"}}, problems)

	_, problems = plan(t, nil, UploadTeam{Name: "  ", Scores: scores(5)})
	require.Equal(t, []Problem{{Row: 1, Code: "empty_name", Name: "  "}}, problems)
}

// qlimaster writes "" for an unknown headcount; a bad one is Plan's to report.
func TestUploadPlayersJSON(t *testing.T) {
	for in, want := range map[string]Players{
		`{"players":"4"}`: "4", `{"players":4}`: "4", `{"players":4.0}`: "4", `{"players":4.5}`: "4.5", `{"players":""}`: "", `{"players":null}`: "", `{"players":"four"}`: "four",
	} {
		var team UploadTeam
		require.NoError(t, json.Unmarshal([]byte(in), &team), in)
		require.Equal(t, want, team.Players, in)
	}
}

func ptr[T any](v T) *T { return &v }

// Combining marks in either order are one name, although folding turns the
// iota subscript into a letter.
func TestKeyCombiningOrder(t *testing.T) {
	require.Equal(t, Key("ᾴ"), Key("ᾴ"))
}

// A blank spreadsheet cell sent as null is unrecorded, not a zero.
func TestPlanNullScores(t *testing.T) {
	var u Upload
	require.NoError(t, json.Unmarshal([]byte(`{"teams":[
		{"name":"Dark Horse","scores":{"1":9,"2":null,"3":4}},
		{"name":"B","scores":{"1":null,"30":null}}]}`), &u))

	lines, _, problems := Plan(u, []KnownTeam{darkHorse, {ID: 2, Name: "B", Keys: []string{"b"}}}, nil)
	require.Equal(t, []Problem{{Row: 2, Code: "no_scores"}}, problems)
	require.Len(t, lines[0].Rounds, 3)
	require.Nil(t, lines[0].Rounds[1])
	require.Equal(t, []*float64{ptr(9.0), nil, ptr(4.0)}, lines[0].Points)
}

func TestPlanBadName(t *testing.T) {
	for _, name := range []string{strings.Repeat("x", MaxName+1), "bell\a", "a\u202eb", "\xff"} {
		_, problems := plan(t, nil, UploadTeam{Name: name, Scores: scores(5), Match: &Match{New: true}})
		require.Equal(t, []Problem{{Row: 1, Code: "bad_name", Name: name}}, problems, name)
	}

	_, problems := plan(t, nil, UploadTeam{Name: strings.Repeat("é", MaxName), Scores: scores(5), Match: &Match{New: true}})
	require.Empty(t, problems)
}

func TestPlanTooManyTeams(t *testing.T) {
	teams := make([]UploadTeam, MaxTeams+1)
	_, problems := plan(t, nil, teams...)
	require.Equal(t, []Problem{{Code: "too_many_teams"}}, problems)

	_, problems = plan(t, nil, teams[1:]...)
	require.Len(t, problems, 2*MaxTeams, "as many as allowed are read: each lacks a name and scores")
}

// Two rows may carry one label when each picks its own team; only a key
// that is claimed, as a new name or an alias, must be unique.
func TestPlanSharedLabel(t *testing.T) {
	known := []KnownTeam{darkHorse, {ID: 2, Name: "B", Keys: []string{"b"}}}
	_, problems := plan(t, known,
		UploadTeam{Name: "The Team", Scores: scores(5), Match: &Match{TeamID: 1}},
		UploadTeam{Name: "the team", Scores: scores(5), Match: &Match{TeamID: 2}})
	require.Empty(t, problems)

	_, problems = plan(t, known,
		UploadTeam{Name: "The Team", Scores: scores(5), Match: &Match{TeamID: 1, Remember: true}},
		UploadTeam{Name: "the team", Scores: scores(5), Match: &Match{TeamID: 2, Remember: true}})
	require.Equal(t, []Problem{{Row: 2, Code: "duplicate_team", Name: "the team"}}, problems)
}

// Without a config the stored caps say how many rounds the night had: they
// bound a total and set every row's width.
func TestPlanStoredRounds(t *testing.T) {
	f := func(v Number) *Number { return &v }
	known := []KnownTeam{darkHorse, {ID: 2, Name: "B", Keys: []string{"b"}}}
	eight := []int64{100, 100, 100, 100, 100, 100, 100, 100}

	lines, caps, problems := Plan(Upload{Teams: []UploadTeam{
		{Name: "Dark Horse", Scores: scores(5)},
		{Name: "B", Total: f(1500)},
	}}, known, eight)
	require.Empty(t, problems)
	require.Equal(t, eight, caps)
	require.Len(t, lines[0].Rounds, 8, "unrecorded trailing rounds stay")

	_, _, problems = Plan(Upload{Teams: []UploadTeam{{Name: "B", Total: f(2*MaxPoints + 1)}}}, known, []int64{100, 100})
	require.Equal(t, []Problem{{Row: 1, Code: "bad_score"}}, problems)
}

// A config that only sets caps, as a spreadsheet's, keeps the stored round
// count.
func TestPlanConfigWithoutRounds(t *testing.T) {
	f := func(v Number) *Number { return &v }
	known := []KnownTeam{darkHorse, {ID: 2, Name: "B", Keys: []string{"b"}}}
	eight := []int64{100, 100, 100, 100, 100, 100, 100, 100}

	_, caps, problems := Plan(Upload{Config: &Config{MaxPoints: 12}, Teams: []UploadTeam{
		{Name: "Dark Horse", Scores: scores(5)},
		{Name: "B", Total: f(1500)},
	}}, known, eight)
	require.Empty(t, problems)
	require.Equal(t, []int64{120, 120, 120, 120, 120, 120, 120, 120}, caps)
}

// A value of the wrong type is refused with its row, not as a bare decode
// error.
func TestPlanWrongTypes(t *testing.T) {
	var u Upload
	require.NoError(t, json.Unmarshal([]byte(`{"teams":[
		{"name":"Dark Horse","scores":{"1":5}},
		{"name":"B","scores":{"1":5,"2":"9"}},
		{"name":"C","scores":[5]},
		{"name":"D","scores":{"1":5},"players":true}]}`), &u))

	known := []KnownTeam{darkHorse, {ID: 2, Name: "B", Keys: []string{"b"}}, {ID: 3, Name: "C", Keys: []string{"c"}}, {ID: 4, Name: "D", Keys: []string{"d"}}}
	_, _, problems := Plan(u, known, nil)
	require.Equal(t, []Problem{
		{Row: 2, Code: "bad_score", Round: 2},
		{Row: 3, Code: "bad_score"},
		{Row: 4, Code: "bad_players"},
	}, problems)
}

func TestPlanNullBadKey(t *testing.T) {
	for _, k := range []string{"03", "31", "x"} {
		var u Upload
		require.NoError(t, json.Unmarshal([]byte(`{"teams":[{"name":"A","match":{"new":true},"scores":{"1":7,"`+k+`":null}}]}`), &u))
		_, _, problems := Plan(u, nil, nil)
		require.NotEmpty(t, problems, k)
		require.Equal(t, "bad_score", problems[0].Code, k)
	}
}

func TestPlanTinyCap(t *testing.T) {
	_, _, problems := Plan(Upload{Config: &Config{MaxPoints: 1e-12}, Teams: []UploadTeam{{Name: "A", Match: &Match{New: true}, Scores: Scores{"1": 0}}}}, nil, nil)
	require.Equal(t, []Problem{{Code: "bad_config"}}, problems)
}

func TestSpaced(t *testing.T) {
	l, _, problems := Plan(Upload{Teams: []UploadTeam{{Name: "geen idee", Match: &Match{New: true, Name: " Geen   Idee "}, Scores: Scores{"1": 1}}}}, nil, nil)
	require.Empty(t, problems)
	require.Equal(t, "Geen Idee", l[0].Team)
}

func TestPlanNumberOutOfRange(t *testing.T) {
	var u Upload
	require.NoError(t, json.Unmarshal([]byte(`{"teams":[{"name":"A","match":{"new":true},"players":1e999,"scores":{"1":1e999}}]}`), &u))
	_, _, problems := Plan(u, nil, nil)
	require.Equal(t, []Problem{{Row: 1, Code: "bad_players"}, {Row: 1, Code: "bad_score", Round: 1}}, problems)
}

// The decoder turns broken bytes into U+FFFD; a team must not be called so.
func TestPlanBrokenBytes(t *testing.T) {
	var u Upload
	require.NoError(t, json.Unmarshal([]byte("{\"teams\":[{\"name\":\"caf\xe9\",\"match\":{\"new\":true},\"scores\":{\"1\":2}}]}"), &u))
	_, _, problems := Plan(u, nil, nil)
	require.Equal(t, "bad_name", problems[0].Code)
}

func TestTenths(t *testing.T) {
	for _, f := range []float64{1e-323, 1e-12, 7.60000000000001, 999.900000000001, 999.999999999999, 7.55, -1, 1000.1, math.NaN(), math.Inf(1)} {
		_, ok := Tenths(f, MaxPoints)
		require.False(t, ok, f)
	}

	for tenths := range int64(MaxPoints*10 + 1) {
		got, ok := Tenths(float64(tenths)/10, MaxPoints)
		require.True(t, ok, tenths)
		require.Equal(t, tenths, got)
	}
}

func TestTotalTenths(t *testing.T) {
	for _, f := range []float64{1e-323, 1e-12, 75.60000000001, 999.9000000005, 7.55, -1, 1000.1, math.NaN()} {
		_, ok := totalTenths(f, MaxPoints)
		require.False(t, ok, f)
	}

	sum := 0.0
	for range 30 {
		sum += 7.6
	}

	require.NotEqual(t, 228.0, sum)

	got, ok := totalTenths(sum, MaxPoints)
	require.True(t, ok, "a sum's rounding is no extra decimal")
	require.Equal(t, int64(2280), got)
}

func TestPlanAcceptsNumbers(t *testing.T) {
	var u Upload
	require.NoError(t, json.Unmarshal([]byte(`{"config":{"max_points":15,"round_max_points":{"1":null}},
		"teams":[{"name":"A","match":{"new":true},"scores":{"1":15}},{"name":"B","match":{"new":true},"total":54.50000000000001}]}`), &u))

	lines, caps, problems := Plan(u, nil, nil)
	require.Empty(t, problems)
	require.Equal(t, []int64{150}, caps, "null is unset")
	require.Equal(t, int64(545), lines[1].Tenths, "a sum's rounding")
}

func TestPlanNumbersOutOfRange(t *testing.T) {
	for body, code := range map[string]string{
		`{"teams":[{"name":"A","match":{"new":true},"total":1e309}]}`:                                       "bad_score",
		`{"teams":[{"name":"A","match":{"new":true},"total":"9"}]}`:                                         "bad_score",
		`{"config":{"max_points":1e309},"teams":[{"name":"A","match":{"new":true},"total":9}]}`:             "bad_config",
		`{"config":{"round_max_points":{"1":1e309}},"teams":[{"name":"A","match":{"new":true},"total":9}]}`: "bad_config",
		`{"config":{"max_points":10.00000000000001},"teams":[{"name":"A","match":{"new":true},"total":9}]}`: "bad_config",
	} {
		var u Upload
		require.NoError(t, json.Unmarshal([]byte(body), &u))

		_, _, problems := Plan(u, nil, nil)
		require.Len(t, problems, 1, body)
		require.Equal(t, code, problems[0].Code, body)
	}
}

func TestNameOK(t *testing.T) {
	for _, name := range []string{"\u200b", " \u200d ", "\u0301", "\u2800", "\u3164", "\uffa0", "a\x07", "a\u202eb", "a\ufffd", strings.Repeat("x", MaxName+1)} {
		require.False(t, NameOK(name), "%q", name)
	}

	for _, name := range []string{"A", "?!", "42", "👨\u200d👩\u200d👧", "क\u094dष"} {
		require.True(t, NameOK(name), "%q", name)
	}
}

func TestParsePoints(t *testing.T) {
	for typed, want := range map[string]float64{"7": 7, "7.5": 7.5, "7,50": 7.5, "1000": 1000, "7.0": 7} {
		got, ok := ParsePoints(typed)
		require.True(t, ok, typed)
		require.InDelta(t, want, got, 0, typed)

		_, ok = ParsePoints(" " + typed + "\t")
		require.True(t, ok, "%s with spaces around it", typed)
	}

	for _, typed := range []string{"", "1,000", "7.55", "7.", ".5", "-1", "1e1", "x"} {
		_, ok := ParsePoints(typed)
		require.False(t, ok, typed)
	}
}
