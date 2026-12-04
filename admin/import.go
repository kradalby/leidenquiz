package admin

import (
	_ "embed"
	"encoding/json"
	"errors"
	"io"
	"mime"
	"net/http"
	"net/url"
	"strconv"
	"strings"

	"github.com/chasefleming/elem-go"
	"github.com/chasefleming/elem-go/attrs"
	qli "github.com/kradalby/qlimaster/quiz"
	"github.com/tailscale/hujson"

	"github.com/kradalby/leidenquiz/db"
	"github.com/kradalby/leidenquiz/ui"
)

const maxImport = 256 << 10

// ImportPrompt uses the active admin origin and selected quiz date.
//
//go:embed upload-prompt.txt
var importPrompt string

type scoreImport struct {
	qli.Quiz

	Date        string               `json:"date"`
	Totals      map[string]*float64  `json:"totals"`
	Matches     map[string]teamMatch `json:"matches"`
	Music       *db.ScoreMusic       `json:"music"`
	DeleteTeams []int64              `json:"delete_team_ids"`
}

type teamMatch struct {
	TeamID   int64 `json:"team_id"`
	New      bool  `json:"new"`
	Remember bool  `json:"remember_alias"`
}

func decodeScoreImport(payload []byte) (scoreImport, error) {
	var in scoreImport
	standard, err := hujson.Standardize(payload)
	if err != nil {
		return in, err
	}
	var shape struct {
		Format string
		Teams  []struct {
			Name    string
			Players json.RawMessage
			Scores  map[string]*float64
			Rounds  []*float64
			Total   *float64
		}
	}
	// The staged archive predates the native JSON contract and uses arrays.
	if err := json.Unmarshal(standard, &shape); err != nil {
		return in, err
	}
	if shape.Format != "" && shape.Format != "leidenquiz/v1" {
		return in, inputError("Unknown upload format.")
	}
	if shape.Format == "leidenquiz/v1" {
		var legacy struct {
			Date    string
			Matches map[string]teamMatch
			Music   *db.ScoreMusic
		}
		if err := json.Unmarshal(standard, &legacy); err != nil {
			return in, err
		}
		in.Date, in.Matches, in.Music = legacy.Date, legacy.Matches, legacy.Music
		in.Teams = make([]qli.Team, len(shape.Teams))
	} else if err := json.Unmarshal(standard, &in); err != nil {
		return in, err
	}
	for i, team := range shape.Teams {
		if shape.Format == "leidenquiz/v1" {
			in.Teams[i].Name = team.Name
			if players := string(team.Players); players != "" && players != "null" {
				in.Teams[i].Players = players
			}
			if len(team.Rounds) > db.ScoreRounds {
				return in, inputError("The file contains too many rounds.")
			}
			in.Teams[i].Scores = make(map[string]float64, len(team.Rounds))
			for j, points := range team.Rounds {
				if points != nil {
					in.Teams[i].Scores[strconv.Itoa(j+1)] = *points
				}
			}
			if team.Total != nil {
				if in.Totals == nil {
					in.Totals = make(map[string]*float64)
				}
				in.Totals[team.Name] = team.Total
			}
		} else {
			for key, score := range team.Scores {
				if score == nil {
					delete(in.Teams[i].Scores, key)
				}
			}
		}
	}
	return in, nil
}

