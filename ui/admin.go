package ui

import (
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/chasefleming/elem-go"
	"github.com/chasefleming/elem-go/attrs"

	"github.com/kradalby/leidenquiz/quiz"
)

// AdminSettings is the settings form's values, as typed.
type AdminSettings struct {
	// Version is which settings the page showed.
	Version     string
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
	// DefaultPrompt is shown to copy back after the prompt was changed.
	DefaultPrompt string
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
	// Keys are the forms of a name it answers to.
	Keys []string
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
	// CancelBox is the Cancelled checkbox, as stored or as typed.
	CancelBox bool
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

	// PlayedAt is where and when, as Publish records it.
	PlayedAt string

	// Prompt is the upload prompt with this night filled in; empty hides it.
	Prompt string

	// Version is what the page shows, for the forms that act on it. "" is a
	// page with a form as typed: it hides what is stored, so nothing on it may
	// act on that.
	Version string

	Scores AdminScores
}

// AdminScores is the scores editor, as stored or as typed.
type AdminScores struct {
	Version string
	// Caps is points per round; its length is the number of rounds shown.
	Caps []string
	Rows []ScoreRow
	// Blank is how many empty rows follow Rows.
	Blank int
	// MinRounds is the rounds saved, which the sheet may not hide.
	MinRounds int
	Teams     []TeamChoice
	// Spellings are the stored aliases, suggested beside team names.
	Spellings []string
	// Flash and Problem answer the last Show or Save, on the sheet, which is
	// where the browser lands.
	Flash, Problem string
	// Pick is the stored winner of a tie for first, "" for none.
	Pick string
	// Live is a published night: a save is public at once.
	Live bool
}

// ScoreRow is one team's line in the scores editor.
type ScoreRow struct {
	Name    string
	Team    string // a team id, "new", or "" to match by name
	Players string
	Rounds  []string
	Total   string
	// Spare is a row the page offered empty.
	Spare bool
	// Remove takes the row off the sheet on the next save.
	Remove bool
	// Problems are why a save was refused, shown under the row.
	Problems []string
}

const inputClass = "min-h-11 w-full min-w-0 rounded-lg border-[1.5px] border-muted bg-white px-3 text-base"

const textareaClass = inputClass + " py-2"

// messages is a page's or a form's answer to the last action.
func messages(flash, problem string) []elem.Node {
	notes := []elem.Node{}
	if flash != "" {
		notes = append(notes, elem.P(attrs.Props{attrs.Role: "status", attrs.Class: "m-0 rounded-xl bg-mist px-4 py-3"}, elem.Text(flash)))
	}

	if problem != "" {
		notes = append(notes, elem.P(attrs.Props{attrs.Role: "alert", attrs.Class: "m-0 rounded-xl bg-pink px-4 py-3 text-ink"}, elem.Text(problem)))
	}

	return notes
}

// AdminPage wraps an admin body: no analytics, never indexed.
func AdminPage(site Site, title, flash, problem string, body ...elem.Node) *elem.Element {
	notes := messages(flash, problem)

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
					elem.A(attrs.Props{attrs.Href: "/admin/teams", attrs.Class: "p-3 text-ink"}, elem.Text("Teams")),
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
	p := attrs.Props{attrs.Name: name, attrs.ID: name, attrs.Value: attr(value), attrs.Class: inputClass, attrs.Type: "text"}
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
	return elem.Input(attrs.Props{attrs.Type: "hidden", attrs.Name: name, attrs.Value: attr(value)})
}

// attr works around elem-go taking a value wrapped in apostrophes for one
// already quoted and dropping them, so 'allo allo' would post as allo allo.
// Wrapped once more, elem-go strips only the added pair and escapes the rest.
func attr(v string) string {
	if len(v) >= 2 && strings.HasPrefix(v, "'") && strings.HasSuffix(v, "'") {
		return "'" + v + "'"
	}

	return v
}

const submitClass = "min-h-11 self-start rounded-full bg-ink px-6 font-semibold text-paper"

func submit(label string) elem.Node {
	return elem.Button(attrs.Props{attrs.Type: "submit", attrs.Class: submitClass}, elem.Text(label))
}

