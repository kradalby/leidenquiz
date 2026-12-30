package admin

import (
	"context"
	"database/sql"
	"html"
	"io"
	"log/slog"
	"maps"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/kradalby/kra/tsauth"
	"github.com/stretchr/testify/require"

	"github.com/kradalby/leidenquiz/db"
	"github.com/kradalby/leidenquiz/db/dbsqlc"
	"github.com/kradalby/leidenquiz/db/dbtest"
	"github.com/kradalby/leidenquiz/quiz"
	"github.com/kradalby/leidenquiz/server"
	"github.com/kradalby/leidenquiz/static"
	"github.com/kradalby/leidenquiz/ui"
)

// A Tuesday morning in Leiden: tonight is today's quiz.
var now = time.Date(2026, 12, 1, 9, 0, 0, 0, time.UTC)

type fixture struct {
	db      *db.DB
	h       http.Handler
	changed int
}

func newAdmin(t *testing.T) *fixture {
	t.Helper()

	set, err := static.Load()
	require.NoError(t, err)

	f := &fixture{db: dbtest.Open(t)}
	a := New(f.db, ui.Site{Assets: set, BaseURL: "https://quiz.example"}, func() { f.changed++ }, slog.New(slog.DiscardHandler), func() time.Time { return now })

	gate, err := tsauth.Require(tsauth.Config{Cap: "kradalby.no/cap/leidenquiz", Dev: true, Log: slog.New(slog.DiscardHandler)}, a.Handler())
	require.NoError(t, err)

	f.h = Headers(gate)

	return f
}

// raw sends a request as the dev listener on loopback receives it.
func (f *fixture) raw(t *testing.T, method, target, contentType string, body io.Reader, headers ...string) *httptest.ResponseRecorder {
	t.Helper()

	r := httptest.NewRequestWithContext(t.Context(), method, "http://127.0.0.1:56670"+target, body)
	r = r.WithContext(context.WithValue(r.Context(), http.LocalAddrContextKey, &net.TCPAddr{IP: net.IPv4(127, 0, 0, 1), Port: 56670}))
	r.RemoteAddr = "127.0.0.1:40000"

	if contentType != "" {
		r.Header.Set("Content-Type", contentType)
	}

	for i := 0; i+1 < len(headers); i += 2 {
		r.Header.Set(headers[i], headers[i+1])
	}

	w := httptest.NewRecorder()
	f.h.ServeHTTP(w, r)

	return w
}

func (f *fixture) get(t *testing.T, target string) *httptest.ResponseRecorder {
	t.Helper()

	return f.raw(t, http.MethodGet, target, "", nil)
}

// post submits the named form, as the page's own form does.
func (f *fixture) post(t *testing.T, target, form string, v url.Values, headers ...string) *httptest.ResponseRecorder {
	t.Helper()

	if v == nil {
		v = url.Values{}
	}

	v.Set("form", form)

	// As the page just opened sends it.
	if !v.Has("version") {
		v.Set("version", f.version(t))

		if form == "settings" {
			st, err := f.db.GetSettings(t.Context())
			require.NoError(t, err)
			v.Set("version", settingsVersion(st))
		}
	}

	if form == "scores" {
		fillSheet(v)
	}

	return f.raw(t, http.MethodPost, target, "application/x-www-form-urlencoded", strings.NewReader(v.Encode()), headers...)
}

// fillSheet adds the fields a sheet always has, empty when not in v.
func fillSheet(v url.Values) {
	rows, _ := strconv.Atoi(v.Get("rows"))
	rounds, _ := strconv.Atoi(v.Get("rounds"))

	names := []string{"filled"}
	for k := 1; k <= rounds; k++ {
		names = append(names, "cap-"+strconv.Itoa(k))
	}

	for i := range rows {
		n := strconv.Itoa(i)

		names = append(names, "name"+n, "team"+n, "players"+n)
		if !v.Has("sum" + n) {
			names = append(names, "total"+n)
		}

		for k := 1; k <= rounds; k++ {
			names = append(names, "r"+n+"-"+strconv.Itoa(k))
		}
	}

	for _, name := range names {
		if !v.Has(name) {
			v.Set(name, "")
		}
	}

	if !v.Has("show") {
		v.Set("save", "1")
	}

	if v.Get("filled") == "" {
		v.Set("filled", "0")
	}
}

// version is the current one, as a dry run or the scores page gets it.
func (f *fixture) version(t *testing.T) string {
	t.Helper()

	v, err := f.db.GetVersion(t.Context())
	require.NoError(t, err)

	return v
}

func (f *fixture) night(t *testing.T, date string) dbsqlc.Night {
	t.Helper()

	n, err := f.db.GetNight(t.Context(), date)
	require.NoError(t, err)

	return n
}

func TestPagesAndHeaders(t *testing.T) {
	f := newAdmin(t)

	for _, target := range []string{"/admin/", "/admin/settings", "/admin/nights/2026-12-01", "/admin/teams"} {
		w := f.get(t, target)
		require.Equal(t, http.StatusOK, w.Code, target)
		require.Equal(t, "no-store", w.Header().Get("Cache-Control"))
		require.Contains(t, w.Header().Get("Content-Security-Policy"), "frame-ancestors 'none'")
	}

	for _, target := range []string{"/admin/nights/tuesday", "/admin/nights/1999-12-31", "/admin/nights/2101-01-04"} {
		require.Equal(t, http.StatusNotFound, f.get(t, target).Code, target)
	}

	require.Zero(t, f.changed, "GET never writes")

	_, err := f.db.GetNight(t.Context(), "2026-12-01")
	require.ErrorIs(t, err, sql.ErrNoRows, "opening a night does not create it")
}

func TestGateRefusesNonLoopbackInDev(t *testing.T) {
	f := newAdmin(t)

	r := httptest.NewRequestWithContext(t.Context(), http.MethodGet, "http://quiz.example/admin/", nil)
	w := httptest.NewRecorder()
	f.h.ServeHTTP(w, r)
	require.Equal(t, http.StatusForbidden, w.Code)
	require.Equal(t, "no-store", w.Header().Get("Cache-Control"), "refusals carry the headers too")
}

func TestCrossOriginWriteRefused(t *testing.T) {
	f := newAdmin(t)

	w := f.post(t, "/admin/nights/2026-11-24/publish", "publish", url.Values{"released": {"0"}}, "Origin", "https://evil.example", "Sec-Fetch-Site", "cross-site")
	require.Equal(t, http.StatusForbidden, w.Code)
	require.Zero(t, f.changed)
}

// An unreadable or foreign body must never read as "clear every field".
func TestMalformedPostsChangeNothing(t *testing.T) {
	f := newAdmin(t)
	dbtest.Music(t, f.db, "2026-11-24", "Rain", 10)

	tests := map[string]struct {
		contentType string
		body        string
		want        int
	}{
		"no content type": {"", "form=info", http.StatusUnsupportedMediaType},
		"json":            {"application/json", `{"form":"info"}`, http.StatusUnsupportedMediaType},
		"empty form":      {"application/x-www-form-urlencoded", "", http.StatusBadRequest},
		"other form":      {"application/x-www-form-urlencoded", "form=schedule", http.StatusBadRequest},
		"too large":       {"application/x-www-form-urlencoded", "form=info&quizmaster=" + strings.Repeat("x", maxForm), http.StatusBadRequest},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			w := f.raw(t, http.MethodPost, "/admin/nights/2026-11-24/info", tt.contentType, strings.NewReader(tt.body))
			require.Equal(t, tt.want, w.Code)

			tracks, err := f.db.ListTracks(t.Context(), "2026-11-24")
			require.NoError(t, err)
			require.Len(t, tracks, 10)
		})
	}

	require.Equal(t, http.StatusUnprocessableEntity, f.post(t, "/admin/nights/2026-11-24/publish", "publish", nil).Code, "publish needs an explicit action")
	require.Zero(t, f.changed)
}

func validSettings() url.Values {
	return url.Values{
		"weekday": {"3"}, "start": {"19:30"}, "fee": {"€4,5"}, "arrive": {"Come early."},
		"venue": {"De Waag"}, "address": {"Aalmarkt 21, Leiden"}, "room": {"downstairs"},
		"map": {"https://maps.example/waag"}, "booking": {""}, "upload_prompt": {"Own prompt."},
	}
}

func TestSaveSettings(t *testing.T) {
	f := newAdmin(t)

	w := f.post(t, "/admin/settings", "settings", validSettings())
	require.Equal(t, http.StatusSeeOther, w.Code)
	require.Equal(t, 1, f.changed)

	st, err := f.db.GetSettings(t.Context())
	require.NoError(t, err)
	require.Equal(t, int64(3), st.Weekday)
	require.Equal(t, int64(450), st.FeeCents)
	require.Equal(t, "De Waag", st.VenueName)
	require.Empty(t, st.BookingUrl)
}

// A field lost on the way must not clear what is stored.
func TestSettingsIncomplete(t *testing.T) {
	f := newAdmin(t)
	require.Equal(t, http.StatusSeeOther, f.post(t, "/admin/settings", "settings", validSettings()).Code)

	want, err := f.db.GetSettings(t.Context())
	require.NoError(t, err)

	for name := range validSettings() {
		v := validSettings()
		v.Del(name)
		require.Equal(t, http.StatusBadRequest, f.post(t, "/admin/settings", "settings", v).Code, name)
	}

	got, err := f.db.GetSettings(t.Context())
	require.NoError(t, err)
	require.Equal(t, want, got)
}

// An old page must not put back what another changed, such as the prompt.
func TestSettingsStale(t *testing.T) {
	const target = "/admin/settings"

	f := newAdmin(t)
	require.Equal(t, http.StatusSeeOther, f.post(t, target, "settings", validSettings()).Code)

	version := formFields(t, f.get(t, target).Body.String(), target).Get("version")

	// One page changes only the prompt, the other only the venue.
	one, other := validSettings(), validSettings()
	one.Set("version", version)
	one.Set("upload_prompt", "Better prompt.")
	other.Set("version", version)
	other.Set("venue", "Typed on an old page")

	require.Equal(t, http.StatusSeeOther, f.post(t, target, "settings", one).Code)
	w := f.post(t, target, "settings", other)
	require.Equal(t, http.StatusUnprocessableEntity, w.Code)
	require.Contains(t, w.Body.String(), "Typed on an old page")

	st, err := f.db.GetSettings(t.Context())
	require.NoError(t, err)
	require.Equal(t, "Better prompt.", st.UploadPrompt)

	// Text that looks like the next field is no other version.
	require.NotEqual(t,
		settingsVersion(dbsqlc.Setting{ArriveNote: "a VenueName:b", VenueName: "c"}),
		settingsVersion(dbsqlc.Setting{ArriveNote: "a", VenueName: "b VenueName:c"}))

	// An upload leaves the page good.
	page := formFields(t, f.get(t, "/admin/settings").Body.String(), "/admin/settings").Get("version")
	_, rep := f.put(t, "2026-11-24", "", team{"teams": []team{newTeam("A", 5)}})
	require.True(t, rep.Saved)

	v := validSettings()
	v.Set("version", page)
	v.Set("fee", "free")
	w = f.post(t, target, "settings", v)
	require.Equal(t, http.StatusUnprocessableEntity, w.Code)

	// Nor does a typing mistake make it old.
	v.Set("version", formFields(t, w.Body.String(), target).Get("version"))
	v.Set("fee", "4.50")
	require.Equal(t, http.StatusSeeOther, f.post(t, target, "settings", v).Code)
}

// The longest settings fit, however they are encoded.
func TestSettingsLongest(t *testing.T) {
	f := newAdmin(t)
	v := validSettings()
	v.Set("upload_prompt", strings.Repeat("😀", maxPrompt))

	for _, name := range []string{"arrive", "venue", "address", "room"} {
		v.Set(name, strings.Repeat("😀", maxText))
	}

	for _, name := range []string{"map", "booking"} {
		v.Set(name, "https://maps.example/"+strings.Repeat("😀", 490))
	}

	require.Greater(t, len(v.Encode()), 64<<10)
	require.Equal(t, http.StatusSeeOther, f.post(t, "/admin/settings", "settings", v).Code)
}

func TestSavePrompt(t *testing.T) {
	tests := map[string]struct{ typed, stored string }{
		"multiline": {"Read {base}/admin/api.\r\n\r\n\tScores for {date}.", "Read {base}/admin/api.\n\n\tScores for {date}."},
		"empty":     {"", ""},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			f := newAdmin(t)
			v := validSettings()
			v.Set("upload_prompt", tt.typed)

			require.Equal(t, http.StatusSeeOther, f.post(t, "/admin/settings", "settings", v).Code)

			st, err := f.db.GetSettings(t.Context())
			require.NoError(t, err)
			require.Equal(t, tt.stored, st.UploadPrompt)
		})
	}
}

