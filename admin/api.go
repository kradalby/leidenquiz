package admin

import (
	"bytes"
	"context"
	"database/sql"
	_ "embed"
	"encoding/json"
	"errors"
	"io"
	"mime"
	"net/http"
	"net/url"
	"slices"
	"strings"

	"github.com/kradalby/leidenquiz/db/dbsqlc"
	"github.com/kradalby/leidenquiz/quiz"
)

//go:embed api.md
var apiDocs string

// Report is the API response to an upload or its dry run.
type Report struct {
	Saved      bool        `json:"saved"`
	Version    string      `json:"version"`
	Rows       []quiz.Line `json:"rows"`
	Caps       []float64   `json:"caps"`
	NewTeams   []string    `json:"new_teams"`
	NewAliases []NewAlias  `json:"new_aliases"`
	// TiedFirst is the teams tied for first, so the uploader can ask who
	// won; without a pick they share the win.
	TiedFirst []string `json:"tied_for_first"`
	// Tiebreak is the pick the night ends up with, kept or sent; 0 is none.
	Tiebreak int64 `json:"tiebreak_team_id"`
	// Released is a published night: a real upload is public at once.
	Released bool `json:"released"`
	// Replaces is how many stored results the upload takes the place of.
	Replaces int64          `json:"replaces"`
	Errors   []quiz.Problem `json:"errors"`
}

// NewAlias is a spelling an upload teaches a team, as stored (its key).
type NewAlias struct {
	Spelling string `json:"spelling"`
	TeamID   int64  `json:"team_id"`
}

var (
	errStale     = errors.New("stale")
	errNotPlayed = errors.New("not_played")
	errDryRun    = errors.New("the query is not one dry_run")
	// errDiscard rolls back a dry run or a refused upload; the Report
	// still says what would have happened.
	errDiscard = errors.New("discard")
)

// applyUpload resolves and, unless dry, replaces the night's results. Run it
// inside a.db.InTx: it returns errDiscard when the transaction must roll
// back (a dry run, or a Report with Errors), and errStale or errNotPlayed
// when the upload is refused outright.
func (a *Admin) applyUpload(ctx context.Context, q *dbsqlc.Queries, date string, u quiz.Upload, dry bool) (Report, error) {
	rep := Report{NewTeams: []string{}, NewAliases: []NewAlias{}, TiedFirst: []string{}, Errors: []quiz.Problem{}}

	n, err := q.GetNight(ctx, date)
	exists := err == nil

	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return rep, err
	}

	if date > quiz.Today(a.now()) || exists && n.Cancelled != 0 {
		return rep, errNotPlayed
	}

	rep.Released = n.Released != 0
	if rep.Replaces, err = q.CountResults(ctx, date); err != nil {
		return rep, err
	}

	// The one version covers a night without a row too: a dry run of a new
	// date can still go stale through team edits.
	if rep.Version, err = q.GetVersion(ctx); err != nil {
		return rep, err
	}

	if !dry && u.Version != rep.Version {
		return rep, errStale
	}

	known, err := knownTeams(ctx, q)
	if err != nil {
		return rep, err
	}

	stored, err := tenths(n.RoundCaps)
	if err != nil {
		return rep, err
	}

	lines, caps, problems := quiz.Plan(u, known, stored)
	// A copy: replaceResults gives new teams ids, which a dry run rolls back.
	rep.Rows, rep.Caps, rep.NewAliases = append([]quiz.Line{}, lines...), points(caps), newAliases(lines)

	for _, l := range lines {
		if l.How == "new" {
			rep.NewTeams = append(rep.NewTeams, l.Team)
		}
	}

	if len(problems) > 0 {
		rep.Errors = problems

		return rep, errDiscard
	}

	// A pick must be a team the upload already names by id: a new team's id is
	// not known before it is saved, so one that happens to fit is a mistake.
	pickKnown := u.Tiebreak == 0 || slices.ContainsFunc(lines, func(l quiz.Line) bool { return l.TeamID == u.Tiebreak })

	// A dry run writes too and then rolls back, so it meets every check a
	// real upload does.
	if err := q.EnsureNight(ctx, date); err != nil {
		return rep, err
	}

	before, err := leaders(ctx, q, date)
	if err != nil {
		return rep, err
	}

	if err := replaceResults(ctx, q, date, lines); err != nil {
		return rep, err
	}

	// Without a config these are the stored caps again.
	b, err := json.Marshal(caps)
	if err != nil {
		return rep, err
	}

	if err := q.SetRoundCaps(ctx, dbsqlc.SetRoundCapsParams{Date: date, RoundCaps: optional(string(b))}); err != nil {
		return rep, err
	}

	tied, err := leaders(ctx, q, date)
	if err != nil {
		return rep, err
	}

	if len(tied) > 1 {
		for _, l := range lines {
			if slices.Contains(tied, l.TeamID) {
				rep.TiedFirst = append(rep.TiedFirst, l.Team)
			}
		}
	}

	tb, ok := settleTiebreak(n.TiebreakTeamID, before, tied, u.Tiebreak)
	if !ok || !pickKnown {
		rep.Errors = []quiz.Problem{{Code: "bad_tiebreak"}}

		return rep, errDiscard
	}

	rep.Tiebreak = tb.Int64
	if err := q.SetTiebreak(ctx, dbsqlc.SetTiebreakParams{Date: date, TiebreakTeamID: tb}); err != nil {
		return rep, err
	}

	if dry {
		return rep, errDiscard
	}

	rep.Rows, rep.NewAliases, rep.Saved = lines, newAliases(lines), true
	rep.Version, err = q.BumpVersion(ctx)

	return rep, err
}

