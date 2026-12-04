package db

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/kradalby/leidenquiz/db/dbsqlc"
	"github.com/kradalby/leidenquiz/quiz"
)

const (
	ScoreRounds  = 8
	MaxScoreRows = 100
)

type ScoreDraft struct {
	Version     string
	Caps        [ScoreRounds]*string
	Rows        []ScoreInput
	Merge       bool
	Music       *ScoreMusic
	DeleteTeams []int64
}

type ScoreSong struct {
	Title  string `json:"title"`
	Artist string `json:"artist"`
}

type ScoreMusic struct {
	Theme       *string     `json:"theme,omitempty"`
	PlaylistURL *string     `json:"playlist_url,omitempty"`
	Songs       []ScoreSong `json:"songs"`
}

type ScoreInput struct {
	Name       string
	Team       string
	Remember   bool
	Players    string
	TotalsOnly bool
	Rounds     [ScoreRounds]string
	Total      string
}

type ScoreReview struct {
	Version string
	Teams   []dbsqlc.Team
	Rows    []ScoreRowReview
	Issues  []string
	Token   string

	caps [ScoreRounds]*int64
}

type ScoreRowReview struct {
	TeamID int64
	Team   string
	Match  string
	Total  string
	Issues []string

	result dbsqlc.InsertResultParams
	key    string
	alias  bool
	big    bool
}

type scoreState struct {
	night   dbsqlc.Night
	teams   []dbsqlc.Team
	byID    map[int64]dbsqlc.Team
	keys    map[string]int64
	aliases map[string]int64
}

func loadScoreState(ctx context.Context, q *dbsqlc.Queries, date string) (scoreState, error) {
	var s scoreState
	n, err := q.GetNight(ctx, date)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return s, err
	}
	s.night = n

	s.teams, err = q.ListTeams(ctx)
	if err != nil {
		return s, err
	}

	aliases, err := q.ListAliases(ctx)
	if err != nil {
		return s, err
	}
	s.byID = make(map[int64]dbsqlc.Team, len(s.teams))
	s.keys = make(map[string]int64, len(s.teams))
	s.aliases = make(map[string]int64, len(aliases))
	for _, team := range s.teams {
		s.byID[team.ID], s.keys[team.NameKey] = team, team.ID
	}
	for _, alias := range aliases {
		s.aliases[alias.Spelling] = alias.TeamID
	}

	return s, nil
}

func scoreString(tenths int64) string {
	s := strconv.FormatInt(tenths/10, 10)
	if tenths%10 != 0 {
		s += "." + strconv.FormatInt(tenths%10, 10)
	}

	return s
}

func scoreStrings(raw sql.NullString, out *[ScoreRounds]string) error {
	if !raw.Valid {
		return nil
	}

	var points []*int64
	if err := json.Unmarshal([]byte(raw.String), &points); err != nil {
		return err
	}
	if len(points) > len(out) {
		return fmt.Errorf("stored score has %d rounds, maximum %d", len(points), len(out))
	}
	for i, p := range points {
		if p != nil {
			out[i] = scoreString(*p)
		}
	}

	return nil
}

// ScoreEntry loads a complete draft without creating the night.
func (d *DB) ScoreEntry(ctx context.Context, date string) (ScoreDraft, ScoreReview, error) {
	var draft ScoreDraft
	var review ScoreReview
	err := d.Read(ctx, func(q *dbsqlc.Queries) error {
		s, err := loadScoreState(ctx, q, date)
		if err != nil {
			return err
		}
		draft.Version = s.night.Version
		tracks, err := q.ListTracks(ctx, date)
		if err != nil {
			return err
		}
		music := ScoreMusic{}
		if s.night.MusicTheme.Valid {
			music.Theme = &s.night.MusicTheme.String
		}
		if s.night.PlaylistUrl.Valid {
			music.PlaylistURL = &s.night.PlaylistUrl.String
		}
		for _, track := range tracks {
			music.Songs = append(music.Songs, ScoreSong{Title: track.Title, Artist: track.Artist})
		}
		if music.Theme != nil || music.PlaylistURL != nil || len(music.Songs) > 0 {
			draft.Music = &music
		}
		review.Version, review.Teams = draft.Version, s.teams
		review.Issues = s.issues(draft.Version)
		var caps [ScoreRounds]string
		if err := scoreStrings(s.night.RoundCaps, &caps); err != nil {
			return err
		}
		for i, limit := range caps {
			if limit != "" {
				draft.Caps[i] = &limit
			}
		}
		rows, err := q.ListNightResults(ctx, date)
		if err != nil {
			return err
		}
		for _, row := range rows {
			in := ScoreInput{
				Name: row.RawName, Team: strconv.FormatInt(row.TeamID, 10),
				Total: scoreString(row.ScoreTenths), TotalsOnly: !row.Rounds.Valid,
			}
			switch {
			case row.Players.Valid:
				in.Players = strconv.FormatInt(row.Players.Int64, 10)
			case row.BigTeam != 0:
				in.Players = "7+"
			}
			if err := scoreStrings(row.Rounds, &in.Rounds); err != nil {
				return err
			}
			draft.Rows = append(draft.Rows, in)
		}

		return nil
	})

	return draft, review, err
}