func TestNightShowsPrompt(t *testing.T) {
	f := newAdmin(t)

	body := f.get(t, "/admin/nights/2026-11-24").Body.String()
	require.Contains(t, body, `<textarea`)
	require.Contains(t, body, "http://127.0.0.1:56670/admin/api")
	require.NotContains(t, body, "https://quiz.example/admin")
	require.Contains(t, body, "the quiz on 2026-11-24")
	require.NotContains(t, body, "{admin}")
	require.NotContains(t, body, "{date}")
	require.Contains(t, body, `data-copy="prompt"`)
	require.Contains(t, body, `/static/copy.`)

	// Only played nights take scores, so only they offer the prompt.
	require.NotContains(t, f.get(t, "/admin/nights/2026-12-08").Body.String(), `data-copy="prompt"`, "future")
	require.Equal(t, http.StatusSeeOther, f.post(t, "/admin/nights/2026-11-17/schedule", "schedule", url.Values{"cancelled": {"1"}}).Code)
	require.NotContains(t, f.get(t, "/admin/nights/2026-11-17").Body.String(), `data-copy="prompt"`, "cancelled")

	// The default stays on the settings page, to copy back.
	require.Contains(t, f.get(t, "/admin/settings").Body.String(), `data-copy="default-prompt"`)

	v := validSettings()
	v.Set("upload_prompt", "{admin}/admin/api then {base}/rounds/{date}")
	require.Equal(t, http.StatusSeeOther, f.post(t, "/admin/settings", "settings", v).Code)
	require.Contains(t, f.get(t, "/admin/nights/2026-11-24").Body.String(),
		"http://127.0.0.1:56670/admin/api then https://quiz.example/rounds/2026-11-24")

	v.Set("upload_prompt", "")
	v.Del("version")
	require.Equal(t, http.StatusSeeOther, f.post(t, "/admin/settings", "settings", v).Code)
	require.NotContains(t, f.get(t, "/admin/nights/2026-11-24").Body.String(), `data-copy`, "no prompt, no box")
}

func TestSettingsRefusesBadInput(t *testing.T) {
	tests := map[string]func(url.Values){
		"script link":       func(v url.Values) { v.Set("booking", "javascript:alert(1)") },
		"relative map":      func(v url.Values) { v.Set("map", "/maps") },
		"no host":           func(v url.Values) { v.Set("map", "https://:443/x") },
		"userinfo":          func(v url.Values) { v.Set("booking", "https://me:pw@book.example") },
		"bidi in link":      func(v url.Values) { v.Set("booking", "https://book.example/"+string(rune(0x202e))) },
		"control in arr":    func(v url.Values) { v.Set("arrive", "Come\x07 early") },
		"bad time":          func(v url.Values) { v.Set("start", "8pm") },
		"bad price":         func(v url.Values) { v.Set("fee", "free") },
		"no venue":          func(v url.Values) { v.Set("venue", " ") },
		"day 7":             func(v url.Values) { v.Set("weekday", "7") },
		"long note":         func(v url.Values) { v.Set("arrive", strings.Repeat("x", maxText+1)) },
		"long prompt":       func(v url.Values) { v.Set("upload_prompt", strings.Repeat("x", maxPrompt+1)) },
		"broken prompt":     func(v url.Values) { v.Set("upload_prompt", "Go\xff") },
		"control in prompt": func(v url.Values) { v.Set("upload_prompt", "Go\x07") },
	}
	for name, change := range tests {
		t.Run(name, func(t *testing.T) {
			f := newAdmin(t)
			v := validSettings()
			change(v)

			w := f.post(t, "/admin/settings", "settings", v)
			require.Equal(t, http.StatusUnprocessableEntity, w.Code)
			require.Contains(t, w.Body.String(), `role="alert"`)
			require.Contains(t, w.Body.String(), `value="downstairs"`, "typed values stay")
			require.Zero(t, f.changed)

			st, err := f.db.GetSettings(t.Context())
			require.NoError(t, err)
			require.Equal(t, dbtest.Seed.VenueName, st.VenueName, "nothing saved")
		})
	}
}

func TestPublishRules(t *testing.T) {
	f := newAdmin(t)
	publish := url.Values{"released": {"1"}}
	finished := url.Values{"released": {"1"}, "finished": {"1"}}

	dbtest.Night(t, f.db, "2026-12-01", false, dbtest.Score{Team: "Quizzly Bears", Points: 60})
	require.Equal(t, http.StatusUnprocessableEntity, f.post(t, "/admin/nights/2026-12-08/publish", "publish", publish).Code, "future")
	require.Equal(t, http.StatusUnprocessableEntity, f.post(t, "/admin/nights/2026-12-01/publish", "publish", publish).Code, "tonight, not finished")
	require.Equal(t, http.StatusUnprocessableEntity, f.post(t, "/admin/nights/2026-11-24/publish", "publish", publish).Code, "nothing to publish")

	require.Equal(t, http.StatusSeeOther, f.post(t, "/admin/nights/2026-12-01/publish", "publish", finished).Code)
	n := f.night(t, "2026-12-01")
	require.Equal(t, int64(1), n.Released)
	require.Equal(t, "Grand Café De Burcht", n.PlayedVenue.String, "where it was played is recorded on publish")
	require.Equal(t, "20:00", n.PlayedTime.String)

	require.Equal(t, http.StatusSeeOther, f.post(t, "/admin/nights/2026-12-01/publish", "publish", url.Values{"released": {"0"}}).Code)
	require.Zero(t, f.night(t, "2026-12-01").Released)

	require.Equal(t, http.StatusSeeOther, f.post(t, "/admin/nights/2026-11-17/schedule", "schedule", url.Values{"cancelled": {"1"}}).Code)
	require.Equal(t, http.StatusUnprocessableEntity, f.post(t, "/admin/nights/2026-11-17/publish", "publish", publish).Code, "cancelled")
}

// Everything else is in order, so only the date or the cancelling refuses.
func TestPublishNeedsAPlayedNight(t *testing.T) {
	f := newAdmin(t)
	dbtest.Night(t, f.db, "2026-12-08", false, dbtest.Score{Team: "A", Points: 5})
	dbtest.Night(t, f.db, "2026-11-24", false, dbtest.Score{Team: "A", Points: 5})
	require.NoError(t, f.db.SetSchedule(t.Context(), dbsqlc.SetScheduleParams{Date: "2026-11-24", Cancelled: 1}))

	for date, why := range map[string]string{"2026-12-08": "on its date or later", "2026-11-24": "A cancelled night"} {
		w := f.post(t, "/admin/nights/"+date+"/publish", "publish", url.Values{"released": {"1"}, "finished": {"1"}})
		require.Equal(t, http.StatusUnprocessableEntity, w.Code)
		require.Regexp(t, `role="alert"[^>]*>[^<]*`+why, w.Body.String())
		require.Zero(t, f.night(t, date).Released)
	}
}

func TestPublishNeedsCompleteMusicAndANight(t *testing.T) {
	f := newAdmin(t)

	v := musicForm("Rain", "")
	v.Set("artist4", "")
	require.Equal(t, http.StatusSeeOther, f.post(t, "/admin/nights/2026-11-24/info", "info", v).Code)

	w := f.post(t, "/admin/nights/2026-11-24/publish", "publish", url.Values{"released": {"1"}})
	require.Equal(t, http.StatusUnprocessableEntity, w.Code, "song 4 has no artist: the site would not show it")
	require.Zero(t, f.night(t, "2026-11-24").Released)

	require.Equal(t, http.StatusUnprocessableEntity, f.post(t, "/admin/nights/2031-01-07/publish", "publish", url.Values{"released": {"0"}}).Code)
	_, err := f.db.GetNight(t.Context(), "2031-01-07")
	require.ErrorIs(t, err, sql.ErrNoRows, "unpublishing nothing creates nothing")
}

func TestNightPageIDsAreUnique(t *testing.T) {
	f := newAdmin(t)
	dbtest.Night(t, f.db, "2026-11-24", false, dbtest.Score{Team: "A", Points: 70}, dbtest.Score{Team: "B", Points: 70})

	page := f.get(t, "/admin/nights/2026-11-24").Body.String()
	seen := map[string]bool{}
	for _, m := range regexp.MustCompile(` id="([^"]+)"`).FindAllStringSubmatch(page, -1) {
		require.False(t, seen[m[1]], "duplicate id %q", m[1])
		seen[m[1]] = true
	}
}

func TestTiePick(t *testing.T) {
	f := newAdmin(t)
	dbtest.Night(t, f.db, "2026-11-24", false,
		dbtest.Score{Team: "A", Points: 70}, dbtest.Score{Team: "B", Points: 70},
		dbtest.Score{Team: "Too big", Points: 70, Big: true}, dbtest.Score{Team: "Too low", Points: 60})

	_, tie, ok := strings.Cut(f.get(t, "/admin/nights/2026-11-24").Body.String(), "Tie for first")
	require.True(t, ok)
	tie, _, _ = strings.Cut(tie, "</form>")
	require.Contains(t, tie, ">B</option>")

	for _, loser := range []string{"Too big", "Too low"} {
		id := strconv.FormatInt(dbtest.Team(t, f.db, loser), 10)
		require.NotContains(t, tie, ">"+loser+"</option>")
		require.Equal(t, http.StatusUnprocessableEntity, f.post(t, "/admin/nights/2026-11-24/tiebreak", "tiebreak", url.Values{"version": {f.version(t)}, "team": {id}}).Code, loser)
	}

	b := dbtest.Team(t, f.db, "B")
	require.Equal(t, http.StatusSeeOther, f.post(t, "/admin/nights/2026-11-24/tiebreak", "tiebreak", url.Values{"version": {f.version(t)}, "team": {strconv.FormatInt(b, 10)}}).Code)
	require.Equal(t, b, f.night(t, "2026-11-24").TiebreakTeamID.Int64)

	require.Equal(t, http.StatusSeeOther, f.post(t, "/admin/nights/2026-11-24/tiebreak", "tiebreak", url.Values{"version": {f.version(t)}, "team": {""}}).Code)
	require.False(t, f.night(t, "2026-11-24").TiebreakTeamID.Valid, "no pick: a shared win")

	// An unbroken tie publishes as a shared win.
	require.Equal(t, http.StatusSeeOther, f.post(t, "/admin/nights/2026-11-24/publish", "publish", url.Values{"released": {"1"}}).Code)

	require.Equal(t, http.StatusSeeOther, f.post(t, "/admin/nights/2026-11-24/publish", "publish", url.Values{"released": {"0"}}).Code)
	require.Equal(t, http.StatusSeeOther, f.post(t, "/admin/nights/2026-11-24/tiebreak", "tiebreak", url.Values{"version": {f.version(t)}, "team": {strconv.FormatInt(b, 10)}}).Code)
	require.Equal(t, http.StatusSeeOther, f.post(t, "/admin/nights/2026-11-24/delete-results", "delete-results", url.Values{"confirm": {"1"}}).Code)
	require.False(t, f.night(t, "2026-11-24").TiebreakTeamID.Valid, "deleting the scores clears the pick")
}

func TestCancelRules(t *testing.T) {
	f := newAdmin(t)
	dbtest.Night(t, f.db, "2026-11-24", false, dbtest.Score{Team: "Quizzly Bears", Points: 60})

	w := f.post(t, "/admin/nights/2026-11-24/schedule", "schedule", url.Values{"cancelled": {"1"}})
	require.Equal(t, http.StatusUnprocessableEntity, w.Code)
	require.Contains(t, w.Body.String(), "Delete them before you cancel it.")
	require.Zero(t, f.night(t, "2026-11-24").Cancelled)

	// A published music-only night: cancelling it must not leave it public.
	dbtest.Night(t, f.db, "2026-11-17", true)
	dbtest.Music(t, f.db, "2026-11-17", "Rain", 10)

	w = f.post(t, "/admin/nights/2026-11-17/schedule", "schedule", url.Values{"cancelled": {"1"}})
	require.Equal(t, http.StatusUnprocessableEntity, w.Code)
	require.Contains(t, w.Body.String(), "Unpublish it before you cancel it.")
}

func TestScheduleOverrideAndInherit(t *testing.T) {
	f := newAdmin(t)

	require.Equal(t, http.StatusSeeOther, f.post(t, "/admin/nights/2026-12-08/schedule", "schedule",
		url.Values{"room": {"Tuinzaal"}, "start": {""}}).Code)

	n := f.night(t, "2026-12-08")
	require.Equal(t, "Tuinzaal", n.Room.String)
	require.False(t, n.StartTime.Valid, "an empty field inherits the default")

	w := f.post(t, "/admin/nights/2026-12-09/schedule", "schedule", url.Values{"room": {"Tuinzaal"}})
	require.Equal(t, http.StatusUnprocessableEntity, w.Code, "a future Wednesday would be saved and shown nowhere")
	require.Contains(t, w.Body.String(), `value="Tuinzaal"`, "typed values stay")
}

func musicForm(theme, playlist string) url.Values {
	v := url.Values{"quizmaster": {"Sam"}, "theme": {theme}, "playlist": {playlist}}
	for i := 1; i <= 10; i++ {
		n := strconv.Itoa(i)
		v.Set("title"+n, "Song "+n)
		v.Set("artist"+n, "Artist "+n)
	}

	return v
}

