package ui

import (
	"strings"
	"time"

	"github.com/chasefleming/elem-go"
	"github.com/chasefleming/elem-go/attrs"
	"github.com/kradalby/kra/seo"

	"github.com/kradalby/leidenquiz/quiz"
)

// Venue is where the quiz is played: data, so the quiz can move.
type Venue struct {
	Name string
	// Address is "street, town".
	Address    string
	MapURL     string
	BookingURL string
}

// Home is the front page's data.
type Home struct {
	Weekday  time.Weekday
	Venue    Venue
	Next     quiz.Occurrence
	HasNext  bool
	FeeCents int64
	Arrive   string
	Season   int
	// Top is the season's podium; the front page shows ranks 1 to 3.
	Top []quiz.Row
	// Latest is the date of the season's last night with results.
	Latest string
	// Skipped is the first night when it is cancelled, to say so.
	Skipped *quiz.Occurrence
}

// The hand-drawn ring around the weekday; a constant, so Raw is safe.
const ring = `<svg aria-hidden="true" viewBox="0 0 300 100" preserveAspectRatio="none" class="pointer-events-none absolute -left-[6%] -top-[8%] h-[120%] w-[112%] overflow-visible text-blue"><path d="M20 55 C 25 15, 270 5, 285 45 C 295 85, 60 100, 25 70 C 5 50, 60 20, 150 18" fill="none" stroke="currentColor" stroke-width="4" stroke-linecap="round"/></svg>`

const (
	iconPicture = `<svg aria-hidden="true" width="60" height="60" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.5" stroke-linecap="round" stroke-linejoin="round" class="text-blue"><rect x="3" y="4" width="18" height="16" rx="2"/><circle cx="9" cy="10" r="2"/><path d="M21 17l-5-5-9 8"/></svg>`
	iconMusic   = `<svg aria-hidden="true" width="60" height="60" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.5" stroke-linecap="round" stroke-linejoin="round" class="text-blue"><path d="M9 18V5l12-2v13"/><circle cx="6" cy="18" r="3"/><circle cx="18" cy="16" r="3"/></svg>`
)

// RoundLabels names the eight rounds; picture is 1, music is 7.
var RoundLabels = [8]string{
	"Picture round", general, general, general, general, general, "Music round", general,
}

const general = "General knowledge"

// HomePage is the front page.
func HomePage(site Site, h Home) (*elem.Element, error) {
	day := h.Weekday.String()

	meta := seo.Meta{
		Title:       "Pub quiz in Leiden, every " + day,
		Description: "A pub quiz every " + day + " at " + h.Venue.Name + " in Leiden: eight rounds of ten questions, with a picture round and a music round. Teams of up to six play for the prize.",
		Path:        "/",
	}
	if h.Skipped != nil {
		meta.JSONLD = append(meta.JSONLD, event(site, h, *h.Skipped, "https://schema.org/EventCancelled"))
	}

	if h.HasNext {
		meta.JSONLD = append(meta.JSONLD, event(site, h, h.Next, "https://schema.org/EventScheduled"))
	}

	return Page(site, meta, NavNone,
		elem.Main(nil,
			hero(h, day),
			format(),
			join(h),
			location(h),
		),
	)
}

func hero(h Home, day string) elem.Node {
	buttons := []elem.Node{}
	if h.Venue.BookingURL != "" {
		buttons = append(buttons, external(h.Venue.BookingURL,
			"rounded-full bg-red px-6 py-[15px] font-semibold text-white no-underline hover:bg-red-dark hover:text-white",
			elem.Text("Book a table at "+h.Venue.Name)))
	}

	buttons = append(buttons, elem.A(attrs.Props{
		attrs.Href:  "/leaderboard",
		attrs.Class: "rounded-full border-2 border-ink px-5 py-[13px] font-semibold text-ink no-underline hover:text-red",
	}, elem.Text("Leaderboard")))

	return elem.Section(attrs.Props{attrs.Class: "mx-auto grid max-w-[1080px] items-center gap-14 px-4 pt-10 pb-16 sm:px-6 sm:pt-16 sm:pb-20 md:grid-cols-2"},
		elem.Div(attrs.Props{attrs.Class: "flex flex-col gap-6"},
			elem.H1(attrs.Props{attrs.Class: "font-display m-0 text-[clamp(44px,6vw,76px)] leading-[1.02] font-medium tracking-[-0.015em]"},
				elem.Text("Pub quiz in Leiden, every "),
				elem.Span(attrs.Props{attrs.Class: "relative inline-block italic text-red"}, elem.Text(day), elem.Raw(ring)),
			),
			elem.P(attrs.Props{attrs.Class: "m-0 max-w-[40ch] text-[17px] leading-relaxed text-body sm:text-[19px]"},
				elem.Text("Eight rounds of ten questions, including a picture round and a music round. Teams of up to six play for the prize. We play at "+h.Venue.Name+"."),
			),
			elem.Div(attrs.Props{attrs.Class: "flex flex-wrap items-center gap-3"}, buttons...),
			nextLine(h),
		),
		scoreSheet(),
	)
}

