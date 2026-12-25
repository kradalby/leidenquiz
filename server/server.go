// Package server answers HTTP: the public pages through the render cache,
// robots.txt and sitemap.xml. Pages are built from validated values only, so
// a cache key never comes from raw request text.
package server

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/chasefleming/elem-go"
	"github.com/kradalby/kra/htmx"
	"github.com/kradalby/kra/htmxjs"
	"github.com/kradalby/kra/render"
	"github.com/kradalby/kra/seo"

	"github.com/kradalby/leidenquiz/db"
	"github.com/kradalby/leidenquiz/db/dbsqlc"
	"github.com/kradalby/leidenquiz/quiz"
	"github.com/kradalby/leidenquiz/ui"
)

// Server serves the public site.
type Server struct {
	db    *db.DB
	site  ui.Site
	cache *render.Store
	now   func() time.Time
	log   *slog.Logger
	csp   string
}

// New returns a server. A nil now is time.Now.
func New(d *db.DB, site ui.Site, log *slog.Logger, now func() time.Time) (*Server, error) {
	if now == nil {
		now = time.Now
	}

	csp, err := publicCSP(site.UmamiScript)
	if err != nil {
		return nil, err
	}

	return &Server{
		db:    d,
		site:  site,
		cache: render.New(now, render.WithLocation(quiz.Amsterdam)),
		now:   now,
		log:   log,
		csp:   csp,
	}, nil
}

// Changed drops every cached page. Every admin write calls it.
func (s *Server) Changed() { s.cache.Invalidate() }

// Mux registers handlers on a listener.
type Mux interface {
	Handle(pattern string, h http.Handler)
}

// Public registers the public pages; mount them on the local listener only,
// so a third-party script on them never shares an origin with the admin.
func (s *Server) Public(m Mux) {
	// htmx, for the leaderboard toggle; the admin does not load it.
	m.Handle("GET "+htmxjs.Prefix, htmxjs.Handler())
	m.Handle("GET /{$}", s.page(s.home))
	m.Handle("GET /leaderboard", s.page(s.board))
	m.Handle("GET /music", s.page(s.music))
	m.Handle("GET /rounds/{date}", s.page(s.round))
	m.Handle("GET /robots.txt", s.headers(http.HandlerFunc(s.robots)))
	m.Handle("GET /sitemap.xml", s.headers(http.HandlerFunc(s.sitemap)))
	m.Handle("GET /llms.txt", s.headers(http.HandlerFunc(s.llms)))
	m.Handle("/", s.headers(http.HandlerFunc(s.notFound)))
}

// Shared registers what both listeners serve.
func (s *Server) Shared(m Mux) {
	m.Handle("GET /static/", s.site.Assets.Handler())
	m.Handle("GET /health", http.HandlerFunc(health))
}

func health(w http.ResponseWriter, _ *http.Request) {
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("X-Robots-Tag", "noindex")
	_, _ = w.Write([]byte("ok\n"))
}

// errNotFound makes a page answer 404, uncached.
var errNotFound = errors.New("not found")

// view is a validated request: the cache key and how to build it.
type view struct {
	key   string
	build render.Builder
	// vary is set on pages whose body depends on a request header.
	vary string
}

func (s *Server) page(route func(*http.Request) (view, error)) http.Handler {
	return s.headers(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		v, err := route(r)
		if err == nil {
			var p *render.Page

			p, err = s.cache.Get(r.Context(), v.key, v.build)
			if err == nil {
				if v.vary != "" {
					w.Header().Add("Vary", v.vary)
				}

				p.ServeHTTP(w, r)

				return
			}
		}

		// htmx swaps error bodies into the page; a full load shows them
		// as pages instead.
		if htmx.IsPartial(r) {
			if !errors.Is(err, errNotFound) {
				s.log.ErrorContext(r.Context(), "render", slog.String("path", r.URL.Path), slog.Any("error", err))
			}

			w.Header().Set("Cache-Control", "no-store")
			w.Header().Add("Vary", "HX-Request-Type")
			htmx.Redirect(w, r, r.URL.RequestURI())

			return
		}

		if errors.Is(err, errNotFound) {
			s.notFound(w, r)

			return
		}

		s.fail(w, r, err)
	}))
}