// newAliases is the spellings lines remember, with their teams' ids: 0 for
// a new team until replaceResults has saved it.
func newAliases(lines []quiz.Line) []NewAlias {
	out := []NewAlias{}
	for _, l := range lines {
		if l.Remember {
			out = append(out, NewAlias{Spelling: quiz.Key(l.Name), TeamID: l.TeamID})
		}
	}

	return out
}

// settleTiebreak is the pick for the teams now tied for first. The stored one
// stays only while the same teams tie as before the upload: it answered that
// tie, not one with another team in it. pick replaces it, and must be one of
// the tied, else it is not ok and nothing may be saved.
func settleTiebreak(stored sql.NullInt64, before, tied []int64, pick int64) (sql.NullInt64, bool) {
	tie := len(tied) > 1

	if pick != 0 {
		return sql.NullInt64{Int64: pick, Valid: true}, tie && slices.Contains(tied, pick)
	}

	// Leaders come in name order, which a rename changes; ids do not.
	if !tie || !slices.Contains(tied, stored.Int64) || !slices.Equal(slices.Sorted(slices.Values(before)), slices.Sorted(slices.Values(tied))) {
		return sql.NullInt64{}, true
	}

	return stored, true
}

// replaceResults stores lines as the night's results, creating new teams and
// remembered aliases first. A new team's line gets its id.
func replaceResults(ctx context.Context, q *dbsqlc.Queries, date string, lines []quiz.Line) error {
	if err := q.DeleteResults(ctx, date); err != nil {
		return err
	}

	for i, l := range lines {
		id := l.TeamID
		if l.How == "new" {
			var err error
			if id, err = q.CreateTeam(ctx, dbsqlc.CreateTeamParams{Name: l.Team, NameKey: quiz.Key(l.Team)}); err != nil {
				return err
			}

			lines[i].TeamID = id
		}

		if l.Remember {
			if err := q.InsertAlias(ctx, dbsqlc.InsertAliasParams{Spelling: quiz.Key(l.Name), TeamID: id}); err != nil {
				return err
			}
		}

		var rounds sql.NullString
		if l.Rounds != nil {
			b, err := json.Marshal(l.Rounds)
			if err != nil {
				return err
			}

			rounds = sql.NullString{String: string(b), Valid: true}
		}

		var players sql.NullInt64
		if l.Players != nil {
			players = sql.NullInt64{Int64: *l.Players, Valid: true}
		}

		if err := q.InsertResult(ctx, dbsqlc.InsertResultParams{
			Date: date, TeamID: id, Tenths: l.Tenths, Rounds: rounds, Players: players, BigTeam: boolInt(l.Big), RawName: l.Name,
		}); err != nil {
			return err
		}
	}

	return nil
}

func knownTeams(ctx context.Context, q *dbsqlc.Queries) ([]quiz.KnownTeam, error) {
	teams, err := q.ListTeams(ctx)
	if err != nil {
		return nil, err
	}

	aliases, err := q.ListAliases(ctx)
	if err != nil {
		return nil, err
	}

	byID := map[int64][]string{}
	for _, al := range aliases {
		byID[al.TeamID] = append(byID[al.TeamID], al.Spelling)
	}

	known := make([]quiz.KnownTeam, 0, len(teams))
	for _, t := range teams {
		known = append(known, quiz.KnownTeam{ID: t.ID, Name: t.Name, Keys: append([]string{t.NameKey}, byID[t.ID]...)})
	}

	return known, nil
}

// tenths reads a stored JSON array of tenths; NULL is nil.
func tenths(s sql.NullString) ([]int64, error) {
	if !s.Valid {
		return nil, nil
	}

	var v []int64

	return v, json.Unmarshal([]byte(s.String), &v)
}

