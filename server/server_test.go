package server

import (
	"database/sql"
	"html"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/kradalby/kra/golden"
	"github.com/kradalby/kra/htmxjs"
	"github.com/stretchr/testify/require"

	"github.com/kradalby/leidenquiz/db"
	"github.com/kradalby/leidenquiz/db/dbsqlc"
	"github.com/kradalby/leidenquiz/db/dbtest"
	"github.com/kradalby/leidenquiz/static"
	"github.com/kradalby/leidenquiz/ui"
)

// A Tuesday morning in Leiden.
var now = time.Date(2026, 12, 1, 9, 0, 0, 0, time.UTC)

type mux struct{ *http.ServeMux }

func (m mux) Handle(p string, h http.Handler) { m.ServeMux.Handle(p, h) }

func newServer(t *testing.T, d *db.DB) (*Server, http.Handler) {
	t.Helper()

	set, err := static.Load()
	require.NoError(t, err)

	s, err := New(d, ui.Site{Assets: set, BaseURL: "https://quiz.example"}, slog.New(slog.DiscardHandler), func() time.Time { return now })
	require.NoError(t, err)

	m := mux{http.NewServeMux()}
	s.Public(m)
	s.Shared(m)

	return s, m
}

// season is two published nights, one held back and one from last year.
func season(t *testing.T) *db.DB {
	t.Helper()

	d := dbtest.Open(t)
	dbtest.Night(t, d, "2026-11-17", true,
		dbtest.Score{Team: "Quizzly Bears", Points: 68},
		dbtest.Score{Team: "Conquistadors", Points: 66.5},
		dbtest.Score{Team: "The Know-It-Ales", Points: 70, Big: true},
	)
	dbtest.Night(t, d, "2026-11-24", true,
		dbtest.Score{Team: "Conquistadors", Points: 71.5, Rounds: []float64{10, 9, 8.5, 9, 9, 9, 9, 8}},
		dbtest.Score{Team: "Quizzly Bears", Points: 60},
	)
	require.NoError(t, d.SetRoundCaps(t.Context(), dbsqlc.SetRoundCapsParams{
		RoundCaps: sql.NullString{String: "[100,100,100,100,100,100,100,80]", Valid: true}, Date: "2026-11-24",
	}))
	dbtest.Music(t, d, "2026-11-24", "Colours in the title", 10)
	// Held back: scores, a full music round and a quizmaster, in a year with
	// public nights and in a year of its own.
	dbtest.Night(t, d, "2026-11-30", false, dbtest.Score{Team: "Spoiler", Points: 80})
	dbtest.Music(t, d, "2026-11-30", "Secret theme", 10)
	require.NoError(t, d.SetNightInfo(t.Context(), dbsqlc.SetNightInfoParams{
		Date: "2026-11-30", Quizmaster: sql.NullString{String: "Hidden QM", Valid: true}, MusicTheme: sql.NullString{String: "Secret theme", Valid: true},
	}))
	dbtest.Night(t, d, "2024-05-07", false, dbtest.Score{Team: "Spoiler", Points: 80})
	// Published, then cancelled behind the admin's back: never public.
	dbtest.Night(t, d, "2026-11-10", true, dbtest.Score{Team: "Spoiler", Points: 80})
	dbtest.Music(t, d, "2026-11-10", "Secret theme", 10)
	require.NoError(t, d.SetSchedule(t.Context(), dbsqlc.SetScheduleParams{Date: "2026-11-10", Cancelled: 1}))
	dbtest.Night(t, d, "2025-12-16", true, dbtest.Score{Team: "Quizzly Bears", Points: 70})
	require.NoError(t, d.SetSeasonNote(t.Context(), dbsqlc.SetSeasonNoteParams{Year: 2026, Note: "Best effort."}))

	return d
}

func get(t *testing.T, h http.Handler, target string, headers ...string) *httptest.ResponseRecorder {
	t.Helper()

	r := httptest.NewRequestWithContext(t.Context(), http.MethodGet, target, nil)
	for i := 0; i+1 < len(headers); i += 2 {
		r.Header.Set(headers[i], headers[i+1])
	}

	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)

	return w
}

func body(t *testing.T, w *httptest.ResponseRecorder) string {
	t.Helper()

	b, err := io.ReadAll(w.Result().Body)
	require.NoError(t, err)

	return string(b)
}

