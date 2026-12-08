package ui

import (
	"strconv"
	"strings"
	"time"

	"github.com/chasefleming/elem-go"
	"github.com/chasefleming/elem-go/attrs"
)

// AdminSettings is the settings form's values, as typed.
type AdminSettings struct {
	Weekday     int
	Start       string
	Fee         string // euros, "3.50"
	Arrive      string
	VenueName   string
	Address     string
	MapURL      string
	BookingURL  string
	DefaultRoom string
	Prompt      string
}

// AdminNightRow is a night in the admin list.
type AdminNightRow struct {
	Date      string
	Cancelled bool
	Released  bool
	Teams     int
	Note      string
}

// TeamChoice is a team to pick from.
type TeamChoice struct {
	ID   int64
	Name string
}

// AdminNight is the night page's values.
type AdminNight struct {
	Date   string
	Stored bool
	Today  bool
	Future bool
	// Defaults describes what empty schedule fields inherit.
	Defaults  string
	Start     string
	Room      string
	Note      string
	Cancelled bool
	Released  bool
	Teams     int
	// Tied are the eligible teams tied for first; Tiebreak is the pick.
	Tied     []TeamChoice
	Tiebreak int64

	PlayedVenue, PlayedRoom, PlayedTime string

	Quizmaster string
	Theme      string
	Playlist   string
	Tracks     [10]Track

	// Prompt is the upload prompt with this night filled in; empty hides it.
	Prompt string
}

const inputClass = "min-h-11 w-full min-w-0 rounded-lg border-[1.5px] border-muted bg-white px-3 text-base"

const textareaClass = inputClass + " py-2"

// AdminPage wraps an admin body: no analytics, never indexed.
func AdminPage(site Site, title, flash, problem string, body ...elem.Node) *elem.Element {
	notes := []elem.Node{}
	if flash != "" {
		notes = append(notes, elem.P(attrs.Props{attrs.Role: "status", attrs.Class: "m-0 rounded-xl bg-mist px-4 py-3"}, elem.Text(flash)))
	}

	if problem != "" {
		notes = append(notes, elem.P(attrs.Props{attrs.Role: "alert", attrs.Class: "m-0 rounded-xl bg-pink px-4 py-3 text-ink"}, elem.Text(problem)))
	}

	return elem.Html(attrs.Props{attrs.Lang: "en"},
		elem.Head(nil,
			elem.Meta(attrs.Props{attrs.Charset: "utf-8"}),
			elem.Meta(attrs.Props{attrs.Name: "viewport", attrs.Content: "width=device-width, initial-scale=1"}),
			elem.Meta(attrs.Props{attrs.Name: "robots", attrs.Content: "noindex"}),
			elem.Title(nil, elem.Text(title+" | Admin | "+SiteName)),
			elem.Link(attrs.Props{attrs.Rel: "icon", attrs.Href: site.Assets.URL("favicon.svg"), attrs.Type: "image/svg+xml"}),
			elem.Link(attrs.Props{attrs.Rel: "stylesheet", attrs.Href: site.Assets.URL("site.css")}),
			elem.Script(attrs.Props{attrs.Src: site.Assets.URL("copy.js"), attrs.Defer: "true"}),
		),
		elem.Body(attrs.Props{attrs.Class: "min-h-screen antialiased"},
			elem.Header(attrs.Props{attrs.Class: "mx-auto flex max-w-[860px] flex-wrap items-center justify-between gap-4 px-4 py-4"},
				elem.A(attrs.Props{attrs.Href: "/admin/", attrs.Class: "font-display flex items-center gap-2.5 text-xl font-semibold text-ink no-underline"},
					logo(), elem.Text("Admin")),
				elem.Nav(attrs.Props{attrs.AriaLabel: "Admin", attrs.Class: "-mx-3 flex flex-wrap text-[15px]"},
					elem.A(attrs.Props{attrs.Href: "/admin/", attrs.Class: "p-3 text-ink"}, elem.Text("Nights")),
					elem.A(attrs.Props{attrs.Href: "/admin/settings", attrs.Class: "p-3 text-ink"}, elem.Text("Settings")),
				),
			),
			elem.Main(attrs.Props{attrs.Class: "mx-auto flex max-w-[860px] flex-col gap-8 px-4 pt-4 pb-16"},
				append(append([]elem.Node{elem.H1(attrs.Props{attrs.Class: "font-display m-0 text-4xl font-medium"}, elem.Text(title))}, notes...), body...)...),
		),
	)
}

