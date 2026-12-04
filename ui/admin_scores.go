package ui

import (
	"strconv"
	"strings"

	"github.com/chasefleming/elem-go"
	"github.com/chasefleming/elem-go/attrs"

	"github.com/kradalby/leidenquiz/db"
	"github.com/kradalby/leidenquiz/db/dbsqlc"
)

// AdminScoresPage edits and reviews a complete night in one form.
func AdminScoresPage(site Site, date string, draft db.ScoreDraft, review db.ScoreReview, reviewed bool) *elem.Element {
	base := "/admin/nights/" + date
	head := make([]elem.Node, 0, db.ScoreRounds+3)
	head = append(head, scoreColumn("Source team"), scoreColumn("Players"))
	caps := make([]elem.Node, 0, db.ScoreRounds+3)
	caps = append(caps, elem.Th(attrs.Props{"scope": "row"}, elem.Text("Round caps")), elem.Td(nil))
	for i, limit := range draft.Caps {
		n := strconv.Itoa(i + 1)
		head = append(head, scoreColumn("R"+n))
		var value string
		if limit != nil {
			value = *limit
		}
		caps = append(caps, elem.Td(nil, scoreCell("Round "+n+" cap", "cap"+n, value, "decimal")))
	}
	head = append(head, scoreColumn("Final total"))
	caps = append(caps, elem.Td(nil))

	rows := make([]elem.Node, 0, len(draft.Rows))
	for i, input := range draft.Rows {
		var result db.ScoreRowReview
		if i < len(review.Rows) {
			result = review.Rows[i]
		}
		rows = append(rows, scoreRow(i, input, result, review.Teams))
	}

	var status string
	if reviewed && review.Token != "" {
		count := 0
		for _, row := range review.Rows {
			if row.Team != "" {
				count++
			}
		}
		status = "Review " + plural(count, "team score", "team scores") + " below. Saving replaces all scores for this date."
	}
	problem := strings.Join(review.Issues, " ")
	if reviewed && review.Token == "" && problem == "" {
		problem = "Check the highlighted rows. Your entries are still in the form."
	}

	buttons := []elem.Node{scoreButton("Review scores", "review")}
	if draft.Version != review.Version {
		buttons = append(buttons, elem.A(attrs.Props{attrs.Href: base + "/scores", attrs.Class: "self-center"}, elem.Text("Reload saved scores")))
	}
	if reviewed && review.Token != "" {
		buttons = append(buttons, scoreButton("Save whole night", "save"))
	}
	if len(draft.Rows) < db.MaxScoreRows {
		buttons = append(buttons, scoreButton("Add rows", "add"))
	}

	return adminPage(site, "Scores · "+FullDate(date), status, problem, "max-w-7xl",
		elem.A(attrs.Props{attrs.Href: base}, elem.Text("Back to night")),
		elem.A(attrs.Props{attrs.Href: base + "/import"}, elem.Text("Upload file or copy LLM prompt")),
		form(base+"/scores", "scores",
			hidden("version", draft.Version), hidden("rows", strconv.Itoa(len(draft.Rows))),
			hidden("review", review.Token),
			note("Enter each team in source order. Leave unknown caps and player counts blank. Enter 0 for a recorded zero. Supply a final total to check it against the round sum."),
			note("Use “Final total only” for a source that gives no round scores. Scroll across the table to reach all columns."),
			elem.Div(attrs.Props{attrs.Class: "overflow-x-auto", attrs.Tabindex: "0", attrs.Role: "region", attrs.AriaLabel: "Whole-night scores"},
				elem.Table(attrs.Props{attrs.Class: "w-full border-separate border-spacing-1 text-left text-sm"},
					elem.THead(nil, elem.Tr(nil, head...), elem.Tr(nil, caps...)),
					elem.TBody(nil, rows...))),
			elem.Div(attrs.Props{attrs.Class: "flex flex-wrap gap-3"}, buttons...),
		),
	)
}

func scoreColumn(label string) elem.Node {
	return elem.Th(attrs.Props{"scope": "col", attrs.Class: "px-1"}, elem.Text(label))
}