func TestSaveMusic(t *testing.T) {
	f := newAdmin(t)

	require.Equal(t, http.StatusSeeOther, f.post(t, "/admin/nights/2026-11-24/info", "info", musicForm("Rain", "https://open.example/list")).Code)

	tracks, err := f.db.ListTracks(t.Context(), "2026-11-24")
	require.NoError(t, err)
	require.Len(t, tracks, 10)
	require.Equal(t, "Song 10", tracks[9].Title)

	bad := musicForm("Storms", "javascript:alert(1)")
	bad.Set("title3", "Changed")
	w := f.post(t, "/admin/nights/2026-11-24/info", "info", bad)
	require.Equal(t, http.StatusUnprocessableEntity, w.Code)
	require.Contains(t, w.Body.String(), `value="Changed"`, "typed songs stay")
	require.Contains(t, w.Body.String(), `value="Storms"`)

	tracks, err = f.db.ListTracks(t.Context(), "2026-11-24")
	require.NoError(t, err)
	require.Equal(t, "Song 3", tracks[2].Title, "a refused save rolls back")
}

func TestPlayedAndDelete(t *testing.T) {
	f := newAdmin(t)

	require.Equal(t, http.StatusSeeOther, f.post(t, "/admin/nights/2026-03-03/played", "played",
		url.Values{"venue": {"De Waag"}, "room": {"downstairs"}, "time": {"19:30"}}).Code)
	require.Equal(t, "De Waag", f.night(t, "2026-03-03").PlayedVenue.String)

	require.Equal(t, http.StatusUnprocessableEntity, f.post(t, "/admin/nights/2026-03-03/delete", "delete", nil).Code, "needs the box ticked")
	require.Equal(t, http.StatusSeeOther, f.post(t, "/admin/nights/2026-03-03/delete", "delete", url.Values{"confirm-night": {"1"}}).Code)

	_, err := f.db.GetNight(t.Context(), "2026-03-03")
	require.ErrorIs(t, err, sql.ErrNoRows)
}

func TestHtmxWriteRedirects(t *testing.T) {
	f := newAdmin(t)

	w := f.post(t, "/admin/settings", "settings", validSettings(), "HX-Request", "true", "HX-Request-Type", "partial")
	require.Equal(t, http.StatusOK, w.Code)
	require.Equal(t, "/admin/settings?saved=1", w.Header().Get("Hx-Redirect"))
}

func TestCents(t *testing.T) {
	for in, want := range map[string]int64{"3.50": 350, "3,5": 350, "€ 4": 400, "0": 0, "12.05": 1205} {
		got, err := cents(in)
		require.NoError(t, err, in)
		require.Equal(t, want, got, in)
	}

	for _, in := range []string{"", "-1", "3.505", "1e3", "1000"} {
		_, err := cents(in)
		require.Error(t, err, in)
	}
}

// The admin's writes reach warm public pages: Changed is wired to the cache.
func TestWritesReachPublicPages(t *testing.T) {
	d := dbtest.Open(t)
	dbtest.Night(t, d, "2026-11-24", true, dbtest.Score{Team: "Quizzly Bears", Points: 60})
	dbtest.Music(t, d, "2026-11-24", "Colours in the title", 10)
	dbtest.Night(t, d, "2026-11-30", false, dbtest.Score{Team: "Spoiler", Points: 80})
	dbtest.Music(t, d, "2026-11-30", "Secret theme", 10)

	set, err := static.Load()
	require.NoError(t, err)

	site := ui.Site{Assets: set, BaseURL: "https://quiz.example"}
	clock := func() time.Time { return now }

	srv, err := server.New(d, site, slog.New(slog.DiscardHandler), clock)
	require.NoError(t, err)

	pub := http.NewServeMux()
	srv.Public(muxFunc(pub.Handle))

	ah := New(d, site, srv.Changed, slog.New(slog.DiscardHandler), clock).Handler()

	get := func(target string, headers ...string) *httptest.ResponseRecorder {
		r := httptest.NewRequestWithContext(t.Context(), http.MethodGet, target, nil)
		for i := 0; i+1 < len(headers); i += 2 {
			r.Header.Set(headers[i], headers[i+1])
		}

		w := httptest.NewRecorder()
		pub.ServeHTTP(w, r)

		return w
	}
	post := func(target string, v url.Values) int {
		version, err := d.GetVersion(t.Context())
		require.NoError(t, err)
		v.Set("version", version)

		r := httptest.NewRequestWithContext(t.Context(), http.MethodPost, target, strings.NewReader(v.Encode()))
		r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		w := httptest.NewRecorder()
		ah.ServeHTTP(w, r)

		return w.Code
	}

	require.NotContains(t, get("/music").Body.String(), "Secret theme")

	require.Equal(t, http.StatusSeeOther, post("/admin/nights/2026-11-30/publish", url.Values{"form": {"publish"}, "released": {"1"}}))
	require.Contains(t, get("/music").Body.String(), "Secret theme")
	require.Equal(t, http.StatusOK, get("/rounds/2026-11-30").Code)

	old := get("/leaderboard").Header().Get("ETag")

	require.Equal(t, http.StatusSeeOther, post("/admin/nights/2026-11-30/publish", url.Values{"form": {"publish"}, "released": {"0"}}))
	require.NotContains(t, get("/music").Body.String(), "Secret theme")
	require.Equal(t, http.StatusNotFound, get("/rounds/2026-11-30").Code)
	require.Equal(t, http.StatusOK, get("/leaderboard", "If-None-Match", old).Code, "an old ETag gets the new page")

	// A round edited to nine songs leaves the archive at once.
	v := url.Values{"form": {"info"}, "theme": {"Colours in the title"}}
	for i := 1; i <= 9; i++ {
		v.Set("title"+strconv.Itoa(i), "T")
		v.Set("artist"+strconv.Itoa(i), "A")
	}

	require.Equal(t, http.StatusSeeOther, post("/admin/nights/2026-11-24/info", v))
	require.NotContains(t, get("/music").Body.String(), "Colours in the title")
}

type muxFunc func(string, http.Handler)

func (f muxFunc) Handle(p string, h http.Handler) { f(p, h) }

func TestScoresFormSaves(t *testing.T) {
	f := newAdmin(t)
	dbtest.Night(t, f.db, "2026-11-24", false, dbtest.Score{Team: "KWV", Points: 12})

	page := f.get(t, "/admin/nights/2026-11-24").Body.String()
	require.Contains(t, page, `name="name0" type="text" value="KWV"`, "stored results are prefilled")
	require.Contains(t, page, `<datalist id="team-names">`)

	w := f.post(t, "/admin/nights/2026-11-24/scores", "scores", url.Values{
		"version": {f.version(t)}, "rows": {"3"}, "filled": {"3"}, "rounds": {"2"}, "cap-1": {"10"}, "cap-2": {"12.5"},
		"name0": {"Geen Idee"}, "team0": {"new"}, "players0": {"4"}, "r0-1": {"9"}, "r0-2": {"8,5"},
		"name1": {"KWV"}, "total1": {"17"},
		"name2": {"Gone"}, "r2-1": {"3"}, "remove2": {"1"},
	})
	require.Equal(t, http.StatusSeeOther, w.Code, w.Body.String())
	require.Equal(t, 1, f.changed)

	rows, err := f.db.ListNightResultsFull(t.Context(), "2026-11-24")
	require.NoError(t, err)
	require.Len(t, rows, 2, "a removed row is skipped")
	require.Equal(t, "Geen Idee", rows[0].TeamName)
	require.Equal(t, int64(175), rows[0].Tenths)
	require.Equal(t, `[90,85]`, rows[0].Rounds.String)
	require.Equal(t, int64(4), rows[0].Players.Int64)
	require.Equal(t, int64(170), rows[1].Tenths)
	require.Equal(t, `[100,125]`, f.night(t, "2026-11-24").RoundCaps.String, "a cap may have a decimal")
}

func TestScoresFormRows(t *testing.T) {
	f := newAdmin(t)

	page := f.get(t, "/admin/nights/2026-11-24").Body.String()
	require.Contains(t, page, `name="name29"`, "an empty night offers a whole quiz of rows")
	require.NotContains(t, page, `name="name30"`)
	require.Contains(t, page, `name="rows" type="hidden" value="30"`)

	dbtest.Night(t, f.db, "2026-11-24", false, dbtest.Score{Team: "A", Points: 60})
	page = f.get(t, "/admin/nights/2026-11-24").Body.String()
	require.Contains(t, page, `name="name3"`, "a stored night offers a few more")
	require.NotContains(t, page, `name="name4"`)

	// show presses Show on page with the fields set as typed.
	show := func(page string, typed url.Values) string {
		v := formFields(t, page, "/admin/nights/2026-11-24/scores", "show")

		for k := range typed {
			v.Set(k, typed.Get(k))
		}

		w := f.raw(t, http.MethodPost, "/admin/nights/2026-11-24/scores", "application/x-www-form-urlencoded", strings.NewReader(v.Encode()))
		require.Equal(t, http.StatusOK, w.Code, w.Body.String())

		return w.Body.String()
	}

	shown := show(page, url.Values{"show-rows": {"40"}, "show-rounds": {"9"}, "name1": {"Typed"}})
	require.Contains(t, shown, `name="name39"`)
	require.NotContains(t, shown, `name="name40"`)
	require.Contains(t, shown, `name="rows" type="hidden" value="40"`)
	require.Contains(t, shown, `name="r0-9"`)
	require.Contains(t, shown, `name="name1" type="text" value="Typed"`, "Show keeps what was typed")
	require.Zero(t, f.changed, "Show saves nothing")
	require.Equal(t, int64(1), count(t, f, "2026-11-24"), "Show saves nothing")

	shown = show(shown, url.Values{"show-rows": {"1"}, "show-rounds": {"0"}, "r1-9": {"7"}})
	require.Contains(t, shown, `name="name1"`, "fewer rows never hide a typed one")
	require.Contains(t, shown, `name="r1-9" type="text" value="7"`, "nor a typed round")
	require.NotContains(t, shown, `name="name2"`)

	shown = show(shown, url.Values{"show-rows": {"100000"}, "show-rounds": {"100000"}})
	require.Contains(t, shown, `name="name199"`)
	require.NotContains(t, shown, `name="name200"`, "bounded")
	require.Contains(t, shown, `name="r0-30"`)
	require.NotContains(t, shown, `name="r0-31"`, "bounded")
}

// A sheet at the row limit gets no blank rows past it, so it still saves.
func TestScoresFormFull(t *testing.T) {
	f := newAdmin(t)

	full := make([]dbtest.Score, maxRows-2)
	for i := range full {
		full[i] = dbtest.Score{Team: "Team " + strconv.Itoa(i), Points: 5}
	}

	dbtest.Night(t, f.db, "2026-11-24", false, full...)

	page := f.get(t, "/admin/nights/2026-11-24").Body.String()
	require.Contains(t, page, `name="rows" type="hidden" value="200"`)

	v := formFields(t, page, "/admin/nights/2026-11-24/scores")
	w := f.raw(t, http.MethodPost, "/admin/nights/2026-11-24/scores", "application/x-www-form-urlencoded", strings.NewReader(v.Encode()))
	require.Equal(t, http.StatusSeeOther, w.Code, w.Body.String())
}

// The largest sheet the page offers fits the form's byte limit.
func TestScoresFormLargest(t *testing.T) {
	f := newAdmin(t)
	dbtest.Night(t, f.db, "2026-11-24", false)

	v := url.Values{"form": {"scores"}, "version": {f.version(t)}, "rows": {strconv.Itoa(maxRows)}, "rounds": {strconv.Itoa(maxRounds)}}
	for i := range maxRows {
		n := strconv.Itoa(i)
		v.Set("name"+n, strings.Repeat("é", quiz.MaxName-4)+n)
		v.Set("team"+n, "new")
		v.Set("players"+n, "100")

		for k := 1; k <= maxRounds; k++ {
			v.Set("r"+n+"-"+strconv.Itoa(k), "999.5")
		}
	}

	fillSheet(v)

	w := f.raw(t, http.MethodPost, "/admin/nights/2026-11-24/scores", "application/x-www-form-urlencoded", strings.NewReader(v.Encode()))
	require.Equal(t, http.StatusSeeOther, w.Code, w.Body.String())
	require.Equal(t, int64(maxRows), count(t, f, "2026-11-24"))
}