// field is a labelled input; extra may set attrs.ID when two forms on one
// page share a field name.
func field(label, name, value string, extra attrs.Props) elem.Node {
	p := attrs.Props{attrs.Name: name, attrs.ID: name, attrs.Value: value, attrs.Class: inputClass, attrs.Type: "text"}
	for k, v := range extra {
		p[k] = v
	}

	return elem.Label(attrs.Props{attrs.For: p[attrs.ID], attrs.Class: "flex min-w-0 flex-col gap-1 text-sm font-medium"},
		elem.Text(label), elem.Input(p))
}

func check(label, name string, on bool) elem.Node {
	p := attrs.Props{attrs.Type: "checkbox", attrs.Name: name, attrs.ID: name, attrs.Value: "1", attrs.Class: "size-5"}
	if on {
		p[attrs.Checked] = "true"
	}

	return elem.Label(attrs.Props{attrs.For: name, attrs.Class: "flex min-h-11 items-center gap-3 text-base"}, elem.Input(p), elem.Text(label))
}

func hidden(name, value string) elem.Node {
	return elem.Input(attrs.Props{attrs.Type: "hidden", attrs.Name: name, attrs.Value: value})
}

func submit(label string) elem.Node {
	return elem.Button(attrs.Props{attrs.Type: "submit", attrs.Class: "min-h-11 self-start rounded-full bg-ink px-6 font-semibold text-paper"}, elem.Text(label))
}

// form posts to action; name is checked by the handler, so an empty or
// mangled body is refused instead of clearing fields.
func form(action, name string, children ...elem.Node) elem.Node {
	return elem.Form(attrs.Props{attrs.Method: "post", attrs.Action: action, attrs.Class: "flex flex-col gap-4 rounded-2xl border-[1.5px] border-line bg-white p-5"},
		append([]elem.Node{hidden("form", name)}, children...)...)
}

func section(title string, children ...elem.Node) elem.Node {
	return elem.Section(attrs.Props{attrs.Class: "flex flex-col gap-3"},
		append([]elem.Node{elem.H2(attrs.Props{attrs.Class: "font-display m-0 text-2xl font-medium"}, elem.Text(title))}, children...)...)
}

func note(text string) elem.Node {
	return elem.P(attrs.Props{attrs.Class: "m-0 text-sm text-muted"}, elem.Text(text))
}

// AdminSettingsPage edits the defaults.
func AdminSettingsPage(site Site, s AdminSettings, flash, problem string) *elem.Element {
	days := make([]elem.Node, 0, 7)
	for d := range 7 {
		p := attrs.Props{attrs.Value: strconv.Itoa(d)}
		if d == s.Weekday {
			p[attrs.Selected] = "true"
		}

		days = append(days, elem.Option(p, elem.Text(time.Weekday(d).String())))
	}

	return AdminPage(site, "Settings", flash, problem,
		form("/admin/settings", "settings",
			elem.Label(attrs.Props{attrs.For: "weekday", attrs.Class: "flex flex-col gap-1 text-sm font-medium"},
				elem.Text("Quiz day"),
				elem.Select(attrs.Props{attrs.Name: "weekday", attrs.ID: "weekday", attrs.Class: inputClass}, days...)),
			field("Start time", "start", s.Start, attrs.Props{attrs.Type: "time"}),
			field("Price per person (€)", "fee", s.Fee, attrs.Props{"inputmode": "decimal"}),
			field("Arrival note", "arrive", s.Arrive, nil),
			field("Venue name", "venue", s.VenueName, nil),
			field("Address (street, town)", "address", s.Address, nil),
			field("Default room", "room", s.DefaultRoom, nil),
			field("Map link", "map", s.MapURL, attrs.Props{attrs.Type: "url"}),
			field("Booking link", "booking", s.BookingURL, attrs.Props{attrs.Type: "url"}),
			elem.Label(attrs.Props{attrs.For: "upload_prompt", attrs.Class: "flex min-w-0 flex-col gap-1 text-sm font-medium"},
				elem.Text("Upload prompt"),
				elem.Textarea(attrs.Props{attrs.Name: "upload_prompt", attrs.ID: "upload_prompt", attrs.Rows: "12", attrs.Class: textareaClass}, elem.Text(s.Prompt))),
			note("Shown on each night's page to paste into an LLM agent with the score file. {base} becomes the site address, {date} the night's date."),
			submit("Save settings"),
		),
	)
}

