package admin

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/kradalby/leidenquiz/db/dbtest"
)

func TestNativeImport(t *testing.T) {
	f := newAdmin(t)
	const date = "2026-07-21"
	const path = "/admin/nights/" + date + "/import"
	dbtest.Night(t, f.db, date, false, dbtest.Score{Team: "Keep me", Points: 12})
	id := dbtest.Team(t, f.db, "Dark Horse")
	const input = `{
	  // Native configuration plus a Leidenquiz music answer key.
	  "version": 1,
	  "config": {"rounds": 8, "round_max_points": {"7": 10}},
	  "teams": [{"id":"t_123", "name":"dark horse","scores":{"1":0,"2":null,"6":7.6,"7":11}}],
	  "music": {"theme": "Pop", "songs": [{"title":"Song","artist":"Artist"}]},
	}`
	preview := f.raw(t, http.MethodPost, path, "application/hujson", strings.NewReader(input))
	require.Equal(t, http.StatusOK, preview.Code, preview.Body.String())
	var reply struct {
		Review struct {
			Version string
			Token   string
			Rows    []struct{ Team string }
		}
	}
	require.NoError(t, json.Unmarshal(preview.Body.Bytes(), &reply))
	require.NotEmpty(t, reply.Review.Token)
	require.Equal(t, "Dark Horse", reply.Review.Rows[0].Team)
	require.Zero(t, f.changed)

	save := func() *httptest.ResponseRecorder {
		return f.raw(t, http.MethodPost, path, "application/hujson", strings.NewReader(input),
			"If-Match", strconv.Quote(reply.Review.Version), "X-Review-Token", reply.Review.Token)
	}
	saved := save()
	require.Equal(t, http.StatusOK, saved.Code, saved.Body.String())
	require.Contains(t, saved.Body.String(), `"saved":true`)
	require.Equal(t, http.StatusConflict, save().Code)
	require.Equal(t, 1, f.changed)

	rows, err := f.db.ListNightResults(t.Context(), date)
	require.NoError(t, err)
	require.Len(t, rows, 2)
	for _, row := range rows {
		if row.TeamID == id {
			require.EqualValues(t, 186, row.ScoreTenths)
			require.JSONEq(t, `[0,null,null,null,null,76,110,null]`, row.Rounds.String)
		}
	}
	require.Equal(t, "Pop", f.night(t, date).MusicTheme.String)
	require.Zero(t, f.night(t, date).Released)
}

func TestImportLegacyTeamRows(t *testing.T) {
	in, err := decodeScoreImport([]byte(`{"format":"leidenquiz/v1","teams":[{"name":"Quiz Queens","players":4,"rounds":[0,null,7.6],"total":12}]}`))
	require.NoError(t, err)
	draft, err := in.draft("2025-09-17", "")
	require.NoError(t, err)
	row := draft.Rows[0]
	require.Equal(t, "4", row.Players)
	require.Equal(t, "0", row.Rounds[0])
	require.Empty(t, row.Rounds[1])
	require.Equal(t, "7.6", row.Rounds[2])
	require.Equal(t, "12", row.Total)
}
