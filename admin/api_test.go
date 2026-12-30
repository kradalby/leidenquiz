package admin

import (
	"bytes"
	"cmp"
	"database/sql"
	"encoding/json"
	"maps"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"reflect"
	"regexp"
	"strconv"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/kradalby/leidenquiz/db/dbsqlc"
	"github.com/kradalby/leidenquiz/db/dbtest"
	"github.com/kradalby/leidenquiz/quiz"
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
		m[strconv.Itoa(i+1)] = p
	}

	return m
}

// put uploads body to a night and decodes the report. A body without a
// version gets the current one, as if from a dry run just before. No dry run
// may leave a trace.
func (f *fixture) put(t *testing.T, date, query string, body any) (*httptest.ResponseRecorder, Report) {
	t.Helper()

	if m, ok := body.(team); ok {
		if _, ok := m["version"]; !ok {
			m = maps.Clone(m)
			m["version"] = f.version(t)
			body = m
		}
	}

	b, err := json.Marshal(body)
	require.NoError(t, err)

	version, changed := f.version(t), f.changed
	before, err := f.db.ListNightResultsFull(t.Context(), date)
	require.NoError(t, err)

	w := f.raw(t, http.MethodPut, "/admin/api/nights/"+date+"/results"+query, "application/json", bytes.NewReader(b))

	if strings.Contains(query, "dry_run=1") {
		after, err := f.db.ListNightResultsFull(t.Context(), date)
		require.NoError(t, err)
		require.Equal(t, before, after)
		require.Equal(t, version, f.version(t))
		require.Equal(t, changed, f.changed)
	}

	var rep Report
	if w.Code == http.StatusOK || w.Code == http.StatusUnprocessableEntity {
		_ = json.Unmarshal(w.Body.Bytes(), &rep)
	}

	if w.Code == http.StatusOK {
		require.Equal(t, f.version(t), rep.Version, "the one to send next")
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

	r := httptest.NewRequestWithContext(t.Context(), http.MethodGet, "https://quiz.tailnet.example/admin/api", nil)
	require.Equal(t, "https://quiz.tailnet.example", adminOrigin(r))
}

// A path that is no date is no night to save.
func TestAPIBadDate(t *testing.T) {
	f := newAdmin(t)
	version := f.version(t)

	w, _ := f.put(t, "2026-02-30", "", team{"teams": []team{newTeam("A", 5)}})
	require.Equal(t, http.StatusNotFound, w.Code)
	require.Equal(t, version, f.version(t))
	require.Zero(t, f.changed)
	require.NotContains(t, f.get(t, "/admin/api/nights/2026-02-30").Body.String(), "no_night")
}

func TestAPIToday(t *testing.T) {
	w, _ := newAdmin(t).put(t, "2026-12-01", "", team{"teams": []team{newTeam("A", 5)}})
	require.Equal(t, http.StatusOK, w.Code, w.Body.String())
}

func TestAPITeams(t *testing.T) {
	f := newAdmin(t)
	dbtest.Night(t, f.db, "2026-11-24", false, dbtest.Score{Team: "Dark Horse", Points: 60})
	id := dbtest.Team(t, f.db, "Dark Horse")
	require.NoError(t, f.db.InsertAlias(t.Context(), dbsqlc.InsertAliasParams{Spelling: "dh", TeamID: id}))

	w := f.get(t, "/admin/api/teams")
	require.Equal(t, http.StatusOK, w.Code)

	require.Equal(t, "application/json", w.Header().Get("Content-Type"))
	require.JSONEq(t, `[{"id":`+strconv.FormatInt(id, 10)+`,"name":"Dark Horse","aliases":["dh"],"nights":1,"last_played":"2026-11-24"}]`, w.Body.String())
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
	require.Equal(t, f.version(t), rep.Version, "a new night has a version too")
	require.Equal(t, []string{"Geen Idee", "KWV"}, rep.NewTeams)
	require.Zero(t, rep.Rows[0].TeamID, "a dry run creates no team")
	_, err := f.db.GetNight(t.Context(), "2026-11-24")
	require.ErrorIs(t, err, sql.ErrNoRows, "a dry run writes nothing")
	require.Zero(t, f.changed)

	body["version"] = rep.Version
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
	w, rep := f.put(t, "2026-11-24", "", team{"teams": []team{newTeam("Good", 5), known("Nobody", 5)}})
	require.Equal(t, http.StatusUnprocessableEntity, w.Code)
	require.Equal(t, []quiz.Problem{{Row: 2, Code: "unmatched_name", Name: "Nobody"}}, rep.Errors)
	_, err := f.db.GetTeamByKey(t.Context(), "good")
	require.ErrorIs(t, err, sql.ErrNoRows, "one bad row refuses them all")
	require.Zero(t, f.changed)
	_, err = f.db.GetNight(t.Context(), "2026-11-24")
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

	w, rep := f.put(t, "2026-11-24", "", team{"teams": []team{known("A", 6), known("B", 7), known("C", 5)}})
	require.Equal(t, http.StatusOK, w.Code, w.Body.String())
	n := f.night(t, "2026-11-24")
	require.False(t, n.TiebreakTeamID.Valid, "A no longer ties")
	require.Equal(t, int64(1), n.Released)

	// An unbroken tie is a shared win, published or not.
	tie := team{"version": rep.Version, "teams": []team{known("A", 7), known("B", 7)}}
	w, rep2 := f.put(t, "2026-11-24", "", tie)
	require.Equal(t, http.StatusOK, w.Code, w.Body.String())
	require.Equal(t, []string{"A", "B"}, rep2.TiedFirst)
	require.False(t, f.night(t, "2026-11-24").TiebreakTeamID.Valid)

	tie["version"], tie["tiebreak_team_id"] = rep2.Version, b
	w, _ = f.put(t, "2026-11-24", "", tie)
	require.Equal(t, http.StatusOK, w.Code, w.Body.String())
	require.Equal(t, b, f.night(t, "2026-11-24").TiebreakTeamID.Int64)
}

func TestAPINewTeamDisplayName(t *testing.T) {
	f := newAdmin(t)
	body := team{"teams": []team{
		{"name": "geen idee", "scores": scores(5), "match": team{"new": true, "name": "Geen Idee"}},
		{"name": "gin listos", "scores": scores(4), "match": team{"new": true, "name": "Dark Listos", "remember": true}},
		{"name": "Quiz Quen", "scores": scores(3), "match": team{"new": true, "name": "Quiz Queen"}},
	}}
	w, rep := f.put(t, "2026-11-24", "?dry_run=1", body)
	require.Equal(t, http.StatusOK, w.Code, w.Body.String())
	require.Equal(t, []NewAlias{{Spelling: "gin listos"}}, rep.NewAliases, "a new team has no id in a dry run")

	w, rep = f.put(t, "2026-11-24", "", body)
	require.Equal(t, http.StatusOK, w.Code, w.Body.String())
	require.Equal(t, []string{"Geen Idee", "Dark Listos", "Quiz Queen"}, rep.NewTeams)
	require.Equal(t, "geen idee", rep.Rows[0].Name)

	listos := dbtest.Team(t, f.db, "Dark Listos")
	require.Equal(t, []NewAlias{{Spelling: "gin listos", TeamID: listos}}, rep.NewAliases, "saved: the real id")
	require.Equal(t, map[string]int64{"gin listos": listos}, aliases(t, f), "only the remembered spelling is an alias")

	w, _ = f.put(t, "2026-11-24", "", team{"teams": []team{known("Geen Idee", 5), known("gin listos", 4), known("Quiz Queen", 3)}})
	require.Equal(t, http.StatusOK, w.Code, w.Body.String())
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

	// The dry run takes the file with its own numeric version.
	require.IsType(t, 1.0, body["version"])
	w, rep := f.put(t, "2026-06-09", "?dry_run=1", body)
	require.Equal(t, http.StatusOK, w.Code, w.Body.String())

	body["version"] = rep.Version
	w, rep = f.put(t, "2026-06-09", "", body)
	require.Equal(t, http.StatusOK, w.Code, w.Body.String())
	require.True(t, rep.Saved)
	require.Equal(t, int64(18), count(t, f, "2026-06-09"))
	require.Equal(t, "[150,150,150,150,150,150,150,150]", f.night(t, "2026-06-09").RoundCaps.String)
}

func TestAPIDryRunValues(t *testing.T) {
	f := newAdmin(t)
	body := team{"teams": []team{newTeam("A", 5)}}

	for _, q := range []string{
		"?dry_run=yes", "?dry_run=", "?dry_run=2",
		"?dry_run=1;", "?&", "?dry_run=f", "?dry_run=t", "?dry_run=TRUE", "?dry_run=%zz", "?dry_run=0&dry_run=1", "?dryrun=1", "?dry_run=0&x=1",
	} {
		w, _ := f.put(t, "2026-11-24", q, body)
		require.Equal(t, http.StatusBadRequest, w.Code, q)
		require.JSONEq(t, `{"error":"bad_dry_run"}`, w.Body.String(), q)
	}

	for _, q := range []string{"?dry_run=true", "?dry_run=1"} {
		w, rep := f.put(t, "2026-11-24", q, body)
		require.Equal(t, http.StatusOK, w.Code, q)
		require.False(t, rep.Saved, q)
	}

	_, err := f.db.GetNight(t.Context(), "2026-11-24")
	require.ErrorIs(t, err, sql.ErrNoRows, "nothing was saved")
	require.Zero(t, f.changed)

	for q, date := range map[string]string{"?dry_run=false": "2026-11-24", "?dry_run=0": "2026-11-17"} {
		w, rep := f.put(t, date, q, team{"teams": []team{newTeam("A"+date, 5)}})
		require.Equal(t, http.StatusOK, w.Code, w.Body.String())
		require.True(t, rep.Saved, q)
		require.Equal(t, int64(1), count(t, f, date))
	}
}

func TestAPIBody(t *testing.T) {
	f := newAdmin(t)
	put := func(body string) *httptest.ResponseRecorder {
		return f.raw(t, http.MethodPut, "/admin/api/nights/2026-11-24/results", "application/json", strings.NewReader(body))
	}

	const documented = 1 << 20 // the 1 MiB in api.md

	one := `{"version":"` + f.version(t) + `","teams":[{"name":"A","scores":{"1":5},"match":{"new":true}}]}`

	w := put(one + one)
	require.Equal(t, http.StatusBadRequest, w.Code, "two documents")
	require.JSONEq(t, `{"error":"bad_json"}`, w.Body.String())

	w = put(one + " x")
	require.Equal(t, http.StatusBadRequest, w.Code, "trailing data")

	w = put(`{"config":{"rounds":"8"},"teams":[]}`)
	require.Equal(t, http.StatusBadRequest, w.Code)
	require.JSONEq(t, `{"error":"bad_json","field":"config.rounds"}`, w.Body.String())

	w = put(`{"teams":[` + strings.Repeat(`{"name":"A"},`, documented/12) + `{}]}`)
	require.Equal(t, http.StatusRequestEntityTooLarge, w.Code)
	require.JSONEq(t, `{"error":"too_large"}`, w.Body.String())

	full := one + strings.Repeat(" ", documented-len(one))
	w = put(full + " ")
	require.Equal(t, http.StatusRequestEntityTooLarge, w.Code, "padding counts")

	require.Zero(t, f.changed)

	w = put(full)
	require.Equal(t, http.StatusOK, w.Code, w.Body.String())

	w = f.raw(t, http.MethodPut, "/admin/api/nights/2026-11-24/results?dry_run=1", "application/json; charset=utf-8", strings.NewReader(`{"teams":[{"name":"A","total":5}]}`))
	require.Equal(t, http.StatusOK, w.Code, w.Body.String())
}

// Lists are [] when empty, never null.
func TestAPIEmptyLists(t *testing.T) {
	f := newAdmin(t)

	w, _ := f.put(t, "2026-11-24", "?dry_run=1", team{"teams": []team{}})
	require.Equal(t, http.StatusUnprocessableEntity, w.Code)
	require.Contains(t, w.Body.String(), `"rows":[]`)

	w, _ = f.put(t, "2026-11-24", "?dry_run=1", team{"teams": []team{newTeam("A", 5)}})
	require.Equal(t, http.StatusOK, w.Code)
	require.Contains(t, w.Body.String(), `"perfect_rounds":[]`)
	require.Contains(t, w.Body.String(), `"rounds":[5]`)
}

// A blank cell sent as null is unrecorded, and round keys past 9 work.
func TestAPIRounds(t *testing.T) {
	f := newAdmin(t)
	sc := team{}
	for k := 1; k <= 30; k++ {
		sc[strconv.Itoa(k)] = 0
	}

	sc["2"] = nil
	sc["10"] = 10

	w, _ := f.put(t, "2026-11-24", "", team{"teams": []team{{"name": "A", "scores": sc, "match": team{"new": true}}}})
	require.Equal(t, http.StatusOK, w.Code, w.Body.String())

	rows, err := f.db.ListNightResultsFull(t.Context(), "2026-11-24")
	require.NoError(t, err)

	var rounds []*int64
	require.NoError(t, json.Unmarshal([]byte(rows[0].Rounds.String), &rounds))
	require.Len(t, rounds, 30)
	require.Nil(t, rounds[1])
	require.Equal(t, int64(100), *rounds[9])
}

// A dry run of a date with no night still goes stale when a team edit
// changes how its names match.
func TestAPIStaleNewNight(t *testing.T) {
	f := newAdmin(t)
	a, b := dbtest.Team(t, f.db, "A"), dbtest.Team(t, f.db, "B")
	require.NoError(t, f.db.InsertAlias(t.Context(), dbsqlc.InsertAliasParams{Spelling: "zed", TeamID: a}))

	body := team{"teams": []team{known("Zed", 5)}}
	w, rep := f.put(t, "2026-11-24", "?dry_run=1", body)
	require.Equal(t, http.StatusOK, w.Code, w.Body.String())
	require.Equal(t, a, rep.Rows[0].TeamID)

	require.Equal(t, http.StatusSeeOther, f.post(t, teamPath(a, "unalias"), "unalias", url.Values{"spelling": {"zed"}}).Code)
	require.Equal(t, http.StatusSeeOther, f.post(t, teamPath(b, "alias"), "alias", url.Values{"spelling": {"zed"}}).Code)

	body["version"] = rep.Version
	w, _ = f.put(t, "2026-11-24", "", body)
	require.Equal(t, http.StatusConflict, w.Code)
	require.Zero(t, count(t, f, "2026-11-24"))
}

// Approving an old dry run must not undo admin edits made since.
func TestAPIStaleAfterAdminEdits(t *testing.T) {
	for _, e := range []struct{ path, form, box string }{
		{"/admin/nights/2026-11-24/delete", "delete", "confirm-night"},
		{"/admin/nights/2026-11-24/delete-results", "delete-results", "confirm"},
	} {
		t.Run(e.form, func(t *testing.T) {
			f := newAdmin(t)
			dbtest.Night(t, f.db, "2026-11-24", false, dbtest.Score{Team: "A", Points: 60})

			body := team{"teams": []team{known("A", 5)}}
			_, rep := f.put(t, "2026-11-24", "?dry_run=1", body)

			require.Equal(t, http.StatusSeeOther, f.post(t, e.path, e.form, url.Values{e.box: {"1"}}).Code)

			body["version"] = rep.Version
			w, _ := f.put(t, "2026-11-24", "", body)
			require.Equal(t, http.StatusConflict, w.Code)
			require.Zero(t, count(t, f, "2026-11-24"), "nothing came back")
		})
	}
}

// A dry run leaves a stored night as it was and ignores the version.
func TestAPIDryRunStoredNight(t *testing.T) {
	f := newAdmin(t)
	dbtest.Night(t, f.db, "2026-11-24", true, dbtest.Score{Team: "A", Points: 7}, dbtest.Score{Team: "B", Points: 7})
	a := dbtest.Team(t, f.db, "A")
	require.NoError(t, f.db.SetTiebreak(t.Context(), dbsqlc.SetTiebreakParams{Date: "2026-11-24", TiebreakTeamID: sql.NullInt64{Int64: a, Valid: true}}))

	before, version := f.night(t, "2026-11-24"), f.version(t)

	row := known("Bee", 9)
	row["match"] = team{"new": true}
	w, rep := f.put(t, "2026-11-24", "?dry_run=1", team{"version": "old", "config": team{"max_points": 9}, "teams": []team{known("A", 1), row}})
	require.Equal(t, http.StatusOK, w.Code, w.Body.String())
	require.False(t, rep.Saved)

	require.Equal(t, before, f.night(t, "2026-11-24"))
	require.Equal(t, version, f.version(t))
	require.Equal(t, int64(2), count(t, f, "2026-11-24"))
	require.Empty(t, aliases(t, f))
}

func TestAPITiebreak(t *testing.T) {
	f := newAdmin(t)
	dbtest.Night(t, f.db, "2026-11-24", true,
		dbtest.Score{Team: "A", Points: 7}, dbtest.Score{Team: "B", Points: 7}, dbtest.Score{Team: "C", Points: 5})
	a, c := dbtest.Team(t, f.db, "A"), dbtest.Team(t, f.db, "C")
	require.NoError(t, f.db.SetTiebreak(t.Context(), dbsqlc.SetTiebreakParams{Date: "2026-11-24", TiebreakTeamID: sql.NullInt64{Int64: a, Valid: true}}))

	// A alone in front: the pick from the old tie goes.
	w, _ := f.put(t, "2026-11-24", "", team{"teams": []team{known("A", 8), known("B", 7), known("C", 5)}})
	require.Equal(t, http.StatusOK, w.Code, w.Body.String())
	require.False(t, f.night(t, "2026-11-24").TiebreakTeamID.Valid)

	// A team alone in front needs no pick, and none is stored.
	version := f.version(t)
	w, rep := f.put(t, "2026-11-24", "", team{"tiebreak_team_id": a, "teams": []team{known("A", 8), known("B", 7), known("C", 5)}})
	require.Equal(t, http.StatusUnprocessableEntity, w.Code)
	require.Equal(t, "bad_tiebreak", rep.Errors[0].Code)
	require.Equal(t, http.StatusUnprocessableEntity,
		f.post(t, "/admin/nights/2026-11-24/tiebreak", "tiebreak", url.Values{"version": {version}, "team": {strconv.FormatInt(a, 10)}}).Code)
	require.False(t, f.night(t, "2026-11-24").TiebreakTeamID.Valid)
	require.Equal(t, version, f.version(t))

	// A now ties C: nobody decided that tie, so they share it. B has as many
	// points, but is too big to win; D has fewer.
	big, d := known("B", 8), dbtest.Team(t, f.db, "D")
	big["players"] = 7
	tie := team{"teams": []team{known("A", 8), big, known("C", 8), known("D", 7)}}
	w, rep = f.put(t, "2026-11-24", "?dry_run=1", tie)
	require.Equal(t, http.StatusOK, w.Code, w.Body.String())
	require.Equal(t, []string{"A", "C"}, rep.TiedFirst, "the dry run names the tie")

	before := f.night(t, "2026-11-24")

	for _, loser := range []int64{dbtest.Team(t, f.db, "B"), d} {
		tie["tiebreak_team_id"] = loser
		w, rep = f.put(t, "2026-11-24", "", tie)
		require.Equal(t, http.StatusUnprocessableEntity, w.Code)
		require.Equal(t, "bad_tiebreak", rep.Errors[0].Code)
		require.Equal(t, before, f.night(t, "2026-11-24"), "nothing was saved")
		require.Equal(t, version, f.version(t))
	}

	stored, err := f.db.ListNightResults(t.Context(), "2026-11-24")
	require.NoError(t, err)
	require.Equal(t, int64(50), stored[2].Tenths)

	tie["tiebreak_team_id"] = c
	w, _ = f.put(t, "2026-11-24", "", tie)
	require.Equal(t, http.StatusOK, w.Code, w.Body.String())
	require.Equal(t, c, f.night(t, "2026-11-24").TiebreakTeamID.Int64)
}

// A pick answers one tie: another team in it makes it a new one.
func TestAPITiebreakNewTie(t *testing.T) {
	f := newAdmin(t)
	dbtest.Night(t, f.db, "2026-11-24", true,
		dbtest.Score{Team: "A", Points: 7}, dbtest.Score{Team: "B", Points: 7}, dbtest.Score{Team: "C", Points: 5})
	a := dbtest.Team(t, f.db, "A")
	require.NoError(t, f.db.SetTiebreak(t.Context(), dbsqlc.SetTiebreakParams{Date: "2026-11-24", TiebreakTeamID: sql.NullInt64{Int64: a, Valid: true}}))

	_, rep := f.put(t, "2026-11-24", "?dry_run=1", team{"teams": []team{known("A", 8), known("B", 8), known("C", 5)}})
	require.Equal(t, a, rep.Tiebreak, "the dry run says the pick stays")

	// Another pick replaces the stored one, when it may win.
	version := f.version(t)
	same := team{"tiebreak_team_id": dbtest.Team(t, f.db, "C"), "teams": []team{known("A", 7), known("B", 7), known("C", 6)}}
	w, rep := f.put(t, "2026-11-24", "", same)
	require.Equal(t, http.StatusUnprocessableEntity, w.Code)
	require.Equal(t, "bad_tiebreak", rep.Errors[0].Code)
	require.Equal(t, version, f.version(t))

	for _, pick := range []int64{dbtest.Team(t, f.db, "B"), a} {
		same["tiebreak_team_id"] = pick
		stored := f.night(t, "2026-11-24")
		_, rep = f.put(t, "2026-11-24", "?dry_run=1", same)
		require.Equal(t, pick, rep.Tiebreak)
		require.False(t, rep.Saved)
		require.Equal(t, stored, f.night(t, "2026-11-24"), "a preview picks nobody")
		_, rep = f.put(t, "2026-11-24", "", same)
		require.Equal(t, pick, rep.Tiebreak)
		require.Equal(t, pick, f.night(t, "2026-11-24").TiebreakTeamID.Int64)
	}

	w, rep = f.put(t, "2026-11-24", "", team{"teams": []team{known("A", 8), known("B", 8), known("C", 5)}})
	require.Equal(t, http.StatusOK, w.Code, w.Body.String())
	require.Equal(t, a, rep.Tiebreak, "A and B still tie")
	require.Equal(t, a, f.night(t, "2026-11-24").TiebreakTeamID.Int64)

	w, rep = f.put(t, "2026-11-24", "", team{"teams": []team{known("A", 8), known("B", 7), known("C", 8)}})
	require.Equal(t, http.StatusOK, w.Code, w.Body.String())
	require.Equal(t, []string{"A", "C"}, rep.TiedFirst)
	require.Zero(t, rep.Tiebreak)
	require.False(t, f.night(t, "2026-11-24").TiebreakTeamID.Valid)
}

func TestAPIReportsLiveNight(t *testing.T) {
	f := newAdmin(t)
	dbtest.Night(t, f.db, "2026-11-24", true, dbtest.Score{Team: "A", Points: 7}, dbtest.Score{Team: "B", Points: 6})

	_, rep := f.put(t, "2026-11-24", "?dry_run=1", team{"teams": []team{known("A", 5)}})
	require.True(t, rep.Released)
	require.Equal(t, int64(2), rep.Replaces)

	_, rep = f.put(t, "2026-11-24", "", team{"teams": []team{known("A", 5)}})
	require.True(t, rep.Saved)
	require.True(t, rep.Released)
	require.Equal(t, int64(2), rep.Replaces)

	_, rep = f.put(t, "2026-11-17", "?dry_run=1", team{"teams": []team{known("A", 5)}})
	require.False(t, rep.Released)
	require.Zero(t, rep.Replaces)
}

func TestAPIWrongScoreType(t *testing.T) {
	f := newAdmin(t)
	w, rep := f.put(t, "2026-11-24", "?dry_run=1", team{"teams": []team{newTeam("A", 5), {"name": "B", "scores": team{"1": "9"}, "match": team{"new": true}}}})
	require.Equal(t, http.StatusUnprocessableEntity, w.Code, w.Body.String())
	require.Equal(t, []quiz.Problem{{Row: 2, Code: "bad_score", Round: 1}}, rep.Errors)
}

// A new team has no id until it is saved, so a pick that would fit one is a
// mistake.
func TestAPITiebreakUnsavedTeam(t *testing.T) {
	f := newAdmin(t)
	for _, query := range []string{"?dry_run=1", ""} {
		w, rep := f.put(t, "2026-11-24", query, team{"tiebreak_team_id": 1, "teams": []team{newTeam("A", 5), newTeam("B", 5)}})
		require.Equal(t, http.StatusUnprocessableEntity, w.Code)
		require.Equal(t, "bad_tiebreak", rep.Errors[0].Code)
	}
}

// The names of the fields are what the agent reads.
func TestAPIReportFields(t *testing.T) {
	f := newAdmin(t)
	kwv := dbtest.Team(t, f.db, "KWV")

	row := known("Wish", 9)
	row["match"] = team{"team_id": kwv, "remember": true}
	row["players"] = 7
	w, _ := f.put(t, "2026-11-24", "?dry_run=1", team{"teams": []team{row, newTeam("B", 10), newTeam("C", 10)}})
	require.Equal(t, http.StatusOK, w.Code)

	id := strconv.FormatInt(kwv, 10)
	require.JSONEq(t, `{"saved":false,"version":"`+f.version(t)+`","rows":[
		{"name":"Wish","team_id":`+id+`,"team":"KWV","how":"match","total":9,"rounds":[9],"players":7,"big_team":true,"perfect_rounds":[]},
		{"name":"B","team_id":0,"team":"B","how":"new","total":10,"rounds":[10],"players":null,"big_team":false,"perfect_rounds":[1]},
		{"name":"C","team_id":0,"team":"C","how":"new","total":10,"rounds":[10],"players":null,"big_team":false,"perfect_rounds":[1]}
	],"caps":[10],"new_teams":["B","C"],"new_aliases":[{"spelling":"wish","team_id":`+id+`}],
	"tied_for_first":["B","C"],"tiebreak_team_id":0,"released":false,"replaces":0,"errors":[]}`, w.Body.String())

	w, _ = f.put(t, "2026-11-24", "?dry_run=1", team{"teams": []team{known("Nobody", 9), {"name": "KWV", "scores": team{"1": "x"}}}})
	require.Contains(t, w.Body.String(), `"errors":[{"row":1,"code":"unmatched_name","name":"Nobody"},{"row":2,"code":"bad_score","round":1}]`)
}

// The example upload in the docs gets the example answer.
func TestAPIDocsExample(t *testing.T) {
	f := newAdmin(t)
	names := map[int64]string{3: "Geen Idee", 14: "Quizteama Aguilera", 21: "Old Sheet Team"}

	for i := range int64(21) {
		require.Equal(t, i+1, dbtest.Team(t, f.db, cmp.Or(names[i+1], "Team "+strconv.FormatInt(i, 10))))
	}

	examples := regexp.MustCompile("(?s)```json\n(.*?)```").FindAllStringSubmatch(strings.ReplaceAll(apiDocs, "k3j9…", f.version(t)), -1)
	require.Len(t, examples, 2)

	w := f.raw(t, http.MethodPut, "/admin/api/nights/2026-11-24/results?dry_run=1", "application/json", strings.NewReader(examples[0][1]))
	require.Equal(t, http.StatusOK, w.Code, w.Body.String())
	require.JSONEq(t, examples[1][1], w.Body.String())
}

// Reading a night back gives all that was stored.
func TestAPIReadBack(t *testing.T) {
	f := newAdmin(t)
	kwv := dbtest.Team(t, f.db, "KWV")
	require.Equal(t, http.StatusSeeOther, f.post(t, teamPath(kwv, "alias"), "alias", url.Values{"spelling": {"Wish"}}).Code)

	row := known("Wish", 9, 8)
	row["players"] = 7
	_, rep := f.put(t, "2026-11-24", "", team{"teams": []team{row, newTeam("B", 5)}})
	require.True(t, rep.Saved)
	require.NoError(t, f.db.SetReleased(t.Context(), dbsqlc.SetReleasedParams{Date: "2026-11-24", Released: 1}))

	body := f.get(t, "/admin/api/nights/2026-11-24").Body.String()
	require.JSONEq(t, `{"date":"2026-11-24","version":"`+rep.Version+`","released":true,"caps":[10,10],"results":[
		{"team_id":`+strconv.FormatInt(kwv, 10)+`,"team":"KWV","raw_name":"Wish","total":17,"rounds":[9,8],"players":7,"big_team":true},
		{"team_id":`+strconv.FormatInt(rep.Rows[1].TeamID, 10)+`,"team":"B","raw_name":"B","total":5,"rounds":[5,null],"players":null,"big_team":false}
	]}`, body)

	dbtest.Night(t, f.db, "2026-11-17", false, dbtest.Score{Team: "B", Points: 50})
	require.Contains(t, f.get(t, "/admin/api/nights/2026-11-17").Body.String(), `"total":50,"rounds":null`)
}

// Every real upload needs the current version: none, a file's own number and
// one from before an upload of known teams are all stale.
func TestAPIVersionRequired(t *testing.T) {
	f := newAdmin(t)
	_, rep := f.put(t, "2026-11-24", "", team{"teams": []team{newTeam("A", 5)}})
	first := rep.Version
	_, rep = f.put(t, "2026-11-24", "", team{"teams": []team{known("A", 6)}})
	require.True(t, rep.Saved)

	for _, version := range []string{``, `"version":1,`, `"version":"` + first + `",`} {
		w := f.raw(t, http.MethodPut, "/admin/api/nights/2026-11-24/results", "application/json",
			strings.NewReader(`{`+version+`"teams":[{"name":"A","scores":{"1":1}}]}`))
		require.Equal(t, http.StatusConflict, w.Code, version)
	}

	rows, err := f.db.ListNightResults(t.Context(), "2026-11-24")
	require.NoError(t, err)
	require.Equal(t, int64(60), rows[0].Tenths)
}

// Two equal fields would leave one of them out, unseen.
func TestAPIRepeatedField(t *testing.T) {
	f := newAdmin(t)

	for field, body := range map[string]string{
		"scores": `{"teams":[{"name":"A","scores":{"1":10},"scores":{"1":3},"match":{"new":true}}]}`,
		"Scores": `{"teams":[{"name":"A","scores":{"1":10},"Scores":{"1":3},"match":{"new":true}}]}`,
		"1":      `{"teams":[{"name":"A","scores":{"1":10,"1":3},"match":{"new":true}}]}`,
		"2":      `{"config":{"round_max_points":{"2":15,"2":10}},"teams":[{"name":"A","scores":{"1":1,"2":3},"match":{"new":true}}]}`,
		"TOTAL":  `{"teams":[{"name":"A","total":1,"TOTAL":2}]}`,
		"config": `{"config":{},"config":"text","teams":[]}`,
		"teams":  `{"teams":[],"x":[{"a":1},{"a":1e999}],"teams":[{"name":"A","scores":{"1":3},"match":{"new":true}}]}`,
	} {
		w := f.raw(t, http.MethodPut, "/admin/api/nights/2026-11-24/results?dry_run=1", "application/json", strings.NewReader(body))
		require.Equal(t, http.StatusBadRequest, w.Code, body)
		require.JSONEq(t, `{"error":"repeated_field","field":"`+field+`"}`, w.Body.String())
	}

	// The decoder takes these for unknown fields, not for a second name.
	w := f.raw(t, http.MethodPut, "/admin/api/nights/2026-11-24/results?dry_run=1", "application/json",
		strings.NewReader(`{"teams":[{"name":"A"," name":"x","Straße":1,"STRASSE":2,"x":{"name":1,"Name":2},"scores":{"1":3},"match":{"new":true}}]}`))
	require.Equal(t, http.StatusOK, w.Code, w.Body.String())

	// A list cut short is refused, not read for ever.
	for _, body := range []string{`{"teams":[1,2`, `{"teams":[1,,2]}`} {
		w := f.raw(t, http.MethodPut, "/admin/api/nights/2026-11-24/results?dry_run=1", "application/json", strings.NewReader(body))
		require.Equal(t, http.StatusBadRequest, w.Code)
		require.JSONEq(t, `{"error":"bad_json"}`, w.Body.String())
	}
}

// uploadShape names every field the upload types have.
func TestUploadShape(t *testing.T) {
	var fields func(typ reflect.Type) shape

	fields = func(typ reflect.Type) shape {
		for typ.Kind() == reflect.Pointer || typ.Kind() == reflect.Slice {
			typ = typ.Elem()
		}

		if typ.Kind() != reflect.Struct {
			return nil
		}

		s := shape{}
		for i := range typ.NumField() {
			s[typ.Field(i).Tag.Get("json")] = fields(typ.Field(i).Type)
		}

		return s
	}

	require.Equal(t, fields(reflect.TypeFor[quiz.Upload]()), uploadShape)
}

// Creating a night renews the version too: of two previews of one new date,
// only the first may be saved.
func TestAPINewNightOnce(t *testing.T) {
	f := newAdmin(t)
	body := team{"teams": []team{newTeam("A", 5)}, "version": f.version(t)}

	w, _ := f.put(t, "2026-11-24", "", body)
	require.Equal(t, http.StatusOK, w.Code, w.Body.String())

	w, _ = f.put(t, "2026-11-24", "", team{"teams": []team{known("A", 6)}, "version": body["version"]})
	require.Equal(t, http.StatusConflict, w.Code)
}

func TestAPINoScores(t *testing.T) {
	f := newAdmin(t)
	dbtest.Team(t, f.db, "A")

	for _, empty := range []any{nil, team{}, team{"1": nil}} {
		w, rep := f.put(t, "2026-11-24", "?dry_run=1", team{"teams": []team{{"name": "A", "scores": empty}}})
		require.Equal(t, http.StatusUnprocessableEntity, w.Code)
		require.Equal(t, "no_scores", rep.Errors[0].Code)

		w, _ = f.put(t, "2026-11-24", "?dry_run=1", team{"teams": []team{{"name": "A", "scores": empty, "total": 5, "match": team{"team_id": 0}}}})
		require.Equal(t, http.StatusOK, w.Code, w.Body.String())
	}

	for _, bad := range []any{"x", team{"01": nil}, team{"1": "x"}, team{"1": 5}} {
		_, rep := f.put(t, "2026-11-24", "?dry_run=1", team{"teams": []team{{"name": "A", "scores": bad, "total": 5}}})
		require.Equal(t, []quiz.Problem{{Row: 1, Code: "total_with_scores"}}, rep.Errors)
	}
}
