package server

import (
	"cmp"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/kradalby/leidenquiz/db"
	"github.com/kradalby/leidenquiz/db/dbsqlc"
	"github.com/kradalby/leidenquiz/quiz"
	"github.com/kradalby/leidenquiz/ui"
)

// Every read for one page runs on q, one snapshot (db.Read).

func isNoRows(err error) bool { return errors.Is(err, sql.ErrNoRows) }

func defaults(st dbsqlc.Setting) quiz.Defaults {
	return quiz.Defaults{Weekday: time.Weekday(st.Weekday), Start: st.StartTime, Room: st.DefaultRoom}
}

func venue(st dbsqlc.Setting) ui.Venue {
	return ui.Venue{Name: st.VenueName, Address: st.VenueAddress, MapURL: st.MapUrl, BookingURL: st.BookingUrl}
}

func str(n sql.NullString) *string {
	if !n.Valid {
		return nil
	}

	return &n.String
}

// lookahead is how many weekly nights the next quiz is searched for, past
// cancellations; overrides are loaded for exactly that span.
const lookahead = 5 * 53

// overrides reads the stored nights from today on, and the first date the
// next quiz can be on: once tonight's is published, it is the last one.
func overrides(ctx context.Context, q *dbsqlc.Queries, today string) (out map[string]quiz.Override, from string, err error) {
	day, err := time.Parse(time.DateOnly, today)
	if err != nil {
		return nil, "", err
	}

	rows, err := q.ListNightsBetween(ctx, dbsqlc.ListNightsBetweenParams{
		FromDate: today,
		ToDate:   day.AddDate(0, 0, 7*lookahead+7).Format(time.DateOnly),
	})
	if err != nil {
		return nil, "", fmt.Errorf("nights: %w", err)
	}

	from = today
	out = make(map[string]quiz.Override, len(rows))
	for _, n := range rows {
		out[n.Date] = quiz.Override{Start: str(n.StartTime), Room: str(n.Room), Note: str(n.Note), Cancelled: n.Cancelled != 0}

		if n.Date == today && n.Released != 0 && n.Cancelled == 0 {
			from = day.AddDate(0, 0, 1).Format(time.DateOnly)
		}
	}

	return out, from, nil
}

// seasons is the newest year with public results, or this year on an empty
// install, and every year a board can be asked for.
func seasons(ctx context.Context, q *dbsqlc.Queries, today string) (int, []int, error) {
	ys, err := q.ListResultYears(ctx)
	if err != nil {
		return 0, nil, fmt.Errorf("years: %w", err)
	}

	if len(ys) == 0 {
		y := quiz.Season(today)

		return y, []int{y}, nil
	}

	years := make([]int, len(ys))
	for i, y := range ys {
		years[i] = int(y)
	}

	return years[0], years, nil
}

func yearRange(season int) (string, string) {
	return fmt.Sprintf("%04d-01-01", season), fmt.Sprintf("%04d-01-01", season+1)
}

func publicResults(ctx context.Context, q *dbsqlc.Queries, from, to string) ([]quiz.Night, error) {
	rows, err := q.ListReleasedResults(ctx, dbsqlc.ListReleasedResultsParams{FromDate: from, ToDate: to})
	if err != nil {
		return nil, fmt.Errorf("results: %w", err)
	}

	var nights []quiz.Night

	for _, r := range rows {
		if len(nights) == 0 || nights[len(nights)-1].Date != r.Date {
			nights = append(nights, quiz.Night{Date: r.Date, Tiebreak: r.TiebreakTeamID.Int64})
		}

		var rounds []*int64
		if r.Rounds.Valid {
			if err := json.Unmarshal([]byte(r.Rounds.String), &rounds); err != nil {
				return nil, fmt.Errorf("rounds of %s: %w", r.Date, err)
			}
		}

		n := &nights[len(nights)-1]
		n.Results = append(n.Results, quiz.Result{Date: r.Date, TeamID: r.TeamID, Team: r.TeamName, Tenths: r.Tenths, Big: r.BigTeam != 0, Rounds: rounds})
	}

	return nights, nil
}

func seasonNights(ctx context.Context, q *dbsqlc.Queries, season int) ([]quiz.Night, error) {
	from, to := yearRange(season)

	return publicResults(ctx, q, from, to)
}

// summaries are the season's nights with results, newest first.
func summaries(ctx context.Context, q *dbsqlc.Queries, season int, nights []quiz.Night) ([]ui.NightSummary, error) {
	from, to := yearRange(season)

	rows, err := q.ListReleasedNights(ctx, dbsqlc.ListReleasedNightsParams{FromDate: from, ToDate: to})
	if err != nil {
		return nil, fmt.Errorf("nights: %w", err)
	}

	byDate := make(map[string]quiz.Night, len(nights))
	for _, n := range nights {
		byDate[n.Date] = n
	}

	var out []ui.NightSummary

	for _, n := range rows {
		night, ok := byDate[n.Date]
		if !ok {
			continue
		}

		sum := ui.NightSummary{Date: n.Date, Quizmaster: n.Quizmaster.String, Teams: len(night.Results)}

		winners := quiz.Winners(night)

		var names []string

		for _, r := range night.Results {
			if slices.Contains(winners, r.TeamID) {
				names, sum.WinnerTenths = append(names, r.Team), r.Tenths
			}
		}

		slices.SortFunc(names, func(a, b string) int { return strings.Compare(strings.ToLower(a), strings.ToLower(b)) })
		sum.Winner = strings.Join(names, " & ")

		out = append(out, sum)
	}

	return out, nil
}