func points(tenths []int64) []float64 {
	out := make([]float64, len(tenths))
	for i, t := range tenths {
		out[i] = float64(t) / 10
	}

	return out
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func apiError(w http.ResponseWriter, status int, code string) {
	writeJSON(w, status, map[string]string{"error": code})
}

func (a *Admin) apiDocs(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "text/markdown; charset=utf-8")
	_, _ = w.Write([]byte(strings.NewReplacer("{admin}", adminOrigin(r), "{base}", a.site.BaseURL).Replace(apiDocs)))
}

// adminOrigin is where this request reached the admin. Admin is served on
// the tailnet only, never at the public BaseURL, and the tailnet host check
// already pins Host to this node's own name.
func adminOrigin(r *http.Request) string {
	if r.TLS != nil {
		return "https://" + r.Host
	}

	return "http://" + r.Host
}

type apiTeam struct {
	ID         int64    `json:"id"`
	Name       string   `json:"name"`
	Aliases    []string `json:"aliases"`
	Nights     int64    `json:"nights"`
	LastPlayed string   `json:"last_played"`
}

// listTeams is every team with its aliases and how often it played, and the
// version they were read at.
func (a *Admin) listTeams(ctx context.Context) (out []apiTeam, version string, err error) {
	err = a.db.Read(ctx, func(q *dbsqlc.Queries) error {
		if version, err = q.GetVersion(ctx); err != nil {
			return err
		}

		teams, err := q.ListTeams(ctx)
		if err != nil {
			return err
		}

		aliases, err := q.ListAliases(ctx)
		if err != nil {
			return err
		}

		stats, err := q.TeamStats(ctx)
		if err != nil {
			return err
		}

		byID := map[int64]*apiTeam{}
		out = make([]apiTeam, len(teams))

		for i, t := range teams {
			out[i] = apiTeam{ID: t.ID, Name: t.Name, Aliases: []string{}}
			byID[t.ID] = &out[i]
		}

		for _, al := range aliases {
			if t := byID[al.TeamID]; t != nil {
				t.Aliases = append(t.Aliases, al.Spelling)
			}
		}

		for _, s := range stats {
			if t := byID[s.TeamID]; t != nil {
				t.Nights, t.LastPlayed = s.Nights, s.LastPlayed
			}
		}

		return nil
	})

	return out, version, err
}

func (a *Admin) apiTeams(w http.ResponseWriter, r *http.Request) {
	out, _, err := a.listTeams(r.Context())
	if err != nil {
		a.fail(w, r, err)

		return
	}

	writeJSON(w, http.StatusOK, out)
}

type apiNight struct {
	Date     string      `json:"date"`
	Version  string      `json:"version"`
	Released bool        `json:"released"`
	Caps     []float64   `json:"caps"`
	Results  []apiResult `json:"results"`
}

type apiResult struct {
	TeamID  int64      `json:"team_id"`
	Team    string     `json:"team"`
	RawName string     `json:"raw_name"`
	Total   float64    `json:"total"`
	Rounds  []*float64 `json:"rounds"` // null: totals only
	Players *int64     `json:"players"`
	BigTeam bool       `json:"big_team"`
}

func (a *Admin) apiNight(w http.ResponseWriter, r *http.Request) {
	date, ok := a.date(w, r)
	if !ok {
		return
	}

	ctx := r.Context()
	out := apiNight{Date: date, Results: []apiResult{}}

	err := a.db.Read(ctx, func(q *dbsqlc.Queries) error {
		n, err := q.GetNight(ctx, date)
		if err != nil {
			return err
		}

		out.Released = n.Released != 0

		if out.Version, err = q.GetVersion(ctx); err != nil {
			return err
		}

		caps, err := tenths(n.RoundCaps)
		if err != nil {
			return err
		}

		out.Caps = points(caps)

		rows, err := q.ListNightResultsFull(ctx, date)
		if err != nil {
			return err
		}

		for _, row := range rows {
			res := apiResult{
				TeamID: row.TeamID, Team: row.TeamName, RawName: row.RawName, Total: float64(row.Tenths) / 10,
				Players: nullInt(row.Players), BigTeam: row.BigTeam != 0,
			}

			if row.Rounds.Valid {
				var rounds []*int64
				if err := json.Unmarshal([]byte(row.Rounds.String), &rounds); err != nil {
					return err
				}

				res.Rounds = make([]*float64, len(rounds))
				for i, t := range rounds {
					if t != nil {
						p := float64(*t) / 10
						res.Rounds[i] = &p
					}
				}
			}

			out.Results = append(out.Results, res)
		}

		return nil
	})

	switch {
	case errors.Is(err, sql.ErrNoRows):
		apiError(w, http.StatusNotFound, "no_night")
	case err != nil:
		a.fail(w, r, err)
	default:
		writeJSON(w, http.StatusOK, out)
	}
}

func nullInt(n sql.NullInt64) *int64 {
	if !n.Valid {
		return nil
	}

	return &n.Int64
}