func nextLine(h Home) elem.Node {
	skipped := elem.Node(elem.None())
	if h.Skipped != nil {
		text := "No quiz on " + LongDate(h.Skipped.Date) + "."
		if h.Skipped.Note != "" {
			text = "No quiz on " + LongDate(h.Skipped.Date) + ": " + h.Skipped.Note
		}

		skipped = elem.P(attrs.Props{attrs.Class: "m-0 rounded-xl bg-pink px-4 py-3 text-[15px] font-semibold text-ink"}, elem.Text(text))
	}

	if !h.HasNext {
		return skipped
	}

	fee := Fee(h.FeeCents) + " per person"
	if h.FeeCents == 0 {
		fee = "free to play"
	}

	parts := []string{h.Next.Room, fee}
	children := []elem.Node{
		elem.Text("Next quiz: "),
		elem.Strong(attrs.Props{attrs.Class: "text-ink"}, elem.Text(LongDate(h.Next.Date)+", "+h.Next.Start)),
		elem.Text(" · " + strings.Join(parts, " · ")),
	}

	if h.Next.Note != "" {
		children = append(children, elem.Br(nil), elem.Text(h.Next.Note))
	}

	if h.Arrive != "" {
		children = append(children, elem.Br(nil), elem.Text(h.Arrive))
	}

	return elem.Fragment(skipped, elem.P(attrs.Props{attrs.Class: "m-0 text-[15px] leading-relaxed text-muted"}, children...))
}

// scoreSheet is a drawing: an example sheet, not data.
func scoreSheet() elem.Node {
	scores := [8]string{"8", "6½", "9", "7", "10"}

	rows := make([]elem.Node, 0, len(RoundLabels))
	for i, label := range RoundLabels {
		rows = append(rows, elem.Div(attrs.Props{attrs.Class: "flex h-9 items-center gap-3 text-[15px]"},
			elem.Span(attrs.Props{attrs.Class: "w-[72px] text-muted"}, elem.Text("Round "+itoa(i+1))),
			elem.Span(attrs.Props{attrs.Class: "flex-1 font-medium"}, elem.Text(label)),
			elem.Span(attrs.Props{attrs.Class: "font-hand w-14 text-right text-[26px] text-blue"}, elem.Text(scores[i])),
			elem.Span(attrs.Props{attrs.Class: "w-7 text-[13px] text-muted"}, elem.Text("/10")),
		))
	}

	return elem.Div(attrs.Props{attrs.Class: "relative p-4"},
		elem.Div(attrs.Props{
			attrs.Role:      "img",
			attrs.AriaLabel: "Example score sheet: eight rounds, round 1 is the picture round, round 7 is the music round",
			attrs.Class:     "flex -rotate-2 flex-col gap-1 rounded-[10px] border-[1.5px] border-ink bg-white px-5 py-6 shadow-[8px_8px_0_var(--color-mist)] sm:px-7",
		},
			elem.Div(attrs.Props{attrs.Class: "flex items-baseline justify-between border-b-[1.5px] border-ink pb-2"},
				elem.Span(attrs.Props{attrs.Class: "text-[13px] font-semibold tracking-widest uppercase"}, elem.Text("Score sheet")),
				elem.Span(attrs.Props{attrs.Class: "font-hand text-[26px] text-blue"}, elem.Text("Team: ________")),
			),
			elem.Fragment(rows...),
			elem.Div(attrs.Props{attrs.Class: "flex items-center justify-between border-t-[1.5px] border-ink pt-2"},
				elem.Span(attrs.Props{attrs.Class: "font-semibold"}, elem.Text("Total")),
				elem.Span(attrs.Props{attrs.Class: "font-hand text-[32px] text-red"}, elem.Text("?? / 80")),
			),
		),
		elem.Div(attrs.Props{
			attrs.AriaHidden: "true",
			attrs.Class:      "absolute -top-4 -right-2 flex size-28 rotate-12 flex-col items-center justify-center rounded-full bg-red text-center text-[13px] leading-tight font-semibold text-white shadow-[0_0_0_4px_var(--color-paper),0_0_0_5.5px_var(--color-red)]",
		},
			elem.Span(attrs.Props{attrs.Class: "font-display text-[34px] leading-none"}, elem.Text("6")),
			elem.Text("or fewer"), elem.Br(nil), elem.Text("to win"),
		),
	)
}

