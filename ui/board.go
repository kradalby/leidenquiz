package ui

import (
	"net/url"
	"strconv"

	"github.com/chasefleming/elem-go"
	"github.com/chasefleming/elem-go/attrs"
	"github.com/kradalby/kra/seo"

	"github.com/kradalby/leidenquiz/quiz"
)

// NightSummary is one published night in a list.
type NightSummary struct {
	Date       string
	Quizmaster string
	Teams      int
	// Winner is empty when the night had none; joint winners share it.
	Winner       string
	WinnerTenths int64
}

// Board is the leaderboard's data.
type Board struct {
	Season int
	// Latest is the newest season with results: the one /leaderboard shows.
	Latest int
	// Seasons are the years with results, newest first.
	Seasons []int
	Weekday string
	ByWins  bool
	Rows    []quiz.Row
	Note    string
	// Nights are the season's published nights, newest first.
	Nights []NightSummary
}

// BoardID is the element htmx swaps when the season or order changes.
const BoardID = "board"

// BoardURL is the address of one view; the defaults stay out of it so each
// view has one canonical address.
func BoardURL(season, latest int, byWins bool) string {
	q := url.Values{}
	if season != latest {
		q.Set("season", strconv.Itoa(season))
	}

	if byWins {
		q.Set("by", "wins")
	}

	if len(q) == 0 {
		return "/leaderboard"
	}

	return "/leaderboard?" + q.Encode()
}

func boardMeta(b Board) seo.Meta {
	return withSite(seo.Meta{
		Title:       "Leaderboard " + itoa(b.Season),
		Description: "Season " + itoa(b.Season) + " of the Leiden Pub Quiz: points, wins and the last five places of every team.",
		// The wins order is the same table: one canonical address.
		Path: BoardURL(b.Season, b.Latest, false),
	})
}

// BoardPage is the leaderboard.
func BoardPage(site Site, b Board) (*elem.Element, error) {
	return Page(site, boardMeta(b), NavBoard, BoardMain(b))
}

// BoardFragment is the part htmx swaps, with the title so the tab follows.
func BoardFragment(b Board) *elem.Element {
	return elem.Fragment(elem.Title(nil, elem.Text(boardMeta(b).FullTitle())), BoardMain(b))
}

// BoardMain is the swapped element itself.
func BoardMain(b Board) *elem.Element {
	m := container("gap-9 pt-10 pb-[72px]",
		boardHead(b),
		podium(b),
		table(b),
		elem.P(attrs.Props{attrs.Class: "-mt-4 mb-0 max-w-[70ch] text-sm leading-relaxed text-muted"},
			elem.Text("Points are the sum of a team's totals this season. A win is first place among teams of six or fewer. Teams with 7+ players get points but no wins."),
		),
		nights(b),
	)
	m.Attrs[attrs.ID] = BoardID

	return m
}

func boardHead(b Board) elem.Node {
	sub := []elem.Node{
		elem.P(attrs.Props{attrs.Class: "m-0 text-base text-muted"},
			elem.Text(plural(len(b.Nights), "quiz", "quizzes")+". Updated after each "+b.Weekday+".")),
	}
	if b.Note != "" {
		sub = append(sub, elem.P(attrs.Props{attrs.Class: "m-0 max-w-[60ch] text-sm text-muted"}, elem.Text(b.Note)))
	}

	toggles := []elem.Node{}

	if len(b.Seasons) > 1 {
		pills := make([]elem.Node, 0, len(b.Seasons))
		for _, y := range b.Seasons {
			pills = append(pills, pillLink("season-"+itoa(y), BoardURL(y, b.Latest, b.ByWins), itoa(y), "#"+BoardID, y == b.Season))
		}

		toggles = append(toggles, elem.Div(attrs.Props{attrs.Role: "group", attrs.AriaLabel: "Season", attrs.Class: "flex gap-1 rounded-full bg-mist p-1"}, pills...))
	}

	toggles = append(toggles, elem.Div(attrs.Props{attrs.Role: "group", attrs.AriaLabel: "Rank by", attrs.Class: "flex gap-1 rounded-full bg-mist p-1"},
		pillLink("by-points", BoardURL(b.Season, b.Latest, false), "Points", "#"+BoardID, !b.ByWins),
		pillLink("by-wins", BoardURL(b.Season, b.Latest, true), "Wins", "#"+BoardID, b.ByWins),
	))

	return elem.Div(attrs.Props{attrs.Class: "flex flex-wrap items-end justify-between gap-5"},
		elem.Div(attrs.Props{attrs.Class: "flex flex-col gap-2"},
			append([]elem.Node{h1(elem.Text("Leaderboard "), em(itoa(b.Season)))}, sub...)...),
		elem.Div(attrs.Props{attrs.Class: "flex flex-wrap items-center gap-3"}, toggles...),
	)
}