// AdminIndexPage lists the coming and the recent nights.
func AdminIndexPage(site Site, coming, recent []AdminNightRow, flash string) *elem.Element {
	list := func(rows []AdminNightRow) elem.Node {
		if len(rows) == 0 {
			return elem.P(attrs.Props{attrs.Class: "m-0 text-muted"}, elem.Text("None."))
		}

		items := make([]elem.Node, 0, len(rows))
		for _, r := range rows {
			state := []string{LongDate(r.Date) + " " + r.Date[:4]}
			if r.Cancelled {
				state = append(state, "cancelled")
			}

			if r.Teams > 0 {
				state = append(state, plural(r.Teams, "team", "teams"))
			}

			if r.Released {
				state = append(state, "published")
			}

			if r.Note != "" {
				state = append(state, r.Note)
			}

			items = append(items, elem.Li(nil, elem.A(attrs.Props{attrs.Href: "/admin/nights/" + r.Date, attrs.Class: "block py-2.5"}, elem.Text(strings.Join(state, " · ")))))
		}

		return elem.Ul(attrs.Props{attrs.Class: "m-0 list-none divide-y divide-line-soft p-0"}, items...)
	}

	return AdminPage(site, "Nights", flash, "",
		elem.Form(attrs.Props{attrs.Method: "get", attrs.Action: "/admin/nights", attrs.Class: "flex flex-wrap items-end gap-3"},
			field("Go to a date", "date", "", attrs.Props{attrs.Type: "date", attrs.Required: "true"}),
			submit("Open"),
		),
		section("Coming", list(coming)),
		section("Recent", list(recent)),
	)
}

// AdminNightPage edits one night.
func AdminNightPage(site Site, n AdminNight, flash, problem string) *elem.Element {
	base := "/admin/nights/" + n.Date

	body := []elem.Node{
		section("Publish", form(base+"/publish", "publish", publishControls(n)...)),
	}

	if n.Prompt != "" {
		body = append(body, section("Upload scores",
			note("Paste this into an LLM agent together with the score file."),
			elem.Textarea(attrs.Props{attrs.ID: "prompt", attrs.Readonly: "true", attrs.Rows: "12", attrs.AriaLabel: "Upload prompt", attrs.Class: textareaClass}, elem.Text(n.Prompt)),
			elem.Button(attrs.Props{attrs.Type: "button", "data-copy": "prompt", attrs.Class: "min-h-11 self-start rounded-full bg-ink px-6 font-semibold text-paper"}, elem.Text("Copy prompt")),
		))
	}

	if len(n.Tied) > 1 {
		body = append(body, section("Tie for first", tiebreak(base, n)))
	}

	body = append(body,
		section("Schedule",
			form(base+"/schedule", "schedule",
				note("This shows on the front page before the night. Empty fields use the default: "+n.Defaults+"."),
				field("Start time", "start", n.Start, attrs.Props{attrs.Type: "time"}),
				field("Room", "room", n.Room, nil),
				field("Note on the front page", "note", n.Note, nil),
				check("Cancelled", "cancelled", n.Cancelled),
				submit("Save schedule"),
			)),
		section("Quizmaster and music round", musicForm(base, n)),
		section("Where it was played",
			form(base+"/played", "played",
				note("Filled in on Publish when empty. Correct it here if the night was played somewhere else."),
				field("Venue", "venue", n.PlayedVenue, attrs.Props{attrs.ID: "played-venue"}),
				field("Room", "room", n.PlayedRoom, attrs.Props{attrs.ID: "played-room"}),
				field("Start time", "time", n.PlayedTime, attrs.Props{attrs.Type: "time", attrs.ID: "played-time"}),
				submit("Save"),
			)),
	)

	if n.Stored {
		body = append(body, section("Delete", deleteForms(base, n)...))
	}

	return AdminPage(site, FullDate(n.Date), flash, problem, body...)
}