// ReviewScores checks a draft against a single snapshot.
func (d *DB) ReviewScores(ctx context.Context, date string, draft ScoreDraft) (ScoreReview, error) {
	var review ScoreReview
	err := d.Read(ctx, func(q *dbsqlc.Queries) error {
		s, err := loadScoreState(ctx, q, date)
		if err != nil {
			return err
		}

		review, err = s.review(ctx, q, date, draft)

		return err
	})

	return review, err
}

func (s scoreState) issues(version string) []string {
	var issues []string
	switch {
	case s.night.Version != version:
		issues = append(issues, "This night changed since you opened it. Reload saved scores before reviewing again.")
	case s.night.Cancelled != 0:
		issues = append(issues, "Restore this cancelled night before saving scores.")
	case s.night.Released != 0:
		issues = append(issues, "Unpublish this night before saving scores.")
	}

	return issues
}

func (s scoreState) review(ctx context.Context, q *dbsqlc.Queries, date string, draft ScoreDraft) (ScoreReview, error) {
	review := ScoreReview{Version: s.night.Version, Teams: s.teams, Issues: s.issues(draft.Version)}
	if len(draft.Rows) > MaxScoreRows {
		review.Issues = append(review.Issues, fmt.Sprintf("Enter up to %d teams.", MaxScoreRows))

		return review, nil
	}

	var storedCaps [ScoreRounds]string
	if err := scoreStrings(s.night.RoundCaps, &storedCaps); err != nil {
		return review, err
	}
	for i, input := range draft.Caps {
		limit := storedCaps[i]
		if input != nil {
			limit = *input
		}
		if strings.TrimSpace(limit) == "" {
			continue
		}
		p, ok := parsePoints(limit)
		if !ok {
			review.Issues = append(review.Issues, fmt.Sprintf("Round %d cap must be a non-negative score with up to one decimal place.", i+1))

			continue
		}
		review.caps[i] = &p
	}

	var entered int
	review.Rows = make([]ScoreRowReview, len(draft.Rows))
	byName := map[string]int{}
	byTeam := map[int64]int{}
	for i, in := range draft.Rows {
		if in == (ScoreInput{}) {
			continue
		}
		entered++
		row := &review.Rows[i]
		s.resolve(in, row)
		row.score(in, date, int64(i+1))
		if row.key != "" {
			if prev, exists := byName[row.key]; exists {
				review.duplicate(prev, i, "has the same source name")
			} else {
				byName[row.key] = i
			}
		}
		if row.TeamID != 0 {
			if prev, exists := byTeam[row.TeamID]; exists {
				review.duplicate(prev, i, "matches the same canonical team")
			} else {
				byTeam[row.TeamID] = i
			}
		}
	}
	if draft.Merge {
		saved, err := q.ListNightResults(ctx, date)
		if err != nil {
			return review, err
		}
		for _, savedRow := range saved {
			if i, ok := byName[teamKey(savedRow.RawName)]; ok &&
				review.Rows[i].TeamID != savedRow.TeamID && !slices.Contains(draft.DeleteTeams, savedRow.TeamID) {
				review.Rows[i].Issues = append(review.Rows[i].Issues, "This source name already has a result for "+savedRow.TeamName+" on this night.")
			}
		}
		for _, id := range draft.DeleteTeams {
			if _, submitted := byTeam[id]; submitted ||
				!slices.ContainsFunc(saved, func(row dbsqlc.ListNightResultsRow) bool { return row.TeamID == id }) {
				review.Issues = append(review.Issues, fmt.Sprintf("Team %d has no removable result on this night or is also being updated.", id))
			}
		}
	}
	if entered == 0 && draft.Music == nil && len(draft.DeleteTeams) == 0 {
		review.Issues = append(review.Issues, "Enter scores for at least one team.")
	}
	if len(review.Issues) > 0 || slices.ContainsFunc(review.Rows, func(row ScoreRowReview) bool { return len(row.Issues) > 0 }) {
		return review, nil
	}

	// Bind the reviewed inputs and choices; Save resolves them again under the write lock.
	payload, err := json.Marshal(struct {
		Date  string
		Draft ScoreDraft
		Rows  []ScoreRowReview
	}{date, draft, review.Rows})
	if err != nil {
		return review, err
	}
	review.Token = fmt.Sprintf("%x", sha256.Sum256(payload))

	return review, nil
}