func (in scoreImport) draft(date, version string) (db.ScoreDraft, error) {
	out := db.ScoreDraft{Version: version, Merge: true, Music: in.Music, DeleteTeams: in.DeleteTeams}
	if in.Date != "" && in.Date != date {
		return out, inputError("The file date differs from the selected quiz date.")
	}
	c := in.Config
	if c.Rounds < 0 || c.Rounds > db.ScoreRounds || c.QuestionsPerRound < 0 || c.MaxPoints < 0 || len(in.DeleteTeams) > db.MaxScoreRows {
		return out, inputError("Invalid quiz configuration. Leidenquiz supports up to eight rounds.")
	}
	rounds := c.Rounds
	if rounds == 0 {
		rounds = db.ScoreRounds
	}
	for key, limit := range c.RoundMaxPoints {
		n, err := strconv.Atoi(key)
		if err != nil || n < 1 || n > rounds || strconv.Itoa(n) != key || limit <= 0 {
			return out, inputError("Round limits must be positive and keyed by round number.")
		}
	}
	for i := 1; i <= rounds; i++ {
		if limit := c.MaxScoreForRound(i); limit > 0 {
			value := strconv.FormatFloat(limit, 'f', -1, 64)
			out.Caps[i-1] = &value
		}
	}
	for _, team := range in.Teams {
		row := db.ScoreInput{Name: team.Name, Players: team.Players}
		match := in.Matches[team.Name]
		switch {
		case match.TeamID < 0 || (match.TeamID != 0 && match.New):
			return out, inputError("A team match must select one existing or new team.")
		case match.New:
			row.Team = "new"
		case match.TeamID != 0:
			row.Team = strconv.FormatInt(match.TeamID, 10)
		}
		row.Remember = match.Remember
		if total := in.Totals[team.Name]; total != nil {
			row.Total = strconv.FormatFloat(*total, 'f', -1, 64)
			row.TotalsOnly = len(team.Scores) == 0
		}
		for key, points := range team.Scores {
			n, err := strconv.Atoi(key)
			if err != nil || n < 1 || n > rounds || strconv.Itoa(n) != key {
				return out, inputError("Score keys must be round numbers within the quiz configuration.")
			}
			row.Rounds[n-1] = strconv.FormatFloat(points, 'f', -1, 64)
		}
		out.Rows = append(out.Rows, row)
	}
	return out, nil
}

func validateImportMusic(m *db.ScoreMusic) error {
	if m == nil {
		return nil
	}
	if len(m.Songs) > 10 {
		return inputError("Music rounds hold up to ten songs.")
	}
	f := &http.Request{PostForm: url.Values{}}
	if m.Theme != nil {
		f.PostForm.Set("theme", *m.Theme)
		theme, err := text(f, "theme", "Music theme", false)
		if err != nil {
			return err
		}
		m.Theme = &theme
	}
	if m.PlaylistURL != nil {
		f.PostForm.Set("playlist", *m.PlaylistURL)
		playlist, err := link(f, "playlist", "Playlist link")
		if err != nil {
			return err
		}
		m.PlaylistURL = &playlist
	}
	for i := range m.Songs {
		song := &m.Songs[i]
		f.PostForm.Set("title", song.Title)
		f.PostForm.Set("artist", song.Artist)
		title, err := text(f, "title", "Song title", true)
		if err != nil {
			return err
		}
		artist, err := text(f, "artist", "Song artist", true)
		if err != nil {
			return err
		}
		song.Title, song.Artist = title, artist
	}
	return nil
}

func (a *Admin) importPage(w http.ResponseWriter, r *http.Request) {
	if date, ok := a.date(w, r); ok {
		a.renderImport(w, r, http.StatusOK, date, "", "", "", db.ScoreReview{})
	}
}

func (a *Admin) postImport(w http.ResponseWriter, r *http.Request) {
	date, ok := a.date(w, r)
	if !ok {
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, maxImport)
	media, _, _ := mime.ParseMediaType(r.Header.Get("Content-Type"))
	asJSON := media == "application/json" || media == "application/hujson"
	var payload []byte
	var readErr error
	version, token := r.Header.Get("If-Match"), r.Header.Get("X-Review-Token")
	if asJSON {
		payload, readErr = io.ReadAll(r.Body)
	} else if media == "multipart/form-data" {
		if readErr = r.ParseMultipartForm(maxImport); readErr == nil {
			defer func() { _ = r.MultipartForm.RemoveAll() }()
			payload = []byte(r.PostForm.Get("data"))
			version, token = r.PostForm.Get("version"), r.PostForm.Get("review")
			if file, _, err := r.FormFile("file"); err == nil {
				defer file.Close()
				payload, readErr = io.ReadAll(file)
			} else if !errors.Is(err, http.ErrMissingFile) {
				readErr = err
			}
			if r.PostForm.Get("action") != "save" {
				token = ""
			}
		}
	} else {
		http.Error(w, "Send JSON, HuJSON or an import form.", http.StatusUnsupportedMediaType)
		return
	}

	respond := func(status int, problem string, review db.ScoreReview, saved bool) {
		if asJSON {
			writeJSON(w, status, struct {
				Error  string         `json:"error,omitempty"`
				Review db.ScoreReview `json:"review"`
				Saved  bool           `json:"saved"`
			}{problem, review, saved})
		} else if saved {
			http.Redirect(w, r, "/admin/nights/"+date+"?saved=1", http.StatusSeeOther)
		} else {
			a.renderImport(w, r, status, date, string(payload), version, problem, review)
		}
	}
	in, err := decodeScoreImport(payload)
	if readErr != nil || err != nil {
		respond(http.StatusBadRequest, "Choose a valid JSON or HuJSON file.", db.ScoreReview{}, false)
		return
	}
	if token == "" && version == "" {
		current, _, err := a.db.ScoreEntry(r.Context(), date)
		if err != nil {
			a.fail(w, r, err)
			return
		}
		version = current.Version
	}
	draft, err := in.draft(date, strings.Trim(version, "\""))
	if err == nil {
		err = validateImportMusic(draft.Music)
	}
	if err != nil {
		respond(http.StatusUnprocessableEntity, err.Error(), db.ScoreReview{}, false)
		return
	}
	var review db.ScoreReview
	if token == "" {
		review, err = a.db.ReviewScores(r.Context(), date, draft)
	} else {
		review, err = a.db.SaveScores(r.Context(), date, draft, token)
	}
	if err != nil {
		a.fail(w, r, err)
		return
	}
	switch {
	case token != "" && token == review.Token && len(review.Issues) == 0:
		a.audit(r, "score import")
		a.changed()
		respond(http.StatusOK, "", review, true)
	case draft.Version != review.Version || token != "" && review.Token != "":
		review.Token = ""
		respond(http.StatusConflict, "Reload the night and preview again.", review, false)
	case review.Token == "":
		respond(http.StatusUnprocessableEntity, "", review, false)
	default:
		respond(http.StatusOK, "", review, false)
	}
}