func formatCard(head elem.Node, title, text string) elem.Node {
	return elem.Div(attrs.Props{attrs.Class: "flex flex-col gap-1.5 rounded-2xl bg-paper p-6"},
		head,
		elem.Span(attrs.Props{attrs.Class: "font-semibold"}, elem.Text(title)),
		elem.Span(attrs.Props{attrs.Class: "text-[15px] leading-normal text-muted"}, elem.Text(text)),
	)
}

func bigNumber(n string) elem.Node {
	return elem.Span(attrs.Props{attrs.Class: "font-display text-[60px] leading-none text-red"}, elem.Text(n))
}

func format() elem.Node {
	return elem.Section(attrs.Props{attrs.ID: "format", attrs.Class: "bg-mist"},
		elem.Div(attrs.Props{attrs.Class: "mx-auto flex max-w-[1080px] flex-col gap-9 px-4 py-16 sm:px-6 sm:py-[72px]"},
			h2("Format"),
			elem.Div(attrs.Props{attrs.Class: "grid grid-cols-2 gap-4 lg:grid-cols-4"},
				formatCard(bigNumber("8"), "Rounds", "Six general knowledge rounds, plus pictures and music."),
				formatCard(bigNumber("10"), "Questions per round", "80 points in total. Half points count."),
				formatCard(elem.Raw(iconPicture), "Picture round", "10 pictures. Round 1."),
				formatCard(elem.Raw(iconMusic), "Music round", "10 song clips. Round 7."),
			),
			elem.P(attrs.Props{attrs.Class: "m-0 max-w-[62ch] text-[17px] leading-relaxed"},
				elem.Text("Teams of up to six players can win the prize. Larger teams can play, but do not count for the prize or for wins on the leaderboard."),
			),
		),
	)
}

func step(n, text string) elem.Node {
	return elem.Li(attrs.Props{attrs.Class: "flex items-baseline gap-3.5"},
		elem.Span(attrs.Props{attrs.Class: "inline-flex size-[30px] flex-none items-center justify-center rounded-full border-[1.5px] border-ink text-sm font-semibold"}, elem.Text(n)),
		elem.Text(text),
	)
}

func join(h Home) elem.Node {
	book := elem.Node(elem.None())
	if h.Venue.BookingURL != "" {
		book = external(h.Venue.BookingURL, "self-start py-3 font-semibold", elem.Text("Book at "+h.Venue.Name+" ↗"))
	}

	return elem.Section(attrs.Props{attrs.Class: "mx-auto grid max-w-[1080px] gap-14 px-4 py-16 sm:px-6 sm:py-[72px] md:grid-cols-2"},
		elem.Div(attrs.Props{attrs.Class: "flex flex-col gap-4"},
			h2("How to join"),
			elem.Ol(attrs.Props{attrs.Class: "m-0 flex list-none flex-col gap-3.5 p-0 text-[17px] leading-normal"},
				step("1", "Book a table at "+h.Venue.Name+" for "+h.Weekday.String()+" evening. Tables fill up."),
				step("2", "Use the same team name every week. The leaderboard adds up your points by name."),
				step("3", "Phones stay away all evening. Talk to your team, and to the table next to you."),
			),
			book,
		),
		seasonTop(h),
	)
}