func (r *ScoreReview) duplicate(first, second int, issue string) {
	r.Rows[first].Issues = append(r.Rows[first].Issues, fmt.Sprintf("Row %d %s.", second+1, issue))
	r.Rows[second].Issues = append(r.Rows[second].Issues, fmt.Sprintf("Row %d %s.", first+1, issue))
}

func (s scoreState) resolve(in ScoreInput, row *ScoreRowReview) {
	name := strings.TrimSpace(in.Name)
	if name == "" || !utf8.ValidString(in.Name) || strings.ContainsFunc(in.Name, unicode.IsControl) || utf8.RuneCountInString(in.Name) > 200 {
		row.Issues = append(row.Issues, "Enter a source team name of up to 200 characters without control characters.")

		return
	}
	key := teamKey(name)
	row.key = key
	matched, match := s.keys[key], "Exact name"
	if matched == 0 {
		matched, match = s.aliases[key], "Confirmed alias"
	}
	switch in.Team {
	case "":
		if matched == 0 {
			row.Issues = append(row.Issues, "Choose an existing team or explicitly create a new team.")

			return
		}
		row.TeamID, row.Match = matched, match
	case "new":
		if matched != 0 {
			row.Issues = append(row.Issues, "This spelling already matches "+s.byID[matched].Name+".")

			return
		}
		row.Team, row.Match = name, "New team"
	default:
		id, _ := strconv.ParseInt(in.Team, 10, 64)
		team, ok := s.byID[id]
		if !ok {
			row.Issues = append(row.Issues, "That team is unavailable. Choose again.")

			return
		}
		row.TeamID, row.Match = team.ID, "Selected team"
	}
	if row.TeamID != 0 {
		row.Team = s.byID[row.TeamID].Name
	}
	if in.Remember {
		switch {
		case row.TeamID == 0:
			row.Issues = append(row.Issues, "Choose an existing team to remember this spelling as an alias.")
		case matched != 0 && matched != row.TeamID:
			row.Issues = append(row.Issues, "This spelling belongs to "+s.byID[matched].Name+". You can link this row only.")
		case matched == 0:
			row.alias = true
			row.Match += " · save alias"
		}
	}
}

var pointDecimal = regexp.MustCompile(`^([0-9]{1,9})(?:[.,]([0-9]))?$`)

func parsePoints(s string) (int64, bool) {
	match := pointDecimal.FindStringSubmatch(strings.TrimSpace(s))
	if match == nil {
		return 0, false
	}
	whole, _ := strconv.ParseInt(match[1], 10, 64)
	part, _ := strconv.ParseInt(match[2], 10, 64)

	return whole*10 + part, true
}

func (r *ScoreRowReview) score(in ScoreInput, date string, order int64) {
	r.result = dbsqlc.InsertResultParams{Date: date, RawName: in.Name, EntryOrder: order}

	switch p := strings.TrimSpace(in.Players); p {
	case "":
	case "7+":
		r.big = true
	default:
		players, err := strconv.ParseInt(p, 10, 64)
		if err != nil || players <= 0 {
			r.Issues = append(r.Issues, "Players must be a positive whole number. Leave blank if unknown.")
		} else {
			r.result.Players = sql.NullInt64{Int64: players, Valid: true}
			r.big = players > quiz.MaxEligiblePlayers
		}
	}
	if r.big {
		r.result.BigTeam = 1
	}

	var sum int64
	var rounds [ScoreRounds]*int64
	var recorded int
	for i, field := range in.Rounds {
		if strings.TrimSpace(field) == "" {
			continue
		}
		if in.TotalsOnly {
			r.Issues = append(r.Issues, fmt.Sprintf("Clear round %d for a final-total-only entry.", i+1))
			continue
		}
		points, ok := parsePoints(field)
		if !ok {
			r.Issues = append(r.Issues, fmt.Sprintf("Round %d needs a non-negative score with up to one decimal place.", i+1))
			continue
		}
		rounds[i] = &points
		recorded++
		sum += points
	}

	total, validTotal := parsePoints(in.Total)
	switch {
	case in.TotalsOnly && !validTotal, strings.TrimSpace(in.Total) != "" && !validTotal:
		r.Issues = append(r.Issues, "Enter a non-negative final total with up to one decimal place.")
	case in.TotalsOnly:
		r.result.ScoreTenths, r.Total = total, scoreString(total)
	case recorded == 0:
		r.Issues = append(r.Issues, "Enter a round score or choose final total only.")
	default:
		r.result.ScoreTenths, r.Total = sum, scoreString(sum)
		if validTotal {
			if recorded == ScoreRounds && sum != total || total < sum {
				r.Issues = append(r.Issues, "Recorded total "+scoreString(total)+" conflicts with the round sum "+r.Total+".")
			}
			r.result.ScoreTenths, r.Total = total, scoreString(total)
		}

		raw, _ := json.Marshal(rounds)
		r.result.Rounds = sql.NullString{String: string(raw), Valid: true}
	}
}