func score(r quiz.Row) string {
	return Points(r.Tenths) + " points · " + plural(r.Wins, "win", "wins")
}

func podium(b Board) elem.Node {
	top := quiz.Podium(b.Rows)
	if len(top) == 0 {
		return elem.P(attrs.Props{attrs.Class: "m-0 text-lg text-body"}, elem.Text("No results yet this season."))
	}

	first, rest := top[:min(3, len(top))], top[min(3, len(top)):]

	cards := make([]elem.Node, 0, len(first))
	for _, r := range first {
		card := "flex min-w-0 flex-col gap-2 rounded-[20px] border-[1.5px] "
		badge := "inline-flex size-11 items-center justify-center self-start rounded-full font-display text-[22px] font-semibold "

		// By rank, not position: two teams tied first are both red.
		switch r.Rank {
		case 1:
			card += "-rotate-[1.5deg] border-red bg-red px-5 py-9 text-white"
			badge += "bg-paper text-red"
		case 2:
			card += "rotate-1 border-blue bg-blue px-5 py-7 text-white"
			badge += "bg-paper text-blue"
		default:
			card += "-rotate-[0.5deg] border-ink bg-white px-5 py-7"
			badge += "bg-ink text-paper"
		}

		cards = append(cards, elem.Div(attrs.Props{attrs.Class: card},
			elem.Span(attrs.Props{attrs.Class: badge}, elem.Text(itoa(r.Rank))),
			elem.Span(attrs.Props{attrs.Class: "font-display text-[26px] leading-tight font-semibold break-words"}, elem.Text(r.Name)),
			elem.Span(attrs.Props{attrs.Class: "text-[15px] opacity-85"}, elem.Text(score(r))),
		))
	}

	runners := make([]elem.Node, 0, len(rest))
	for _, r := range rest {
		runners = append(runners, elem.Div(attrs.Props{attrs.Class: "flex min-w-0 flex-wrap items-center gap-x-3.5 gap-y-2 rounded-2xl border-[1.5px] border-line bg-white px-[18px] py-3.5"},
			elem.Span(attrs.Props{attrs.Class: "font-display inline-flex size-9 flex-none items-center justify-center rounded-full bg-chip text-lg font-semibold"}, elem.Text(itoa(r.Rank))),
			elem.Span(attrs.Props{attrs.Class: "min-w-0 flex-[1_1_140px] text-[17px] font-semibold break-words"}, elem.Text(r.Name)),
			elem.Span(attrs.Props{attrs.Class: "text-sm text-muted"}, elem.Text(score(r))),
		))
	}

	return elem.Div(attrs.Props{attrs.Class: "flex flex-col gap-3.5"},
		elem.Div(attrs.Props{attrs.Class: "grid items-end gap-4 md:grid-cols-3"}, cards...),
		elem.If[elem.Node](len(runners) > 0,
			elem.Div(attrs.Props{attrs.Class: "grid gap-3 md:grid-cols-2"}, runners...),
			elem.None()),
	)
}

// placeChip is a team's place on one night.
func placeChip(p int) elem.Node {
	class := "inline-flex size-[26px] items-center justify-center rounded-full text-xs font-semibold "

	switch p {
	case 1:
		class += "bg-red text-white"
	case 2:
		class += "bg-blue text-white"
	case 3:
		class += "bg-mist"
	default:
		class += "bg-chip"
	}

	return elem.Span(attrs.Props{attrs.Class: class, attrs.Title: "Place " + itoa(p)}, elem.Text(itoa(p)))
}