// dryRun reads the upload's query. None is a real upload; any other must be
// exactly one dry_run with a documented value, so a mangled or misspelt dry
// run never saves. URL.Query would drop the malformed parts unseen.
func dryRun(raw string) (bool, error) {
	if raw == "" {
		return false, nil
	}

	query, err := url.ParseQuery(raw)
	if err != nil {
		return false, err
	}

	if v := query["dry_run"]; len(query) == 1 && len(v) == 1 {
		switch v[0] {
		case "1", "true":
			return true, nil
		case "0", "false":
			return false, nil
		}
	}

	return false, errDryRun
}

// shape is the fields the decoder looks for in an object, in any case, and
// the shape of what each holds. A list has the shape of its items.
type shape map[string]shape

var uploadShape = shape{
	"version": nil, "tiebreak_team_id": nil,
	"config": {"rounds": nil, "questions_per_round": nil, "max_points": nil, "round_max_points": nil},
	"teams": {
		"name": nil, "players": nil, "scores": nil, "total": nil,
		"match": {"team_id": nil, "remember": nil, "new": nil, "name": nil},
	},
}

// repeatedField finds an object with a field twice in a JSON document: the
// same name, or one upload field in two cases.
func repeatedField(doc []byte) (string, bool) {
	if !json.Valid(doc) {
		return "", false
	}

	dec := json.NewDecoder(bytes.NewReader(doc))
	dec.UseNumber() // one out of range is for Plan to refuse

	return repeatedIn(dec, uploadShape)
}

// repeatedIn needs valid JSON: on a list cut short it would never end.
func repeatedIn(dec *json.Decoder, s shape) (string, bool) {
	open, _ := dec.Token()
	if open != json.Delim('{') && open != json.Delim('[') {
		return "", false
	}

	seen := map[string]bool{}

	for dec.More() {
		inner := s

		if open == json.Delim('{') {
			t, _ := dec.Token()
			name, _ := t.(string)

			key := name

			for f := range s {
				if strings.EqualFold(f, name) {
					key = f
				}
			}

			if seen[key] {
				return name, true
			}

			seen[key] = true
			inner = s[key]
		}

		if name, ok := repeatedIn(dec, inner); ok {
			return name, true
		}
	}

	_, _ = dec.Token() // the closing one

	return "", false
}

// maxUpload bounds an upload body: quiz.MaxTeams rows of quiz.MaxRounds fit
// well inside it.
const maxUpload = 1 << 20

func (a *Admin) putResults(w http.ResponseWriter, r *http.Request) {
	date, ok := a.date(w, r)
	if !ok {
		return
	}

	mt, _, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
	if err != nil || mt != "application/json" {
		apiError(w, http.StatusUnsupportedMediaType, "content_type")

		return
	}

	dry, err := dryRun(r.URL.RawQuery)
	if err != nil {
		apiError(w, http.StatusBadRequest, "bad_dry_run")

		return
	}

	// qlimaster files carry a numeric file-format "version": only a string
	// is a night version.
	var body struct {
		quiz.Upload

		Version any `json:"version"`
	}

	// Unmarshal takes one JSON document: a second one after it is an error.
	b, err := io.ReadAll(http.MaxBytesReader(w, r.Body, maxUpload))
	if err == nil {
		// The decoder keeps the last of two equal fields, unseen.
		if field, ok := repeatedField(b); ok {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "repeated_field", "field": field})

			return
		}

		err = json.Unmarshal(b, &body)
	}

	var tooBig *http.MaxBytesError
	var wrongType *json.UnmarshalTypeError

	switch {
	case errors.As(err, &tooBig):
		apiError(w, http.StatusRequestEntityTooLarge, "too_large")

		return
	case errors.As(err, &wrongType):
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "bad_json", "field": wrongType.Field})

		return
	case err != nil:
		apiError(w, http.StatusBadRequest, "bad_json")

		return
	}

	u := body.Upload
	u.Version, _ = body.Version.(string)

	var rep Report

	ctx := r.Context()
	err = a.db.InTx(ctx, func(q *dbsqlc.Queries) error {
		var err error
		rep, err = a.applyUpload(ctx, q, date, u, dry)

		return err
	})

	switch {
	case errors.Is(err, errStale):
		apiError(w, http.StatusConflict, "stale")
	case errors.Is(err, errNotPlayed):
		apiError(w, http.StatusUnprocessableEntity, "not_played")
	case errors.Is(err, errDiscard) && len(rep.Errors) > 0:
		writeJSON(w, http.StatusUnprocessableEntity, rep)
	case errors.Is(err, errDiscard):
		writeJSON(w, http.StatusOK, rep)
	case err != nil:
		a.fail(w, r, err)
	default:
		a.audit(r, "upload")
		a.changed()
		writeJSON(w, http.StatusOK, rep)
	}
}
