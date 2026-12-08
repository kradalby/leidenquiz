package admin

import (
	"bytes"
	"database/sql"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/kradalby/leidenquiz/db/dbsqlc"
	"github.com/kradalby/leidenquiz/db/dbtest"
)

type team = map[string]any

func newTeam(name string, points ...float64) team {
	return team{"name": name, "scores": scores(points...), "match": team{"new": true}}
}

func known(name string, points ...float64) team {
	return team{"name": name, "scores": scores(points...)}
}

func scores(points ...float64) map[string]float64 {
	m := map[string]float64{}
	for i, p := range points {
		m[string(rune('1'+i))] = p
	}

	return m
}

// put uploads body to a night and decodes the report.
func (f *fixture) put(t *testing.T, date, query string, body any) (*httptest.ResponseRecorder, Report) {
	t.Helper()

	b, err := json.Marshal(body)
	require.NoError(t, err)

	w := f.raw(t, http.MethodPut, "/admin/api/nights/"+date+"/results"+query, "application/json", bytes.NewReader(b))

	var rep Report
	if w.Code == http.StatusOK || w.Code == http.StatusUnprocessableEntity {
		_ = json.Unmarshal(w.Body.Bytes(), &rep)
	}

	return w, rep
}

func count(t *testing.T, f *fixture, date string) int64 {
	t.Helper()

	n, err := f.db.CountResults(t.Context(), date)
	require.NoError(t, err)

	return n
}

func TestAPIDocs(t *testing.T) {
	f := newAdmin(t)
	w := f.get(t, "/admin/api")
	require.Equal(t, http.StatusOK, w.Code)
	require.Equal(t, "text/markdown; charset=utf-8", w.Header().Get("Content-Type"))
	// Admin is on the tailnet listener only: its links name the host the
	// request reached, the public site only its own pages.
	require.Contains(t, w.Body.String(), "http://127.0.0.1:56670/admin/api/teams")
	require.NotContains(t, w.Body.String(), "https://quiz.example/admin")
	require.Contains(t, w.Body.String(), "https://quiz.example/rounds/{date}")
	require.Contains(t, w.Body.String(), "dry_run=1")
	require.NotContains(t, w.Body.String(), "{base}")
	require.NotContains(t, w.Body.String(), "{admin}")
}

func TestAPITeams(t *testing.T) {
	f := newAdmin(t)
	dbtest.Night(t, f.db, "2026-11-24", false, dbtest.Score{Team: "Dark Horse", Points: 60})
	id := dbtest.Team(t, f.db, "Dark Horse")
	require.NoError(t, f.db.InsertAlias(t.Context(), dbsqlc.InsertAliasParams{Spelling: "dh", TeamID: id}))

	w := f.get(t, "/admin/api/teams")
	require.Equal(t, http.StatusOK, w.Code)

	var got []apiTeam
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &got))
	require.Equal(t, []apiTeam{{ID: id, Name: "Dark Horse", Aliases: []string{"dh"}, Nights: 1, LastPlayed: "2026-11-24"}}, got)
}