func table(b Board) elem.Node {
	if len(b.Rows) == 0 {
		return elem.None()
	}

	th := func(text, class string) elem.Node {
		return elem.Th(attrs.Props{attrs.Scope: "col", attrs.Class: "px-2 py-3.5 font-medium " + class}, elem.Text(text))
	}

	num := func(text string, on bool) elem.Node {
		class := "px-2 py-3.5 text-right "
		if on {
			class += "font-semibold text-red"
		}

		return elem.Td(attrs.Props{attrs.Class: class}, elem.Text(text))
	}

	rows := make([]elem.Node, 0, len(b.Rows))
	for _, r := range b.Rows {
		chips := make([]elem.Node, 0, len(r.Last))
		for _, p := range r.Last {
			chips = append(chips, placeChip(p))
		}

		name := []elem.Node{elem.Text(r.Name)}
		if r.Big {
			name = append(name, elem.Span(attrs.Props{attrs.Class: "ml-2 rounded-full bg-chip px-2 py-0.5 text-xs font-medium whitespace-nowrap text-muted"}, elem.Text("7+ players")))
		}

		rows = append(rows, elem.Tr(attrs.Props{attrs.Class: "border-t border-line-soft"},
			elem.Td(attrs.Props{attrs.Class: "py-3.5 pr-2 pl-5 text-muted"}, elem.Text(itoa(r.Rank))),
			elem.Td(attrs.Props{attrs.Class: "px-2 py-3.5 font-semibold"}, name...),
			num(Points(r.Tenths), !b.ByWins),
			num(itoa(r.Wins), b.ByWins),
			elem.Td(attrs.Props{attrs.Class: "px-2 py-3.5 text-right text-muted"}, elem.Text(itoa(r.Played))),
			elem.Td(attrs.Props{attrs.Class: "px-2 py-3.5 text-right text-muted"}, elem.Text(Avg(r.AvgTenths()))),
			elem.Td(attrs.Props{attrs.Class: "py-3.5 pr-5 pl-6"}, elem.Span(attrs.Props{attrs.Class: "inline-flex gap-1"}, chips...)),
		))
	}

	return elem.Section(attrs.Props{attrs.Class: "overflow-hidden rounded-[20px] border-[1.5px] border-ink bg-white"},
		elem.Div(attrs.Props{attrs.Class: "overflow-x-auto"},
			elem.Table(attrs.Props{attrs.Class: "w-full min-w-[640px] border-collapse text-base tabular-nums"},
				elem.Caption(attrs.Props{attrs.Class: "sr-only"}, elem.Text("Season "+itoa(b.Season)+" standings")),
				elem.THead(nil, elem.Tr(attrs.Props{attrs.Class: "bg-paper text-left text-[13px] text-muted"},
					elem.Th(attrs.Props{attrs.Scope: "col", attrs.Class: "w-12 py-3.5 pr-2 pl-5 font-medium"}, elem.Text("#")),
					th("Team", ""),
					th("Points", "text-right"),
					th("Wins", "text-right"),
					th("Played", "text-right"),
					th("Average", "text-right"),
					elem.Th(attrs.Props{attrs.Scope: "col", attrs.Class: "py-3.5 pr-5 pl-6 font-medium"}, elem.Text("Last 5 places")),
				)),
				elem.TBody(nil, rows...),
			),
		),
	)
}

func nights(b Board) elem.Node {
	if len(b.Nights) == 0 {
		return elem.None()
	}

	cards := make([]elem.Node, 0, len(b.Nights))
	for _, n := range b.Nights {
		cards = append(cards, nightCard(n))
	}

	return elem.Section(attrs.Props{attrs.Class: stackClass},
		h2("Results by quiz"),
		elem.Div(attrs.Props{attrs.Class: "grid gap-3 sm:grid-cols-2 lg:grid-cols-3"}, cards...),
	)
}

func nightCard(n NightSummary) elem.Node {
	when := ShortDate(n.Date)
	if n.Quizmaster != "" {
		when += " · QM " + n.Quizmaster
	}

	winner := "No winner"
	if n.Winner != "" {
		winner = n.Winner + ", " + Points(n.WinnerTenths)
	}

	return elem.A(attrs.Props{
		attrs.Href:  "/rounds/" + n.Date,
		attrs.Class: "flex flex-col gap-1 rounded-[14px] border-[1.5px] border-line bg-white p-[18px] text-ink no-underline hover:border-ink hover:text-ink",
	},
		elem.Span(attrs.Props{attrs.Class: "text-sm text-muted"}, elem.Text(when)),
		elem.Span(attrs.Props{attrs.Class: boldClass}, elem.Text(winner)),
		elem.Span(attrs.Props{attrs.Class: "text-sm text-red"}, elem.Text(plural(n.Teams, "team", "teams")+" →")),
	)
}