func writeJSON(w http.ResponseWriter, status int, value any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(value)
}

func (a *Admin) renderImport(w http.ResponseWriter, r *http.Request, status int, date, payload, version, problem string, review db.ScoreReview) {
	settings, err := a.db.GetSettings(r.Context())
	if err != nil {
		a.fail(w, r, err)
		return
	}
	template := settings.UploadPrompt
	if template == "" {
		template = importPrompt
	}
	docs := strings.TrimRight(a.site.BaseURL, "/") + "/static/score-api.txt"
	prompt := strings.NewReplacer("{quiz date}", date, "{docs URL}", docs).Replace(template)
	p := func(s string) elem.Node { return elem.P(nil, elem.Text(s)) }
	children := []elem.Node{
		elem.A(attrs.Props{attrs.Href: "/admin/nights/" + date + "/scores"}, elem.Text("Enter scores manually")),
		elem.A(attrs.Props{attrs.Href: "/admin/api"}, elem.Text("API guide")),
		elem.Label(nil, elem.Text("Copy prompt"), elem.Textarea(attrs.Props{"readonly": "readonly", "rows": "6", attrs.Class: "w-full"}, elem.Text(prompt))),
	}
	for _, issue := range review.Issues {
		children = append(children, p(issue))
	}
	for _, row := range review.Rows {
		if row.Team != "" {
			children = append(children, p(row.Team+" · "+row.Match+" · "+row.Total))
		}
		for _, issue := range row.Issues {
			children = append(children, p(issue))
		}
	}
	buttons := []elem.Node{
		elem.Button(attrs.Props{attrs.Type: "submit", attrs.Name: "action", attrs.Value: "review"}, elem.Text("Preview import")),
	}
	if review.Token != "" {
		buttons = append(buttons, elem.Button(attrs.Props{attrs.Type: "submit", attrs.Name: "action", attrs.Value: "save"}, elem.Text("Save reviewed import")))
	}
	children = append(children, elem.Form(attrs.Props{attrs.Method: "post", "enctype": "multipart/form-data", attrs.Class: "flex flex-col gap-3"},
		elem.Input(attrs.Props{attrs.Type: "hidden", attrs.Name: "version", attrs.Value: version}),
		elem.Input(attrs.Props{attrs.Type: "hidden", attrs.Name: "review", attrs.Value: review.Token}),
		elem.Label(nil, elem.Text("JSON or HuJSON file"), elem.Input(attrs.Props{attrs.Type: "file", attrs.Name: "file", "accept": ".json,.hujson"})),
		elem.Label(nil, elem.Text("Or paste JSON"), elem.Textarea(attrs.Props{attrs.Name: "data", "rows": "12", attrs.Class: "w-full"}, elem.Text(payload))),
		elem.Div(attrs.Props{attrs.Class: "flex gap-3"}, buttons...),
	))
	a.render(w, status, ui.AdminPage(a.site, "Import scores · "+ui.FullDate(date), "", problem, children...))
}