// A new night shows eight rounds to start with, but saves only those used.
func TestScoresFormNewNightRounds(t *testing.T) {
	const night = "/admin/nights/2026-11-24"

	f := newAdmin(t)

	page := f.get(t, "/admin/nights/2026-11-24").Body.String()
	require.Contains(t, page, `name="r0-8"`)
	require.Contains(t, page, `id="show-rounds" max="30" min="0"`)
	require.NotContains(t, page, "Merged or deleted", "only for a team that is gone")
	require.NotContains(t, page, night+`/delete"`, "nothing to delete yet")

	v := formFields(t, page, "/admin/nights/2026-11-24/scores")
	v.Set("name0", "A")
	v.Set("team0", "new")

	for k := 1; k <= 5; k++ {
		v.Set("r0-"+strconv.Itoa(k), "5")
	}

	w := f.raw(t, http.MethodPost, "/admin/nights/2026-11-24/scores", "application/x-www-form-urlencoded", strings.NewReader(v.Encode()))
	require.Equal(t, http.StatusSeeOther, w.Code, w.Body.String())
	require.Equal(t, "[100,100,100,100,100]", f.night(t, "2026-11-24").RoundCaps.String)

	page = f.get(t, "/admin/nights/2026-11-24").Body.String()
	require.Contains(t, page, `id="show-rounds" max="30" min="5"`)
	require.Contains(t, page, `<td class="p-1 px-2 text-right tabular-nums">25<`, "the total of round scores is shown")
	require.NotContains(t, page, `name="total0"`, "and not sent")
	require.Contains(t, page, `action="/admin/nights/2026-11-24/scores#scores"`, "a redraw lands on the sheet")

	require.Contains(t, page, night+`/delete"`)

	// A cell no save takes gives no total, not garbage.
	for typed, says := range map[string]string{"Inf": "is not a score", "99999": "Round 2: a score is 0 to"} {
		v = formFields(t, page, night+"/scores")
		v.Set("r0-2", typed)
		w = f.raw(t, http.MethodPost, night+"/scores", "application/x-www-form-urlencoded", strings.NewReader(v.Encode()))
		require.Equal(t, http.StatusUnprocessableEntity, w.Code, typed)
		require.Contains(t, w.Body.String(), says)

		again := formFields(t, w.Body.String(), night+"/scores")
		require.True(t, again.Has("total0"), "a total field instead")
		require.False(t, again.Has("sum0"))
	}
}

func TestScoresFormLargeTotal(t *testing.T) {
	f := newAdmin(t)
	_, rep := f.put(t, "2026-11-17", "", team{"config": team{"max_points": 500}, "teams": []team{newTeam("Big", 500, 500.5)}})
	require.True(t, rep.Saved)
	require.Contains(t, f.get(t, "/admin/nights/2026-11-17").Body.String(), `tabular-nums">1000.5<`, "as it may be typed back")
}

// formFields reads the fields a browser would submit from the form whose
// action is action.
func formFields(t *testing.T, page, action string, button ...string) url.Values {
	t.Helper()

	_, form, ok := strings.Cut(page, `action="`+action+`"`)
	if !ok { // an action with a fragment
		_, form, ok = strings.Cut(page, `action="`+action+`#`)
	}

	require.True(t, ok, action)
	form, _, ok = strings.Cut(form, "</form>")
	require.True(t, ok, action)

	// attr is an attribute's value, "" when absent.
	attr := func(tag, name string) string {
		m := regexp.MustCompile(`\s` + name + `=(?:"([^"]*)"|'([^']*)')`).FindStringSubmatch(tag)
		if m == nil {
			return ""
		}

		return html.UnescapeString(m[1] + m[2])
	}

	v := url.Values{}

	pressed := ""
	for _, tag := range regexp.MustCompile(`<button[^>]*>`).FindAllString(form, -1) {
		if attr(tag, "type") == "submit" && !strings.Contains(tag, " disabled") && (len(button) == 0 || attr(tag, "name") == button[0]) {
			pressed = tag
		}
	}

	if name := attr(pressed, "name"); name != "" {
		v.Set(name, attr(pressed, "value"))
	}

	for _, m := range regexp.MustCompile(`(?s)<textarea([^>]*)>(.*?)</textarea>`).FindAllStringSubmatch(form, -1) {
		v.Set(attr(m[1], "name"), html.UnescapeString(m[2]))
	}

	for _, tag := range regexp.MustCompile(`<input[^>]*>`).FindAllString(form, -1) {
		if attr(tag, "type") == "checkbox" && !strings.Contains(tag, " checked") {
			continue
		}

		v.Set(attr(tag, "name"), attr(tag, "value"))
	}

	for _, m := range regexp.MustCompile(`(?s)<select([^>]*)>(.*?)</select>`).FindAllStringSubmatch(form, -1) {
		opts := regexp.MustCompile(`<option[^>]*>`).FindAllString(m[2], -1)
		require.NotEmpty(t, opts)

		pick := opts[0]
		for _, o := range opts {
			if strings.Contains(o, " selected") {
				pick = o
			}
		}

		v.Set(attr(m[1], "name"), attr(pick, "value"))
	}

	return v
}

// Saving the form as shown changes nothing: unrecorded rounds, caps,
// players, raw names and totals-only rows all survive.
func TestScoresFormRoundTrip(t *testing.T) {
	f := newAdmin(t)
	ctx := t.Context()
	dbtest.Night(t, f.db, "2026-11-24", false)
	geen := dbtest.Team(t, f.db, "Geen Idee")
	kwv := dbtest.Team(t, f.db, "KWV")

	require.NoError(t, f.db.SetRoundCaps(ctx, dbsqlc.SetRoundCapsParams{Date: "2026-11-24", RoundCaps: sql.NullString{String: "[100,120,100]", Valid: true}}))
	require.NoError(t, f.db.InsertResult(ctx, dbsqlc.InsertResultParams{
		Date: "2026-11-24", TeamID: geen, Tenths: 175, Rounds: sql.NullString{String: "[90,null,85]", Valid: true},
		Players: sql.NullInt64{Int64: 7, Valid: true}, BigTeam: 1, RawName: "geen ide",
	}))
	require.NoError(t, f.db.InsertResult(ctx, dbsqlc.InsertResultParams{Date: "2026-11-24", TeamID: kwv, Tenths: 545, RawName: "K.W.V."}))

	before, err := f.db.ListNightResultsFull(ctx, "2026-11-24")
	require.NoError(t, err)

	v := formFields(t, f.get(t, "/admin/nights/2026-11-24").Body.String(), "/admin/nights/2026-11-24/scores")
	w := f.raw(t, http.MethodPost, "/admin/nights/2026-11-24/scores", "application/x-www-form-urlencoded", strings.NewReader(v.Encode()))
	require.Equal(t, http.StatusSeeOther, w.Code, w.Body.String())

	after, err := f.db.ListNightResultsFull(ctx, "2026-11-24")
	require.NoError(t, err)
	require.Equal(t, before, after)
	require.Equal(t, `[90,null,85]`, after[1].Rounds.String, "highest total first")
	require.Equal(t, "[100,120,100]", f.night(t, "2026-11-24").RoundCaps.String)
}

func TestScoresFormProblems(t *testing.T) {
	f := newAdmin(t)
	dbtest.Night(t, f.db, "2026-11-24", false, dbtest.Score{Team: "A", Points: 60})

	w := f.post(t, "/admin/nights/2026-11-24/scores", "scores", url.Values{
		"version": {f.version(t)}, "rows": {"2"}, "rounds": {"1"},
		"name0": {"A"}, "r0-1": {"5"},
		"name1": {"Nobody"}, "r1-1": {"4"},
	})
	require.Equal(t, http.StatusUnprocessableEntity, w.Code)
	require.Contains(t, w.Body.String(), "Row 2: No team has this name", "shown beside its row")
	require.Contains(t, w.Body.String(), `value="Nobody"`, "typed rows stay")
	require.NotContains(t, w.Body.String(), notPlayed)
	require.Zero(t, f.changed)

	rows, err := f.db.ListNightResults(t.Context(), "2026-11-24")
	require.NoError(t, err)
	require.Len(t, rows, 1)
	require.Equal(t, int64(600), rows[0].Tenths, "nothing stored")
}

func TestScoresFormStale(t *testing.T) {
	f := newAdmin(t)
	dbtest.Night(t, f.db, "2026-11-24", false, dbtest.Score{Team: "A", Points: 60})

	w := f.post(t, "/admin/nights/2026-11-24/scores", "scores", url.Values{
		"version": {"old"}, "rows": {"1"}, "rounds": {"1"}, "name0": {"A"}, "r0-1": {"5"},
	})
	require.Equal(t, http.StatusUnprocessableEntity, w.Code)
	require.Contains(t, w.Body.String(), "something changed elsewhere since this page was opened")
	require.Zero(t, f.changed)
	require.Equal(t, int64(1), count(t, f, "2026-11-24"))

	// The sheet comes back as typed, with the current version: saving it
	// again works.
	v := formFields(t, w.Body.String(), "/admin/nights/2026-11-24/scores")
	require.Equal(t, "5", v.Get("r0-1"))
	require.Equal(t, f.version(t), v.Get("version"))
	w = f.raw(t, http.MethodPost, "/admin/nights/2026-11-24/scores", "application/x-www-form-urlencoded", strings.NewReader(v.Encode()))
	require.Equal(t, http.StatusSeeOther, w.Code, w.Body.String())
}

// A stale save shows what the next save would replace, and the answer is on
// the sheet, where the browser lands.
func TestScoresFormStaleShowsStored(t *testing.T) {
	f := newAdmin(t)
	const target = "/admin/nights/2026-11-24/scores"

	send := func(v url.Values) *httptest.ResponseRecorder {
		return f.raw(t, http.MethodPost, target, "application/x-www-form-urlencoded", strings.NewReader(v.Encode()))
	}

	_, rep := f.put(t, "2026-11-24", "", team{"teams": []team{newTeam("A", 5, 7.5), newTeam("B", 6, 6), newTeam("Gone", 1, 1)}})
	require.True(t, rep.Saved)

	sheet := formFields(t, f.get(t, "/admin/nights/2026-11-24").Body.String(), target)

	// Someone else corrects A, removes Gone, adds C and raises a maximum.
	_, rep = f.put(t, "2026-11-24", "", team{
		"config": team{"round_max_points": team{"2": 12}},
		"teams":  []team{known("A", 9, 7.5), known("B", 6, 6), newTeam("C", 2, 2)},
	})
	require.True(t, rep.Saved)

	for name, v := range sheet {
		if v[0] == "7.5" {
			sheet.Set(name, "7,50") // the same score
		}
	}

	w := send(sheet)
	require.Equal(t, http.StatusUnprocessableEntity, w.Code)

	page := html.UnescapeString(w.Body.String())
	require.Contains(t, page, "Stored now: round 1: 9.")
	require.Equal(t, 1, strings.Count(page, "Stored now:"), "B is the same")
	require.Contains(t, page, "saving removes them unless you add them: C (round 1: 2, round 2: 2).")
	require.Contains(t, page, "not stored: Gone.")
	require.Contains(t, page, "Stored maximum now: round 2: 12.")

	_, after, ok := strings.Cut(page, `id="scores"`)
	require.True(t, ok)
	require.Contains(t, after, "Not saved:")
	require.Equal(t, 1, strings.Count(page, "Not saved:"))

	// Having seen it, saving again goes through, and "Saved." is in view.
	w = send(formFields(t, page, target))
	require.Equal(t, http.StatusSeeOther, w.Code, w.Body.String())
	require.Equal(t, "/admin/nights/2026-11-24?saved=1#top", w.Header().Get("Location"))
}

func TestScoresFormAnswersOnSheet(t *testing.T) {
	f := newAdmin(t)
	dbtest.Night(t, f.db, "2026-11-24", false, dbtest.Score{Team: "A", Points: 60})

	row := func() url.Values {
		return url.Values{"version": {f.version(t)}, "rows": {"1"}, "rounds": {"1"}, "name0": {"A"}, "r0-1": {"x"}}
	}

	w := f.post(t, "/admin/nights/2026-11-24/scores", "scores", row())
	_, after, _ := strings.Cut(w.Body.String(), `id="scores"`)
	require.Contains(t, after, "is not a score")

	show := row()
	show.Set("show", "1")
	show.Del("save")
	w = f.post(t, "/admin/nights/2026-11-24/scores", "scores", show)
	_, after, _ = strings.Cut(w.Body.String(), `id="scores"`)
	require.Contains(t, after, "Not saved yet.")

	// Cancelled since.
	require.Equal(t, http.StatusSeeOther, f.post(t, "/admin/nights/2026-11-17/schedule", "schedule", url.Values{"cancelled": {"1"}}).Code)

	v := row()
	v.Set("r0-1", "5")
	w = f.post(t, "/admin/nights/2026-11-17/scores", "scores", v)
	require.Equal(t, http.StatusUnprocessableEntity, w.Code)
	require.Contains(t, w.Body.String(), "a cancelled night none.")
}