func (s *Server) fail(w http.ResponseWriter, r *http.Request, err error) {
	s.log.ErrorContext(r.Context(), "render", slog.String("path", r.URL.Path), slog.Any("error", err))
	http.Error(w, "Something went wrong. Try again in a moment.", http.StatusInternalServerError)
}

func (s *Server) notFound(w http.ResponseWriter, r *http.Request) {
	p, err := ui.NotFound(s.site)
	if err != nil {
		s.fail(w, r, err)

		return
	}

	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(http.StatusNotFound)
	_, _ = w.Write([]byte(p.Render()))
}

// publicCSP allows only this origin, plus umami's when it is on.
func publicCSP(umamiScript string) (string, error) {
	extra := ""

	if umamiScript != "" {
		u, err := url.Parse(umamiScript)
		if err != nil || u.Scheme != "https" || u.Hostname() == "" || u.User != nil {
			return "", fmt.Errorf("umami script %q: must be an https URL", umamiScript)
		}

		extra = " https://" + u.Host
	}

	return strings.Join([]string{
		"default-src 'self'",
		"script-src 'self'" + extra,
		"connect-src 'self'" + extra,
		"style-src 'self'",
		"img-src 'self' data:",
		"font-src 'self'",
		"object-src 'none'",
		"base-uri 'self'",
		"form-action 'self'",
		"frame-ancestors 'none'",
	}, "; "), nil
}

func (s *Server) headers(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h := w.Header()
		h.Set("Content-Security-Policy", s.csp)
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("Referrer-Policy", "strict-origin-when-cross-origin")
		next.ServeHTTP(w, r)
	})
}

// read builds a page from one database snapshot.
func (s *Server) read(ctx context.Context, fn func(*dbsqlc.Queries) (*elem.Element, error)) (*elem.Element, error) {
	var page *elem.Element

	err := s.db.Read(ctx, func(q *dbsqlc.Queries) error {
		var err error

		page, err = fn(q)

		return err
	})

	return page, err
}

func (s *Server) home(*http.Request) (view, error) {
	return view{key: "home", build: func(ctx context.Context) (*elem.Element, error) {
		return s.read(ctx, func(q *dbsqlc.Queries) (*elem.Element, error) { return s.buildHome(ctx, q) })
	}}, nil
}

func (s *Server) buildHome(ctx context.Context, q *dbsqlc.Queries) (*elem.Element, error) {
	st, err := q.GetSettings(ctx)
	if err != nil {
		return nil, fmt.Errorf("settings: %w", err)
	}

	today := quiz.Today(s.now())

	ov, err := overrides(ctx, q, today)
	if err != nil {
		return nil, err
	}

	d := defaults(st)

	// Once tonight's quiz is published it is the last one, not the next.
	from := today

	n, err := q.GetNight(ctx, today)
	if err != nil && !isNoRows(err) {
		return nil, fmt.Errorf("tonight: %w", err)
	}

	if n.Released != 0 && n.Cancelled == 0 {
		from = quiz.Today(s.now().AddDate(0, 0, 1))
	}

	first, err := quiz.Occurrences(d, ov, from, 1)
	if err != nil {
		return nil, err
	}

	next, ok, err := quiz.Next(d, ov, from, lookahead)
	if err != nil {
		return nil, err
	}

	season, _, err := seasons(ctx, q, today)
	if err != nil {
		return nil, err
	}

	nights, err := seasonNights(ctx, q, season)
	if err != nil {
		return nil, err
	}

	h := ui.Home{
		Weekday:  d.Weekday,
		Venue:    venue(st),
		Next:     next,
		HasNext:  ok,
		FeeCents: st.FeeCents,
		Arrive:   st.ArriveNote,
		Season:   season,
		Top:      quiz.Podium(quiz.Standings(nights, false)),
	}
	if len(nights) > 0 {
		h.Latest = nights[len(nights)-1].Date
	}

	if first[0].Cancelled {
		h.Skipped = &first[0]
	}

	return ui.HomePage(s.site, h)
}