func publishControls(n AdminNight) []elem.Node {
	switch {
	case n.Released:
		return []elem.Node{
			elem.P(attrs.Props{attrs.Class: "m-0"}, elem.Text("Published. Scores and complete rounds are on the site.")),
			hidden("released", "0"),
			submit("Unpublish"),
		}
	case n.Future:
		return []elem.Node{note("A night can be published on its date or later.")}
	case n.Cancelled:
		return []elem.Node{note("A cancelled night cannot be published.")}
	}

	out := []elem.Node{
		elem.P(attrs.Props{attrs.Class: "m-0"}, elem.Text("Not published. Its scores and rounds are hidden; its schedule is public.")),
		hidden("released", "1"),
	}
	if n.Today {
		out = append(out, check("The quiz is finished", "finished", false))
	}

	return append(out, submit("Publish"))
}

func tiebreak(base string, n AdminNight) elem.Node {
	opts := make([]elem.Node, 0, 1+len(n.Tied))
	opts = append(opts, elem.Option(attrs.Props{attrs.Value: ""}, elem.Text("Pick the winner")))
	for _, t := range n.Tied {
		p := attrs.Props{attrs.Value: strconv.FormatInt(t.ID, 10)}
		if t.ID == n.Tiebreak {
			p[attrs.Selected] = "true"
		}

		opts = append(opts, elem.Option(p, elem.Text(t.Name)))
	}

	return form(base+"/tiebreak", "tiebreak",
		note("These teams have the same top score. The tie-break question decides who wins."),
		elem.Label(attrs.Props{attrs.For: "team", attrs.Class: "flex flex-col gap-1 text-sm font-medium"},
			elem.Text("Winner"),
			elem.Select(attrs.Props{attrs.Name: "team", attrs.ID: "team", attrs.Class: inputClass}, opts...)),
		submit("Save winner"),
	)
}

func musicForm(base string, n AdminNight) elem.Node {
	tracks := make([]elem.Node, 0, len(n.Tracks))
	for i, t := range n.Tracks {
		pos := strconv.Itoa(i + 1)
		tracks = append(tracks, elem.Fieldset(attrs.Props{attrs.Class: "m-0 grid min-w-0 gap-2 border-0 p-0 sm:grid-cols-2"},
			elem.Legend(attrs.Props{attrs.Class: "mb-1 text-sm font-semibold"}, elem.Text("Song "+pos)),
			field("Title", "title"+pos, t.Title, nil),
			field("Artist", "artist"+pos, t.Artist, nil),
		))
	}

	return form(base+"/info", "info",
		field("Quizmaster", "quizmaster", n.Quizmaster, nil),
		field("Music theme", "theme", n.Theme, nil),
		field("Playlist link", "playlist", n.Playlist, attrs.Props{attrs.Type: "url"}),
		note("The round shows on the site once all ten songs have a title and an artist and the night is published."),
		elem.Fragment(tracks...),
		submit("Save"),
	)
}

func deleteForms(base string, n AdminNight) []elem.Node {
	out := []elem.Node{}
	if n.Teams > 0 {
		out = append(out, form(base+"/delete-results", "delete-results",
			note("Removes the "+plural(n.Teams, "team's score", "teams' scores")+" of this night. A new import can add them again."),
			check("Yes, delete the scores", "confirm", false),
			submit("Delete scores"),
		))
	}

	return append(out, form(base+"/delete", "delete",
		note("Removes the night with its scores, music and schedule."),
		check("Yes, delete this night", "confirm-night", false),
		submit("Delete night"),
	))
}