// Names go as typed: an unchanged raw name is saved unchanged, and one the
// API accepted never blocks the form.
func TestScoresFormKeepsRawNames(t *testing.T) {
	f := newAdmin(t)
	ctx := t.Context()
	dbtest.Night(t, f.db, "2026-11-24", false)
	kwv := dbtest.Team(t, f.db, "KWV")
	allo := dbtest.Team(t, f.db, "Allo")
	long := strings.Repeat("x", quiz.MaxName)

	require.NoError(t, f.db.InsertResult(ctx, dbsqlc.InsertResultParams{Date: "2026-11-24", TeamID: kwv, Tenths: 50, RawName: " KWV "}))
	require.NoError(t, f.db.InsertResult(ctx, dbsqlc.InsertResultParams{Date: "2026-11-24", TeamID: allo, Tenths: 40, RawName: "'Allo 'Allo'"}))

	v := formFields(t, f.get(t, "/admin/nights/2026-11-24").Body.String(), "/admin/nights/2026-11-24/scores")
	require.Equal(t, "'Allo 'Allo'", v.Get("name1"), "apostrophes survive the page")
	w := f.raw(t, http.MethodPost, "/admin/nights/2026-11-24/scores", "application/x-www-form-urlencoded", strings.NewReader(v.Encode()))
	require.Equal(t, http.StatusSeeOther, w.Code, w.Body.String())

	rows, err := f.db.ListNightResultsFull(ctx, "2026-11-24")
	require.NoError(t, err)
	require.Equal(t, " KWV ", rows[0].RawName)
	require.Equal(t, "'Allo 'Allo'", rows[1].RawName)

	v = formFields(t, f.get(t, "/admin/nights/2026-11-24").Body.String(), "/admin/nights/2026-11-24/scores")
	v.Set("name0", long)
	w = f.raw(t, http.MethodPost, "/admin/nights/2026-11-24/scores", "application/x-www-form-urlencoded", strings.NewReader(v.Encode()))
	require.Equal(t, http.StatusSeeOther, w.Code, "the API's limit: "+w.Body.String())

	v = formFields(t, f.get(t, "/admin/nights/2026-11-24").Body.String(), "/admin/nights/2026-11-24/scores")
	v.Set("name0", long+"x")
	w = f.raw(t, http.MethodPost, "/admin/nights/2026-11-24/scores", "application/x-www-form-urlencoded", strings.NewReader(v.Encode()))
	require.Equal(t, http.StatusUnprocessableEntity, w.Code)
	require.Contains(t, w.Body.String(), "Row 1: The name is longer than 200")
}

func teamPath(id int64, action string) string {
	return "/admin/teams/" + strconv.FormatInt(id, 10) + "/" + action
}

// aliases maps each stored spelling to its team.
func aliases(t *testing.T, f *fixture) map[string]int64 {
	t.Helper()

	rows, err := f.db.ListAliases(t.Context())
	require.NoError(t, err)

	out := map[string]int64{}
	for _, r := range rows {
		out[r.Spelling] = r.TeamID
	}

	return out
}

func TestRenameKeepsAlias(t *testing.T) {
	f := newAdmin(t)
	id := dbtest.Team(t, f.db, "Quizzly Bears")

	require.Equal(t, http.StatusSeeOther, f.post(t, teamPath(id, "rename"), "rename", url.Values{"name": {" Quizzly Bears United "}}).Code)
	require.Equal(t, 1, f.changed)

	team, err := f.db.GetTeamByKey(t.Context(), "quizzly bears united")
	require.NoError(t, err)
	require.Equal(t, id, team.ID)
	require.Equal(t, "Quizzly Bears United", team.Name)
	require.Equal(t, map[string]int64{"quizzly bears": id}, aliases(t, f), "the old name still matches")

	require.Equal(t, http.StatusSeeOther, f.post(t, teamPath(id, "rename"), "rename", url.Values{"name": {"Quizzly Bears"}}).Code)
	require.Equal(t, map[string]int64{"quizzly bears united": id}, aliases(t, f), "an alias that becomes the name is dropped")

	require.Equal(t, http.StatusSeeOther, f.post(t, teamPath(id, "rename"), "rename", url.Values{"name": {"QUIZZLY Bears"}}).Code)
	team, err = f.db.GetTeamByKey(t.Context(), "quizzly bears")
	require.NoError(t, err)
	require.Equal(t, "QUIZZLY Bears", team.Name, "its own name in other letters")
	require.Equal(t, map[string]int64{"quizzly bears united": id}, aliases(t, f))
}

func TestRenameCollision(t *testing.T) {
	f := newAdmin(t)
	a := dbtest.Team(t, f.db, "A")
	b := dbtest.Team(t, f.db, "B")
	require.NoError(t, f.db.InsertAlias(t.Context(), dbsqlc.InsertAliasParams{Spelling: "bee", TeamID: b}))

	for _, name := range []string{"b", "Bee", " "} {
		w := f.post(t, teamPath(a, "rename"), "rename", url.Values{"name": {name}})
		require.Equal(t, http.StatusUnprocessableEntity, w.Code, name)
		require.Contains(t, w.Body.String(), `role="alert"`)

		if name == " " {
			require.Contains(t, w.Body.String(), "Name is required")
		}
	}

	require.Zero(t, f.changed)

	team, err := f.db.GetTeamByKey(t.Context(), "a")
	require.NoError(t, err)
	require.Equal(t, a, team.ID)
}

func TestAliasAddRemove(t *testing.T) {
	f := newAdmin(t)
	a := dbtest.Team(t, f.db, "Quizzly Bears")
	dbtest.Team(t, f.db, "Other")

	require.Equal(t, http.StatusSeeOther, f.post(t, teamPath(a, "alias"), "alias", url.Values{"spelling": {"QUIZZLY  BARES"}}).Code)
	require.Equal(t, map[string]int64{"quizzly bares": a}, aliases(t, f))
	require.Contains(t, f.get(t, "/admin/teams").Body.String(), "quizzly bares")

	for _, s := range []string{"quizzly  bears", "Other", ""} {
		require.Equal(t, http.StatusUnprocessableEntity, f.post(t, teamPath(a, "alias"), "alias", url.Values{"spelling": {s}}).Code, s)
	}

	require.Equal(t, http.StatusSeeOther, f.post(t, teamPath(a, "unalias"), "unalias", url.Values{"spelling": {"quizzly bares"}}).Code)
	require.Empty(t, aliases(t, f))
	require.Equal(t, 2, f.changed)

	w := f.post(t, teamPath(a, "unalias"), "unalias", url.Values{"spelling": {"quizzly bares"}})
	require.Equal(t, http.StatusUnprocessableEntity, w.Code, "nothing to remove")
	require.Contains(t, w.Body.String(), "no such spelling")
}

// elem-go takes a value wrapped in apostrophes for one already quoted; the
// page must still post it back as stored.
func TestQuotedValues(t *testing.T) {
	f := newAdmin(t)
	a := dbtest.Team(t, f.db, "'t Is Wat'")

	require.Equal(t, http.StatusSeeOther, f.post(t, teamPath(a, "alias"), "alias", url.Values{"spelling": {"'allo allo'"}}).Code)
	require.Equal(t, map[string]int64{"'allo allo'": a}, aliases(t, f))

	page := f.get(t, "/admin/teams").Body.String()
	require.Equal(t, "'t Is Wat'", formFields(t, page, teamPath(a, "rename")).Get("name"))

	v := formFields(t, page, teamPath(a, "unalias"))
	require.Equal(t, "'allo allo'", v.Get("spelling"))
	w := f.raw(t, http.MethodPost, teamPath(a, "unalias"), "application/x-www-form-urlencoded", strings.NewReader(v.Encode()))
	require.Equal(t, http.StatusSeeOther, w.Code, w.Body.String())
	require.Empty(t, aliases(t, f))
}

func TestMergeMovesEverything(t *testing.T) {
	f := newAdmin(t)
	dbtest.Night(t, f.db, "2026-11-24", false, dbtest.Score{Team: "Bears", Points: 70}, dbtest.Score{Team: "C", Points: 70})
	dbtest.Night(t, f.db, "2026-11-17", false, dbtest.Score{Team: "Quizzly Bears", Points: 50})

	from := dbtest.Team(t, f.db, "Bears")
	into := dbtest.Team(t, f.db, "Quizzly Bears")
	require.NoError(t, f.db.SetTiebreak(t.Context(), dbsqlc.SetTiebreakParams{Date: "2026-11-24", TiebreakTeamID: sql.NullInt64{Int64: from, Valid: true}}))
	require.NoError(t, f.db.InsertAlias(t.Context(), dbsqlc.InsertAliasParams{Spelling: "beers", TeamID: from}))

	w := f.post(t, teamPath(into, "merge"), "merge", url.Values{"from": {"Bears"}})
	require.Equal(t, http.StatusUnprocessableEntity, w.Code, "needs the box ticked")
	require.Contains(t, w.Body.String(), "merge Bears into Quizzly Bears", "names what would merge")
	require.Zero(t, f.changed)
	require.Equal(t, from, f.night(t, "2026-11-24").TiebreakTeamID.Int64, "nothing moved")

	w = f.post(t, teamPath(into, "merge"), "merge", url.Values{"from": {"Bears"}, "confirm": {"1"}})
	require.Equal(t, http.StatusSeeOther, w.Code, w.Body.String())
	require.Equal(t, 1, f.changed)

	rows, err := f.db.ListNightResults(t.Context(), "2026-11-24")
	require.NoError(t, err)
	require.Len(t, rows, 2)
	require.Contains(t, []int64{rows[0].TeamID, rows[1].TeamID}, into)

	require.Equal(t, into, f.night(t, "2026-11-24").TiebreakTeamID.Int64)

	require.Equal(t, map[string]int64{"beers": into, "bears": into}, aliases(t, f))

	_, err = f.db.GetTeamByKey(t.Context(), "bears")
	require.ErrorIs(t, err, sql.ErrNoRows)
}

func TestMergeRefusesSharedNight(t *testing.T) {
	f := newAdmin(t)
	dbtest.Night(t, f.db, "2026-11-24", false, dbtest.Score{Team: "A", Points: 70}, dbtest.Score{Team: "B", Points: 60})

	a := dbtest.Team(t, f.db, "A")

	w := f.post(t, teamPath(a, "merge"), "merge", url.Values{"from": {"B"}, "confirm": {"1"}})
	require.Equal(t, http.StatusUnprocessableEntity, w.Code)
	require.Contains(t, w.Body.String(), "2026-11-24")

	require.Equal(t, http.StatusUnprocessableEntity, f.post(t, teamPath(a, "merge"), "merge", url.Values{"from": {"A"}, "confirm": {"1"}}).Code, "not into itself")
	require.Contains(t, f.post(t, teamPath(a, "merge"), "merge", url.Values{"from": {"A"}, "confirm": {"1"}}).Body.String(), "cannot be merged into itself")

	for target, want := range map[string]string{teamPath(a, "merge"): "No team is called Nobody.", teamPath(9999, "merge"): "There is no such team."} {
		w = f.post(t, target, "merge", url.Values{"from": {"Nobody"}, "confirm": {"1"}})
		require.Equal(t, http.StatusUnprocessableEntity, w.Code)
		require.Contains(t, w.Body.String(), want)
	}

	require.Equal(t, http.StatusNotFound, f.post(t, "/admin/teams/x/merge", "merge", url.Values{"from": {"B"}, "confirm": {"1"}}).Code)
	require.Zero(t, f.changed)
	require.Equal(t, int64(2), count(t, f, "2026-11-24"))
}

// A dry run approved before an admin edit may say something else after
// it, so every edit stales every dry run, new nights' included.
func TestEditsStaleDryRuns(t *testing.T) {
	f := newAdmin(t)
	dbtest.Night(t, f.db, "2026-11-24", true, dbtest.Score{Team: "X", Points: 50}, dbtest.Score{Team: "Y", Points: 50})
	dbtest.Night(t, f.db, "2026-11-17", false, dbtest.Score{Team: "Z", Points: 50})
	x := dbtest.Team(t, f.db, "X")

	a := dbtest.Team(t, f.db, "A")
	dbtest.Team(t, f.db, "B")

	edits := []struct {
		path, form string
		v          url.Values
	}{
		{teamPath(a, "rename"), "rename", url.Values{"name": {"Aa"}}},
		{teamPath(a, "alias"), "alias", url.Values{"spelling": {"ay"}}},
		{teamPath(a, "unalias"), "unalias", url.Values{"spelling": {"ay"}}},
		{teamPath(a, "merge"), "merge", url.Values{"from": {"B"}, "confirm": {"1"}}},
		{"/admin/nights/2026-11-24/tiebreak", "tiebreak", url.Values{"team": {strconv.FormatInt(x, 10)}}},
		{"/admin/nights/2026-11-24/publish", "publish", url.Values{"released": {"0"}}},
		{"/admin/nights/2026-11-24/schedule", "schedule", nil},
		{"/admin/nights/2026-11-17/delete-results", "delete-results", url.Values{"confirm": {"1"}}},
		{"/admin/nights/2026-11-17/delete", "delete", url.Values{"confirm-night": {"1"}}},
	}
	for _, e := range edits {
		before := f.version(t)
		require.Equal(t, http.StatusSeeOther, f.post(t, e.path, e.form, e.v).Code, e.form)
		require.NotEqual(t, before, f.version(t), e.form)
	}
}

// Aliases are suggested as a sheet wrote them, not as their folded key,
// since a pick is saved as the raw name.
func TestScoresFormSuggestsAliases(t *testing.T) {
	f := newAdmin(t)
	ctx := t.Context()
	dbtest.Night(t, f.db, "2026-11-24", false)
	id := dbtest.Team(t, f.db, "Top 10 or nothing")
	require.NoError(t, f.db.InsertAlias(ctx, dbsqlc.InsertAliasParams{Spelling: "top 9 or nothing", TeamID: id}))
	require.NoError(t, f.db.InsertResult(ctx, dbsqlc.InsertResultParams{Date: "2026-11-24", TeamID: id, Tenths: 50, RawName: "Top 9 or Nothing"}))

	require.NoError(t, f.db.InsertResult(ctx, dbsqlc.InsertResultParams{Date: "2026-11-24", TeamID: dbtest.Team(t, f.db, "Alpha"), Tenths: 40, RawName: "Alhpa"}))

	page := f.get(t, "/admin/nights/2026-11-24").Body.String()
	require.NotContains(t, page, `<option value="Alhpa">`, "a typo picked once is no alias")
	require.Contains(t, page, `<option value="Top 9 or Nothing">`)
	require.NotContains(t, page, `<option value="top 9 or nothing">`)
}

