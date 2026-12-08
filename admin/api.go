package admin

import (
	"context"
	"crypto/rand"
	"database/sql"
	_ "embed"
	"encoding/json"
	"errors"
	"mime"
	"net/http"
	"slices"
	"strings"

	"github.com/kradalby/leidenquiz/db/dbsqlc"
	"github.com/kradalby/leidenquiz/quiz"
)

//go:embed api.md
var apiDocs string

// Report is the API response and the admin form's preview.
type Report struct {
	Saved      bool           `json:"saved"`
	Version    string         `json:"version"`
	Rows       []quiz.Line    `json:"rows"`
	Caps       []float64      `json:"caps"`
	NewTeams   []string       `json:"new_teams"`
	NewAliases []NewAlias     `json:"new_aliases"`
	Errors     []quiz.Problem `json:"errors"`
}

// NewAlias is a spelling an upload teaches a team, as stored (its key).
type NewAlias struct {
	Spelling string `json:"spelling"`
	TeamID   int64  `json:"team_id"`
}

var (
	errStale     = errors.New("stale")
	errNotPlayed = errors.New("not_played")
	// errDiscard rolls back a dry run or a refused upload; the Report
	// still says what would have happened.
	errDiscard = errors.New("discard")
)

// applyUpload resolves and, unless dry, replaces the night's results. Run it
// inside a.db.InTx: it returns errDiscard when the transaction must roll
// back (a dry run, or a Report with Errors), and errStale or errNotPlayed
// when the upload is refused outright.
func (a *Admin) applyUpload(ctx context.Context, q *dbsqlc.Queries, date string, u quiz.Upload, dry bool) (Report, error) {
	rep := Report{NewTeams: []string{}, NewAliases: []NewAlias{}, Errors: []quiz.Problem{}}

	n, err := q.GetNight(ctx, date)
	exists := err == nil

	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return rep, err
	}

	if date > quiz.Today(a.now()) || exists && n.Cancelled != 0 {
		return rep, errNotPlayed
	}

	rep.Version = n.Version
	if !dry && exists && u.Version != n.Version {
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
	rep.Rows, rep.Caps = slices.Clone(lines), points(caps)

	for _, l := range lines {
		if l.How == "new" {
			rep.NewTeams = append(rep.NewTeams, l.Team)
		}

		if l.Remember {
			rep.NewAliases = append(rep.NewAliases, NewAlias{Spelling: quiz.Key(l.Name), TeamID: l.TeamID})
		}
	}

	if len(problems) > 0 {
		rep.Errors = problems

		return rep, errDiscard
	}

	// A dry run writes too and then rolls back, so it meets every check a
	// real upload does.
	if err := q.EnsureNight(ctx, dbsqlc.EnsureNightParams{Date: date, Version: rand.Text()}); err != nil {
		return rep, err
	}

	if err := replaceResults(ctx, q, date, lines); err != nil {
		return rep, err
	}

	// Stored caps stay unless the upload brings its own or has more rounds.
	if u.Config != nil || stored == nil || len(caps) != len(stored) {
		b, err := json.Marshal(caps)
		if err != nil {
			return rep, err
		}

		if err := q.SetRoundCaps(ctx, dbsqlc.SetRoundCapsParams{Date: date, RoundCaps: optional(string(b))}); err != nil {
			return rep, err
		}
	}

	if needed, err := settleTiebreak(ctx, q, n, date, u.Tiebreak); err != nil {
		return rep, err
	} else if needed {
		rep.Errors = []quiz.Problem{{Code: "tiebreak_needed"}}

		return rep, errDiscard
	}

	if dry {
		return rep, errDiscard
	}

	rep.Rows, rep.Version, rep.Saved = lines, rand.Text(), true

	return rep, q.SetVersion(ctx, dbsqlc.SetVersionParams{Date: date, Version: rep.Version})
}

// settleTiebreak keeps the stored pick only while that team still ties for
// first, and takes pick when it is one of the tied. needed means a published
// night would be left with an unbroken tie, so it would not be publishable.
func settleTiebreak(ctx context.Context, q *dbsqlc.Queries, n dbsqlc.Night, date string, pick int64) (bool, error) {
	tied, err := leaders(ctx, q, date)
	if err != nil {
		return false, err
	}

	tb := n.TiebreakTeamID
	if !slices.Contains(tied, tb.Int64) {
		tb = sql.NullInt64{}
	}

	if len(tied) > 1 && slices.Contains(tied, pick) {
		tb = sql.NullInt64{Int64: pick, Valid: true}
	}

	if n.Released != 0 && len(tied) > 1 && !tb.Valid {
		return true, nil
	}

	return false, q.SetTiebreak(ctx, dbsqlc.SetTiebreakParams{Date: date, TiebreakTeamID: tb})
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
			if id, err = q.CreateTeam(ctx, dbsqlc.CreateTeamParams{Name: l.Team, NameKey: quiz.Key(l.Name)}); err != nil {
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

// listTeams is every team with its aliases and how often it played.
func (a *Admin) listTeams(ctx context.Context) ([]apiTeam, error) {
	var out []apiTeam

	err := a.db.Read(ctx, func(q *dbsqlc.Queries) error {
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

	return out, err
}

func (a *Admin) apiTeams(w http.ResponseWriter, r *http.Request) {
	out, err := a.listTeams(r.Context())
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

		out.Version, out.Released = n.Version, n.Released != 0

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

// maxUpload bounds an upload body; a night of 30 teams is a few KB.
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

	// qlimaster files carry a numeric file-format "version": only a string
	// is a night version.
	var body struct {
		quiz.Upload

		Version any `json:"version"`
	}

	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, maxUpload)).Decode(&body); err != nil {
		apiError(w, http.StatusBadRequest, "bad_json")

		return
	}

	u := body.Upload
	u.Version, _ = body.Version.(string)
	dry := r.URL.Query().Get("dry_run") == "1"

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
