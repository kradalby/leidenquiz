package admin

import (
	"database/sql"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/kradalby/leidenquiz/db/dbtest"
)

func TestScoreReviewAndSave(t *testing.T) {
	f := newAdmin(t)
	date := "2025-09-17"
	base := "/admin/nights/" + date
	path := base + "/scores"

	w := f.get(t, path)
	require.Equal(t, http.StatusOK, w.Code)
	_, err := f.db.GetNight(t.Context(), date)
	require.ErrorIs(t, err, sql.ErrNoRows)
	require.Zero(t, f.changed)

	require.Equal(t, http.StatusSeeOther, f.post(t, base+"/info", "info", musicForm("Pop Hits", "")).Code)
	n := f.night(t, date)

	v := url.Values{
		"version": {n.Version}, "rows": {"2"}, "name0": {" Quiz Queens "}, "team0": {"new"}, "total0": {"54.6"},
		"name1": {"Dark Listos"}, "team1": {"new"}, "players1": {"8"},
	}
	for i, score := range []string{"7", "9", "4", "6", "4", "7.6", "8.5", "8.5"} {
		v.Set("round0-"+strconv.Itoa(i+1), score)
	}
	for i, score := range []string{"0", "7", "7", "8", "7", "7", "7", "11.5"} {
		v.Set("round1-"+strconv.Itoa(i+1), score)
	}

	v.Del("round1-1")
	require.Equal(t, http.StatusOK, f.post(t, path, "scores", v).Code, "missing round scores stay blank")
	v.Set("round1-1", "0")

	v.Set("cap8", "11")
	w = f.post(t, path, "scores", v)
	require.Equal(t, http.StatusOK, w.Code, "scores can exceed the round maximum")
	v.Set("cap8", "12")

	w = f.post(t, path, "scores", v)
	require.Equal(t, http.StatusOK, w.Code)
	require.Contains(t, w.Body.String(), "Quiz Queens · New team")
	require.Contains(t, w.Body.String(), "Reviewed total 54.6")
	review := regexp.MustCompile(`name="review"[^>]*value="([a-f0-9]{64})"`).FindStringSubmatch(w.Body.String())
	require.Len(t, review, 2)
	require.Equal(t, 1, f.changed, "reads and reviews have no side effects")
	count, err := f.db.CountResults(t.Context(), date)
	require.NoError(t, err)
	require.Zero(t, count)

	v.Set("action", "save")
	v.Set("review", review[1])
	v.Set("players0", "4")
	require.Equal(t, http.StatusConflict, f.post(t, path, "scores", v).Code, "changed draft needs review")
	v.Del("players0")
	require.Equal(t, http.StatusSeeOther, f.post(t, path, "scores", v).Code)
	require.Equal(t, 2, f.changed)
	require.Equal(t, http.StatusConflict, f.post(t, path, "scores", v).Code, "a saved review cannot be replayed")
	require.Equal(t, 2, f.changed)

	rows, err := f.db.ListNightResults(t.Context(), date)
	require.NoError(t, err)
	require.Len(t, rows, 2)
	require.Equal(t, " Quiz Queens ", rows[0].RawName)
	require.EqualValues(t, 546, rows[0].ScoreTenths)
	require.False(t, rows[0].Players.Valid)
	require.JSONEq(t, "[70,90,40,60,40,76,85,85]", rows[0].Rounds.String)
	require.Equal(t, "Dark Listos", rows[1].RawName)
	require.EqualValues(t, 8, rows[1].Players.Int64)
	require.EqualValues(t, 1, rows[1].BigTeam)
	require.JSONEq(t, "[0,70,70,80,70,70,70,115]", rows[1].Rounds.String)
	n = f.night(t, date)
	require.Zero(t, n.Released)
	require.Equal(t, "Pop Hits", n.MusicTheme.String)
	tracks, err := f.db.ListTracks(t.Context(), date)
	require.NoError(t, err)
	require.Len(t, tracks, 10)

	v.Set("action", "review")
	v.Set("version", n.Version)
	v.Del("cap8")
	v.Set("team0", "")
	v.Set("team1", "")
	v.Set("round1-8", "12.5")
	w = f.post(t, path, "scores", v)
	require.Equal(t, http.StatusOK, w.Code)
	require.Contains(t, w.Body.String(), "Reviewed total 55.5")
}

func TestScoreTeamChoices(t *testing.T) {
	f := newAdmin(t)
	date := "2026-07-21"
	path := "/admin/nights/" + date + "/scores"
	dbtest.Team(t, f.db, "Top 9 or nothing")
	top10 := dbtest.Team(t, f.db, "Top 10 or nothing")
	dbtest.Team(t, f.db, "Café Crew")

	v := url.Values{
		"rows": {"2"}, "mode0": {"1"}, "mode1": {"1"},
		"name0": {"Top 9 or nothing"}, "total0": {"61"},
		"name1": {"Top 10 or nothing"}, "total1": {"62"},
	}
	w := f.post(t, path, "scores", v)
	require.Equal(t, http.StatusOK, w.Code)
	require.Contains(t, w.Body.String(), "Top 9 or nothing · Exact name")
	require.Contains(t, w.Body.String(), "Top 10 or nothing · Exact name")

	v.Set("team0", strconv.FormatInt(top10, 10))
	w = f.post(t, path, "scores", v)
	require.Equal(t, http.StatusUnprocessableEntity, w.Code)
	require.Contains(t, w.Body.String(), "Row 1 matches the same canonical team")
	require.Contains(t, w.Body.String(), "Row 2 matches the same canonical team")

	v.Set("name1", "  Cafe\u0301 CREW  ")
	w = f.post(t, path, "scores", v)
	require.Equal(t, http.StatusOK, w.Code)
	require.Contains(t, w.Body.String(), "Top 10 or nothing · Selected team")
	require.Contains(t, w.Body.String(), "Café Crew · Exact name")

	v.Set("alias0", "1")
	w = f.post(t, path, "scores", v)
	require.Equal(t, http.StatusUnprocessableEntity, w.Code)
	require.Contains(t, w.Body.String(), "This spelling belongs to Top 9 or nothing")

	v.Set("name0", "Top Ten")
	w = f.post(t, path, "scores", v)
	require.Equal(t, http.StatusOK, w.Code)
	review := regexp.MustCompile(`name="review"[^>]*value="([a-f0-9]{64})"`).FindStringSubmatch(w.Body.String())
	require.Len(t, review, 2)
	v.Set("review", review[1])
	v.Set("action", "save")
	require.Equal(t, http.StatusSeeOther, f.post(t, path, "scores", v).Code)
	rows, err := f.db.ListNightResults(t.Context(), date)
	require.NoError(t, err)
	require.Equal(t, top10, rows[0].TeamID)
	require.Equal(t, "Top Ten", rows[0].RawName)
	require.False(t, rows[0].Rounds.Valid)

	v.Set("rows", "1")
	v.Del("team0")
	v.Del("alias0")
	v.Set("action", "review")
	w = f.post(t, "/admin/nights/2026-06-09/scores", "scores", v)
	require.Equal(t, http.StatusOK, w.Code)
	require.Contains(t, w.Body.String(), "Top 10 or nothing · Confirmed alias")
}