func scoreButton(label, action string) elem.Node {
	return elem.Button(attrs.Props{
		attrs.Type: "submit", attrs.Name: "action", attrs.Value: action,
		attrs.Class: "min-h-11 rounded-full bg-ink px-5 font-semibold text-paper",
	}, elem.Text(label))
}

func scoreCell(label, name, value, mode string) elem.Node {
	return elem.Input(attrs.Props{
		attrs.Type: "text", attrs.Name: name, attrs.Value: value, attrs.AriaLabel: label,
		attrs.Class: inputClass, "inputmode": mode, attrs.Autocomplete: "off",
	})
}

func scoreRow(i int, input db.ScoreInput, result db.ScoreRowReview, teams []dbsqlc.Team) elem.Node {
	n := strconv.Itoa(i)
	label := "Row " + strconv.Itoa(i+1) + " "
	name := scoreCell(label+"source team name", "name"+n, input.Name, "text")
	options := []elem.Node{
		scoreTeamOption("", "Match source name", input.Team),
		scoreTeamOption("new", "Create new team", input.Team),
	}
	found := input.Team == "" || input.Team == "new"
	summary := "Choose team"
	if input.Team == "new" {
		summary = "Create new team"
	}
	for _, team := range teams {
		id := strconv.FormatInt(team.ID, 10)
		if input.Team == id {
			found, summary = true, team.Name
		}
		options = append(options, scoreTeamOption(id, team.Name, input.Team))
	}
	if !found {
		options = append(options, scoreTeamOption(input.Team, "Unavailable team", input.Team))
	}

	identity := []elem.Node{
		elem.Summary(attrs.Props{attrs.Class: "cursor-pointer"}, elem.Text(summary)),
		elem.Select(attrs.Props{
			attrs.Name: "team" + n, attrs.AriaLabel: label + "canonical team", attrs.Class: inputClass,
		}, options...),
		check("Remember spelling as alias", "alias"+n, input.Remember),
	}
	if input != (db.ScoreInput{}) {
		identity = append(identity, elem.Button(attrs.Props{
			attrs.Type: "submit", attrs.Name: "remove", attrs.Value: n,
			attrs.AriaLabel: "Remove " + strings.TrimSpace(label), attrs.Class: "min-h-11 underline",
		}, elem.Text("Remove row")))
	}
	details := attrs.Props{attrs.Class: "mt-1"}
	if len(result.Issues) > 0 {
		details["open"] = "true"
	}
	team := []elem.Node{name, elem.Details(details, identity...)}
	if result.Team != "" {
		team = append(team, elem.P(attrs.Props{attrs.Class: "my-1 font-semibold"}, elem.Text(result.Team+" · "+result.Match)))
	}
	if len(result.Issues) > 0 {
		items := make([]elem.Node, 0, len(result.Issues))
		for _, issue := range result.Issues {
			items = append(items, elem.Li(nil, elem.Text(issue)))
		}
		team = append(team, elem.Ul(attrs.Props{attrs.Class: "my-1 rounded-lg bg-pink py-2 pr-2 pl-6"}, items...))
	}

	cells := []elem.Node{
		elem.Td(attrs.Props{attrs.Class: "min-w-60 align-top"}, team...),
		elem.Td(attrs.Props{attrs.Class: "min-w-20 align-top"}, scoreCell(label+"players", "players"+n, input.Players, "numeric")),
	}
	for i, score := range input.Rounds {
		round := strconv.Itoa(i + 1)
		cells = append(cells, elem.Td(attrs.Props{attrs.Class: "min-w-16 align-top"}, scoreCell(label+"round "+round, "round"+n+"-"+round, score, "decimal")))
	}

	total := []elem.Node{
		scoreCell(label+"final total", "total"+n, input.Total, "decimal"),
		check("Final total only", "mode"+n, input.TotalsOnly),
	}
	if result.Total != "" {
		total = append(total, note("Reviewed total "+result.Total))
	}

	return elem.Tr(nil, append(cells, elem.Td(attrs.Props{attrs.Class: "min-w-32 align-top"}, total...))...)
}

func scoreTeamOption(value, label, selected string) elem.Node {
	p := attrs.Props{attrs.Value: value}
	if value == selected {
		p[attrs.Selected] = "true"
	}

	return elem.Option(p, elem.Text(label))
}