func (s *Server) board(r *http.Request) (view, error) {
	query, err := url.ParseQuery(r.URL.RawQuery)
	if err != nil {
		return view{}, errNotFound
	}

	// 0 is the latest season; which year that is, is read with the page.
	var season int

	if v := query.Get("season"); v != "" {
		season, err = strconv.Atoi(v)
		if err != nil || season < 1 || season > 9999 {
			return view{}, errNotFound
		}
	}

	var byWins bool

	switch query.Get("by") {
	case "", "points":
	case "wins":
		byWins = true
	default:
		return view{}, errNotFound
	}

	partial := htmx.IsPartial(r)
	key := fmt.Sprintf("board/%d/%t/%t", season, byWins, partial)

	return view{key: key, vary: "HX-Request-Type", build: func(ctx context.Context) (*elem.Element, error) {
		return s.read(ctx, func(q *dbsqlc.Queries) (*elem.Element, error) {
			b, err := boardData(ctx, q, quiz.Today(s.now()), season, byWins)
			if err != nil {
				return nil, err
			}

			if partial {
				return ui.BoardFragment(b), nil
			}

			return ui.BoardPage(s.site, b)
		})
	}}, nil
}

// boardData resolves the season inside the page's snapshot, so a publish
// between the request and the build cannot leave a stale season list.
func boardData(ctx context.Context, q *dbsqlc.Queries, today string, season int, byWins bool) (ui.Board, error) {
	latest, years, err := seasons(ctx, q, today)
	if err != nil {
		return ui.Board{}, err
	}

	if season == 0 {
		season = latest
	}

	if !slices.Contains(years, season) {
		return ui.Board{}, errNotFound
	}

	st, err := q.GetSettings(ctx)
	if err != nil {
		return ui.Board{}, fmt.Errorf("settings: %w", err)
	}

	nights, err := seasonNights(ctx, q, season)
	if err != nil {
		return ui.Board{}, err
	}

	note, err := q.GetSeasonNote(ctx, int64(season))
	if err != nil && !isNoRows(err) {
		return ui.Board{}, fmt.Errorf("season note: %w", err)
	}

	sums, err := summaries(ctx, q, season, nights)
	if err != nil {
		return ui.Board{}, err
	}

	return ui.Board{
		Season:  season,
		Latest:  latest,
		Seasons: years,
		Weekday: time.Weekday(st.Weekday).String(),
		ByWins:  byWins,
		Rows:    quiz.Standings(nights, byWins),
		Note:    note,
		Nights:  sums,
	}, nil
}

func (s *Server) music(*http.Request) (view, error) {
	return view{key: "music", build: func(ctx context.Context) (*elem.Element, error) {
		return s.read(ctx, func(q *dbsqlc.Queries) (*elem.Element, error) {
			rounds, err := musicRounds(ctx, q)
			if err != nil {
				return nil, err
			}

			return ui.MusicPage(s.site, rounds)
		})
	}}, nil
}

func (s *Server) round(r *http.Request) (view, error) {
	t, err := time.Parse(time.DateOnly, r.PathValue("date"))
	if err != nil {
		return view{}, errNotFound
	}

	// The key is the parsed date, not the typed one.
	date := t.Format(time.DateOnly)

	// Existence and release are checked in the build: a 404 there is an
	// error and so never cached.
	return view{key: "round/" + date, build: func(ctx context.Context) (*elem.Element, error) {
		return s.read(ctx, func(q *dbsqlc.Queries) (*elem.Element, error) {
			rd, err := roundData(ctx, q, date)
			if err != nil {
				return nil, err
			}

			latest, years, err := seasons(ctx, q, quiz.Today(s.now()))
			if err != nil {
				return nil, err
			}

			// A music-only night's year may have no board.
			rd.Board = "/leaderboard"
			if y := quiz.Season(date); slices.Contains(years, y) {
				rd.Board = ui.BoardURL(y, latest, false)
			}

			return ui.RoundPage(s.site, rd)
		})
	}}, nil
}

func (s *Server) robots(w http.ResponseWriter, _ *http.Request) {
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	_, _ = w.Write([]byte(seo.Robots(s.site.BaseURL, false)))
}