func seasonTop(h Home) elem.Node {
	if len(h.Top) == 0 {
		return elem.Div(attrs.Props{attrs.Class: "flex flex-col gap-4"},
			elem.H2(attrs.Props{attrs.Class: "font-display m-0 text-[32px] font-medium sm:text-[40px]"}, elem.Text("Season "), em(itoa(h.Season))),
			elem.P(attrs.Props{attrs.Class: "m-0 text-body"}, elem.Text("No results yet this season.")),
		)
	}

	items := make([]elem.Node, 0, len(h.Top))
	for _, r := range h.Top {
		if r.Rank > 3 {
			break
		}

		badge := "bg-mist"
		border := "border-line"

		switch r.Rank {
		case 1:
			badge, border = "bg-red text-white", "border-ink"
		case 2:
			badge = "bg-blue text-white"
		}

		items = append(items, elem.Li(attrs.Props{attrs.Class: "flex items-center gap-3.5 rounded-xl border-[1.5px] bg-white px-4 py-3 " + border},
			elem.Span(attrs.Props{attrs.Class: "inline-flex size-8 flex-none items-center justify-center rounded-full font-semibold " + badge}, elem.Text(itoa(r.Rank))),
			elem.Span(attrs.Props{attrs.Class: "min-w-0 flex-1 font-semibold break-words"}, elem.Text(r.Name)),
			elem.Span(attrs.Props{attrs.Class: "hidden text-[15px] text-muted sm:inline"}, elem.Text(plural(r.Wins, "win", "wins"))),
			elem.Span(attrs.Props{attrs.Class: "w-16 text-right tabular-nums"}, elem.Text(Points(r.Tenths))),
		))
	}

	return elem.Div(attrs.Props{attrs.Class: "flex flex-col gap-4"},
		elem.Div(attrs.Props{attrs.Class: "flex flex-wrap items-baseline justify-between gap-3"},
			elem.H2(attrs.Props{attrs.Class: "font-display m-0 text-[32px] font-medium sm:text-[40px]"}, elem.Text("Season "), em(itoa(h.Season))),
			elem.A(attrs.Props{attrs.Href: "/leaderboard", attrs.Class: "py-2 font-semibold"}, elem.Text("Full table")),
		),
		elem.Ol(attrs.Props{attrs.Class: "m-0 flex list-none flex-col gap-2 p-0"}, items...),
		elem.P(attrs.Props{attrs.Class: "m-0 text-[15px] text-muted"},
			elem.Text("Last quiz: "+LongDate(h.Latest)+" · "),
			elem.A(attrs.Props{attrs.Href: "/rounds/" + h.Latest, attrs.Class: "font-semibold"}, elem.Text("Results of this quiz")),
		),
	)
}

func location(h Home) elem.Node {
	lines := []elem.Node{elem.Text(h.Venue.Name)}
	for part := range strings.SplitSeq(h.Venue.Address, ",") {
		lines = append(lines, elem.Br(nil), elem.Text(strings.TrimSpace(part)))
	}

	where := elem.Node(elem.None())
	if h.HasNext {
		where = elem.P(attrs.Props{attrs.Class: "m-0 text-[15px] text-dim"}, elem.Text("Next quiz: "+h.Next.Room+"."))
	}

	maps := elem.Node(elem.None())
	if h.Venue.MapURL != "" {
		maps = external(h.Venue.MapURL, "self-start py-3 font-semibold text-pink hover:text-white", elem.Text("Open in maps ↗"))
	}

	return elem.Section(attrs.Props{attrs.ID: "visit", attrs.Class: "mx-auto mb-[72px] max-w-[1080px] px-4 sm:px-6"},
		elem.Div(attrs.Props{attrs.Class: "flex flex-col gap-3 rounded-3xl bg-ink p-8 text-paper sm:p-10"},
			elem.H2(attrs.Props{attrs.Class: "font-display m-0 text-[32px] font-medium sm:text-[40px]"}, elem.Text("Location")),
			elem.P(attrs.Props{attrs.Class: "m-0 text-[17px] leading-relaxed"}, lines...),
			where,
			maps,
		),
	)
}

// event is a quiz night as schema.org data, so search shows the date.
func event(site Site, h Home, o quiz.Occurrence, status string) map[string]any {
	// "Street 1, 1234 AB Leiden": the town is after the last comma.
	street, town := h.Venue.Address, ""
	if i := strings.LastIndex(h.Venue.Address, ","); i >= 0 {
		street, town = h.Venue.Address[:i], h.Venue.Address[i+1:]
	}

	start := o.Date
	if t, err := time.ParseInLocation(time.DateOnly+" 15:04", o.Date+" "+o.Start, quiz.Amsterdam); err == nil {
		start = t.Format(time.RFC3339)
	}

	offer := map[string]any{
		"@type":         "Offer",
		"price":         price(h.FeeCents),
		"priceCurrency": "EUR",
	}
	if h.Venue.BookingURL != "" {
		offer["url"] = h.Venue.BookingURL
	}

	return map[string]any{
		"@type":               "Event",
		"name":                SiteName,
		"description":         "Eight rounds of ten questions, including a picture round and a music round.",
		"startDate":           start,
		"eventStatus":         status,
		"eventAttendanceMode": "https://schema.org/OfflineEventAttendanceMode",
		"location": map[string]any{
			"@type": "Place",
			"name":  h.Venue.Name,
			"address": map[string]any{
				"@type":           "PostalAddress",
				"streetAddress":   strings.TrimSpace(street),
				"addressLocality": strings.TrimSpace(town),
				"addressCountry":  "NL",
			},
		},
		"offers":    offer,
		"organizer": map[string]any{"@type": "Organization", "name": SiteName, "url": site.BaseURL + "/"},
	}
}
