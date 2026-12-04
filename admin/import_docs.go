package admin

import (
	"encoding/json"
	"errors"
	"io"
	"mime"
	"net/http"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/chasefleming/elem-go"
	"github.com/chasefleming/elem-go/attrs"

	"github.com/kradalby/leidenquiz/db"
	"github.com/kradalby/leidenquiz/static"
	"github.com/kradalby/leidenquiz/ui"
)

func (a *Admin) apiGuide(w http.ResponseWriter, r *http.Request) {
	if r.Header.Get("Accept") == "text/plain" {
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		_, _ = io.WriteString(w, static.ScoreAPIGuide)
		return
	}
	settings, err := a.db.GetSettings(r.Context())
	if err != nil {
		a.fail(w, r, err)
		return
	}
	prompt := settings.UploadPrompt
	if prompt == "" {
		prompt = importPrompt
	}
	a.render(w, http.StatusOK, ui.AdminPage(a.site, "Score upload API", flash(r), "",
		elem.Form(attrs.Props{attrs.Method: "post", attrs.Action: "/admin/api/prompt", attrs.Class: "flex flex-col gap-3"},
			elem.Input(attrs.Props{attrs.Type: "hidden", attrs.Name: "form", attrs.Value: "upload-prompt"}),
			elem.Label(nil, elem.Text("Upload prompt"), elem.Textarea(attrs.Props{attrs.Name: "prompt", "rows": "7", attrs.Class: "w-full"}, elem.Text(prompt))),
			elem.Button(attrs.Props{attrs.Type: "submit"}, elem.Text("Save prompt")),
		),
		elem.A(attrs.Props{attrs.Href: "/admin/teams"}, elem.Text("Manage teams and aliases")),
		elem.Pre(attrs.Props{attrs.Class: "whitespace-pre-wrap"}, elem.Text(static.ScoreAPIGuide)),
	))
}

func (a *Admin) saveUploadPrompt(w http.ResponseWriter, r *http.Request) {
	prompt := strings.TrimSpace(r.PostForm.Get("prompt"))
	if len(prompt) > 4000 || !utf8.ValidString(prompt) ||
		(prompt != "" && (!strings.Contains(prompt, "{quiz date}") || !strings.Contains(prompt, "{docs URL}"))) {
		http.Error(w, "Keep {quiz date} and {docs URL} in the prompt, or clear the field to restore the default.", http.StatusUnprocessableEntity)
		return
	}
	if err := a.db.SetUploadPrompt(r.Context(), prompt); err != nil {
		a.fail(w, r, err)
		return
	}
	a.audit(r, "upload prompt")
	a.changed()
	http.Redirect(w, r, "/admin/api?saved=1", http.StatusSeeOther)
}

func (a *Admin) teams(w http.ResponseWriter, r *http.Request) {
	teams, err := a.db.TeamDirectory(r.Context())
	if err != nil {
		a.fail(w, r, err)
		return
	}
	w.Header().Set("Vary", "Accept")
	if wantsScoreJSON(r) {
		writeJSON(w, http.StatusOK, teams)
		return
	}
	a.renderTeamDirectory(w, teams, "")
}

func (a *Admin) changeTeam(w http.ResponseWriter, r *http.Request) {
	var change db.TeamChange
	media, _, _ := mime.ParseMediaType(r.Header.Get("Content-Type"))
	r.Body = http.MaxBytesReader(w, r.Body, maxForm)
	asJSON := media == "application/json"
	switch media {
	case "application/json":
		decoder := json.NewDecoder(r.Body)
		decoder.DisallowUnknownFields()
		if decoder.Decode(&change) != nil || decoder.Decode(new(any)) != io.EOF {
			http.Error(w, "Invalid team change.", http.StatusBadRequest)
			return
		}
	case "application/x-www-form-urlencoded":
		if r.ParseForm() != nil || r.PostForm.Get("form") != "teams" {
			http.Error(w, "Invalid team form.", http.StatusBadRequest)
			return
		}
		change.TeamID, _ = strconv.ParseInt(r.PostForm.Get("team_id"), 10, 64)
		change.Name, change.Action = r.PostForm.Get("name"), r.PostForm.Get("action")
	default:
		http.Error(w, "Send JSON or the team form.", http.StatusUnsupportedMediaType)
		return
	}
	err := a.db.ChangeTeam(r.Context(), change)
	switch {
	case err == nil:
		a.audit(r, "team "+change.Action)
		a.changed()
		if asJSON {
			w.WriteHeader(http.StatusNoContent)
		} else {
			http.Redirect(w, r, "/admin/teams", http.StatusSeeOther)
		}
	case errors.Is(err, db.ErrTeamChange):
		if asJSON {
			writeJSON(w, http.StatusUnprocessableEntity, map[string]string{"error": err.Error()})
			return
		}
		teams, errRead := a.db.TeamDirectory(r.Context())
		if errRead != nil {
			a.fail(w, r, errRead)
			return
		}
		a.renderTeamDirectory(w, teams, err.Error())
	default:
		a.fail(w, r, err)
	}
}

func (a *Admin) renderTeamDirectory(w http.ResponseWriter, teams []db.DirectoryTeam, problem string) {
	options := make([]elem.Node, 0, len(teams)+1)
	options = append(options, elem.Option(attrs.Props{attrs.Value: ""}, elem.Text("Select a team")))
	rows := make([]elem.Node, 0, len(teams))
	for _, team := range teams {
		options = append(options, elem.Option(attrs.Props{attrs.Value: strconv.FormatInt(team.ID, 10)}, elem.Text(team.Name)))
		label := team.Name
		if len(team.Aliases) > 0 {
			label += " · " + strings.Join(team.Aliases, ", ")
		}
		rows = append(rows, elem.Li(nil, elem.Text(label)))
	}
	button := func(action, title string) elem.Node {
		return elem.Button(attrs.Props{attrs.Type: "submit", attrs.Name: "action", attrs.Value: action}, elem.Text(title))
	}
	status := http.StatusOK
	if problem != "" {
		status = http.StatusUnprocessableEntity
	}
	a.render(w, status, ui.AdminPage(a.site, "Teams and aliases", "", problem,
		elem.Form(attrs.Props{attrs.Method: "post", attrs.Class: "flex flex-col gap-3"},
			elem.Input(attrs.Props{attrs.Type: "hidden", attrs.Name: "form", attrs.Value: "teams"}),
			elem.Label(nil, elem.Text("Team"), elem.Select(attrs.Props{attrs.Name: "team_id"}, options...)),
			elem.Label(nil, elem.Text("Name or alias"), elem.Input(attrs.Props{attrs.Name: "name", "maxlength": "200"})),
			elem.Div(attrs.Props{attrs.Class: "flex flex-wrap gap-3"},
				button("create", "Create team"), button("rename", "Rename team"),
				button("add_alias", "Add alias"), button("remove_alias", "Remove alias"),
			),
		),
		elem.Ul(nil, rows...),
	))
}