// pages is every indexable page, for sitemap.xml and llms.txt alike, so
// neither can miss one.
func pages(ctx context.Context, q *dbsqlc.Queries) ([]seo.Page, error) {
	out := []seo.Page{
		{Path: "/", Title: "Front page", Note: "when and where the next quiz is, the format, how to join"},
	}

	ys, err := q.ListResultYears(ctx)
	if err != nil {
		return nil, err
	}

	if len(ys) == 0 {
		out = append(out, seo.Page{Path: "/leaderboard", Title: "Leaderboard", Note: "the season's points and wins per team"})
	}

	for i, y := range ys {
		p := seo.Page{Path: ui.BoardURL(int(y), int(ys[0]), false), Title: "Leaderboard " + strconv.Itoa(int(y))}
		if i == 0 {
			p.Note = "the current season's points and wins per team"
		}

		out = append(out, p)
	}

	out = append(out, seo.Page{Path: "/music", Title: "Music rounds", Note: "every song of round 7, with the theme of each night"})

	dates, err := publicRounds(ctx, q)
	if err != nil {
		return nil, err
	}

	for _, d := range dates {
		out = append(out, seo.Page{Path: "/rounds/" + d, Title: "Results, " + ui.FullDate(d)})
	}

	return out, nil
}

func (s *Server) sitemap(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()

	var ps []seo.Page

	err := s.db.Read(ctx, func(q *dbsqlc.Queries) error {
		var err error

		ps, err = pages(ctx, q)

		return err
	})
	if err != nil {
		s.fail(w, r, err)

		return
	}

	b, err := seo.Sitemap(s.site.BaseURL, ps)
	if err != nil {
		s.fail(w, r, err)

		return
	}

	w.Header().Set("Content-Type", "application/xml; charset=utf-8")
	// Unpublishing must take a date out at once.
	w.Header().Set("Cache-Control", "no-cache")
	_, _ = w.Write(b)
}

// llms is /llms.txt: the quiz in a few lines for AI assistants, from the
// same settings and pages the site shows.
func (s *Server) llms(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()

	var site seo.Site

	err := s.db.Read(ctx, func(q *dbsqlc.Queries) error {
		st, err := q.GetSettings(ctx)
		if err != nil {
			return err
		}

		today := quiz.Today(s.now())

		ov, err := overrides(ctx, q, today)
		if err != nil {
			return err
		}

		next, ok, err := quiz.Next(defaults(st), ov, today, lookahead)
		if err != nil {
			return err
		}

		ps, err := pages(ctx, q)
		if err != nil {
			return err
		}

		site = llmsSite(st, next, ok, ps)

		return nil
	})
	if err != nil {
		s.fail(w, r, err)

		return
	}

	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	w.Header().Set("Cache-Control", "no-cache")
	_, _ = w.Write([]byte(seo.LLMs(s.site.BaseURL, site)))
}

func llmsSite(st dbsqlc.Setting, next quiz.Occurrence, hasNext bool, ps []seo.Page) seo.Site {
	day := time.Weekday(st.Weekday).String()

	fee := ui.Fee(st.FeeCents) + " per person"
	if st.FeeCents == 0 {
		fee = "free to play"
	}

	facts := []string{
		"When: every " + day + ", " + st.StartTime,
		"Where: " + st.VenueName + ", " + st.VenueAddress + " (" + st.DefaultRoom + ")",
		"Price: " + fee,
	}
	if st.ArriveNote != "" {
		facts = append(facts, "Arrival: "+st.ArriveNote)
	}

	if st.BookingUrl != "" {
		facts = append(facts, "Book a table: "+st.BookingUrl)
	}

	if hasNext {
		facts = append(facts, "Next quiz: "+ui.FullDate(next.Date)+", "+next.Start+", "+next.Room)
	}

	return seo.Site{
		Name: ui.SiteName,
		Summary: "A pub quiz in Leiden every " + day + " at " + st.VenueName + ": eight rounds of ten questions, " +
			"with a picture round (round 1) and a music round (round 7). Teams of up to six play for the prize; larger teams can play but cannot win it.",
		Facts: facts,
		Body: "The leaderboard adds up each team's points over a calendar year. A win is first place among teams of six or fewer. " +
			"Results and the songs of the music round go on the site after each quiz.",
		Sections: []seo.Section{{Title: "Pages", Items: seo.PageItems(ps)}},
	}
}
