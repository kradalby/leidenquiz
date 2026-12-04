package admin

import (
	"encoding/json"
	"net/http"
	"net/url"
	"slices"
	"strconv"

	"github.com/kradalby/kra/htmx"

	"github.com/kradalby/leidenquiz/db"
	"github.com/kradalby/leidenquiz/ui"
)

const scoreRowBatch = 10

func (a *Admin) scores(w http.ResponseWriter, r *http.Request) {
	date, ok := a.date(w, r)
	if !ok {
		return
	}
	draft, review, err := a.db.ScoreEntry(r.Context(), date)
	if err != nil {
		a.fail(w, r, err)

		return
	}
	a.renderScores(w, r, http.StatusOK, date, draft, review, false)
}

func scoreDraft(f url.Values) (db.ScoreDraft, bool) {
	draft := db.ScoreDraft{Version: f.Get("version")}
	count, err := strconv.Atoi(f.Get("rows"))
	if err != nil || count < 1 || count > db.MaxScoreRows {
		return draft, false
	}

	for i := range draft.Caps {
		key := "cap" + strconv.Itoa(i+1)
		if f.Has(key) {
			value := f.Get(key)
			draft.Caps[i] = &value
		}
	}
	draft.Rows = make([]db.ScoreInput, count)
	for i := range draft.Rows {
		n := strconv.Itoa(i)
		row := &draft.Rows[i]
		row.Name, row.Team = f.Get("name"+n), f.Get("team"+n)
		row.Players, row.Total = f.Get("players"+n), f.Get("total"+n)
		row.TotalsOnly, row.Remember = f.Get("mode"+n) == "1", f.Get("alias"+n) == "1"
		for j := range row.Rounds {
			row.Rounds[j] = f.Get("round" + n + "-" + strconv.Itoa(j+1))
		}
	}

	return draft, true
}

func (a *Admin) postScores(w http.ResponseWriter, r *http.Request) {
	date, ok := a.date(w, r)
	if !ok {
		return
	}
	draft, ok := scoreDraft(r.PostForm)
	if !ok {
		http.Error(w, "Invalid score row count.", http.StatusBadRequest)

		return
	}

	var review db.ScoreReview
	var err error
	status := http.StatusOK
	action := r.PostForm.Get("action")
	if action == "" && r.PostForm.Has("remove") {
		action = "remove"
	}
	switch action {
	case "add", "remove":
		if action == "add" {
			count := min(db.MaxScoreRows-len(draft.Rows), scoreRowBatch)
			draft.Rows = append(draft.Rows, make([]db.ScoreInput, count)...)
		} else {
			row, err := strconv.Atoi(r.PostForm.Get("remove"))
			if err != nil || row < 0 || row >= len(draft.Rows) {
				http.Error(w, "Invalid score row.", http.StatusBadRequest)

				return
			}
			draft.Rows = slices.Delete(draft.Rows, row, row+1)
		}
		_, review, err = a.db.ScoreEntry(r.Context(), date)
		if review.Version != draft.Version {
			review.Issues = append(review.Issues, "This night changed since you opened it. Reload saved scores before reviewing again.")
		}
	case "", "review":
		review, err = a.db.ReviewScores(r.Context(), date, draft)
		if review.Token == "" {
			status = http.StatusUnprocessableEntity
		}
	case "save":
		token := r.PostForm.Get("review")
		review, err = a.db.SaveScores(r.Context(), date, draft, token)
		if err == nil && token != "" && review.Token == token && len(review.Issues) == 0 {
			a.audit(r, "scores")
			a.changed()

			if wantsScoreJSON(r) {
				a.scoreJSON(w, http.StatusOK, date, draft, review, true)
			} else {
				htmx.Redirect(w, r, "/admin/nights/"+date+"?saved=1")
			}

			return
		}
		status = http.StatusUnprocessableEntity
		if review.Version != draft.Version || review.Token != "" {
			status = http.StatusConflict
		}
		review.Token = ""
	default:
		http.Error(w, "Unknown score action.", http.StatusBadRequest)

		return
	}
	if err != nil {
		a.fail(w, r, err)

		return
	}
	a.renderScores(w, r, status, date, draft, review, action == "" || action == "review" || action == "save" && status == http.StatusUnprocessableEntity)
}

func wantsScoreJSON(r *http.Request) bool { return r.Header.Get("Accept") == "application/json" }

func (a *Admin) scoreJSON(w http.ResponseWriter, status int, date string, draft db.ScoreDraft, review db.ScoreReview, saved bool) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	if err := json.NewEncoder(w).Encode(struct {
		Date   string
		Draft  db.ScoreDraft
		Review db.ScoreReview
		Saved  bool
	}{date, draft, review, saved}); err != nil {
		a.log.Debug("score response", "error", err)
	}
}

func (a *Admin) renderScores(w http.ResponseWriter, r *http.Request, status int, date string, draft db.ScoreDraft, review db.ScoreReview, reviewed bool) {
	w.Header().Set("Vary", "Accept")
	if wantsScoreJSON(r) {
		a.scoreJSON(w, status, date, draft, review, false)

		return
	}

	if review.Token == "" && len(draft.Rows) < scoreRowBatch {
		draft.Rows = append(draft.Rows, make([]db.ScoreInput, scoreRowBatch-len(draft.Rows))...)
	}
	a.render(w, status, ui.AdminScoresPage(a.site, date, draft, review, reviewed))
}