func TestPagesGolden(t *testing.T) {
	_, h := newServer(t, season(t))

	for name, target := range map[string]string{
		"home":       "/",
		"board":      "/leaderboard",
		"board-2025": "/leaderboard?season=2025&by=wins",
		"music":      "/music",
		"round":      "/rounds/2026-11-24",
		"not-found":  "/nope",
		"board-frag": "/leaderboard?by=wins",
	} {
		t.Run(name, func(t *testing.T) {
			var hdr []string
			if name == "board-frag" {
				hdr = []string{"HX-Request", "true", "HX-Request-Type", "partial"}
			}

			w := get(t, h, target, hdr...)
			golden.HTML(t, name, body(t, w))
		})
	}
}

func TestRoundBreakdown(t *testing.T) {
	_, h := newServer(t, season(t))

	b := body(t, get(t, h, "/rounds/2026-11-24"))
	require.Equal(t, 2, strings.Count(b, `title="Perfect round"`), "against each round's own maximum")
	require.Contains(t, b, `<abbr title="Round 8">R8</abbr>`)
	require.Contains(t, body(t, get(t, h, "/")), `href="/rounds/2026-11-24"`)
	require.NotContains(t, body(t, get(t, h, "/rounds/2026-11-17")), "<abbr", "no rounds, no round columns")
}

// A round nobody wrote down is a dash, not a zero.
func TestRoundUnrecorded(t *testing.T) {
	d := dbtest.Open(t)
	dbtest.Night(t, d, "2026-11-24", true)
	require.NoError(t, d.InsertResult(t.Context(), dbsqlc.InsertResultParams{
		Date: "2026-11-24", TeamID: dbtest.Team(t, d, "A"), Tenths: 90, Rounds: sql.NullString{String: "[90,null]", Valid: true}, RawName: "A",
	}))

	_, h := newServer(t, d)
	w := get(t, h, "/rounds/2026-11-24")
	require.Equal(t, http.StatusOK, w.Code)
	require.Contains(t, body(t, w), ">–<")
}

// A quiz published on its own night is the last one, not the next.
func TestNextAfterPublish(t *testing.T) {
	for name, tt := range map[string]struct {
		released  bool
		cancelled string
		next      string
		skipped   string // the date the page says has no quiz
	}{
		"not published":           {false, "", "1 December", ""},
		"published":               {true, "", "8 December", ""},
		"next week cancelled":     {true, "2026-12-08", "15 December", "8 December"},
		"published and cancelled": {true, "2026-12-01", "8 December", "1 December"},
	} {
		t.Run(name, func(t *testing.T) {
			d := dbtest.Open(t)
			dbtest.Night(t, d, "2026-12-01", tt.released, dbtest.Score{Team: "A", Points: 5})

			if tt.cancelled != "" {
				require.NoError(t, d.EnsureNight(t.Context(), tt.cancelled))
				require.NoError(t, d.SetSchedule(t.Context(), dbsqlc.SetScheduleParams{Date: tt.cancelled, Cancelled: 1}))
			}

			_, h := newServer(t, d)
			home := body(t, get(t, h, "/"))
			require.Contains(t, home, "Tuesday "+tt.next+", 20:00")
			require.Contains(t, body(t, get(t, h, "/llms.txt")), "Next quiz: Tuesday "+tt.next+" 2026, 20:00")

			if tt.skipped == "" {
				require.NotContains(t, home, "No quiz on")
			} else {
				require.Contains(t, home, "No quiz on Tuesday "+tt.skipped+".")
			}
		})
	}
}

// The day after a published night can be a quiz too, also when the clock
// changes in between.
func TestNextAfterPublishClockChange(t *testing.T) {
	seed := dbtest.Seed
	seed.Weekday = int64(time.Sunday)
	d, err := db.Open(t.Context(), filepath.Join(t.TempDir(), "test.db"), seed)
	require.NoError(t, err)
	t.Cleanup(func() { _ = d.Close() })
	dbtest.Night(t, d, "2026-03-28", true, dbtest.Score{Team: "A", Points: 5})

	s, h := newServer(t, d)
	s.now = func() time.Time { return time.Date(2026, 3, 28, 22, 30, 0, 0, time.UTC) }

	require.Contains(t, body(t, get(t, h, "/")), "Sunday 29 March, 20:00")
	require.Contains(t, body(t, get(t, h, "/llms.txt")), "Next quiz: Sunday 29 March 2026, 20:00")
}