// A name typed in the admin is one an upload could send.
func TestTeamNamesMeetUploadRules(t *testing.T) {
	f := newAdmin(t)
	a := dbtest.Team(t, f.db, "A")

	require.Equal(t, http.StatusUnprocessableEntity, f.post(t, teamPath(a, "rename"), "rename", url.Values{"name": {"A\u202eB"}}).Code)
	require.Equal(t, http.StatusUnprocessableEntity, f.post(t, teamPath(a, "alias"), "alias", url.Values{"spelling": {"A\u202eB"}}).Code)
	require.Zero(t, f.changed)

	require.Equal(t, http.StatusSeeOther, f.post(t, teamPath(a, "rename"), "rename", url.Values{"name": {"Geen   Idee"}}).Code)

	team, err := f.db.GetTeam(t.Context(), a)
	require.NoError(t, err)
	require.Equal(t, "Geen Idee", team.Name)
}

func TestDeleteTeam(t *testing.T) {
	f := newAdmin(t)
	dbtest.Night(t, f.db, "2026-11-24", false, dbtest.Score{Team: "A", Points: 70})
	a, unused := dbtest.Team(t, f.db, "A"), dbtest.Team(t, f.db, "Typo")

	page := f.get(t, "/admin/teams").Body.String()
	require.Contains(t, page, teamPath(unused, "delete"))
	require.NotContains(t, page, teamPath(a, "delete"))

	require.Equal(t, http.StatusUnprocessableEntity, f.post(t, teamPath(a, "delete"), "delete", nil).Code, "it has played")
	require.Equal(t, http.StatusSeeOther, f.post(t, teamPath(unused, "delete"), "delete", nil).Code)

	_, err := f.db.GetTeam(t.Context(), unused)
	require.ErrorIs(t, err, sql.ErrNoRows)
	require.Equal(t, int64(1), count(t, f, "2026-11-24"))
}

func TestDeleteResultsDropsCaps(t *testing.T) {
	f := newAdmin(t)
	_, rep := f.put(t, "2026-11-24", "", team{"config": team{"rounds": 8, "max_points": 15}, "teams": []team{newTeam("A", 5)}})
	require.True(t, rep.Saved)
	require.Equal(t, http.StatusSeeOther, f.post(t, "/admin/nights/2026-11-24/delete-results", "delete-results", url.Values{"confirm": {"1"}}).Code)

	_, rep = f.put(t, "2026-11-24", "", team{"teams": []team{known("A", 5, 6)}})
	require.Equal(t, []float64{10, 10}, rep.Caps)
}

// A removed row leaves no round behind.
func TestScoresFormRemovedRowRounds(t *testing.T) {
	f := newAdmin(t)
	w := f.post(t, "/admin/nights/2026-11-24/scores", "scores", url.Values{
		"version": {f.version(t)}, "rows": {"2"}, "filled": {"2"}, "rounds": {"8"},
		"name0": {"A"}, "team0": {"new"}, "r0-1": {"5"}, "name1": {"B"}, "r1-8": {"5"}, "remove1": {"1"},
	})
	require.Equal(t, http.StatusSeeOther, w.Code, w.Body.String())
	require.Equal(t, "[100]", f.night(t, "2026-11-24").RoundCaps.String)
}

// A pick answers the tie its page showed, not one that came after.
func TestTiePickStale(t *testing.T) {
	f := newAdmin(t)
	dbtest.Night(t, f.db, "2026-11-24", false, dbtest.Score{Team: "A", Points: 7}, dbtest.Score{Team: "B", Points: 7}, dbtest.Score{Team: "C", Points: 5})
	a, c := dbtest.Team(t, f.db, "A"), dbtest.Team(t, f.db, "C")

	const target = "/admin/nights/2026-11-24/tiebreak"

	old := formFields(t, f.get(t, "/admin/nights/2026-11-24").Body.String(), target)
	old.Set("team", strconv.FormatInt(a, 10))

	_, rep := f.put(t, "2026-11-24", "", team{"tiebreak_team_id": c, "teams": []team{known("A", 8), known("B", 7), known("C", 8)}})
	require.True(t, rep.Saved)

	require.Equal(t, http.StatusUnprocessableEntity, f.post(t, target, "tiebreak", old).Code)
	require.Equal(t, http.StatusUnprocessableEntity, f.post(t, target, "tiebreak", url.Values{"version": {f.version(t)}}).Code, "no team field is not no pick")
	require.Equal(t, c, f.night(t, "2026-11-24").TiebreakTeamID.Int64)
}

// A team merged away since the page was opened must be picked again, not
// matched by name to some other team.
func TestScoresFormMergedPick(t *testing.T) {
	f := newAdmin(t)
	alpha, gamma := dbtest.Team(t, f.db, "Alpha"), dbtest.Team(t, f.db, "Gamma")
	dbtest.Team(t, f.db, "Beta")

	row := known("Beta", 5)
	row["match"] = team{"team_id": alpha}
	_, rep := f.put(t, "2026-11-24", "", team{"teams": []team{row}})
	require.True(t, rep.Saved)

	const target = "/admin/nights/2026-11-24/scores"

	send := func(page string) *httptest.ResponseRecorder {
		return f.raw(t, http.MethodPost, target, "application/x-www-form-urlencoded", strings.NewReader(formFields(t, page, target).Encode()))
	}

	page := f.get(t, "/admin/nights/2026-11-24").Body.String()
	require.Equal(t, http.StatusSeeOther, f.post(t, teamPath(gamma, "merge"), "merge", url.Values{"from": {"alpha"}, "confirm": {"1"}}).Code)

	w := send(page)
	require.Equal(t, http.StatusUnprocessableEntity, w.Code)
	require.Contains(t, w.Body.String(), "saving removes them unless you add them: Beta (Gamma) (round 1: ")
	require.Contains(t, w.Body.String(), "Merged or deleted: pick again")

	w = send(w.Body.String())
	require.Equal(t, http.StatusUnprocessableEntity, w.Code)
	require.Contains(t, w.Body.String(), "The picked team does not exist.")
	require.Contains(t, w.Body.String(), "See row 1.")

	rows, err := f.db.ListNightResults(t.Context(), "2026-11-24")
	require.NoError(t, err)
	require.Equal(t, gamma, rows[0].TeamID)
}

func TestScoresFormStaleRounds(t *testing.T) {
	f := newAdmin(t)
	_, rep := f.put(t, "2026-11-24", "", team{"teams": []team{newTeam("A", 5)}})
	require.True(t, rep.Saved)

	const target = "/admin/nights/2026-11-24/scores"

	page := f.get(t, "/admin/nights/2026-11-24").Body.String()
	_, rep = f.put(t, "2026-11-24", "", team{"config": team{"rounds": 2, "round_max_points": team{"2": 12}}, "teams": []team{known("A", 5)}})
	require.True(t, rep.Saved)

	w := f.raw(t, http.MethodPost, target, "application/x-www-form-urlencoded", strings.NewReader(formFields(t, page, target).Encode()))
	require.Equal(t, http.StatusUnprocessableEntity, w.Code)
	require.Contains(t, w.Body.String(), "Stored rounds now: 2; saving makes it 1.")
	require.Contains(t, w.Body.String(), "Stored maximum now: round 2: 12.")

	// A round only the sheet has is stored with no maximum at all.
	longer := url.Values{"version": {"old"}, "rows": {"1"}, "rounds": {"3"}, "name0": {"A"}, "r0-1": {"5"}, "cap-2": {"12"}, "cap-3": {"15"}}
	w = f.post(t, target, "scores", longer)
	require.Contains(t, w.Body.String(), "Stored rounds now: 2; saving makes it 3.")
	require.NotContains(t, w.Body.String(), "Stored maximum now")

	// Nor has a new night, which only offers some.
	w = f.post(t, "/admin/nights/2026-11-17/scores", "scores", longer)
	require.Contains(t, w.Body.String(), "Stored rounds now: 0; saving makes it 3.")
	require.NotContains(t, w.Body.String(), "Stored maximum now")
}

// Scores without a name, and a row lost on the way, are refused: only Remove
// takes a team off.
func TestScoresFormNeverDropsRows(t *testing.T) {
	f := newAdmin(t)
	dbtest.Night(t, f.db, "2026-11-24", true, dbtest.Score{Team: "A", Points: 60}, dbtest.Score{Team: "B", Points: 50})

	const target = "/admin/nights/2026-11-24/scores"

	page := f.get(t, "/admin/nights/2026-11-24").Body.String()
	require.Contains(t, page, "saving changes the site at once")

	send := func(edit func(url.Values)) *httptest.ResponseRecorder {
		v := formFields(t, page, target)
		edit(v)

		return f.raw(t, http.MethodPost, target, "application/x-www-form-urlencoded", strings.NewReader(v.Encode()))
	}

	w := send(func(v url.Values) { v.Set("name1", "") })
	require.Equal(t, http.StatusUnprocessableEntity, w.Code)
	require.Contains(t, w.Body.String(), "Row 2: The name is empty.")

	// Nor does emptying the whole row.
	w = send(func(v url.Values) {
		for name := range v {
			if strings.HasSuffix(name, "1") && !strings.HasPrefix(name, "cap") {
				v.Set(name, "")
			}
		}
	})
	require.Equal(t, http.StatusUnprocessableEntity, w.Code)
	require.Contains(t, w.Body.String(), "Row 2: The name is empty.")

	// A field lost on the way makes the form unreadable, to save or to show.
	for _, show := range []string{"", "1"} {
		w = send(func(v url.Values) {
			if show != "" {
				v.Set("show", show)
				v.Del("save")
			}

			for name := range v {
				if name == "name4" || name == "team4" || name == "players4" || name == "total4" {
					v.Del(name)
				}
			}
		})
		require.Equal(t, http.StatusBadRequest, w.Code)
	}

	require.Contains(t, page, `name="remove1" type="checkbox"`)
	require.Equal(t, int64(2), count(t, f, "2026-11-24"))

	w = send(func(v url.Values) { v.Set("remove1", "1") })
	require.Equal(t, http.StatusSeeOther, w.Code, w.Body.String())
	require.Equal(t, int64(1), count(t, f, "2026-11-24"))
}

// A sheet with its rounds cleared saves totals and no rounds.
func TestScoresFormClearsRounds(t *testing.T) {
	f := newAdmin(t)
	_, rep := f.put(t, "2026-11-24", "", team{"config": team{"max_points": 15}, "teams": []team{newTeam("A", 5)}})
	require.True(t, rep.Saved)

	w := f.post(t, "/admin/nights/2026-11-24/scores", "scores", url.Values{
		"version": {f.version(t)}, "rows": {"1"}, "rounds": {"1"}, "cap-1": {""}, "name0": {"A"}, "r0-1": {""}, "total0": {"50"},
	})
	require.Equal(t, http.StatusSeeOther, w.Code, w.Body.String())
	require.Equal(t, "[]", f.night(t, "2026-11-24").RoundCaps.String)
}

// A round with only a maximum is a round; a maximum of 0 is none.
func TestScoresFormMaximums(t *testing.T) {
	f := newAdmin(t)
	dbtest.Team(t, f.db, "A")

	sheet := url.Values{"rows": {"1"}, "rounds": {"3"}, "cap-1": {""}, "cap-2": {"12"}, "cap-3": {""}, "name0": {"A"}, "r0-1": {"5"}}
	require.Equal(t, http.StatusSeeOther, f.post(t, "/admin/nights/2026-11-24/scores", "scores", sheet).Code)
	require.Equal(t, "[100,120]", f.night(t, "2026-11-24").RoundCaps.String)

	sheet.Set("version", f.version(t))
	sheet.Set("cap-2", "0")
	w := f.post(t, "/admin/nights/2026-11-24/scores", "scores", sheet)
	require.Equal(t, http.StatusUnprocessableEntity, w.Code)
	require.Contains(t, w.Body.String(), "Round 2: the maximum must be more than 0.")
}

// Problems go beside their rows as the sheet counts them, each row named
// once; what is about no row goes on top.
func TestScoresFormProblemRows(t *testing.T) {
	const night = "/admin/nights/2026-11-24"

	f := newAdmin(t)
	dbtest.Night(t, f.db, "2026-11-24", false, dbtest.Score{Team: "A", Points: 60})
	page := f.get(t, night).Body.String()

	sheet := formFields(t, page, night+"/scores")
	sheet.Set("remove0", "1")

	all := f.post(t, night+"/scores", "scores", sheet).Body.String()
	require.Contains(t, all, "Nothing was saved. Enter at least one team.")

	sheet.Set("name1", "Nobody")
	sheet.Set("total1", "99999")

	one := f.post(t, night+"/scores", "scores", sheet).Body.String()
	require.Regexp(t, "Row 2: No team has this name[^<]* A score is 0 to", one)
	require.Regexp(t, `role="alert"[^>]*>Nothing was saved\. See row 2\.<`, one)
}