func TestAPIUploadCreatesNight(t *testing.T) {
	f := newAdmin(t)
	body := team{"teams": []team{newTeam("Geen Idee", 9, 8), newTeam("KWV", 10, 9)}}

	w := f.get(t, "/admin/api/nights/2026-11-24")
	require.Equal(t, http.StatusNotFound, w.Code)
	require.JSONEq(t, `{"error":"no_night"}`, w.Body.String())

	w, rep := f.put(t, "2026-11-24", "?dry_run=1", body)
	require.Equal(t, http.StatusOK, w.Code, w.Body.String())
	require.False(t, rep.Saved)
	require.Empty(t, rep.Version)
	require.Equal(t, []string{"Geen Idee", "KWV"}, rep.NewTeams)
	require.Zero(t, rep.Rows[0].TeamID, "a dry run creates no team")
	_, err := f.db.GetNight(t.Context(), "2026-11-24")
	require.ErrorIs(t, err, sql.ErrNoRows, "a dry run writes nothing")
	require.Zero(t, f.changed)

	body["version"] = ""
	w, rep = f.put(t, "2026-11-24", "", body)
	require.Equal(t, http.StatusOK, w.Code, w.Body.String())
	require.True(t, rep.Saved)
	require.NotEmpty(t, rep.Version)
	require.Equal(t, int64(2), count(t, f, "2026-11-24"))
	require.Equal(t, 1, f.changed)
	require.Equal(t, dbtest.Team(t, f.db, "KWV"), rep.Rows[1].TeamID, "saved rows name the new team")

	w = f.get(t, "/admin/api/nights/2026-11-24")
	require.Equal(t, http.StatusOK, w.Code)

	var n apiNight
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &n))
	require.Equal(t, rep.Version, n.Version)
	require.Equal(t, []float64{10, 10}, n.Caps)
	require.Len(t, n.Results, 2)
	require.Equal(t, "KWV", n.Results[0].Team)
	require.Equal(t, []*float64{ptr(10.0), ptr(9.0)}, n.Results[0].Rounds)

	require.Equal(t, http.StatusUnsupportedMediaType,
		f.raw(t, http.MethodPut, "/admin/api/nights/2026-11-24/results", "text/plain", bytes.NewReader([]byte("{}"))).Code)
	require.Equal(t, http.StatusBadRequest,
		f.raw(t, http.MethodPut, "/admin/api/nights/2026-11-24/results", "application/json", bytes.NewReader([]byte("{"))).Code)
}

func ptr[T any](v T) *T { return &v }

func TestAPIStale(t *testing.T) {
	f := newAdmin(t)
	dbtest.Night(t, f.db, "2026-11-24", false, dbtest.Score{Team: "A", Points: 60})

	w, _ := f.put(t, "2026-11-24", "", team{"version": "nope", "teams": []team{known("A", 1)}})
	require.Equal(t, http.StatusConflict, w.Code)
	require.JSONEq(t, `{"error":"stale"}`, w.Body.String())

	rows, err := f.db.ListNightResults(t.Context(), "2026-11-24")
	require.NoError(t, err)
	require.Equal(t, int64(600), rows[0].Tenths)
	require.Zero(t, f.changed)
}

func TestAPIUnmatched(t *testing.T) {
	f := newAdmin(t)
	w, rep := f.put(t, "2026-11-24", "", team{"teams": []team{known("Nobody", 5)}})
	require.Equal(t, http.StatusUnprocessableEntity, w.Code)
	require.Equal(t, "unmatched_name", rep.Errors[0].Code)
	require.Zero(t, f.changed)
	_, err := f.db.GetNight(t.Context(), "2026-11-24")
	require.ErrorIs(t, err, sql.ErrNoRows)
}

func TestAPIRemember(t *testing.T) {
	f := newAdmin(t)
	id := dbtest.Team(t, f.db, "Top 10 or nothing")

	row := known("Top 9 or nothing", 5)
	row["match"] = team{"team_id": id, "remember": true}
	w, rep := f.put(t, "2026-11-17", "", team{"teams": []team{row}})
	require.Equal(t, http.StatusOK, w.Code, w.Body.String())
	require.Equal(t, []NewAlias{{Spelling: "top 9 or nothing", TeamID: id}}, rep.NewAliases)

	w, rep = f.put(t, "2026-11-24", "", team{"teams": []team{known("TOP 9 or nothing", 5)}})
	require.Equal(t, http.StatusOK, w.Code, w.Body.String())
	require.Equal(t, id, rep.Rows[0].TeamID)
	require.Equal(t, "alias", rep.Rows[0].How)
}