// 11 out of 10 is perfect too.
func TestRoundOverMaximum(t *testing.T) {
	d := dbtest.Open(t)
	dbtest.Night(t, d, "2026-11-24", true,
		dbtest.Score{Team: "Alpha", Points: 20, Rounds: []float64{11, 9}}, dbtest.Score{Team: "Beta", Points: 17, Rounds: []float64{9, 8}})
	require.NoError(t, d.SetRoundCaps(t.Context(), dbsqlc.SetRoundCapsParams{RoundCaps: sql.NullString{String: "[100,100]", Valid: true}, Date: "2026-11-24"}))
	_, h := newServer(t, d)

	b := body(t, get(t, h, "/rounds/2026-11-24"))
	require.Equal(t, 1, strings.Count(b, `title="Perfect round"`))
	require.Contains(t, b, "is a perfect round", "the legend, also when the last team has none")
}

func TestTiedNights(t *testing.T) {
	d := dbtest.Open(t)
	dbtest.Night(t, d, "2026-11-24", true,
		dbtest.Score{Team: "Zulu", Points: 70}, dbtest.Score{Team: "Alpha", Points: 70}, dbtest.Score{Team: "Mid", Points: 60})
	_, h := newServer(t, d)

	b := body(t, get(t, h, "/rounds/2026-11-24"))
	require.Equal(t, 2, strings.Count(b, ">Joint winner<"), "an unbroken tie is a shared win")
	require.Contains(t, body(t, get(t, h, "/leaderboard")), "Alpha &amp; Zulu, 70")

	require.NoError(t, d.SetTiebreak(t.Context(), dbsqlc.SetTiebreakParams{Date: "2026-11-24", TiebreakTeamID: sql.NullInt64{Int64: dbtest.Team(t, d, "Zulu"), Valid: true}}))
	_, h = newServer(t, d)

	b = body(t, get(t, h, "/rounds/2026-11-24"))
	require.Equal(t, 1, strings.Count(b, ">Winner<"))
	require.NotContains(t, b, "Joint winner")
	require.Less(t, strings.Index(b, "Zulu"), strings.Index(b, "Alpha"), "the tie-break winner leads its tie")
}

func TestStatusAndValidation(t *testing.T) {
	_, h := newServer(t, season(t))

	tests := []struct {
		target string
		want   int
	}{
		{"/", http.StatusOK},
		{"/leaderboard", http.StatusOK},
		{"/leaderboard?season=2025", http.StatusOK},
		{"/leaderboard?by=points", http.StatusOK},
		{"/leaderboard?season=1999", http.StatusNotFound},
		{"/leaderboard?season=abc", http.StatusNotFound},
		{"/leaderboard?by=name", http.StatusNotFound},
		{"/rounds/2026-11-24", http.StatusOK},
		{"/rounds/2026-11-30", http.StatusNotFound}, // not published
		{"/rounds/2026-12-08", http.StatusNotFound}, // no such night
		{"/rounds/24-11-2026", http.StatusNotFound},
		{"/music", http.StatusOK},
		{"/health", http.StatusOK},
		{"/nope", http.StatusNotFound},
	}
	for _, tt := range tests {
		t.Run(tt.target, func(t *testing.T) {
			w := get(t, h, tt.target)
			require.Equal(t, tt.want, w.Code)

			if tt.target != "/health" {
				require.NotEmpty(t, w.Header().Get("Content-Security-Policy"), "every page carries the CSP")
			}
		})
	}
}

var partial = []string{"HX-Request", "true", "HX-Request-Type", "partial"}

func TestUnpublishedNeverShows(t *testing.T) {
	_, h := newServer(t, season(t))

	for _, target := range []string{
		"/", "/leaderboard", "/leaderboard?by=wins", "/leaderboard?season=2025", "/music", "/sitemap.xml",
		"/rounds/2026-11-24", "/rounds/2026-11-17",
	} {
		for _, hdr := range [][]string{nil, partial} {
			b := body(t, get(t, h, target, hdr...))
			for _, secret := range []string{"Spoiler", "Secret theme", "Hidden QM", "2026-11-30", "2026-11-10", "2024-05-07", "season=2024"} {
				require.NotContains(t, b, secret, target)
			}
		}
	}

	for _, target := range []string{"/rounds/2026-11-30", "/rounds/2026-11-10", "/rounds/2024-05-07", "/leaderboard?season=2024"} {
		require.Equal(t, http.StatusNotFound, get(t, h, target).Code, target)
	}
}