// form posts to action, with autocomplete off: a browser that refills old
// input on reload would put it beside a newer hidden version. The
// handler checks name, so an empty or mangled body is refused instead of
// clearing fields.
//
// version is what the page showed, for a handler that refuses an older one;
// "" sends none.
func form(action, name, version string, children ...elem.Node) elem.Node {
	head := []elem.Node{hidden("form", name)}
	if version != "" {
		head = append(head, hidden("version", version))
	}

	return elem.Form(attrs.Props{attrs.Method: "post", attrs.Action: action, attrs.Autocomplete: "off", attrs.Class: "flex flex-col gap-4 rounded-2xl border-[1.5px] border-line bg-white p-5"},
		append(head, children...)...)
}

func section(title string, children ...elem.Node) elem.Node {
	return elem.Section(attrs.Props{attrs.Class: stackClass},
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
		form("/admin/settings", "settings", s.Version,
			elem.Label(attrs.Props{attrs.For: "weekday", attrs.Class: "flex flex-col gap-1 text-sm font-medium"},
				elem.Text("Quiz day"),
				elem.Select(attrs.Props{attrs.Name: "weekday", attrs.ID: "weekday", attrs.Class: inputClass}, days...)),
			field("Start time", "start", s.Start, attrs.Props{attrs.Type: "time"}),
			field("Price per person (€)", "fee", s.Fee, attrs.Props{inputMode: "decimal"}),
			field("Arrival note", "arrive", s.Arrive, nil),
			field("Venue name", "venue", s.VenueName, nil),
			field("Address (street, town)", "address", s.Address, nil),
			field("Default room", "room", s.DefaultRoom, nil),
			field("Map link", "map", s.MapURL, attrs.Props{attrs.Type: "url"}),
			field("Booking link", "booking", s.BookingURL, attrs.Props{attrs.Type: "url"}),
			elem.Label(attrs.Props{attrs.For: "upload_prompt", attrs.Class: "flex min-w-0 flex-col gap-1 text-sm font-medium"},
				elem.Text("Upload prompt"),
				elem.Textarea(attrs.Props{attrs.Name: "upload_prompt", attrs.ID: "upload_prompt", attrs.Rows: "12", attrs.Class: textareaClass}, elem.Text(s.Prompt))),
			note("Shown on each played night's page to paste into an LLM agent with the score file; empty hides it. {admin} becomes the admin address, {base} the public site address, {date} the night's date."),
			submit("Save settings"),
		),
		elem.Details(attrs.Props{attrs.Class: stackClass},
			elem.Summary(attrs.Props{attrs.Class: "min-h-11 cursor-pointer font-semibold"}, elem.Text("Default upload prompt")),
			note("The prompt the site started with, to copy back into the field above."),
			copyBox("default-prompt", "Default upload prompt", s.DefaultPrompt),
		),
	)
}