// SaveScores replaces exactly one night's scores, provided the same review is still valid.
func (d *DB) SaveScores(ctx context.Context, date string, draft ScoreDraft, token string) (ScoreReview, error) {
	var review ScoreReview
	err := d.InTx(ctx, func(q *dbsqlc.Queries) error {
		s, err := loadScoreState(ctx, q, date)
		if err != nil {
			return err
		}
		review, err = s.review(ctx, q, date, draft)
		if err != nil || review.Token == "" {
			return err
		}
		if token != review.Token {
			review.Issues = append(review.Issues, "This draft or its team matches changed. Review the current scores and choices before saving.")

			return nil
		}

		return storeScores(ctx, q, s.night, date, review.caps, review.Rows, draft)
	})

	return review, err
}

func storeScores(ctx context.Context, q *dbsqlc.Queries, night dbsqlc.Night, date string, caps [ScoreRounds]*int64, rows []ScoreRowReview, draft ScoreDraft) error {
	version := rand.Text()
	if err := q.EnsureNight(ctx, dbsqlc.EnsureNightParams{Date: date, Version: version}); err != nil {
		return err
	}
	if !draft.Merge {
		if err := q.DeleteResults(ctx, date); err != nil {
			return err
		}
	}

	for _, id := range draft.DeleteTeams {
		if err := q.DeleteTeamResult(ctx, dbsqlc.DeleteTeamResultParams{Date: date, TeamID: id}); err != nil {
			return err
		}
	}

	for _, row := range rows {
		if row.key == "" {
			continue
		}
		id := row.TeamID
		if id == 0 {
			var err error
			id, err = q.CreateTeam(ctx, dbsqlc.CreateTeamParams{Name: row.Team, NameKey: row.key})
			if err != nil {
				return err
			}
		}
		if row.alias {
			if err := q.CreateAlias(ctx, dbsqlc.CreateAliasParams{Spelling: row.key, TeamID: id}); err != nil {
				return err
			}
		}
		row.result.TeamID = id
		if err := q.InsertResult(ctx, row.result); err != nil {
			return err
		}
	}

	if music := draft.Music; music != nil {
		info := dbsqlc.SetNightInfoParams{Date: date, Quizmaster: night.Quizmaster, MusicTheme: night.MusicTheme, PlaylistUrl: night.PlaylistUrl}
		if music.Theme != nil {
			info.MusicTheme = sql.NullString{String: *music.Theme, Valid: *music.Theme != ""}
		}
		if music.PlaylistURL != nil {
			info.PlaylistUrl = sql.NullString{String: *music.PlaylistURL, Valid: *music.PlaylistURL != ""}
		}
		if err := q.SetNightInfo(ctx, info); err != nil {
			return err
		}
		if music.Songs != nil {
			if err := q.DeleteTracks(ctx, date); err != nil {
				return err
			}
			for i, song := range music.Songs {
				if err := q.InsertTrack(ctx, dbsqlc.InsertTrackParams{Date: date, Pos: int64(i + 1), Title: song.Title, Artist: song.Artist}); err != nil {
					return err
				}
			}
		}
	}

	saved, err := q.ListNightResults(ctx, date)
	if err != nil {
		return err
	}
	results := make([]quiz.Result, 0, len(saved))
	for _, row := range saved {
		results = append(results, quiz.Result{TeamID: row.TeamID, Tenths: row.ScoreTenths, Big: row.BigTeam != 0})
	}

	tiebreak := night.TiebreakTeamID
	if leaders := quiz.Leaders(results); len(leaders) < 2 || !slices.Contains(leaders, tiebreak.Int64) {
		tiebreak = sql.NullInt64{}
	}

	var storedCaps sql.NullString
	for _, limit := range caps {
		if limit != nil {
			raw, _ := json.Marshal(caps)
			storedCaps = sql.NullString{String: string(raw), Valid: true}

			break
		}
	}

	return q.SetScoreReviewState(ctx, dbsqlc.SetScoreReviewStateParams{
		Version: version, Date: date, RoundCaps: storedCaps, TiebreakTeamID: tiebreak,
	})
}