func TestCancelledNightOnHome(t *testing.T) {
	d := dbtest.Open(t)
	// Every Tuesday in December off: the next quiz is in January.
	for _, date := range []string{"2026-12-01", "2026-12-08", "2026-12-15", "2026-12-22", "2026-12-29"} {
		require.NoError(t, d.EnsureNight(t.Context(), date))
		require.NoError(t, d.SetSchedule(t.Context(), dbsqlc.SetScheduleParams{
			Date: date, Cancelled: 1, Note: sql.NullString{String: "Christmas break", Valid: true},
		}))
	}

	_, h := newServer(t, d)
	b := body(t, get(t, h, "/"))
	require.Contains(t, b, "No quiz on Tuesday 1 December: Christmas break")
	require.Contains(t, b, "https://schema.org/EventCancelled")
	require.Contains(t, b, "Tuesday 5 January, 20:00")
}

func TestMusicOnlyRound(t *testing.T) {
	d := dbtest.Open(t)
	dbtest.Night(t, d, "2026-11-24", true)
	dbtest.Night(t, d, "2026-11-17", true) // nothing to show
	dbtest.Music(t, d, "2026-11-24", "Rain", 10)
	_, h := newServer(t, d)

	require.Equal(t, http.StatusOK, get(t, h, "/rounds/2026-11-24").Code)
	require.Contains(t, body(t, get(t, h, "/rounds/2026-11-24")), `href="/leaderboard">Back`, "its year has no board")
	require.Equal(t, http.StatusNotFound, get(t, h, "/rounds/2026-11-17").Code, "an empty night has no page")
	require.Contains(t, body(t, get(t, h, "/sitemap.xml")), "/rounds/2026-11-24")
	require.NotContains(t, body(t, get(t, h, "/sitemap.xml")), "/rounds/2026-11-17")
}

func TestPartialErrorLoadsAFullPage(t *testing.T) {
	_, h := newServer(t, season(t))

	w := get(t, h, "/leaderboard?season=1999", partial...)
	require.Equal(t, "/leaderboard?season=1999", w.Header().Get("Hx-Redirect"), "htmx would swap the 404 page into the board")
	require.Equal(t, http.StatusNotFound, get(t, h, "/leaderboard?season=%zz").Code, "malformed query")
}

func TestBoardFragmentOnlyForPartial(t *testing.T) {
	_, h := newServer(t, season(t))

	full := get(t, h, "/leaderboard")
	require.Contains(t, body(t, full), "<html")
	require.Contains(t, full.Header().Values("Vary"), "HX-Request-Type")

	part := body(t, get(t, h, "/leaderboard", "HX-Request", "true", "HX-Request-Type", "partial"))
	require.NotContains(t, part, "<html")
	require.Contains(t, part, `id="board"`)
	require.Contains(t, part, "<title>Leaderboard 2026 | Leiden Pub Quiz</title>")

	// htmx 4 restores history on Back with a full request: the whole page.
	restore := body(t, get(t, h, "/leaderboard", "HX-Request-Type", "full", "HX-History-Restore-Request", "true"))
	require.Contains(t, restore, "<html")
}

func TestStandingsOnTheBoard(t *testing.T) {
	_, h := newServer(t, season(t))

	b := body(t, get(t, h, "/leaderboard"))
	// 66.5 + 71.5 = 138, ahead of 68 + 60 = 128; the 7+ team scores 70 and no win.
	require.Less(t, strings.Index(b, "Conquistadors"), strings.Index(b, "Quizzly Bears"))
	require.Contains(t, b, "138 points · 1 win")
	require.Contains(t, b, "Leaderboard 2026 | Leiden Pub Quiz", "the title keeps the site name")
	require.Contains(t, b, "128 points · 1 win", "the 7+ team's top score leaves the win to Quizzly Bears")
	require.Contains(t, b, "70 points · 0 wins")
}