// copyBox is read-only text with a button that copies it.
func copyBox(id, label, text string) elem.Node {
	return elem.Fragment(
		elem.Textarea(attrs.Props{attrs.ID: id, attrs.Readonly: "true", attrs.Rows: "12", attrs.AriaLabel: label, attrs.Class: textareaClass}, elem.Text(text)),
		elem.Button(attrs.Props{attrs.Type: "button", "data-copy": id, attrs.Class: submitClass}, elem.Text("Copy prompt")),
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

// AdminTeam is a team on the teams page.
type AdminTeam struct {
	ID         int64
	Name       string
	Aliases    []string
	Nights     int64
	LastPlayed string
}

// AdminTeamsPage renames teams, edits the spellings they answer to, and
// merges two that are one.
func AdminTeamsPage(site Site, teams []AdminTeam, version, flash, problem string) *elem.Element {
	names := make([]elem.Node, 0, len(teams))
	items := make([]elem.Node, 0, len(teams))

	for _, t := range teams {
		id := strconv.FormatInt(t.ID, 10)
		base := "/admin/teams/" + id
		names = append(names, elem.Option(attrs.Props{attrs.Value: attr(t.Name)}, elem.Text("")))

		summary := []string{t.Name, plural(int(t.Nights), "night", "nights")}
		if t.LastPlayed != "" {
			summary = append(summary, "last "+t.LastPlayed)
		}

		spellings := make([]elem.Node, 0, len(t.Aliases))
		for _, s := range t.Aliases {
			spellings = append(spellings, elem.Li(nil,
				elem.Form(attrs.Props{attrs.Method: "post", attrs.Action: base + "/unalias", attrs.Class: "flex flex-wrap items-center gap-3"},
					hidden("form", "unalias"), hidden("version", version), hidden("spelling", s),
					elem.Span(nil, elem.Text(s)),
					elem.Button(attrs.Props{attrs.Type: "submit", attrs.AriaLabel: "Remove " + s, attrs.Class: "min-h-11 px-3 text-ink underline"}, elem.Text("Remove")),
				)))
		}

		var unused elem.Node = elem.None()
		if t.Nights == 0 {
			unused = form(base+"/delete", "delete", version, note("This team has no scores."), submit("Delete team"))
		}

		items = append(items, elem.Details(attrs.Props{attrs.Class: "rounded-2xl border-[1.5px] border-line bg-white p-5"},
			elem.Summary(attrs.Props{attrs.Class: "min-h-11 cursor-pointer font-semibold"}, elem.Text(strings.Join(summary, " · "))),
			elem.Div(attrs.Props{attrs.Class: "mt-4 flex flex-col gap-4"},
				form(base+"/rename", "rename", version,
					note("The old name stays as a spelling, so sheets that use it still match."),
					field("Name", "name", t.Name, attrs.Props{attrs.ID: "name-" + id}),
					submit("Rename"),
				),
				note("Other spellings that are this team. Case does not matter."),
				elem.Ul(attrs.Props{attrs.Class: "m-0 list-none divide-y divide-line-soft p-0"}, spellings...),
				form(base+"/alias", "alias", version,
					field("New spelling", "spelling", "", attrs.Props{attrs.ID: "spelling-" + id}),
					submit("Add spelling"),
				),
				form(base+"/merge", "merge", version,
					note("For two teams that are really one: the other team's scores, spellings and tie-break wins move to "+t.Name+", and it is deleted."),
					field("Name of the team to merge into this one", "from", "", attrs.Props{attrs.ID: "from-" + id, attrs.List: "team-names"}),
					elem.Label(attrs.Props{attrs.For: "confirm-" + id, attrs.Class: "flex min-h-11 items-center gap-3 text-base"},
						elem.Input(attrs.Props{attrs.Type: "checkbox", attrs.Name: "confirm", attrs.ID: "confirm-" + id, attrs.Value: "1", attrs.Class: "size-5"}),
						elem.Text("Yes, merge it into "+t.Name+". This cannot be undone.")),
					submit("Merge"),
				),
				unused,
			),
		))
	}

	if len(items) == 0 {
		items = append(items, elem.P(attrs.Props{attrs.Class: "m-0 text-muted"}, elem.Text("None.")))
	}

	return AdminPage(site, "Teams", flash, problem,
		elem.Datalist(attrs.Props{attrs.ID: "team-names"}, names...),
		elem.Div(attrs.Props{attrs.Class: stackClass}, items...))
}

// AdminNightPage edits one night.
func AdminNightPage(site Site, n AdminNight, flash, problem string) *elem.Element {
	base := "/admin/nights/" + n.Date

	unsaved := n.Version == ""

	publish := form(base+"/publish", "publish", n.Version, publishControls(n)...)
	if unsaved {
		// The address is the refused form's, so a reload would send it again.
		publish = elem.P(attrs.Props{attrs.Class: "m-0 text-sm text-muted"},
			elem.Text("Something below is not saved. Save it first, or "),
			elem.A(attrs.Props{attrs.Href: base, attrs.Class: "text-ink underline"}, elem.Text("drop it and show what is stored")),
			elem.Text("."))
	}

	body := []elem.Node{section("Publish", publish)}

	// Scores are for nights that were played. A sheet typed before the night
	// was cancelled still shows, or its text would be lost.
	played := !n.Future && !n.Cancelled
	if played || n.Scores.Flash+n.Scores.Problem != "" {
		if played && n.Prompt != "" {
			body = append(body, section("Upload scores",
				note("Paste this into an LLM agent together with the score file."),
				copyBox("prompt", "Upload prompt", n.Prompt),
			))
		}

		body = append(body, section("Scores", scoresForm(base, n.Scores)))
	}

	if len(n.Tied) > 1 && !unsaved {
		body = append(body, section("Tie for first", tiebreak(base, n)))
	}

	body = append(body,
		section("Schedule",
			form(base+"/schedule", "schedule", "",
				note("This shows on the front page before the night. Empty fields use the default: "+n.Defaults+"."),
				field("Start time", "start", n.Start, attrs.Props{attrs.Type: "time"}),
				field("Room", "room", n.Room, nil),
				field("Note on the front page", "note", n.Note, nil),
				check("Cancelled", "cancelled", n.CancelBox),
				submit("Save schedule"),
			)),
		section("Quizmaster and music round", musicForm(base, n)),
		section("Where it was played",
			form(base+"/played", "played", "",
				note("Filled in on Publish when empty. Correct it here if the night was played somewhere else."),
				field("Venue", "venue", n.PlayedVenue, attrs.Props{attrs.ID: "played-venue"}),
				field("Room", "room", n.PlayedRoom, attrs.Props{attrs.ID: "played-room"}),
				field("Start time", "time", n.PlayedTime, attrs.Props{attrs.Type: "time", attrs.ID: "played-time"}),
				submit("Save"),
			)),
	)

	if n.Stored && !unsaved {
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
	if n.PlayedAt != "" {
		out = append(out, note("Publish records where it was played: "+n.PlayedAt+"."))
	}

	if n.Today {
		out = append(out, check("The quiz is finished", "finished", false))
	}

	return append(out, submit("Publish"))
}

func tiebreak(base string, n AdminNight) elem.Node {
	opts := make([]elem.Node, 0, 1+len(n.Tied))
	opts = append(opts, elem.Option(attrs.Props{attrs.Value: ""}, elem.Text("No pick: they share the win")))
	for _, t := range n.Tied {
		p := attrs.Props{attrs.Value: strconv.FormatInt(t.ID, 10)}
		if t.ID == n.Tiebreak {
			p[attrs.Selected] = "true"
		}

		opts = append(opts, elem.Option(p, elem.Text(t.Name)))
	}

	return form(base+"/tiebreak", "tiebreak", n.Version,
		note("These teams have the same top score. Pick the team that won the tie-break question, or leave it unpicked and they all win."),
		elem.Label(attrs.Props{attrs.For: "team", attrs.Class: "flex flex-col gap-1 text-sm font-medium"},
			elem.Text("Winner"),
			elem.Select(attrs.Props{attrs.Name: "team", attrs.ID: "team", attrs.Class: inputClass}, opts...)),
		submit("Save winner"),
	)
}

const cellClass = "min-h-11 w-16 rounded-lg border-[1.5px] border-muted bg-white px-2 text-base"

// scoresForm is the table that saves the night's scores the way an upload
// does. Its Show button posts the same form to redraw it at another size,
// so nothing typed is lost.
func scoresForm(base string, s AdminScores) elem.Node {
	input := func(name, value, label, class string, extra attrs.Props) elem.Node {
		p := attrs.Props{attrs.Type: "text", attrs.Name: name, attrs.Value: attr(value), attrs.AriaLabel: label, attrs.Class: class}
		for k, v := range extra {
			p[k] = v
		}

		return elem.Td(attrs.Props{attrs.Class: "p-1"}, elem.Input(p))
	}
	number := attrs.Props{inputMode: "decimal"}
	th := func(text string) elem.Node {
		return elem.Th(attrs.Props{attrs.Scope: "col", attrs.Class: "p-1 font-medium"}, elem.Text(text))
	}

	cols := 5 + len(s.Caps)
	head := append(make([]elem.Node, 0, cols), th("Name"), th("Team"), th("Players"))
	caps := append(make([]elem.Node, 0, cols), elem.Td(attrs.Props{"colspan": "3", attrs.Class: "p-1 text-right"}, elem.Text("Maximum per round")))

	for k, c := range s.Caps {
		round := strconv.Itoa(k + 1)
		head = append(head, th(round))
		caps = append(caps, input("cap-"+round, c, "Round "+round+" maximum", cellClass, attrs.Props{inputMode: "decimal", attrs.Placeholder: "10"}))
	}

	head = append(head, th("Total"), th("Remove"))
	rows := []elem.Node{elem.Tr(nil, head...), elem.Tr(nil, caps...)}

	for i, r := range append(slices.Clone(s.Rows), make([]ScoreRow, s.Blank)...) {
		n := strconv.Itoa(i)
		label := "Row " + strconv.Itoa(i+1)

		opt := func(value, text string) elem.Node {
			p := attrs.Props{attrs.Value: value}
			if value == r.Team {
				p[attrs.Selected] = "true"
			}

			return elem.Option(p, elem.Text(text))
		}

		opts := append(make([]elem.Node, 0, 2+len(s.Teams)), opt("", "Match by name"), opt("new", "New team"))
		for _, t := range s.Teams {
			opts = append(opts, opt(strconv.FormatInt(t.ID, 10), t.Name))
		}

		// Without its option the browser would send "Match by name" instead,
		// and the scores could land on another team.
		if r.Team != "" && r.Team != "new" && !slices.ContainsFunc(s.Teams, func(t TeamChoice) bool { return strconv.FormatInt(t.ID, 10) == r.Team }) {
			opts = append(opts, opt(r.Team, "Merged or deleted: pick again"))
		}

		cells := append(make([]elem.Node, 0, cols),
			input("name"+n, r.Name, label+" name", inputClass+" min-w-40", attrs.Props{attrs.List: "team-names"}),
			elem.Td(attrs.Props{attrs.Class: "p-1"}, elem.Select(attrs.Props{attrs.Name: "team" + n, attrs.AriaLabel: label + " team", attrs.Class: inputClass + " min-w-40"}, opts...)),
			input("players"+n, r.Players, label+" players", cellClass, attrs.Props{inputMode: "numeric"}),
		)

		for k := range s.Caps {
			var v string
			if k < len(r.Rounds) {
				v = r.Rounds[k]
			}

			round := strconv.Itoa(k + 1)
			cells = append(cells, input("r"+n+"-"+round, v, label+" round "+round, cellClass, number))
		}

		// A row with round scores has their sum as its total, shown and
		// never sent: sum says so, or a total lost on the way looks the same.
		if sum, ok := roundSum(r.Rounds); ok && r.Total == "" {
			cells = append(cells, elem.Td(attrs.Props{attrs.Class: "p-1 px-2 text-right tabular-nums"}, elem.Text(sum), hidden("sum"+n, "1")))
		} else {
			cells = append(cells, input("total"+n, r.Total, label+" total", cellClass, number))
		}

		if i < len(s.Rows) {
			p := attrs.Props{attrs.Type: "checkbox", attrs.Name: "remove" + n, attrs.Value: "1", attrs.AriaLabel: label + " remove", attrs.Class: "size-5"}
			if r.Remove {
				p[attrs.Checked] = "true"
			}

			cells = append(cells, elem.Td(attrs.Props{attrs.Class: "p-1 text-center"}, elem.Input(p)))
		}

		rows = append(rows, elem.Tr(nil, cells...))

		if len(r.Problems) > 0 {
			rows = append(rows, elem.Tr(nil, elem.Td(attrs.Props{"colspan": strconv.Itoa(cols), attrs.Role: "alert", attrs.Class: "p-1 text-red"},
				elem.Text(label+": "+strings.Join(r.Problems, " ")))))
		}
	}

	names := make([]elem.Node, 0, len(s.Teams)+len(s.Spellings))
	for _, t := range s.Teams {
		names = append(names, elem.Option(attrs.Props{attrs.Value: attr(t.Name)}, elem.Text("")))
	}

	for _, sp := range s.Spellings {
		names = append(names, elem.Option(attrs.Props{attrs.Value: attr(sp)}, elem.Text("")))
	}

	shown := len(s.Rows) + s.Blank

	top := messages(s.Flash, s.Problem)
	if s.Live {
		top = append(top, note("This night is published: saving changes the site at once."))
	}

	if s.Pick != "" {
		top = append(top, note(s.Pick+" is picked as the winner of the tie for first. Saving drops the pick unless the same teams tie."))
	}

	// #scores: a redraw, by Show or by Enter in a cell, lands back on the
	// sheet instead of the top of the page.
	return form(base+"/scores#scores", "scores", s.Version,
		elem.Div(attrs.Props{attrs.ID: "scores", attrs.Class: "flex flex-col gap-4"}, append(top,
			elem.Div(attrs.Props{attrs.Class: "flex flex-wrap items-end gap-3"},
				field("Rounds", "show-rounds", strconv.Itoa(len(s.Caps)),
					attrs.Props{attrs.Type: "number", attrs.Min: strconv.Itoa(s.MinRounds), attrs.Max: strconv.Itoa(quiz.MaxRounds)}),
				field("Rows", "show-rows", strconv.Itoa(shown),
					attrs.Props{attrs.Type: "number", attrs.Min: strconv.Itoa(len(s.Rows)), attrs.Max: strconv.Itoa(quiz.MaxTeams)}),
				elem.Button(attrs.Props{attrs.Type: "submit", attrs.Name: "show", attrs.Value: "1", attrs.Class: "min-h-11 rounded-full border-[1.5px] border-ink px-6 font-semibold"},
					elem.Text("Show")),
			),
		)...),
		note("Show changes the rounds and rows on the sheet and keeps what is typed; only Save scores saves. "+
			"Saving replaces the night's scores, checked like an upload. Pick a team when a name is new or spelt differently; the pick decides, not the name. "+
			"Tick Remove to take a team off the night. Give round scores or a total, not both. "+
			"A row's total of its rounds is updated by Show or Save; to give a total instead, clear its rounds and press Show. "+
			"To drop the last round, clear its maximum and scores and save."),
		hidden("filled", strconv.Itoa(len(s.Rows))),
		hidden("rows", strconv.Itoa(shown)),
		hidden("rounds", strconv.Itoa(len(s.Caps))),
		elem.Div(attrs.Props{attrs.Class: "overflow-x-auto"},
			elem.Table(attrs.Props{attrs.Class: "text-left text-sm"}, rows...)),
		elem.Datalist(attrs.Props{attrs.ID: "team-names"}, names...),
		// Named, so a Show that lost its name on the way does not save.
		elem.Button(attrs.Props{attrs.Type: "submit", attrs.Name: "save", attrs.Value: "1", attrs.Class: submitClass}, elem.Text("Save scores")),
	)
}

// roundSum adds up typed round scores; false when there are none or one is
// not a number.
func roundSum(rounds []string) (string, bool) {
	var tenths int64

	seen := false

	for _, v := range rounds {
		if strings.TrimSpace(v) == "" {
			continue
		}

		// Only what a save could take.
		p, ok := quiz.ParsePoints(v)
		t, fine := quiz.Tenths(p, quiz.MaxPoints)

		if !ok || !fine {
			return "", false
		}

		tenths += t
		seen = true
	}

	// Plain, not grouped as 1,000: it may be typed back.
	return strconv.FormatFloat(float64(tenths)/10, 'f', -1, 64), seen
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

	return form(base+"/info", "info", "",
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
		out = append(out, form(base+"/delete-results", "delete-results", n.Version,
			note("Removes the "+plural(n.Teams, "team's score", "teams' scores")+" of this night. An upload can add them again."),
			check("Yes, delete the scores", "confirm", false),
			submit("Delete scores"),
		))
	}

	return append(out, form(base+"/delete", "delete", n.Version,
		note("Removes the night with its scores, music and schedule."),
		check("Yes, delete this night", "confirm-night", false),
		submit("Delete night"),
	))
}