// Show fits the sheet to the size asked for, but keeps what is typed.
func TestScoresFormShrinks(t *testing.T) {
	const night = "/admin/nights/2026-11-24"

	f := newAdmin(t)
	page := f.get(t, night).Body.String()

	for typed, want := range map[string]string{"": "2", "cap-4": "4", "r0-6": "6"} {
		sheet := formFields(t, page, night+"/scores", "show")
		sheet.Set("name0", "A")
		sheet.Set("show-rounds", "2")

		if typed != "" {
			sheet.Set(typed, "9")
		}

		w := f.post(t, night+"/scores", "scores", sheet)
		require.Equal(t, http.StatusOK, w.Code)
		require.Regexp(t, `role="status">Not saved yet\.<`, w.Body.String(), "news, not a problem")

		again := formFields(t, w.Body.String(), night+"/scores", "show")
		require.Equal(t, want, again.Get("rounds"), typed)
		require.Equal(t, http.StatusOK, f.post(t, night+"/scores", "scores", again).Code, "has the fields of its size")
	}
}

// What a stale save says about a sheet with one thing changed, or nothing.
func TestScoresFormStaleSays(t *testing.T) {
	const night = "/admin/nights/2026-11-24"

	f := newAdmin(t)
	dbtest.Team(t, f.db, "Beta")

	row := team{"name": "Alpha", "total": 8, "players": 4, "match": team{"new": true}}
	_, rep := f.put(t, "2026-11-24", "", team{"teams": []team{row}})
	require.True(t, rep.Saved)

	page := f.get(t, night).Body.String()

	for field, tt := range map[string]struct{ typed, says string }{
		"":         {"", "saving again replaces it. Your sheet is the same as what is stored.<"},
		"players0": {"5", "Row 1: Stored now: players: 4.<"},
		"total0":   {"9", "Row 1: Stored now: total: 8.<"},
		"name0":    {"Beta", `Row 1: Stored now: name: "Alpha".<`}, // the pick decides
	} {
		sheet := formFields(t, page, night+"/scores")
		sheet.Set("version", "old")

		if field != "" {
			sheet.Set(field, tt.typed)
		}

		says := html.UnescapeString(f.post(t, night+"/scores", "scores", sheet).Body.String())
		require.Contains(t, says, tt.says)
		require.NotContains(t, says, "saving removes")
		require.Equal(t, field == "", strings.Contains(says, "is the same as what is stored"))
	}
}

func TestScoresFormSuggestsUnusedAlias(t *testing.T) {
	f := newAdmin(t)
	a := dbtest.Team(t, f.db, "Alpha")
	require.Equal(t, http.StatusSeeOther, f.post(t, teamPath(a, "alias"), "alias", url.Values{"spelling": {"Bravo"}}).Code)
	require.Contains(t, f.get(t, "/admin/nights/2026-11-24").Body.String(), `<option value="bravo">`)
}

// What was confirmed on an old page is not done to what came after.
func TestOldPagesDoNotAct(t *testing.T) {
	f := newAdmin(t)
	dbtest.Night(t, f.db, "2026-11-24", false, dbtest.Score{Team: "A", Points: 5})
	dbtest.Night(t, f.db, "2026-11-17", false, dbtest.Score{Team: "B", Points: 5})
	a := dbtest.Team(t, f.db, "A")

	night, teams := f.get(t, "/admin/nights/2026-11-24").Body.String(), f.get(t, "/admin/teams").Body.String()
	_, rep := f.put(t, "2026-11-24", "", team{"teams": []team{newTeam("C", 9)}})
	require.True(t, rep.Saved)

	for _, tt := range []struct{ page, path, box string }{
		{night, "/admin/nights/2026-11-24/publish", "finished"},
		{night, "/admin/nights/2026-11-24/delete-results", "confirm"},
		{night, "/admin/nights/2026-11-24/delete", "confirm-night"},
		{teams, teamPath(a, "merge"), "confirm"},
		{teams, teamPath(a, "rename"), ""},
	} {
		v := formFields(t, tt.page, tt.path)
		v.Set(tt.box, "1")

		if v.Has("from") {
			v.Set("from", "B")
		}

		w := f.raw(t, http.MethodPost, tt.path, "application/x-www-form-urlencoded", strings.NewReader(v.Encode()))
		require.Equal(t, http.StatusUnprocessableEntity, w.Code, tt.path)
		require.Contains(t, w.Body.String(), "changed elsewhere", tt.path)
	}

	require.Equal(t, rep.Version, f.version(t), "nothing was written")

	// Typed text is never refused for it.
	w := f.raw(t, http.MethodPost, "/admin/nights/2026-11-24/info", "application/x-www-form-urlencoded",
		strings.NewReader(formFields(t, night, "/admin/nights/2026-11-24/info").Encode()))
	require.Equal(t, http.StatusSeeOther, w.Code)
}

// A redrawn sheet hides what is stored, so its page has no form that acts on it.
func TestScoresFormUnsavedDoesNotAct(t *testing.T) {
	const night = "/admin/nights/2026-11-24"

	f := newAdmin(t)
	a, b := dbtest.Team(t, f.db, "A"), dbtest.Team(t, f.db, "B")
	dbtest.Night(t, f.db, "2026-11-24", false, dbtest.Score{Team: "A", Points: 5}, dbtest.Score{Team: "B", Points: 5})
	require.NotEqual(t, a, b)

	sheet := formFields(t, f.get(t, night).Body.String(), night+"/scores")
	_, rep := f.put(t, "2026-11-24", "", team{"teams": []team{known("A", 9), known("B", 9)}})
	require.True(t, rep.Saved)

	acts := []string{"/publish", "/tiebreak", "/delete-results", "/delete"}
	page := f.get(t, night).Body.String()

	for _, act := range acts {
		require.Contains(t, page, `action="`+night+act+`"`)
	}

	send := func(v url.Values) string {
		return f.raw(t, http.MethodPost, night+"/scores", "application/x-www-form-urlencoded", strings.NewReader(v.Encode())).Body.String()
	}

	// Refused as stale, the sheet takes the fresh version; Show passes it on.
	stale := send(sheet)
	require.Contains(t, stale, "changed elsewhere")

	again := formFields(t, stale, night+"/scores", "show")
	require.Equal(t, f.version(t), again.Get("version"))

	for _, page := range []string{stale, send(again)} {
		for _, act := range acts {
			require.NotContains(t, page, `action="`+night+act+`"`)
		}
	}
}

// A refused edit hides what is stored, so the page cannot publish it.
func TestRefusedMusicDoesNotAct(t *testing.T) {
	const night = "/admin/nights/2026-11-24"

	f := newAdmin(t)
	alpha := dbtest.Team(t, f.db, "Alpha")
	dbtest.Night(t, f.db, "2026-11-24", false, dbtest.Score{Team: "Alpha", Points: 5}, dbtest.Score{Team: "Beta", Points: 5})
	require.NoError(t, f.db.SetTiebreak(t.Context(), dbsqlc.SetTiebreakParams{Date: "2026-11-24", TiebreakTeamID: sql.NullInt64{Int64: alpha, Valid: true}}))
	require.Equal(t, http.StatusSeeOther, f.post(t, night+"/info", "info", musicForm("Fresh", "")).Code)

	w := f.post(t, night+"/info", "info", url.Values{"playlist": {"ftp://x"}})
	require.Equal(t, http.StatusUnprocessableEntity, w.Code)

	page := w.Body.String()
	require.NotContains(t, page, "Fresh")
	require.NotContains(t, page, `action="`+night+`/publish"`)
	require.NotContains(t, page, `action="`+night+`/delete"`)
	require.Contains(t, page, `href="`+night+`"`, "the way back to what is stored")
	require.Contains(t, page, "Alpha is picked as the winner of the tie")
}

// What a stale sheet would undo is on it: the scores of a row it removes,
// and a pick made since.
func TestScoresFormStaleShowsLosses(t *testing.T) {
	const night = "/admin/nights/2026-11-24"

	f := newAdmin(t)
	alpha := dbtest.Team(t, f.db, "Alpha")
	dbtest.Night(t, f.db, "2026-11-24", false, dbtest.Score{Team: "Alpha", Points: 5}, dbtest.Score{Team: "Beta", Points: 5})

	sheet := formFields(t, f.get(t, night).Body.String(), night+"/scores")
	sheet.Set("remove1", "1")

	_, rep := f.put(t, "2026-11-24", "", team{"teams": []team{known("Alpha", 8.8), known("Beta", 8.8)}, "tiebreak_team_id": alpha})
	require.True(t, rep.Saved)

	page := f.raw(t, http.MethodPost, night+"/scores", "application/x-www-form-urlencoded", strings.NewReader(sheet.Encode())).Body.String()
	require.Contains(t, page, "(round 1: 8.8).")
	require.Contains(t, page, "Alpha is picked as the winner of the tie")
}

// Publishing records the venue as the page showed it.
func TestPublishAfterSettingsChange(t *testing.T) {
	const night = "/admin/nights/2026-11-24"

	f := newAdmin(t)
	dbtest.Night(t, f.db, "2026-11-24", false, dbtest.Score{Team: "A", Points: 5})

	old := formFields(t, f.get(t, night).Body.String(), night+"/publish")
	require.Equal(t, http.StatusSeeOther, f.post(t, "/admin/settings", "settings", validSettings()).Code)

	w := f.post(t, night+"/publish", "publish", old)
	require.Equal(t, http.StatusUnprocessableEntity, w.Code)
	require.Zero(t, f.night(t, "2026-11-24").Released)

	require.Contains(t, w.Body.String(), "where it was played: De Waag, downstairs, 19:30.", "what the retry records")

	// The refused page is as stored, so its own form may act.
	again := formFields(t, w.Body.String(), night+"/publish")
	require.Equal(t, http.StatusSeeOther, f.post(t, night+"/publish", "publish", again).Code)
}

// A night cancelled meanwhile takes no scores, but what was typed stays to
// be copied.
func TestScoresFormCancelledNight(t *testing.T) {
	const night = "/admin/nights/2026-11-24"

	f := newAdmin(t)
	page := f.get(t, night).Body.String()
	require.Equal(t, http.StatusSeeOther, f.post(t, night+"/schedule", "schedule", url.Values{"cancelled": {"1"}}).Code)

	for button, code := range map[string]int{"save": http.StatusUnprocessableEntity, "show": http.StatusOK} {
		sheet := formFields(t, page, night+"/scores", button)
		sheet.Set("name0", "Typed")
		w := f.post(t, night+"/scores", "scores", sheet)
		require.Equal(t, code, w.Code)
		require.Equal(t, 1, strings.Count(w.Body.String(), notPlayed))
		require.NotContains(t, w.Body.String(), `data-copy="prompt"`)
		require.Equal(t, "Typed", formFields(t, w.Body.String(), night+"/scores").Get("name0"))
	}

	require.Zero(t, count(t, f, "2026-11-24"))

	require.Equal(t, "1", formFields(t, f.get(t, night).Body.String(), night+"/schedule").Get("cancelled"), "or saving the schedule would play the night")

	const future = "/admin/nights/2099-11-24"

	w := f.post(t, future+"/scores", "scores", formFields(t, page, night+"/scores", "show"))
	require.Equal(t, http.StatusOK, w.Code)
	require.Equal(t, 1, strings.Count(w.Body.String(), notPlayed))
}

// A new team on a stale sheet is only that: not taken, not "the same".
func TestScoresFormStaleNewTeam(t *testing.T) {
	const night = "/admin/nights/2026-11-24"

	f := newAdmin(t)
	dbtest.Night(t, f.db, "2026-11-24", false, dbtest.Score{Team: "Alpha", Points: 7})
	sheet := formFields(t, f.get(t, night).Body.String(), night+"/scores")
	sheet.Set("version", "old")
	sheet.Set("name1", "Fresh")
	sheet.Set("team1", "new")
	sheet.Set("total1", "5")

	page := f.post(t, night+"/scores", "scores", sheet).Body.String()
	require.Contains(t, page, "On your sheet but not stored: Fresh.")
	require.NotContains(t, page, "Merged or deleted")
	require.NotContains(t, page, "Not a new team")
	require.NotContains(t, page, "is the same as what is stored")
	require.NotContains(t, page, "Stored now", "nothing is, for this team")
}

// Two rows of one team are not the same as its one stored row.
func TestScoresFormStaleTwice(t *testing.T) {
	const night = "/admin/nights/2026-11-24"

	f := newAdmin(t)
	dbtest.Night(t, f.db, "2026-11-24", false, dbtest.Score{Team: "Alpha", Points: 7})
	sheet := formFields(t, f.get(t, night).Body.String(), night+"/scores")
	sheet.Set("version", "old")
	sheet.Set("name1", "Alpha")
	sheet.Set("total1", "7")

	w := f.post(t, night+"/scores", "scores", sheet)
	require.Contains(t, w.Body.String(), "Alpha is on the sheet twice.")
	require.NotContains(t, w.Body.String(), "is the same as what is stored")
}