func TestCacheDropsOnChange(t *testing.T) {
	d := season(t)
	s, h := newServer(t, d)

	require.Equal(t, http.StatusNotFound, get(t, h, "/rounds/2026-11-30").Code)
	require.NotContains(t, body(t, get(t, h, "/")), "Spoiler")

	require.NoError(t, d.SetReleased(t.Context(), dbsqlc.SetReleasedParams{Date: "2026-11-30", Released: 1}))
	require.Equal(t, http.StatusOK, get(t, h, "/rounds/2026-11-30").Code, "a 404 is never cached")
	require.NotContains(t, body(t, get(t, h, "/")), "Spoiler", "kept until Changed")

	s.Changed()
	require.Contains(t, body(t, get(t, h, "/")), "Spoiler")
}

func TestIncompleteMusicStaysHidden(t *testing.T) {
	d := season(t)
	dbtest.Music(t, d, "2026-11-17", "Half done", 9)
	_, h := newServer(t, d)

	b := body(t, get(t, h, "/music"))
	require.Contains(t, b, "Colours in the title")
	require.NotContains(t, b, "Half done")
}

func TestEmptyInstall(t *testing.T) {
	_, h := newServer(t, dbtest.Open(t))

	require.Equal(t, http.StatusOK, get(t, h, "/leaderboard?season=2026").Code, "the season it shows can be asked for")

	require.Contains(t, body(t, get(t, h, "/")), "No results yet this season.")
	require.Contains(t, body(t, get(t, h, "/leaderboard")), "2026 is the first season on this site", "the note is seeded")
	require.Contains(t, body(t, get(t, h, "/leaderboard")), "Leaderboard <em class=\"text-red\">2026</em>")
	require.Contains(t, body(t, get(t, h, "/music")), "No music rounds yet.")
}

func TestRobotsAndSitemap(t *testing.T) {
	_, h := newServer(t, season(t))

	require.Equal(t, "User-agent: *\nAllow: /\n\nSitemap: https://quiz.example/sitemap.xml\n", body(t, get(t, h, "/robots.txt")))

	sm := body(t, get(t, h, "/sitemap.xml"))
	for _, loc := range []string{"/", "/leaderboard", "/music", "/leaderboard?season=2025", "/rounds/2026-11-24", "/rounds/2026-11-17", "/rounds/2025-12-16"} {
		require.Contains(t, sm, "<loc>https://quiz.example"+strings.ReplaceAll(loc, "&", "&amp;")+"</loc>")
	}

	require.NotContains(t, sm, "2026-11-30", "unpublished nights stay out")
}

func TestLLMsListsTheSitemapPages(t *testing.T) {
	_, h := newServer(t, season(t))

	w := get(t, h, "/llms.txt")
	require.Equal(t, "text/plain; charset=utf-8", w.Header().Get("Content-Type"))

	llms := body(t, w)
	golden.HTML(t, "llms", llms)

	for _, m := range regexp.MustCompile(`<loc>([^<]+)</loc>`).FindAllStringSubmatch(body(t, get(t, h, "/sitemap.xml")), -1) {
		require.Contains(t, llms, "]("+html.UnescapeString(m[1])+")", "every sitemap page is in llms.txt")
	}

	for _, secret := range []string{"Spoiler", "Secret theme", "2026-11-30", "/admin"} {
		require.NotContains(t, llms, secret)
	}
}

func TestHtmxScriptIsServed(t *testing.T) {
	_, h := newServer(t, season(t))

	src := regexp.MustCompile(`<script defer src="([^"]+)">`).FindStringSubmatch(body(t, get(t, h, "/leaderboard")))
	require.NotNil(t, src)
	require.True(t, strings.HasPrefix(src[1], htmxjs.Prefix), src[1])

	w := get(t, h, src[1])
	require.Equal(t, http.StatusOK, w.Code)
	require.Contains(t, w.Header().Get("Content-Type"), "javascript")
}

func TestPublicCSP(t *testing.T) {
	csp, err := publicCSP("https://umami.example/script.js")
	require.NoError(t, err)
	require.Contains(t, csp, "script-src 'self' https://umami.example;")
	require.Contains(t, csp, "connect-src 'self' https://umami.example;")

	_, err = publicCSP("http://umami.example/script.js")
	require.Error(t, err)
}
