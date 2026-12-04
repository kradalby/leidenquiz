package ui

import (
	"github.com/chasefleming/elem-go"
	"github.com/chasefleming/elem-go/attrs"
	"github.com/kradalby/kra/seo"
)

// Track is one song of a music round.
type Track struct{ Title, Artist string }

// MusicRound is one night's round 7.
type MusicRound struct {
	Date       string
	Quizmaster string
	Theme      string
	Playlist   string
	Tracks     []Track
}

// MusicPage is the archive of music rounds, newest first.
func MusicPage(site Site, rounds []MusicRound) (*elem.Element, error) {
	meta := seo.Meta{
		Title:       "Music rounds",
		Description: "Every song from the Leiden Pub Quiz music round, with the theme of each night.",
		Path:        "/music",
	}

	body := []elem.Node{
		elem.Div(attrs.Props{attrs.Class: "flex flex-col gap-2"},
			h1(elem.Text("Music rounds")),
			elem.P(attrs.Props{attrs.Class: "m-0 max-w-[60ch] text-base text-muted"}, elem.Text("Every song from round 7, with the theme.")),
		),
	}

	if len(rounds) == 0 {
		body = append(body, elem.P(attrs.Props{attrs.Class: "m-0 text-lg text-body"}, elem.Text("No music rounds yet.")))
	} else {
		body = append(body, musicCard(rounds[0], true))
	}

	if len(rounds) > 1 {
		older := make([]elem.Node, 0, len(rounds)-1)
		var lastYear string
		for _, r := range rounds[1:] {
			if year := r.Date[:4]; year != lastYear {
				older = append(older, elem.H3(attrs.Props{attrs.Class: "m-0 border-b border-line py-4 font-display text-lg"}, elem.Text(year)))
				lastYear = year
			}
			older = append(older, musicDetails(r))
		}

		body = append(body, elem.Section(attrs.Props{attrs.Class: "flex flex-col gap-3"},
			h2("Earlier quizzes"),
			elem.Div(attrs.Props{attrs.Class: "border-t-2 border-ink"}, older...),
		))
	}

	return Page(site, meta, NavMusic, container("gap-9 pt-10 pb-[72px]", body...))
}

func when(date, quizmaster string) string {
	s := FullDate(date)
	if quizmaster != "" {
		s += " · QM " + quizmaster
	}

	return s
}

// musicCard is a round in full; withLink links its night.
func musicCard(r MusicRound, withLink bool) elem.Node {
	side := []elem.Node{
		elem.Span(attrs.Props{attrs.Class: "text-sm text-muted"}, elem.Text(when(r.Date, r.Quizmaster))),
		elem.Span(attrs.Props{attrs.Class: "text-[13px] font-semibold tracking-widest text-blue uppercase"}, elem.Text("Theme")),
		elem.H2(attrs.Props{attrs.Class: "font-display m-0 text-[32px] leading-tight font-medium sm:text-[38px]"}, elem.Text(r.Theme)),
	}

	if r.Playlist != "" {
		side = append(side, external(r.Playlist,
			"mt-2 self-start rounded-full border-2 border-ink px-5 py-3 font-semibold text-ink no-underline hover:text-red",
			elem.Text("Open as playlist ↗")))
	}

	if withLink {
		side = append(side, elem.A(attrs.Props{attrs.Href: "/rounds/" + r.Date, attrs.Class: "self-start py-2 text-sm font-semibold"}, elem.Text("Results of this quiz")))
	}

	return elem.Section(attrs.Props{attrs.Class: "grid items-start gap-8 rounded-[20px] border-[1.5px] border-ink bg-white p-6 sm:p-8 md:grid-cols-2"},
		elem.Div(attrs.Props{attrs.Class: "flex flex-col gap-3"}, side...),
		trackList(r.Tracks),
	)
}

func trackList(tracks []Track) elem.Node {
	items := make([]elem.Node, 0, len(tracks))
	for i, t := range tracks {
		items = append(items, elem.Li(attrs.Props{attrs.Class: "flex items-baseline gap-3.5 border-b border-line-soft py-2.5"},
			elem.Span(attrs.Props{attrs.Class: "w-6 flex-none text-right text-muted tabular-nums"}, elem.Text(itoa(i+1))),
			elem.Span(attrs.Props{attrs.Class: "flex min-w-0 flex-1 flex-wrap gap-x-2.5"},
				elem.Span(attrs.Props{attrs.Class: "font-semibold"}, elem.Text(t.Title)),
				elem.Span(attrs.Props{attrs.Class: "text-muted"}, elem.Text(t.Artist)),
			),
		))
	}

	return elem.Ol(attrs.Props{attrs.Class: "m-0 flex list-none flex-col p-0"}, items...)
}

func musicDetails(r MusicRound) elem.Node {
	songs := make([]elem.Node, 0, len(r.Tracks))
	for _, t := range r.Tracks {
		songs = append(songs, elem.Li(nil, elem.Text(t.Title+" — "+t.Artist)))
	}

	tail := []elem.Node{elem.Ol(attrs.Props{attrs.Class: "mt-0 mb-2 list-decimal pl-6 leading-[1.9] text-body sm:pl-[164px]"}, songs...)}
	if r.Playlist != "" {
		tail = append(tail, external(r.Playlist, "mb-4 inline-block font-semibold sm:ml-[164px]", elem.Text("Open as playlist ↗")))
	}

	return elem.Details(attrs.Props{attrs.Class: "border-b border-line"},
		append([]elem.Node{elem.Summary(attrs.Props{attrs.Class: "box-border flex min-h-11 flex-wrap items-baseline gap-x-6 gap-y-1.5 py-4"},
			elem.Span(attrs.Props{attrs.Class: "w-[140px] text-muted"}, elem.Text(ShortDate(r.Date))),
			elem.Span(attrs.Props{attrs.Class: "flex-1 font-semibold"}, elem.Text(r.Theme)),
			elem.Span(attrs.Props{attrs.Class: "text-sm font-semibold text-red"}, elem.Text(plural(len(r.Tracks), "song", "songs")+" +")),
		)}, tail...)...,
	)
}