// The size fields never go below what is stored, and take what a number
// field sends.
func TestScoresFormSizes(t *testing.T) {
	const night = "/admin/nights/2026-11-24"

	f := newAdmin(t)
	dbtest.Night(t, f.db, "2026-11-24", false, dbtest.Score{Team: "A", Points: 7})
	sheet := formFields(t, f.get(t, night).Body.String(), night+"/scores", "show")
	_, rep := f.put(t, "2026-11-24", "", team{"teams": []team{known("A", 3, 4)}})
	require.True(t, rep.Saved)

	for typed, rounds := range map[string]string{"": "2", "0": "2", "9.0": "9", "NaN": "2", "1e9": "30"} {
		sheet.Set("show-rounds", typed)
		sheet.Set("show-rows", "32.0")
		again := formFields(t, f.post(t, night+"/scores", "scores", sheet).Body.String(), night+"/scores")
		require.Equal(t, rounds, again.Get("rounds"), typed)
		require.Equal(t, "32", again.Get("rows"))

		// Left empty, both stay.
		again.Set("show-rounds", "")
		again.Set("show-rows", "")
		again.Set("show", "1")
		again.Del("save")
		again = formFields(t, f.post(t, night+"/scores", "scores", again).Body.String(), night+"/scores")
		require.Equal(t, rounds, again.Get("rounds"), typed)
		require.Equal(t, "32", again.Get("rows"))
	}

	sheet.Set("show-rows", "NaN")
	again := formFields(t, f.post(t, night+"/scores", "scores", sheet).Body.String(), night+"/scores")
	require.Equal(t, sheet.Get("rows"), again.Get("rows"))
}

// Saving another field from the page as shown keeps the prompt.
func TestSettingsPageKeepsPrompt(t *testing.T) {
	const target = "/admin/settings"

	f := newAdmin(t)
	v := validSettings()
	v.Set("upload_prompt", "One <line>.\n\nTwo & three.")
	require.Equal(t, http.StatusSeeOther, f.post(t, target, "settings", v).Code)

	page := formFields(t, f.get(t, target).Body.String(), target)
	page.Set("venue", "Elsewhere")
	w := f.raw(t, http.MethodPost, target, "application/x-www-form-urlencoded", strings.NewReader(page.Encode()))
	require.Equal(t, http.StatusSeeOther, w.Code)

	st, err := f.db.GetSettings(t.Context())
	require.NoError(t, err)
	require.Equal(t, "Elsewhere", st.VenueName)
	require.Equal(t, "One <line>.\n\nTwo & three.", st.UploadPrompt)
}

func TestScoresFormSuggestsOnlyNames(t *testing.T) {
	f := newAdmin(t)
	a := dbtest.Team(t, f.db, "A")
	long := strings.Repeat("x", quiz.MaxName-1)
	require.Equal(t, http.StatusSeeOther, f.post(t, teamPath(a, "alias"), "alias", url.Values{"spelling": {long + "ß"}}).Code)
	require.NotContains(t, f.get(t, "/admin/nights/2026-11-24").Body.String(), long)
}

func TestScoresFormTypedTotalIsExact(t *testing.T) {
	f := newAdmin(t)
	dbtest.Team(t, f.db, "A")

	// Next to round scores it is refused, and stays on the sheet.
	w := f.post(t, "/admin/nights/2026-11-24/scores", "scores", url.Values{"rows": {"1"}, "rounds": {"1"}, "name0": {"A"}, "r0-1": {"5"}, "total0": {"7"}})
	require.Equal(t, http.StatusUnprocessableEntity, w.Code)
	require.Equal(t, "7", formFields(t, w.Body.String(), "/admin/nights/2026-11-24/scores").Get("total0"))

	for _, total := range []string{"999.999999999999", "7.60000000000000001", "1000.00000000000000001", "7.55"} {
		w := f.post(t, "/admin/nights/2026-11-24/scores", "scores", url.Values{"rows": {"1"}, "rounds": {"0"}, "name0": {"A"}, "total0": {total}})
		require.Equal(t, http.StatusUnprocessableEntity, w.Code, total)
	}
}

// Each form that acts carries the version of the page it is on.
func TestActingFormsCarryVersion(t *testing.T) {
	const night = "/admin/nights/2026-11-24"

	f := newAdmin(t)
	unused := dbtest.Team(t, f.db, "Unused")
	require.Equal(t, http.StatusSeeOther, f.post(t, teamPath(unused, "alias"), "alias", url.Values{"spelling": {"Spare"}}).Code)
	dbtest.Night(t, f.db, "2026-11-24", false, dbtest.Score{Team: "A", Points: 5}, dbtest.Score{Team: "B", Points: 5})

	for page, actions := range map[string][]string{
		night: {night + "/publish", night + "/tiebreak", night + "/delete-results", night + "/delete", night + "/scores"},
		"/admin/teams": {
			teamPath(unused, "rename"), teamPath(unused, "alias"), teamPath(unused, "unalias"),
			teamPath(unused, "merge"), teamPath(unused, "delete"),
		},
	} {
		body := f.get(t, page).Body.String()
		for _, action := range actions {
			require.Equal(t, f.version(t), formFields(t, body, action).Get("version"), action)
		}
	}
}

// A refused schedule keeps the typed checkbox, and the page around it stays
// as stored.
func TestRefusedCancelKeepsSheet(t *testing.T) {
	const night = "/admin/nights/2026-11-24"

	f := newAdmin(t)
	dbtest.Night(t, f.db, "2026-11-24", false, dbtest.Score{Team: "A", Points: 5})

	w := f.post(t, night+"/schedule", "schedule", url.Values{"cancelled": {"1"}})
	require.Equal(t, http.StatusUnprocessableEntity, w.Code)

	page := w.Body.String()
	require.Equal(t, "1", formFields(t, page, night+"/schedule").Get("cancelled"))
	require.Equal(t, "A", formFields(t, page, night+"/scores").Get("name0"))
}

func TestScoresFormIncomplete(t *testing.T) {
	const night = "/admin/nights/2026-11-24"

	f := newAdmin(t)
	_, rep := f.put(t, "2026-11-24", "", team{
		"config": map[string]any{"rounds": 2, "max_points": 12}, "teams": []team{newTeam("A", 5, 6)},
	})
	require.True(t, rep.Saved)

	page := f.get(t, night).Body.String()
	version := f.version(t)

	for _, lost := range []string{"cap-2", "r0-2", "name0", "team0", "players0", "filled", "rows", "rounds"} {
		for _, show := range []string{"", "1"} {
			v := formFields(t, page, night+"/scores")
			require.True(t, v.Has(lost), lost)
			v.Del(lost)

			if show != "" {
				v.Set("show", show)
				v.Del("save")
			}

			w := f.raw(t, http.MethodPost, night+"/scores", "application/x-www-form-urlencoded", strings.NewReader(v.Encode()))
			require.Equal(t, http.StatusBadRequest, w.Code, lost)
		}
	}

	// A count too low, a field no page of this size has, or one sent twice
	// would drop something.
	for name, change := range map[string]func(v url.Values){
		"rows":       func(v url.Values) { v.Set("rows", "0"); v.Set("filled", "0") },
		"rounds":     func(v url.Values) { v.Set("rounds", "1") },
		"minus":      func(v url.Values) { v.Set("filled", "-1") },
		"rounds gap": func(v url.Values) { v.Set("rounds", "1"); v.Del("cap-2") },
		"far row":    func(v url.Values) { v.Set("name40", "B") },
		"twice":      func(v url.Values) { v.Add("r0-2", "8") },
		"remove=0":   func(v url.Values) { v.Set("remove0", "0") },
		"total":      func(v url.Values) { v.Del("total1") },
		"spare":      func(v url.Values) { v.Set("name1", "B"); v.Set("remove1", "1") },
		"no button":  func(v url.Values) { v.Del("save") },
		"two":        func(v url.Values) { v.Set("show", "1") },
		"both":       func(v url.Values) { v.Set("show", "") },
		"empty show": func(v url.Values) { v.Set("show", ""); v.Del("save") },
		"lost row": func(v url.Values) {
			for name := range v {
				if regexp.MustCompile(`^(name|team|players|total|sum|r)[0-9]`).MatchString(name) {
					v.Del(name)
				}
			}

			v.Set("rows", "0")
		},
	} {
		v := formFields(t, page, night+"/scores")
		change(v)

		w := f.raw(t, http.MethodPost, night+"/scores", "application/x-www-form-urlencoded", strings.NewReader(v.Encode()))
		require.Equal(t, http.StatusBadRequest, w.Code, name)
	}

	require.Equal(t, version, f.version(t), "nothing was written")
}

func TestScoresFormStaleMatch(t *testing.T) {
	f := newAdmin(t)
	alpha, beta := dbtest.Team(t, f.db, "Alpha"), dbtest.Team(t, f.db, "Beta")
	require.Equal(t, http.StatusSeeOther, f.post(t, teamPath(alpha, "alias"), "alias", url.Values{"spelling": {"Red"}}).Code)

	old := url.Values{"version": {f.version(t)}, "rows": {"1"}, "rounds": {"1"}, "name0": {"Red"}, "r0-1": {"9"}}

	require.Equal(t, http.StatusSeeOther, f.post(t, teamPath(alpha, "unalias"), "unalias", url.Values{"spelling": {"red"}}).Code)
	require.Equal(t, http.StatusSeeOther, f.post(t, teamPath(beta, "alias"), "alias", url.Values{"spelling": {"Red"}}).Code)

	w := f.post(t, "/admin/nights/2026-11-24/scores", "scores", old)
	require.Contains(t, w.Body.String(), "not stored: Red (Beta).")

	w = f.post(t, "/admin/nights/2026-11-24/scores", "scores",
		url.Values{"version": {"old"}, "rows": {"1"}, "rounds": {"0"}, "name0": {"Red"}, "team0": {"new"}, "total0": {"9"}})
	require.Contains(t, html.UnescapeString(w.Body.String()), "Not a new team: the name is Beta's now.")
	require.NotContains(t, w.Body.String(), "is the same as what is stored")

	_, rep := f.put(t, "2026-11-24", "", team{"teams": []team{known("Red", 9)}})
	require.True(t, rep.Saved)

	old.Set("version", "old")
	w = f.post(t, "/admin/nights/2026-11-24/scores", "scores", old)
	require.Contains(t, w.Body.String(), "Matches Beta now.", "also when every cell is the same")

	for _, row := range []url.Values{{"name0": {"Beta"}}, {"name0": {"Red"}, "team0": {strconv.FormatInt(beta, 10)}}} {
		row.Set("version", "old")
		row.Set("rows", "1")
		row.Set("rounds", "1")
		row.Set("r0-1", "9")
		w = f.post(t, "/admin/nights/2026-11-24/scores", "scores", row)
		require.Contains(t, w.Body.String(), "changed elsewhere")
		require.NotContains(t, w.Body.String(), "Matches Beta now.")
		require.NotContains(t, w.Body.String(), "Not a new team")
	}

	taken := maps.Clone(old)
	taken.Set("team0", "new")
	w = f.post(t, "/admin/nights/2026-11-24/scores", "scores", taken)
	require.Contains(t, html.UnescapeString(w.Body.String()), "Not a new team: the name is Beta's now.")
	require.NotContains(t, w.Body.String(), "is the same as what is stored")
	require.Contains(t, w.Body.String(), "saving removes them unless you add them: Red (Beta) (round 1: 9)", "it does if the name is changed")

	_, rep = f.put(t, "2026-11-24", "", team{"teams": []team{known(" Red ", 9)}})
	require.True(t, rep.Saved)

	old.Set("version", "old")
	w = f.post(t, "/admin/nights/2026-11-24/scores", "scores", old)
	require.Contains(t, html.UnescapeString(w.Body.String()), `Stored now: name: " Red ".`)
}

// A message counts rows as the redrawn sheet does, and Show totals only what
// Save takes.
func TestScoresFormRowNumbers(t *testing.T) {
	f := newAdmin(t)
	w := f.post(t, "/admin/nights/2026-11-24/scores", "scores", url.Values{"rows": {"3"}, "rounds": {"1"}, "name0": {"A"}, "r0-1": {"1e1"}, "total2": {"x"}, "show": {"1"}})
	require.Contains(t, w.Body.String(), `name="total0"`, "1e1 is no score")

	w = f.post(t, "/admin/nights/2026-11-24/scores", "scores", url.Values{"rows": {"3"}, "rounds": {"1"}, "name0": {"A"}, "r0-1": {"1"}, "total2": {"x"}})
	require.Contains(t, html.UnescapeString(w.Body.String()), `Row 2, total: "x" is not a score.`)
}

// A browser that refills old cells on reload would pair them with a newer
// version.
func TestFormsAreNotRefilled(t *testing.T) {
	f := newAdmin(t)
	page := f.get(t, "/admin/nights/2026-11-24").Body.String()
	require.Equal(t, strings.Count(page, "<form "), strings.Count(page, `autocomplete="off"`))
}