func musicRound(date string, quizmaster, theme, playlist sql.NullString, tracks []dbsqlc.MusicTrack) ui.MusicRound {
	r := ui.MusicRound{
		Date:       date,
		Quizmaster: quizmaster.String,
		Theme:      cmp.Or(theme.String, "No theme"),
		Playlist:   playlist.String,
	}
	for _, t := range tracks {
		r.Tracks = append(r.Tracks, ui.Track{Title: t.Title, Artist: t.Artist})
	}

	return r
}

// public is every public night with its complete music, newest first.
func public(ctx context.Context, q *dbsqlc.Queries) ([]dbsqlc.ListReleasedNightsRow, map[string][]dbsqlc.MusicTrack, error) {
	nights, err := q.ListReleasedNights(ctx, dbsqlc.ListReleasedNightsParams{FromDate: "0000-01-01", ToDate: "9999-12-31"})
	if err != nil {
		return nil, nil, fmt.Errorf("nights: %w", err)
	}

	tracks, err := q.ListAllTracks(ctx)
	if err != nil {
		return nil, nil, fmt.Errorf("tracks: %w", err)
	}

	byDate := map[string][]dbsqlc.MusicTrack{}
	for _, t := range tracks {
		byDate[t.Date] = append(byDate[t.Date], t)
	}

	for d, ts := range byDate {
		if !db.MusicComplete(ts) {
			delete(byDate, d)
		}
	}

	return nights, byDate, nil
}

// musicRounds are the complete rounds of public nights, newest first.
func musicRounds(ctx context.Context, q *dbsqlc.Queries) ([]ui.MusicRound, error) {
	nights, music, err := public(ctx, q)
	if err != nil {
		return nil, err
	}

	var out []ui.MusicRound

	for _, n := range nights {
		if ts, ok := music[n.Date]; ok {
			out = append(out, musicRound(n.Date, n.Quizmaster, n.MusicTheme, n.PlaylistUrl, ts))
		}
	}

	return out, nil
}

// publicRounds are the dates with a round page: the rule roundData follows.
func publicRounds(ctx context.Context, q *dbsqlc.Queries) ([]string, error) {
	nights, music, err := public(ctx, q)
	if err != nil {
		return nil, err
	}

	var out []string

	for _, n := range nights {
		if _, ok := music[n.Date]; n.Teams > 0 || ok {
			out = append(out, n.Date)
		}
	}

	return out, nil
}

// roundData is one public night; a night with neither scores nor a complete
// round has no page, as it has no place in the sitemap.
func roundData(ctx context.Context, q *dbsqlc.Queries, date string) (ui.Round, error) {
	n, err := q.GetNight(ctx, date)
	if isNoRows(err) || (err == nil && (n.Released == 0 || n.Cancelled != 0)) {
		return ui.Round{}, errNotFound
	}

	if err != nil {
		return ui.Round{}, fmt.Errorf("night: %w", err)
	}

	t, _ := time.Parse(time.DateOnly, date)

	nights, err := publicResults(ctx, q, date, t.AddDate(0, 0, 1).Format(time.DateOnly))
	if err != nil {
		return ui.Round{}, err
	}

	rd := ui.Round{
		Date: date, Quizmaster: n.Quizmaster.String,
		Venue: n.PlayedVenue.String, Room: n.PlayedRoom.String, Start: n.PlayedTime.String,
	}

	if len(nights) == 1 {
		night := nights[0]
		places := quiz.Places(night.Results)
		winners := quiz.Winners(night)

		var caps []int64
		if n.RoundCaps.Valid {
			if err := json.Unmarshal([]byte(n.RoundCaps.String), &caps); err != nil {
				return ui.Round{}, fmt.Errorf("round caps: %w", err)
			}
		}

		width := 0
		for _, r := range night.Results {
			width = max(width, len(r.Rounds))
		}

		// No stored cap is 10 points, as in quiz.Caps.
		for len(caps) < width {
			caps = append(caps, 100)
		}

		rd.Caps = caps[:width]

		for _, r := range night.Results {
			p := ui.Placed{
				Place: places[r.TeamID], Name: r.Team, Tenths: r.Tenths, Big: r.Big, Winner: slices.Contains(winners, r.TeamID),
				Rounds: r.Rounds, Perfect: map[int]bool{},
			}

			for i, v := range r.Rounds {
				p.Perfect[i] = v != nil && *v >= caps[i]
			}

			rd.Results = append(rd.Results, p)
		}

		// The tie-break winner leads the teams it tied with.
		first := func(p ui.Placed) int {
			if p.Winner {
				return 0
			}

			return 1
		}

		slices.SortFunc(rd.Results, func(a, b ui.Placed) int {
			return cmp.Or(cmp.Compare(a.Place, b.Place), cmp.Compare(first(a), first(b)), strings.Compare(strings.ToLower(a.Name), strings.ToLower(b.Name)))
		})
	}

	tracks, err := q.ListTracks(ctx, date)
	if err != nil {
		return ui.Round{}, fmt.Errorf("tracks: %w", err)
	}

	if db.MusicComplete(tracks) {
		m := musicRound(n.Date, n.Quizmaster, n.MusicTheme, n.PlaylistUrl, tracks)
		rd.Music = &m
	}

	if len(rd.Results) == 0 && rd.Music == nil {
		return ui.Round{}, errNotFound
	}

	return rd, nil
}
