package ui

import (
	"strings"

	"github.com/chasefleming/elem-go"
	"github.com/chasefleming/elem-go/attrs"
	"github.com/kradalby/kra/seo"
)

// Placed is one team's line on a night.
type Placed struct {
	Place  int
	Name   string
	Tenths int64
	Big    bool
	Winner bool
	// Rounds is tenths per round, nil = unrecorded; nil for a totals-only row.
	Rounds []*int64
	// Perfect marks rounds scored at or above their cap, by index.
	Perfect map[int]bool
}

// Round is one published night.
type Round struct {
	Date       string
	Quizmaster string
	Venue      string
	Room       string
	Start      string
	// Board is the leaderboard of the night's season.
	Board   string
	Results []Placed
	// Caps is tenths per round; its length is the round columns shown.
	Caps []int64
	// Music is nil until the round is complete.
	Music *MusicRound
}

// RoundPage is the results of one night.
func RoundPage(site Site, r Round) (*elem.Element, error) {
	meta := seo.Meta{
		Title:       "Results, " + FullDate(r.Date),
		Description: roundDescription(r),
		Path:        "/rounds/" + r.Date,
	}

	parts := []string{when(r.Date, r.Quizmaster)}
	for _, s := range []string{r.Venue, r.Room, r.Start} {
		if s != "" {
			parts = append(parts, s)
		}
	}

	where := strings.Join(parts, " · ")

	body := []elem.Node{
		elem.Div(attrs.Props{attrs.Class: "flex flex-col gap-2"},
			h1(elem.Text("Results "), em(DayMonth(r.Date))),
			elem.P(attrs.Props{attrs.Class: "m-0 text-base text-muted"}, elem.Text(where)),
		),
		results(r.Results, len(r.Caps)),
	}

	if r.Music != nil {
		body = append(body, musicCard(*r.Music, false))
	}

	body = append(body, elem.A(attrs.Props{attrs.Href: r.Board, attrs.Class: "self-start py-2 font-semibold"}, elem.Text("Back to the leaderboard")))

	return Page(site, meta, NavNone, container("gap-9 pt-10 pb-[72px]", body...))
}

func results(rs []Placed, rounds int) elem.Node {
	if len(rs) == 0 {
		return elem.P(attrs.Props{attrs.Class: "m-0 text-lg text-body"}, elem.Text("No scores for this quiz."))
	}

	badge, winners := "Winner", 0
	for _, r := range rs {
		if r.Winner {
			winners++
		}
	}

	if winners > 1 {
		badge = "Joint winner"
	}

	rows := make([]elem.Node, 0, len(rs))
	for _, r := range rs {
		name := []elem.Node{elem.Text(r.Name)}
		if r.Winner {
			name = append(name, elem.Span(attrs.Props{attrs.Class: "ml-2 rounded-full bg-red px-2 py-0.5 text-xs font-semibold text-white"}, elem.Text(badge)))
		}

		if r.Big {
			name = append(name, elem.Span(attrs.Props{attrs.Class: "ml-2 rounded-full bg-chip px-2 py-0.5 text-xs font-medium whitespace-nowrap text-muted"}, elem.Text("7+ players")))
		}

		// The team stays in view while the rounds scroll on a phone, so a long
		// name must leave room for them.
		cells := []elem.Node{
			elem.Td(attrs.Props{attrs.Class: "w-12 py-3.5 pr-2 pl-5"}, placeChip(r.Place)),
			elem.Th(attrs.Props{attrs.Scope: "row", attrs.Class: "sticky left-0 bg-white px-2 py-3.5 text-left font-semibold"},
				elem.Div(attrs.Props{attrs.Class: "max-w-[45vw] wrap-break-word"}, name...)),
		}
		for i := range rounds {
			cells = append(cells, roundCell(r, i))
		}

		cells = append(cells, elem.Td(attrs.Props{attrs.Class: "py-3.5 pr-5 pl-2 text-right"}, elem.Text(Points(r.Tenths))))
		rows = append(rows, elem.Tr(attrs.Props{attrs.Class: "border-t border-line-soft"}, cells...))
	}

	head := []elem.Node{
		elem.Th(attrs.Props{attrs.Scope: "col", attrs.Class: "py-3.5 pr-2 pl-5 font-medium"}, elem.Text("Place")),
		elem.Th(attrs.Props{attrs.Scope: "col", attrs.Class: "sticky left-0 bg-paper px-2 py-3.5 font-medium"}, elem.Text("Team")),
	}
	for i := range rounds {
		n := itoa(i + 1)
		head = append(head, elem.Th(attrs.Props{attrs.Scope: "col", attrs.Class: "px-1.5 py-3.5 text-center font-medium"},
			elem.Abbr(attrs.Props{attrs.Title: "Round " + n}, elem.Text("R"+n))))
	}

	head = append(head, elem.Th(attrs.Props{attrs.Scope: "col", attrs.Class: "py-3.5 pr-5 pl-2 text-right font-medium"}, elem.Text("Points")))

	// relative: the sr-only text is absolute, and must be clipped by this
	// box instead of widening the page.
	table := elem.Section(attrs.Props{attrs.Class: "relative overflow-x-auto rounded-[20px] border-[1.5px] border-ink bg-white"},
		elem.Table(attrs.Props{attrs.Class: "w-full border-collapse text-base tabular-nums"},
			elem.THead(nil, elem.Tr(attrs.Props{attrs.Class: "bg-paper text-left text-[13px] text-muted"}, head...)),
			elem.TBody(nil, rows...),
		),
	)

	perfect := false
	for _, r := range rs {
		for _, p := range r.Perfect {
			perfect = perfect || p
		}
	}

	if !perfect {
		return table
	}

	// The cells' title never shows on a touch screen; screen readers have
	// their own text.
	return elem.Div(attrs.Props{attrs.Class: "flex flex-col gap-2"},
		table,
		elem.P(attrs.Props{attrs.Class: "m-0 text-sm text-muted", attrs.AriaHidden: "true"},
			elem.Span(attrs.Props{attrs.Class: "rounded bg-red px-1.5 py-0.5 font-semibold whitespace-nowrap text-white"}, elem.Text("Red")),
			elem.Text(" is a perfect round: the round's maximum or more."),
		),
	)
}

// roundCell is one round's score; unrecorded is a dash.
func roundCell(r Placed, i int) elem.Node {
	text := "–"
	if i < len(r.Rounds) && r.Rounds[i] != nil {
		text = Points(*r.Rounds[i])
	}

	if !r.Perfect[i] {
		return elem.Td(attrs.Props{attrs.Class: "px-1.5 py-3.5 text-center text-body"}, elem.Text(text))
	}

	return elem.Td(attrs.Props{attrs.Class: "px-1.5 py-3.5 text-center"},
		elem.Span(attrs.Props{attrs.Title: "Perfect round", attrs.Class: "rounded bg-red px-1.5 py-0.5 font-semibold whitespace-nowrap text-white"},
			elem.Text(text), elem.Span(attrs.Props{attrs.Class: "sr-only"}, elem.Text(", perfect round")),
		),
	)
}

func roundDescription(r Round) string {
	on := " of the Leiden Pub Quiz on " + FullDate(r.Date)

	switch {
	case len(r.Results) == 0:
		return "The music round" + on + "."
	case r.Music == nil:
		return "Results" + on + ": " + plural(len(r.Results), "team", "teams") + "."
	default:
		return "Results and music round" + on + ": " + plural(len(r.Results), "team", "teams") + "."
	}
}