func TestAPIFuture(t *testing.T) {
	f := newAdmin(t)
	w, _ := f.put(t, "2026-12-08", "", team{"teams": []team{newTeam("A", 5)}})
	require.Equal(t, http.StatusUnprocessableEntity, w.Code)
	require.JSONEq(t, `{"error":"not_played"}`, w.Body.String())

	require.Equal(t, http.StatusSeeOther, f.post(t, "/admin/nights/2026-11-17/schedule", "schedule", map[string][]string{"cancelled": {"1"}}).Code)
	w, _ = f.put(t, "2026-11-17", "?dry_run=1", team{"teams": []team{newTeam("A", 5)}})
	require.Equal(t, http.StatusUnprocessableEntity, w.Code, "cancelled")
}

func TestAPICapsKept(t *testing.T) {
	f := newAdmin(t)
	w, rep := f.put(t, "2026-11-24", "", team{"config": team{"rounds": 2, "max_points": 15}, "teams": []team{newTeam("A", 15, 5)}})
	require.Equal(t, http.StatusOK, w.Code, w.Body.String())
	require.Equal(t, []int{1}, rep.Rows[0].Perfect)

	w, rep = f.put(t, "2026-11-24", "", team{"version": rep.Version, "teams": []team{known("A", 10, 5)}})
	require.Equal(t, http.StatusOK, w.Code, w.Body.String())
	require.Equal(t, []float64{15, 15}, rep.Caps)
	require.Equal(t, "[150,150]", f.night(t, "2026-11-24").RoundCaps.String)
}

func TestAPIPublishedTiebreak(t *testing.T) {
	f := newAdmin(t)
	dbtest.Night(t, f.db, "2026-11-24", true,
		dbtest.Score{Team: "A", Points: 7}, dbtest.Score{Team: "B", Points: 7}, dbtest.Score{Team: "C", Points: 6})
	a, b := dbtest.Team(t, f.db, "A"), dbtest.Team(t, f.db, "B")
	require.NoError(t, f.db.SetTiebreak(t.Context(), dbsqlc.SetTiebreakParams{Date: "2026-11-24", TiebreakTeamID: sql.NullInt64{Int64: a, Valid: true}}))

	w, rep := f.put(t, "2026-11-24", "", team{"version": "2026-11-24", "teams": []team{known("A", 6), known("B", 7), known("C", 5)}})
	require.Equal(t, http.StatusOK, w.Code, w.Body.String())
	n := f.night(t, "2026-11-24")
	require.False(t, n.TiebreakTeamID.Valid, "A no longer ties")
	require.Equal(t, int64(1), n.Released)

	tie := team{"version": rep.Version, "teams": []team{known("A", 7), known("B", 7)}}
	w, rep2 := f.put(t, "2026-11-24", "", tie)
	require.Equal(t, http.StatusUnprocessableEntity, w.Code)
	require.Equal(t, "tiebreak_needed", rep2.Errors[0].Code)
	require.Equal(t, int64(3), count(t, f, "2026-11-24"), "rolled back")

	tie["tiebreak_team_id"] = b
	w, _ = f.put(t, "2026-11-24", "", tie)
	require.Equal(t, http.StatusOK, w.Code, w.Body.String())
	require.Equal(t, b, f.night(t, "2026-11-24").TiebreakTeamID.Int64)
}

// A qlimaster file as saved, with fields the API does not use.
func TestAPIQlimasterFile(t *testing.T) {
	f := newAdmin(t)

	raw, err := os.ReadFile("testdata/qlimaster.json")
	require.NoError(t, err)

	var body map[string]any
	require.NoError(t, json.Unmarshal(raw, &body))

	for _, t := range body["teams"].([]any) {
		t.(map[string]any)["match"] = team{"new": true}
	}

	w, rep := f.put(t, "2026-06-09", "", body)
	require.Equal(t, http.StatusOK, w.Code, w.Body.String())
	require.True(t, rep.Saved)
	require.Equal(t, int64(18), count(t, f, "2026-06-09"))
	require.Equal(t, "[150,150,150,150,150,150,150,150]", f.night(t, "2026-06-09").RoundCaps.String)
}
