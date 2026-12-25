// Package admin is the tailnet-only admin: settings, nights, their scores
// and teams as HTML forms, and the JSON score upload API under /admin/api.
// GET never writes; every write is a POST form or the API's PUT, is logged
// with who made it, and ends with Changed, so the public cache drops what
// it showed.
package admin

import (
	"cmp"
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"math"
	"mime"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/chasefleming/elem-go"
	"github.com/kradalby/kra/htmx"
	"github.com/kradalby/kra/tsauth"

	"github.com/kradalby/leidenquiz/db"
	"github.com/kradalby/leidenquiz/db/dbsqlc"
	"github.com/kradalby/leidenquiz/quiz"
	"github.com/kradalby/leidenquiz/ui"
)

// Admin serves /admin/.
type Admin struct {
	db      *db.DB
	site    ui.Site
	changed func()
	now     func() time.Time
	log     *slog.Logger
}

// New returns the admin. changed is called after every write.
func New(d *db.DB, site ui.Site, changed func(), log *slog.Logger, now func() time.Time) *Admin {
	if now == nil {
		now = time.Now
	}

	return &Admin{db: d, site: site, changed: changed, now: now, log: log}
}

// The admin loads nothing from elsewhere and is never framed or cached.
const csp = "default-src 'self'; script-src 'self'; style-src 'self'; img-src 'self' data:; font-src 'self'; object-src 'none'; base-uri 'self'; form-action 'self'; frame-ancestors 'none'"

// Headers wraps the whole admin, outside the auth gate, so refusals carry
// them too.
func Headers(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h := w.Header()
		h.Set("Content-Security-Policy", csp)
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("Cache-Control", "no-store")
		h.Set("Referrer-Policy", "same-origin")
		next.ServeHTTP(w, r)
	})
}

// Handler is the admin's routes, all under /admin/.
func (a *Admin) Handler() http.Handler {
	m := http.NewServeMux()
	m.HandleFunc("GET /admin/{$}", a.index)
	m.HandleFunc("GET /admin/settings", a.settings)
	m.HandleFunc("POST /admin/settings", a.posted("settings", a.saveSettings))
	m.HandleFunc("GET /admin/nights", a.lookup)
	m.HandleFunc("GET /admin/nights/{date}", a.night)
	m.HandleFunc("POST /admin/nights/{date}/schedule", a.posted("schedule", a.saveSchedule))
	m.HandleFunc("POST /admin/nights/{date}/info", a.posted("info", a.saveInfo))
	m.HandleFunc("POST /admin/nights/{date}/played", a.posted("played", a.savePlayed))
	m.HandleFunc("POST /admin/nights/{date}/publish", a.posted("publish", a.publish))
	m.HandleFunc("POST /admin/nights/{date}/scores", a.posted("scores", a.saveScores))
	m.HandleFunc("POST /admin/nights/{date}/tiebreak", a.posted("tiebreak", a.saveTiebreak))
	m.HandleFunc("POST /admin/nights/{date}/delete-results", a.posted("delete-results", a.deleteResults))
	m.HandleFunc("POST /admin/nights/{date}/delete", a.posted("delete", a.deleteNight))
	m.HandleFunc("GET /admin/teams", a.teams)
	m.HandleFunc("POST /admin/teams/{id}/rename", a.posted("rename", a.renameTeam))
	m.HandleFunc("POST /admin/teams/{id}/alias", a.posted("alias", a.addAlias))
	m.HandleFunc("POST /admin/teams/{id}/unalias", a.posted("unalias", a.removeAlias))
	m.HandleFunc("POST /admin/teams/{id}/merge", a.posted("merge", a.mergeTeam))
	m.HandleFunc("POST /admin/teams/{id}/delete", a.posted("delete", a.deleteTeam))
	m.HandleFunc("GET /admin/api", a.apiDocs)
	m.HandleFunc("GET /admin/api/teams", a.apiTeams)
	m.HandleFunc("GET /admin/api/nights/{date}", a.apiNight)
	m.HandleFunc("PUT /admin/api/nights/{date}/results", a.putResults)

	return m
}

// maxForm bounds a form body. It fits the largest, a scores sheet: maxRows of
// maxRounds, with names of quiz.MaxName multibyte characters, all
// percent-encoded.
const maxForm = 1 << 20

// posted parses the form before anything opens a transaction, and refuses a
// body that is not the named form: an empty or unreadable POST must never
// read as "clear every field".
func (a *Admin) posted(form string, next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		mt, _, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
		if err != nil || mt != "application/x-www-form-urlencoded" {
			http.Error(w, "Send the form as application/x-www-form-urlencoded.", http.StatusUnsupportedMediaType)

			return
		}

		r.Body = http.MaxBytesReader(w, r.Body, maxForm)
		if err := r.ParseForm(); err != nil {
			http.Error(w, "The form could not be read.", http.StatusBadRequest)

			return
		}

		if r.PostForm.Get("form") != form {
			http.Error(w, "This is not the "+form+" form.", http.StatusBadRequest)

			return
		}

		next(w, r)
	}
}

// inputError is a problem with what was typed; the page says it.
type inputError string

func (e inputError) Error() string { return string(e) }

func (a *Admin) render(w http.ResponseWriter, status int, page *elem.Element) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.WriteHeader(status)
	_, _ = w.Write([]byte(page.Render())) //nolint:gosec // G705: elem-go escapes every text node and attribute
}

func (a *Admin) fail(w http.ResponseWriter, r *http.Request, err error) {
	a.log.ErrorContext(r.Context(), "admin", slog.String("path", r.URL.Path), slog.Any("error", err))
	http.Error(w, "Something went wrong; the log has the details.", http.StatusInternalServerError)
}

// audit records who changed what.
func (a *Admin) audit(r *http.Request, what string) {
	u, _ := tsauth.UserFrom(r.Context())
	a.log.InfoContext(r.Context(), "admin write", slog.String("what", what), slog.String("path", r.URL.Path),
		slog.String("user", u.Login), slog.String("node", u.Node))
}

func flash(r *http.Request) string {
	if r.URL.Query().Get("saved") != "" {
		return "Saved."
	}

	return ""
}

func (a *Admin) index(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	today := quiz.Today(a.now())

	var coming, recent []ui.AdminNightRow

	err := a.db.Read(ctx, func(q *dbsqlc.Queries) error {
		st, err := q.GetSettings(ctx)
		if err != nil {
			return err
		}

		stored, err := q.ListNightsBetween(ctx, dbsqlc.ListNightsBetweenParams{FromDate: today, ToDate: "9999-12-31"})
		if err != nil {
			return err
		}

		overrides := map[string]quiz.Override{}
		byDate := map[string]dbsqlc.Night{}

		for _, n := range stored {
			overrides[n.Date] = quiz.Override{Start: nullable(n.StartTime), Room: nullable(n.Room), Note: nullable(n.Note), Cancelled: n.Cancelled != 0}
			byDate[n.Date] = n
		}

		occ, err := quiz.Occurrences(defaults(st), overrides, today, 8)
		if err != nil {
			return err
		}

		for _, o := range occ {
			row := ui.AdminNightRow{Date: o.Date, Cancelled: o.Cancelled, Note: o.Note}
			if n, ok := byDate[o.Date]; ok {
				row.Released = n.Released != 0

				teams, err := q.CountResults(ctx, o.Date)
				if err != nil {
					return err
				}

				row.Teams = int(teams)
			}

			coming = append(coming, row)
		}

		past, err := q.ListNightsBefore(ctx, dbsqlc.ListNightsBeforeParams{Date: today, Limit: 20})
		if err != nil {
			return err
		}

		for _, n := range past {
			recent = append(recent, ui.AdminNightRow{Date: n.Date, Cancelled: n.Cancelled != 0, Released: n.Released != 0, Teams: int(n.Teams)})
		}

		return nil
	})
	if err != nil {
		a.fail(w, r, err)

		return
	}

	a.render(w, http.StatusOK, ui.AdminIndexPage(a.site, coming, recent, flash(r)))
}

func (a *Admin) lookup(w http.ResponseWriter, r *http.Request) {
	t, ok := parseDate(r.URL.Query().Get("date"))
	if !ok {
		http.Redirect(w, r, "/admin/", http.StatusSeeOther)

		return
	}

	// Rebuilt from the parsed date, so nothing typed reaches the Location.
	http.Redirect(w, r, "/admin/nights/"+t.Format(time.DateOnly), http.StatusSeeOther) //nolint:gosec // G710: a formatted date, not input
}

// parseDate accepts the dates a quiz night can have.
func parseDate(s string) (time.Time, bool) {
	t, err := time.Parse(time.DateOnly, s)
	if err != nil || t.Year() < 2000 || t.Year() > 2100 {
		return time.Time{}, false
	}

	return t, true
}

func defaults(st dbsqlc.Setting) quiz.Defaults {
	return quiz.Defaults{Weekday: time.Weekday(st.Weekday), Start: st.StartTime, Room: st.DefaultRoom}
}

func nullable(n sql.NullString) *string {
	if !n.Valid {
		return nil
	}

	return &n.String
}

// optional stores an empty field as NULL: inherit the default.
func optional(s string) sql.NullString { return sql.NullString{String: s, Valid: s != ""} }

func boolInt(b bool) int64 {
	if b {
		return 1
	}

	return 0
}

// --- input ---

var hhmm = regexp.MustCompile(`^([01][0-9]|2[0-3]):[0-5][0-9]$`)

// maxText bounds every free-text field.
const maxText = 200

func text(r *http.Request, name, label string, required bool) (string, error) {
	v := strings.TrimSpace(r.PostForm.Get(name))

	switch {
	case required && v == "":
		return "", inputError(label + " is required.")
	case !utf8.ValidString(v) || strings.ContainsFunc(v, unicode.IsControl):
		return "", inputError(label + " has characters that cannot be shown.")
	case utf8.RuneCountInString(v) > maxText:
		return "", inputError(fmt.Sprintf("%s is longer than %d characters.", label, maxText))
	}

	return v, nil
}

func clock(r *http.Request, name string, required bool) (string, error) {
	v := strings.TrimSpace(r.PostForm.Get(name))
	if v == "" && !required {
		return "", nil
	}

	if !hhmm.MatchString(v) {
		return "", inputError("Time must be like 20:00.")
	}

	return v, nil
}

// link must be an absolute http(s) URL with a host, or empty: it ends up in
// an href on the public site.
func link(r *http.Request, name, label string) (string, error) {
	v := strings.TrimSpace(r.PostForm.Get(name))
	if v == "" {
		return "", nil
	}

	u, err := url.Parse(v)
	if err != nil || (u.Scheme != "https" && u.Scheme != "http") || u.Hostname() == "" || u.User != nil ||
		len(v) > 2000 || strings.ContainsFunc(v, func(c rune) bool { return unicode.IsControl(c) || unicode.Is(unicode.Cf, c) }) {
		return "", inputError(label + " must be a full link starting with https://.")
	}

	return v, nil
}

var euros = regexp.MustCompile(`^([0-9]{1,3})(?:[.,]([0-9]{1,2}))?$`)

func cents(s string) (int64, error) {
	m := euros.FindStringSubmatch(strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(s), "€")))
	if m == nil {
		return 0, inputError("Price must be like 3.50.")
	}

	whole, _ := strconv.ParseInt(m[1], 10, 64)
	frac := m[2]

	if len(frac) == 1 {
		frac += "0"
	}

	part, _ := strconv.ParseInt("0"+frac, 10, 64)

	return whole*100 + part, nil
}

// --- settings ---

// settingsVersion changes with the settings only: the version uploads renew
// would refuse a prompt typed during one.
func settingsVersion(st dbsqlc.Setting) string {
	st.Version = ""

	return fmt.Sprintf("%x", sha256.Sum256(fmt.Appendf(nil, "%#v", st)))
}

func settingsView(st dbsqlc.Setting) ui.AdminSettings {
	return ui.AdminSettings{
		Version: settingsVersion(st), Weekday: int(st.Weekday), Start: st.StartTime, Fee: fmt.Sprintf("%d.%02d", st.FeeCents/100, st.FeeCents%100),
		Arrive: st.ArriveNote, VenueName: st.VenueName, Address: st.VenueAddress, MapURL: st.MapUrl,
		BookingURL: st.BookingUrl, DefaultRoom: st.DefaultRoom, Prompt: st.UploadPrompt,
		DefaultPrompt: db.DefaultPrompt,
	}
}

func (a *Admin) settings(w http.ResponseWriter, r *http.Request) {
	st, err := a.db.GetSettings(r.Context())
	if err != nil {
		a.fail(w, r, err)

		return
	}

	a.render(w, http.StatusOK, ui.AdminSettingsPage(a.site, settingsView(st), flash(r), ""))
}

func (a *Admin) saveSettings(w http.ResponseWriter, r *http.Request) {
	// A field lost on the way is not one that was cleared.
	for _, name := range []string{"weekday", "start", "fee", "arrive", "venue", "address", "room", "map", "booking", "upload_prompt"} {
		if !r.PostForm.Has(name) {
			http.Error(w, errForm.Error(), http.StatusBadRequest)

			return
		}
	}

	p, err := parseSettings(r)
	if err == nil {
		ctx := r.Context()
		err = a.db.InTx(ctx, func(q *dbsqlc.Queries) error {
			st, err := q.GetSettings(ctx)
			if err != nil {
				return err
			}

			if r.PostForm.Get("version") != settingsVersion(st) {
				return inputError("Not saved: the settings changed since this page was opened. Copy what you typed, then open the settings again.")
			}

			return q.UpdateSettings(ctx, p)
		})
	}

	var bad inputError
	if errors.As(err, &bad) {
		f := r.PostForm
		v := ui.AdminSettings{
			Version: f.Get("version"),
			Start:   f.Get("start"), Fee: f.Get("fee"), Arrive: f.Get("arrive"), VenueName: f.Get("venue"),
			Address: f.Get("address"), MapURL: f.Get("map"), BookingURL: f.Get("booking"), DefaultRoom: f.Get("room"),
			Prompt: f.Get("upload_prompt"), DefaultPrompt: db.DefaultPrompt,
		}
		v.Weekday, _ = strconv.Atoi(f.Get("weekday"))
		a.render(w, http.StatusUnprocessableEntity, ui.AdminSettingsPage(a.site, v, "", string(bad)))

		return
	}

	if err != nil {
		a.fail(w, r, err)

		return
	}

	a.audit(r, "settings")
	a.changed()
	htmx.Redirect(w, r, "/admin/settings?saved=1")
}

func parseSettings(r *http.Request) (dbsqlc.UpdateSettingsParams, error) {
	var p dbsqlc.UpdateSettingsParams

	day, err := strconv.Atoi(r.PostForm.Get("weekday"))
	if err != nil || day < 0 || day > 6 {
		return p, inputError("Pick a quiz day.")
	}

	p.Weekday = int64(day)

	steps := []func() error{
		func() (err error) { p.StartTime, err = clock(r, "start", true); return err },
		func() (err error) { p.FeeCents, err = cents(r.PostForm.Get("fee")); return err },
		func() (err error) { p.ArriveNote, err = text(r, "arrive", "Arrival note", false); return err },
		func() (err error) { p.VenueName, err = text(r, "venue", "Venue name", true); return err },
		func() (err error) { p.VenueAddress, err = text(r, "address", "Address", true); return err },
		func() (err error) { p.DefaultRoom, err = text(r, "room", "Default room", true); return err },
		func() (err error) { p.MapUrl, err = link(r, "map", "Map link"); return err },
		func() (err error) { p.BookingUrl, err = link(r, "booking", "Booking link"); return err },
		func() (err error) { p.UploadPrompt, err = prompt(r); return err },
	}
	for _, step := range steps {
		if err := step(); err != nil {
			return p, err
		}
	}

	return p, nil
}

// maxPrompt bounds the upload prompt, which is longer than other free text.
const maxPrompt = 4000

// prompt is multiline text: the only control characters kept are newlines
// and tabs, and a browser's CRLF becomes LF.
func prompt(r *http.Request) (string, error) {
	v := strings.TrimSpace(strings.ReplaceAll(r.PostForm.Get("upload_prompt"), "\r\n", "\n"))

	switch {
	case !utf8.ValidString(v) || strings.ContainsFunc(v, func(c rune) bool { return unicode.IsControl(c) && c != '\n' && c != '\t' }):
		return "", inputError("Upload prompt has characters that cannot be shown.")
	case utf8.RuneCountInString(v) > maxPrompt:
		return "", inputError(fmt.Sprintf("Upload prompt is longer than %d characters.", maxPrompt))
	}

	return v, nil
}

// --- nights ---

func (a *Admin) date(w http.ResponseWriter, r *http.Request) (string, bool) {
	t, ok := parseDate(r.PathValue("date"))
	if !ok {
		http.NotFound(w, r)

		return "", false
	}

	return t.Format(time.DateOnly), true
}

func (a *Admin) nightView(r *http.Request, date string) (ui.AdminNight, error) {
	var v ui.AdminNight

	ctx := r.Context()

	err := a.db.Read(ctx, func(q *dbsqlc.Queries) error {
		st, err := q.GetSettings(ctx)
		if err != nil {
			return err
		}

		today := quiz.Today(a.now())
		v = ui.AdminNight{Date: date, Today: date == today, Future: date > today, Defaults: st.StartTime + ", " + st.DefaultRoom}
		v.Prompt = strings.NewReplacer("{admin}", adminOrigin(r), "{base}", a.site.BaseURL, "{date}", date).Replace(st.UploadPrompt)
		v.Version, v.Scores.Version = st.Version, st.Version

		teams, err := knownTeams(ctx, q)
		if err != nil {
			return err
		}

		// Keys is the name key, then the aliases.
		var aliases []string
		for _, t := range teams {
			v.Scores.Teams = append(v.Scores.Teams, ui.TeamChoice{ID: t.ID, Name: t.Name, Keys: t.Keys})
			aliases = append(aliases, t.Keys[1:]...)
		}

		// Aliases are stored folded; suggest them as some sheet wrote them,
		// since a pick becomes the raw name.
		aliased := map[string]bool{}
		for _, al := range aliases {
			aliased[al] = true
		}

		raws, err := q.ListRawNames(ctx)
		if err != nil {
			return err
		}

		for _, raw := range raws {
			if k := quiz.Key(raw); aliased[k] {
				v.Scores.Spellings = append(v.Scores.Spellings, raw)
				delete(aliased, k)
			}
		}

		// One added by hand was on no sheet yet.
		for _, al := range aliases {
			if aliased[al] && quiz.NameOK(al) { // a folded key may be too long
				v.Scores.Spellings = append(v.Scores.Spellings, al)
			}
		}

		n, err := q.GetNight(ctx, date)
		if errors.Is(err, sql.ErrNoRows) {
			return nil
		}

		if err != nil {
			return err
		}

		v.Stored = true
		v.Start, v.Room, v.Note, v.Cancelled, v.Released = n.StartTime.String, n.Room.String, n.Note.String, n.Cancelled != 0, n.Released != 0
		v.CancelBox = v.Cancelled
		v.Scores.Live = v.Released
		v.Quizmaster, v.Theme, v.Playlist = n.Quizmaster.String, n.MusicTheme.String, n.PlaylistUrl.String
		v.PlayedVenue, v.PlayedRoom, v.PlayedTime = n.PlayedVenue.String, n.PlayedRoom.String, n.PlayedTime.String
		v.Tiebreak = n.TiebreakTeamID.Int64

		at := played(st, n)
		v.PlayedAt = strings.Join([]string{at.PlayedVenue.String, at.PlayedRoom.String, at.PlayedTime.String}, ", ")

		if err := storedScores(ctx, q, n, &v.Scores); err != nil {
			return err
		}

		results, err := q.ListNightResults(ctx, date)
		if err != nil {
			return err
		}

		v.Teams = len(results)

		nr := make([]quiz.Result, 0, len(results))
		for _, r := range results {
			nr = append(nr, quiz.Result{TeamID: r.TeamID, Team: r.TeamName, Tenths: r.Tenths, Big: r.BigTeam != 0})
		}

		if leaders := quiz.Leaders(nr); len(leaders) > 1 {
			for _, r := range nr {
				if slices.Contains(leaders, r.TeamID) {
					v.Tied = append(v.Tied, ui.TeamChoice{ID: r.TeamID, Name: r.Team})

					if r.TeamID == v.Tiebreak {
						v.Scores.Pick = r.Team
					}
				}
			}
		}

		tracks, err := q.ListTracks(ctx, date)
		if err != nil {
			return err
		}

		for _, t := range tracks {
			if t.Pos >= 1 && t.Pos <= 10 {
				v.Tracks[t.Pos-1] = ui.Track{Title: t.Title, Artist: t.Artist}
			}
		}

		return nil
	})

	// Saved rounds may not be hidden; the default for a new night is only
	// what is shown first.
	v.Scores.MinRounds = len(v.Scores.Caps)
	if len(v.Scores.Caps) == 0 && len(v.Scores.Rows) == 0 {
		v.Scores.Caps = make([]string, defaultRounds)
	}

	v.Scores.Blank = blanks(len(v.Scores.Rows))

	return v, err
}

// blanks is how many empty rows follow n filled ones, within maxRows.
func blanks(n int) int {
	if n == 0 {
		return defaultRows
	}

	return min(blankRows, maxRows-n)
}

func (a *Admin) night(w http.ResponseWriter, r *http.Request) {
	date, ok := a.date(w, r)
	if !ok {
		return
	}

	v, err := a.nightView(r, date)
	if err != nil {
		a.fail(w, r, err)

		return
	}

	a.render(w, http.StatusOK, ui.AdminNightPage(a.site, v, flash(r), ""))
}

// typed puts what was submitted back into the form, so a refused save does
// not throw away the rest of what was typed. The page then hides what is
// stored, so it gets no version to act on it with.
func typed(v *ui.AdminNight, r *http.Request) {
	f, version := r.PostForm, v.Version
	v.Version = ""

	switch f.Get("form") {
	default: // nothing typed
		v.Version = version
	case "schedule":
		v.Start, v.Room, v.Note, v.CancelBox = f.Get("start"), f.Get("room"), f.Get("note"), f.Get("cancelled") == "1"
	case "info":
		v.Quizmaster, v.Theme, v.Playlist = f.Get("quizmaster"), f.Get("theme"), f.Get("playlist")
		for i := range v.Tracks {
			pos := strconv.Itoa(i + 1)
			v.Tracks[i] = ui.Track{Title: f.Get("title" + pos), Artist: f.Get("artist" + pos)}
		}
	case "played":
		v.PlayedVenue, v.PlayedRoom, v.PlayedTime = f.Get("venue"), f.Get("room"), f.Get("time")
	case "scores":
		// The page adds blank rows again. saveScores refused a sheet that does
		// not read.
		caps, rows, _ := readSheet(f)
		v.Scores.Version, v.Scores.Caps, v.Scores.Rows = f.Get("version"), caps, slices.DeleteFunc(rows, blankRow)

		resize(&v.Scores, f)
	}
}

// resize sizes the typed sheet as its Rounds and Rows fields ask, never
// below what is saved or typed: hiding a round would drop it on save.
func resize(s *ui.AdminScores, f url.Values) {
	filled := len(s.Rows)

	// A number field may send 9 as 9.0; one left empty keeps the size.
	size := func(name string, now, most int) int {
		k, err := strconv.ParseFloat(f.Get(name), 64)
		if err != nil || math.IsNaN(k) {
			return now
		}

		return int(min(max(k, 0), float64(most)))
	}

	shown, _ := strconv.Atoi(f.Get("rows")) // readSheet took it
	s.Blank = max(size("show-rows", shown, maxRows)-filled, 0)
	k := size("show-rounds", len(s.Caps), maxRounds)

	least := s.MinRounds
	for i, c := range s.Caps {
		if strings.TrimSpace(c) != "" {
			least = max(least, i+1)
		}
	}

	for _, row := range s.Rows {
		for i, v := range row.Rounds {
			if strings.TrimSpace(v) != "" {
				least = max(least, i+1)
			}
		}
	}

	k = min(max(k, least), maxRounds)
	for len(s.Caps) < k {
		s.Caps = append(s.Caps, "")
	}

	s.Caps = s.Caps[:k]
	for i := range s.Rows {
		s.Rows[i].Rounds = s.Rows[i].Rounds[:min(k, len(s.Rows[i].Rounds))]
	}
}

// write runs fn on a night (created if new) in one transaction, then
// answers: back to the page, or the page again with the problem.
func (a *Admin) write(w http.ResponseWriter, r *http.Request, fn func(ctx context.Context, q *dbsqlc.Queries, date string) error) {
	a.writeNight(w, r, true, "", fn)
}

// change is write for actions on a night that must already exist.
func (a *Admin) change(w http.ResponseWriter, r *http.Request, fn func(ctx context.Context, q *dbsqlc.Queries, date string) error) {
	a.writeNight(w, r, false, "", fn)
}

var errNoNight = inputError("There is no such night yet.")

// current refuses an action from a page that is out of date: what it would
// delete, publish or merge is not what the page showed. Every team form
// counts: an old rename would undo a newer one. A night's schedule, music and
// venue forms do without, so an upload elsewhere never costs anyone a typed
// music round.
func current(ctx context.Context, q *dbsqlc.Queries, r *http.Request) error {
	version, err := q.GetVersion(ctx)
	if err == nil && r.PostForm.Get("version") != version {
		return inputError("Not saved: something changed elsewhere since this page was opened. This page is up to date now; check it and try again.")
	}

	return err
}

// writeNight is write and change; it ends at to, or the night's page.
func (a *Admin) writeNight(w http.ResponseWriter, r *http.Request, create bool, to string, fn func(ctx context.Context, q *dbsqlc.Queries, date string) error) {
	date, ok := a.date(w, r)
	if !ok {
		return
	}

	ctx := r.Context()

	err := a.db.InTx(ctx, func(q *dbsqlc.Queries) error {
		if create {
			if err := q.EnsureNight(ctx, date); err != nil {
				return err
			}
		} else if _, err := q.GetNight(ctx, date); errors.Is(err, sql.ErrNoRows) {
			return errNoNight
		} else if err != nil {
			return err
		}

		if err := fn(ctx, q, date); err != nil {
			return err
		}

		// Any night write may change what a pending dry run showed, such as
		// its tie-break or whether it is published.
		_, err := q.BumpVersion(ctx)

		return err
	})

	var bad inputError
	if errors.As(err, &bad) {
		v, verr := a.nightView(r, date)
		if verr != nil {
			a.fail(w, r, verr)

			return
		}

		typed(&v, r)
		a.render(w, http.StatusUnprocessableEntity, ui.AdminNightPage(a.site, v, "", string(bad)))

		return
	}

	if err != nil {
		a.fail(w, r, err)

		return
	}

	a.audit(r, r.PostForm.Get("form"))
	a.changed()
	htmx.Redirect(w, r, cmp.Or(to, "/admin/nights/"+date+"?saved=1"))
}

func (a *Admin) saveSchedule(w http.ResponseWriter, r *http.Request) {
	a.write(w, r, func(ctx context.Context, q *dbsqlc.Queries, date string) error {
		start, err := clock(r, "start", false)
		if err != nil {
			return err
		}

		room, err := text(r, "room", "Room", false)
		if err != nil {
			return err
		}

		note, err := text(r, "note", "Note", false)
		if err != nil {
			return err
		}

		n, err := q.GetNight(ctx, date)
		if err != nil {
			return err
		}

		st, err := q.GetSettings(ctx)
		if err != nil {
			return err
		}

		// shortcut: nights are weekly only, so a future date off the quiz day
		// would be saved and then shown nowhere; allow it with one-off dates.
		day := time.Weekday(st.Weekday)
		if t, _ := time.Parse(time.DateOnly, date); date >= quiz.Today(a.now()) && t.Weekday() != day {
			return inputError("The quiz is on " + day.String() + "s and this date is a " + t.Weekday().String() + ". Pick a " + day.String() + ".")
		}

		cancelled := r.PostForm.Get("cancelled") == "1"
		if cancelled {
			if n.Released != 0 {
				return inputError("This night is published. Unpublish it before you cancel it.")
			}

			teams, err := q.CountResults(ctx, date)
			if err != nil {
				return err
			}

			if teams > 0 {
				return inputError("This night has scores. Delete them before you cancel it.")
			}
		}

		return q.SetSchedule(ctx, dbsqlc.SetScheduleParams{
			Date: date, StartTime: optional(start), Room: optional(room), Note: optional(note), Cancelled: boolInt(cancelled),
		})
	})
}

func (a *Admin) saveInfo(w http.ResponseWriter, r *http.Request) {
	a.write(w, r, func(ctx context.Context, q *dbsqlc.Queries, date string) error {
		qm, err := text(r, "quizmaster", "Quizmaster", false)
		if err != nil {
			return err
		}

		theme, err := text(r, "theme", "Music theme", false)
		if err != nil {
			return err
		}

		playlist, err := link(r, "playlist", "Playlist link")
		if err != nil {
			return err
		}

		if err := q.SetNightInfo(ctx, dbsqlc.SetNightInfoParams{
			Date: date, Quizmaster: optional(qm), MusicTheme: optional(theme), PlaylistUrl: optional(playlist),
		}); err != nil {
			return err
		}

		if err := q.DeleteTracks(ctx, date); err != nil {
			return err
		}

		for i := 1; i <= 10; i++ {
			pos := strconv.Itoa(i)

			title, err := text(r, "title"+pos, "Song "+pos+" title", false)
			if err != nil {
				return err
			}

			artist, err := text(r, "artist"+pos, "Song "+pos+" artist", false)
			if err != nil {
				return err
			}

			if title == "" && artist == "" {
				continue
			}

			if err := q.InsertTrack(ctx, dbsqlc.InsertTrackParams{Date: date, Pos: int64(i), Title: title, Artist: artist}); err != nil {
				return err
			}
		}

		return nil
	})
}

func (a *Admin) savePlayed(w http.ResponseWriter, r *http.Request) {
	a.write(w, r, func(ctx context.Context, q *dbsqlc.Queries, date string) error {
		v, err := text(r, "venue", "Venue", false)
		if err != nil {
			return err
		}

		room, err := text(r, "room", "Room", false)
		if err != nil {
			return err
		}

		at, err := clock(r, "time", false)
		if err != nil {
			return err
		}

		return q.SetPlayed(ctx, dbsqlc.SetPlayedParams{Date: date, PlayedVenue: optional(v), PlayedRoom: optional(room), PlayedTime: optional(at)})
	})
}

func (a *Admin) saveTiebreak(w http.ResponseWriter, r *http.Request) {
	a.change(w, r, func(ctx context.Context, q *dbsqlc.Queries, date string) error {
		if err := current(ctx, q, r); err != nil {
			return err
		}

		if !r.PostForm.Has("team") {
			return inputError("Pick a team, or no pick.")
		}

		// No pick is a shared win.
		if r.PostForm.Get("team") == "" {
			return q.SetTiebreak(ctx, dbsqlc.SetTiebreakParams{Date: date})
		}

		id, err := strconv.ParseInt(r.PostForm.Get("team"), 10, 64)
		if err != nil {
			return inputError("Pick one of the teams tied for first.")
		}

		tied, err := leaders(ctx, q, date)
		if err != nil {
			return err
		}

		if len(tied) < 2 || !slices.Contains(tied, id) {
			return inputError("Pick one of the teams tied for first.")
		}

		return q.SetTiebreak(ctx, dbsqlc.SetTiebreakParams{Date: date, TiebreakTeamID: sql.NullInt64{Int64: id, Valid: true}})
	})
}

func leaders(ctx context.Context, q *dbsqlc.Queries, date string) ([]int64, error) {
	rows, err := q.ListNightResults(ctx, date)
	if err != nil {
		return nil, err
	}

	rs := make([]quiz.Result, 0, len(rows))
	for _, r := range rows {
		rs = append(rs, quiz.Result{TeamID: r.TeamID, Tenths: r.Tenths, Big: r.BigTeam != 0})
	}

	return quiz.Leaders(rs), nil
}

func (a *Admin) publish(w http.ResponseWriter, r *http.Request) {
	a.change(w, r, func(ctx context.Context, q *dbsqlc.Queries, date string) error {
		if err := current(ctx, q, r); err != nil {
			return err
		}

		var release bool

		switch r.PostForm.Get("released") {
		case "1":
			release = true
		case "0":
		default:
			return inputError("Choose Publish or Unpublish.")
		}

		if !release {
			return q.SetReleased(ctx, dbsqlc.SetReleasedParams{Date: date, Released: 0})
		}

		if err := a.publishable(ctx, q, r, date); err != nil {
			return err
		}

		if err := fillPlayed(ctx, q, date); err != nil {
			return err
		}

		return q.SetReleased(ctx, dbsqlc.SetReleasedParams{Date: date, Released: 1})
	})
}

func (a *Admin) publishable(ctx context.Context, q *dbsqlc.Queries, r *http.Request, date string) error {
	today := quiz.Today(a.now())

	n, err := q.GetNight(ctx, date)
	if err != nil {
		return err
	}

	switch {
	case date > today:
		return inputError("A night can be published on its date or later.")
	case n.Cancelled != 0:
		return inputError("A cancelled night cannot be published.")
	case date == today && r.PostForm.Get("finished") != "1":
		return inputError("Tick \"The quiz is finished\" to publish tonight's quiz.")
	}

	teams, err := q.CountResults(ctx, date)
	if err != nil {
		return err
	}

	tracks, err := q.ListTracks(ctx, date)
	if err != nil {
		return err
	}

	if teams == 0 && !db.MusicComplete(tracks) {
		return inputError("There is nothing to publish yet: no scores and no complete music round (ten songs, each with a title and an artist).")
	}

	return nil
}

// fillPlayed records where and when the night was played, once: a later
// venue move must not rewrite history.
func fillPlayed(ctx context.Context, q *dbsqlc.Queries, date string) error {
	n, err := q.GetNight(ctx, date)
	if err != nil {
		return err
	}

	st, err := q.GetSettings(ctx)
	if err != nil {
		return err
	}

	return q.SetPlayed(ctx, played(st, n))
}

// played is where and when a night was: as stored, else as scheduled.
func played(st dbsqlc.Setting, n dbsqlc.Night) dbsqlc.SetPlayedParams {
	o := quiz.Resolve(defaults(st), n.Date, map[string]quiz.Override{n.Date: {Start: nullable(n.StartTime), Room: nullable(n.Room)}})

	fill := func(cur sql.NullString, v string) sql.NullString {
		if cur.Valid {
			return cur
		}

		return optional(v)
	}

	return dbsqlc.SetPlayedParams{
		Date:        n.Date,
		PlayedVenue: fill(n.PlayedVenue, st.VenueName),
		PlayedRoom:  fill(n.PlayedRoom, o.Room),
		PlayedTime:  fill(n.PlayedTime, o.Start),
	}
}

func confirmed(r *http.Request, box string) error {
	if r.PostForm.Get(box) != "1" {
		return inputError("Tick the box to confirm.")
	}

	return nil
}

func (a *Admin) deleteResults(w http.ResponseWriter, r *http.Request) {
	a.change(w, r, func(ctx context.Context, q *dbsqlc.Queries, date string) error {
		if err := current(ctx, q, r); err != nil {
			return err
		}

		if err := confirmed(r, "confirm"); err != nil {
			return err
		}

		if err := q.DeleteResults(ctx, date); err != nil {
			return err
		}

		// The caps, and with them the round count, described those scores.
		if err := q.SetRoundCaps(ctx, dbsqlc.SetRoundCapsParams{Date: date}); err != nil {
			return err
		}

		return q.SetTiebreak(ctx, dbsqlc.SetTiebreakParams{Date: date})
	})
}

func (a *Admin) deleteNight(w http.ResponseWriter, r *http.Request) {
	a.writeNight(w, r, false, "/admin/?saved=1", func(ctx context.Context, q *dbsqlc.Queries, date string) error {
		if err := current(ctx, q, r); err != nil {
			return err
		}

		if err := confirmed(r, "confirm-night"); err != nil {
			return err
		}

		return q.DeleteNight(ctx, date)
	})
}

// --- scores ---

const (
	// defaultRounds is shown first for a night with no scores yet; Show
	// changes it.
	defaultRounds = 8
	maxRounds     = quiz.MaxRounds
	maxRows       = quiz.MaxTeams
	// blankRows follow a night's stored rows; a night with none gets
	// defaultRows, enough for a whole quiz typed by hand.
	blankRows   = 3
	defaultRows = 30
)

// storedScores fills the editor with the night's caps and results.
func storedScores(ctx context.Context, q *dbsqlc.Queries, n dbsqlc.Night, s *ui.AdminScores) error {
	caps, err := tenths(n.RoundCaps)
	if err != nil {
		return err
	}

	for _, c := range caps {
		s.Caps = append(s.Caps, decimal(c))
	}

	results, err := q.ListNightResultsFull(ctx, n.Date)
	if err != nil {
		return err
	}

	for _, r := range results {
		row := ui.ScoreRow{Name: r.RawName, Team: strconv.FormatInt(r.TeamID, 10)}
		if r.Players.Valid {
			row.Players = strconv.FormatInt(r.Players.Int64, 10)
		}

		if !r.Rounds.Valid {
			row.Total = decimal(r.Tenths)
		} else {
			var rounds []*int64
			if err := json.Unmarshal([]byte(r.Rounds.String), &rounds); err != nil {
				return err
			}

			for _, t := range rounds {
				var v string
				if t != nil {
					v = decimal(*t)
				}

				row.Rounds = append(row.Rounds, v)
			}

			for len(s.Caps) < len(rounds) {
				s.Caps = append(s.Caps, "")
			}
		}

		s.Rows = append(s.Rows, row)
	}

	return nil
}

func decimal(tenths int64) string { return strconv.FormatFloat(float64(tenths)/10, 'f', -1, 64) }

// saveScores saves the editor through applyUpload, so it meets every check
// an upload does. Its Show button only redraws the sheet at the size asked
// for, keeping what was typed, and saves nothing.
func (a *Admin) saveScores(w http.ResponseWriter, r *http.Request) {
	date, ok := a.date(w, r)
	if !ok {
		return
	}

	caps, rows, err := readSheet(r.PostForm)
	if err != nil {
		http.Error(w, errForm.Error(), http.StatusBadRequest)

		return
	}

	if r.PostForm.Get("show") != "" {
		a.scoresAgain(w, r, date, http.StatusOK, "Not saved yet.", nil, false)

		return
	}

	ctx := r.Context()

	var rep Report

	u, err := parseScores(r.PostForm.Get("version"), caps, rows)
	if err == nil {
		err = a.db.InTx(ctx, func(q *dbsqlc.Queries) error {
			// The sheet always says its rounds: none left means none, not
			// the stored ones an upload without a config keeps.
			if u.Config == nil {
				if err := q.SetRoundCaps(ctx, dbsqlc.SetRoundCapsParams{Date: date}); err != nil {
					return err
				}
			}

			var err error
			rep, err = a.applyUpload(ctx, q, date, u, false)

			return err
		})
	}

	var bad inputError

	switch {
	case errors.As(err, &bad):
		a.scoresAgain(w, r, date, http.StatusUnprocessableEntity, string(bad), nil, false)
	case errors.Is(err, errStale):
		a.scoresAgain(w, r, date, http.StatusUnprocessableEntity,
			"Not saved: something changed elsewhere since this page was opened. Compare the sheet with what is stored now; saving again replaces it.", nil, true)
	case errors.Is(err, errNotPlayed):
		a.scoresAgain(w, r, date, http.StatusUnprocessableEntity, notPlayed, nil, false)
	case errors.Is(err, errDiscard):
		a.scoresAgain(w, r, date, http.StatusUnprocessableEntity, "Nothing was saved.", rep.Errors, false)
	case err != nil:
		a.fail(w, r, err)
	default:
		a.audit(r, "scores")
		a.changed()
		// A browser carries the form's #scores over the redirect, past the
		// "Saved." at the top, unless the target has its own fragment.
		htmx.Redirect(w, r, "/admin/nights/"+date+"?saved=1#top")
	}
}

const notPlayed = "A night gets scores on its date or later, and a cancelled night none."

// scoresAgain shows the page again with the sheet as typed, each problem
// beside its row and the rest in msg: a flash on 200, else the problem.
// fresh takes the current version, so the next save is checked against
// what is stored now instead of being stale for good; what that save would
// replace is shown, since nobody has seen it yet.
func (a *Admin) scoresAgain(w http.ResponseWriter, r *http.Request, date string, status int, msg string, problems []quiz.Problem, fresh bool) {
	v, err := a.nightView(r, date)
	if err != nil {
		a.fail(w, r, err)

		return
	}

	stored := v.Scores

	typed(&v, r)

	notes := []string{msg}

	if fresh {
		v.Scores.Version = stored.Version
		notes = append(notes, compareStored(stored, &v.Scores)...)
	}

	// Problems count rows from 1 without the removed ones, as parseScores does.
	byRow := map[int]int{}
	for i, row := range v.Scores.Rows {
		if !row.Remove {
			byRow[len(byRow)+1] = i
		}
	}

	var bad []string

	for _, p := range problems {
		if i, ok := byRow[p.Row]; ok {
			if n := strconv.Itoa(i + 1); !slices.Contains(bad, n) {
				bad = append(bad, n)
			}

			v.Scores.Rows[i].Problems = append(v.Scores.Rows[i].Problems, problemText(p))
		} else {
			notes = append(notes, problemText(p))
		}
	}

	if len(bad) > 0 {
		notes = append(notes, "See row "+strings.Join(bad, ", ")+".")
	}

	if (v.Future || v.Cancelled) && msg != notPlayed {
		notes = append(notes, notPlayed)
	}

	text := strings.Join(notes, " ")
	if status == http.StatusOK {
		v.Scores.Flash = text
	} else {
		v.Scores.Problem = text
	}

	a.render(w, status, ui.AdminNightPage(a.site, v, "", ""))
}

// compareStored says where the typed sheet differs from what is stored:
// under a row for its cells, else in the returned notes.
func compareStored(stored ui.AdminScores, sheet *ui.AdminScores) []string {
	ids, teams := map[string]string{}, map[string]string{}
	for _, t := range stored.Teams {
		teams[strconv.FormatInt(t.ID, 10)] = t.Name
		for _, k := range t.Keys {
			ids[k] = strconv.FormatInt(t.ID, 10)
		}
	}

	// label is a row's name, with its team when that is called otherwise.
	label := func(row ui.ScoreRow, id string) string {
		name := cmp.Or(strings.TrimSpace(row.Name), "a row without a name")
		if t := teams[id]; t != "" && t != name {
			name += " (" + t + ")"
		}

		return name
	}

	rows := map[string]ui.ScoreRow{}
	for _, row := range stored.Rows {
		rows[row.Team] = row
	}

	onSheet := map[string]bool{}

	var added, removed, caps, notes []string

	same := true

	for i, row := range sheet.Rows {
		if row.Remove {
			continue
		}

		id := row.Team
		if id == "" || id == "new" {
			id = ids[quiz.Key(row.Name)]
		}

		// It is not that team's row yet: a result stored for the team is still
		// lost if the name is changed, so it stays in the list of those.
		if row.Team == "new" && id != "" {
			same = false
			sheet.Rows[i].Problems = append(sheet.Rows[i].Problems, "Not a new team: the name is "+teams[id]+"'s now. Pick that team or change the name.")

			continue
		}

		old, ok := rows[id]
		if !ok {
			added = append(added, label(row, id))

			continue
		}

		if onSheet[id] {
			same = false
			sheet.Rows[i].Problems = append(sheet.Rows[i].Problems, teams[id]+" is on the sheet twice.")

			continue
		}

		onSheet[id] = true

		// The name may have matched another team when it was typed.
		if row.Team == "" && strings.TrimSpace(row.Name) != teams[id] {
			sheet.Rows[i].Problems = append(sheet.Rows[i].Problems, "Matches "+teams[id]+" now.")
		}

		if diff := rowDiff(old, row); len(diff) > 0 {
			same = false
			sheet.Rows[i].Problems = append(sheet.Rows[i].Problems, "Stored now: "+strings.Join(diff, ", ")+".")
		}
	}

	for _, row := range stored.Rows {
		if !onSheet[row.Team] {
			was := strings.Join(rowDiff(row, ui.ScoreRow{Name: row.Name}), ", ")
			removed = append(removed, label(row, row.Team)+" ("+was+")")
		}
	}

	// An empty maximum is saved as 10.
	most := func(caps []string, k int) string { return cmp.Or(cell(caps, k), "10") }

	for k := range max(len(stored.Caps), len(sheet.Caps)) {
		if was := most(stored.Caps, k); was != most(sheet.Caps, k) {
			caps = append(caps, fmt.Sprintf("round %d: %s", k+1, was))
		}
	}

	if len(removed) > 0 {
		notes = append(notes, "Stored but not on your sheet, so saving removes them unless you add them: "+strings.Join(removed, "; ")+".")
	}

	if len(added) > 0 {
		notes = append(notes, "On your sheet but not stored: "+strings.Join(added, ", ")+".")
	}

	if saves := usedRounds(sheet.Caps, sheet.Rows); saves != stored.MinRounds {
		notes = append(notes, fmt.Sprintf("Stored rounds now: %d; saving makes it %d.", stored.MinRounds, saves))
	}

	if len(caps) > 0 {
		notes = append(notes, "Stored maximum now: "+strings.Join(caps, ", ")+".")
	}

	if same && len(notes) == 0 {
		notes = append(notes, "Your sheet is the same as what is stored.")
	}

	return notes
}

// rowDiff is old's cells where row has something else.
func rowDiff(old, row ui.ScoreRow) []string {
	var out []string

	add := func(what, was, is string) {
		if was != is {
			out = append(out, what+": "+cmp.Or(was, "empty"))
		}
	}

	add("name", strconv.Quote(old.Name), strconv.Quote(row.Name))
	add("players", strings.TrimSpace(old.Players), strings.TrimSpace(row.Players))

	for k := range max(len(old.Rounds), len(row.Rounds)) {
		add("round "+strconv.Itoa(k+1), cell(old.Rounds, k), cell(row.Rounds, k))
	}

	add("total", cell([]string{old.Total}, 0), cell([]string{row.Total}, 0))

	return out
}

// cell is a score field in one spelling, so "7,50" equals "7.5"; "" past the
// end.
func cell(cells []string, k int) string {
	if k >= len(cells) {
		return ""
	}

	if p, ok := quiz.ParsePoints(cells[k]); ok {
		return strconv.FormatFloat(p, 'f', -1, 64)
	}

	return strings.TrimSpace(cells[k])
}

func problemText(p quiz.Problem) string {
	switch p.Code {
	case "no_teams":
		return "Enter at least one team."
	case "too_many_teams":
		return fmt.Sprintf("A night has at most %d teams.", quiz.MaxTeams)
	case "bad_config":
		return fmt.Sprintf("A round maximum is more than 0 and at most %d, with at most one decimal.", quiz.MaxPoints)
	case "empty_name":
		return "The name is empty. To take the row off the sheet, tick Remove."
	case "bad_name":
		return fmt.Sprintf("The name is longer than %d characters or has characters that cannot be shown.", quiz.MaxName)
	case "unknown_team":
		return "The picked team does not exist."
	case "unmatched_name":
		return "No team has this name. Pick the team, or New team."
	case "duplicate_team":
		return "This team is on the sheet twice, or another team has this name."
	case "bad_players":
		return fmt.Sprintf("Players must be a whole number from 1 to %d.", quiz.MaxPlayers)
	case "total_with_scores":
		return "Give round scores or a total, not both."
	case "no_scores":
		return "There is no score."
	case "bad_score":
		if p.Round > 0 {
			return fmt.Sprintf("Round %d: a score is 0 to %d, with at most one decimal.", p.Round, quiz.MaxPoints)
		}

		return fmt.Sprintf("A score is 0 to %d per round, with at most one decimal.", quiz.MaxPoints)
	}

	return p.Code
}

// readSheet reads the editor's maximums and rows as typed. It must have
// exactly the fields of a page of its size, each once: one lost on the way is
// not one that was cleared, and one too many would be dropped, unseen.
func readSheet(f url.Values) ([]string, []ui.ScoreRow, error) {
	n, err := formCount(f, "rows", maxRows)
	rounds, rerr := formCount(f, "rounds", maxRounds)
	filled, ferr := formCount(f, "filled", n)
	err = errors.Join(err, rerr, ferr)

	// One button: a Show that lost its field must not save.
	if f.Has("show") == f.Has("save") || f.Get("show")+f.Get("save") != "1" {
		err = errors.Join(err, errForm)
	}

	known := map[string]bool{"form": true, "version": true, "rows": true, "rounds": true, "filled": true, "show": true, "save": true, "show-rows": true, "show-rounds": true}

	get := func(name string) string {
		known[name] = true

		if !f.Has(name) {
			err = errors.Join(err, errForm)
		}

		return f.Get(name)
	}

	caps, rows := make([]string, rounds), make([]ui.ScoreRow, n)
	for k := range caps {
		caps[k] = get("cap-" + strconv.Itoa(k+1))
	}

	for i := range rows {
		n := strconv.Itoa(i)
		row := ui.ScoreRow{
			Name: get("name" + n), Team: get("team" + n), Players: get("players" + n),
			Spare: i >= filled, Remove: f.Has("remove" + n), Rounds: make([]string, rounds),
		}

		if row.Remove && (get("remove"+n) != "1" || row.Spare) {
			err = errors.Join(err, errForm)
		}

		// A computed total is not sent.
		if f.Has("sum" + n) {
			known["sum"+n] = true
		} else {
			row.Total = get("total" + n)
		}

		for k := range row.Rounds {
			row.Rounds[k] = get("r" + n + "-" + strconv.Itoa(k+1))
		}

		rows[i] = row
	}

	for name, values := range f {
		if !known[name] || len(values) != 1 {
			err = errors.Join(err, errForm)
		}
	}

	return caps, rows, err
}

// blankRow is a spare row nothing was typed in. A row that had a team is
// never blank: only Remove takes it off.
func blankRow(r ui.ScoreRow) bool {
	return r.Spare && strings.TrimSpace(r.Name+r.Team+r.Players+r.Total+strings.Join(r.Rounds, "")) == ""
}

// usedRounds is the last round with a maximum or a score that will be
// saved, so a blank column never becomes a round.
func usedRounds(caps []string, rows []ui.ScoreRow) int {
	last := 0

	used := func(cells []string) {
		for k, v := range cells {
			if strings.TrimSpace(v) != "" {
				last = max(last, k+1)
			}
		}
	}

	used(caps)

	for _, row := range rows {
		if !row.Remove {
			used(row.Rounds)
		}
	}

	return last
}

// sheetPoints reads a score field; empty is nil.
func sheetPoints(s, where string) (p *float64, err error) {
	if s = strings.TrimSpace(s); s == "" {
		return p, err
	}

	v, ok := quiz.ParsePoints(s)
	if !ok {
		err = inputError(fmt.Sprintf("%s: %q is not a score. Write a number with at most one decimal.", where, s))
	}

	return &v, err
}

// parseScores reads the editor into an upload, without its blank and removed
// rows. Names go as typed, for Plan to check as it does an upload's, so an
// unchanged one is saved unchanged.
func parseScores(version string, caps []string, rows []ui.ScoreRow) (quiz.Upload, error) {
	u := quiz.Upload{Version: version}

	rounds := usedRounds(caps, rows)
	if rounds > 0 {
		c := quiz.Config{Rounds: rounds, RoundMaxPoints: map[string]quiz.Number{}}

		for k, s := range caps[:rounds] {
			p, err := sheetPoints(s, fmt.Sprintf("Round %d maximum", k+1))
			if err != nil {
				return u, err
			}

			if p == nil {
				continue
			}

			if *p == 0 {
				return u, inputError(fmt.Sprintf("Round %d: the maximum must be more than 0.", k+1))
			}

			c.RoundMaxPoints[strconv.Itoa(k+1)] = quiz.Number(*p)
		}

		u.Config = &c
	}

	// Rows are counted as the redrawn sheet will, without the blank ones.
	for i, row := range slices.DeleteFunc(slices.Clone(rows), blankRow) {
		if row.Remove {
			continue
		}

		name := cmp.Or(strings.TrimSpace(row.Name), "Row "+strconv.Itoa(i+1))
		t := quiz.UploadTeam{Name: row.Name, Players: quiz.Players(strings.TrimSpace(row.Players)), Scores: quiz.Scores{}}

		for k, s := range row.Rounds[:rounds] {
			p, err := sheetPoints(s, fmt.Sprintf("%s, round %d", name, k+1))
			if err != nil {
				return u, err
			}

			if p != nil {
				t.Scores[strconv.Itoa(k+1)] = *p
			}
		}

		total, err := sheetPoints(row.Total, name+", total")
		if err != nil {
			return u, err
		}

		t.Total = (*quiz.Number)(total)

		switch row.Team {
		case "":
		case "new":
			t.Match = &quiz.Match{New: true}
		default:
			id, err := strconv.ParseInt(row.Team, 10, 64)
			if err != nil {
				return u, inputError("Pick a team for " + name + ".")
			}

			t.Match = &quiz.Match{TeamID: id}
		}

		u.Teams = append(u.Teams, t)
	}

	return u, nil
}

var errForm = inputError("The form could not be read; reload the page.")

// formCount reads a count the page wrote, bounded so a forged form cannot
// make the server loop.
func formCount(f url.Values, name string, most int) (int, error) {
	n, err := strconv.Atoi(f.Get(name))
	if err != nil || n < 0 || n > most {
		return 0, errForm
	}

	return n, nil
}

// --- teams ---

func (a *Admin) teams(w http.ResponseWriter, r *http.Request) {
	a.teamsPage(w, r, http.StatusOK, flash(r), "")
}

func (a *Admin) teamsPage(w http.ResponseWriter, r *http.Request, status int, flash, problem string) {
	list, version, err := a.listTeams(r.Context())
	if err != nil {
		a.fail(w, r, err)

		return
	}

	teams := make([]ui.AdminTeam, 0, len(list))
	for _, t := range list {
		teams = append(teams, ui.AdminTeam{ID: t.ID, Name: t.Name, Aliases: t.Aliases, Nights: t.Nights, LastPlayed: t.LastPlayed})
	}

	a.render(w, status, ui.AdminTeamsPage(a.site, teams, version, flash, problem))
}

var errNoTeam = inputError("There is no such team.")

// writeTeam runs fn on an existing team in one transaction, then answers:
// back to the list, or the list again with the problem.
func (a *Admin) writeTeam(w http.ResponseWriter, r *http.Request, fn func(ctx context.Context, q *dbsqlc.Queries, team dbsqlc.Team) error) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		http.NotFound(w, r)

		return
	}

	ctx := r.Context()

	err = a.db.InTx(ctx, func(q *dbsqlc.Queries) error {
		if err := current(ctx, q, r); err != nil {
			return err
		}

		team, err := q.GetTeam(ctx, id)
		if errors.Is(err, sql.ErrNoRows) {
			return errNoTeam
		}

		if err != nil {
			return err
		}

		if err := fn(ctx, q, team); err != nil {
			return err
		}

		// A dry run approved before may now match its names differently.
		_, err = q.BumpVersion(ctx)

		return err
	})

	var bad inputError
	if errors.As(err, &bad) {
		a.teamsPage(w, r, http.StatusUnprocessableEntity, "", string(bad))

		return
	}

	if err != nil {
		a.fail(w, r, err)

		return
	}

	a.audit(r, r.PostForm.Get("form"))
	a.changed()
	htmx.Redirect(w, r, "/admin/teams?saved=1")
}

// claimable refuses a key that already names or matches another team: two
// teams answering to one spelling would make matching a guess.
func claimable(ctx context.Context, q *dbsqlc.Queries, id int64, key string) error {
	t, err := q.GetTeamByKey(ctx, key)
	if err == nil && t.ID != id {
		return inputError("Another team is called " + t.Name + ".")
	}

	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return err
	}

	al, err := q.GetAlias(ctx, key)
	if err == nil && al.TeamID != id {
		return inputError("Another team already answers to " + key + ".")
	}

	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return err
	}

	return nil
}

// teamName is a required name an upload could send too.
func teamName(r *http.Request, name, label string) (string, error) {
	v, err := text(r, name, label, true)
	if err == nil && !quiz.NameOK(v) {
		err = inputError(label + " has characters that cannot be shown.")
	}

	return quiz.Spaced(v), err
}

func (a *Admin) renameTeam(w http.ResponseWriter, r *http.Request) {
	a.writeTeam(w, r, func(ctx context.Context, q *dbsqlc.Queries, team dbsqlc.Team) error {
		name, err := teamName(r, "name", "Name")
		if err != nil {
			return err
		}

		key := quiz.Key(name)
		if err := claimable(ctx, q, team.ID, key); err != nil {
			return err
		}

		// The new name may have been an alias; it needs none now.
		if _, err := q.DeleteAlias(ctx, dbsqlc.DeleteAliasParams{Spelling: key, TeamID: team.ID}); err != nil {
			return err
		}

		if err := q.RenameTeam(ctx, dbsqlc.RenameTeamParams{Name: name, NameKey: key, ID: team.ID}); err != nil {
			return err
		}

		if key == team.NameKey {
			return nil
		}

		// Sheets with the old name keep matching.
		return q.InsertAlias(ctx, dbsqlc.InsertAliasParams{Spelling: team.NameKey, TeamID: team.ID})
	})
}

func (a *Admin) addAlias(w http.ResponseWriter, r *http.Request) {
	a.writeTeam(w, r, func(ctx context.Context, q *dbsqlc.Queries, team dbsqlc.Team) error {
		s, err := teamName(r, "spelling", "Spelling")
		if err != nil {
			return err
		}

		key := quiz.Key(s)
		if key == team.NameKey {
			return inputError(team.Name + " already matches " + s + " by its name.")
		}

		if err := claimable(ctx, q, team.ID, key); err != nil {
			return err
		}

		return q.InsertAlias(ctx, dbsqlc.InsertAliasParams{Spelling: key, TeamID: team.ID})
	})
}

func (a *Admin) removeAlias(w http.ResponseWriter, r *http.Request) {
	a.writeTeam(w, r, func(ctx context.Context, q *dbsqlc.Queries, team dbsqlc.Team) error {
		// The stored spelling, as the page wrote it.
		n, err := q.DeleteAlias(ctx, dbsqlc.DeleteAliasParams{Spelling: r.PostForm.Get("spelling"), TeamID: team.ID})
		if err == nil && n == 0 {
			return inputError(team.Name + " has no such spelling.")
		}

		return err
	})
}

// deleteTeam removes a team without results, such as one a replaced upload
// made by mistake: merging it would keep its name as a spelling.
func (a *Admin) deleteTeam(w http.ResponseWriter, r *http.Request) {
	a.writeTeam(w, r, func(ctx context.Context, q *dbsqlc.Queries, team dbsqlc.Team) error {
		n, err := q.CountTeamResults(ctx, team.ID)
		if err != nil {
			return err
		}

		if n > 0 {
			return inputError(team.Name + " has played, so it cannot be deleted.")
		}

		return q.DeleteTeam(ctx, team.ID)
	})
}

// mergeTeam folds the team from into this one: its results, aliases and
// tie-break wins move over and its name becomes an alias.
func (a *Admin) mergeTeam(w http.ResponseWriter, r *http.Request) {
	a.writeTeam(w, r, func(ctx context.Context, q *dbsqlc.Queries, into dbsqlc.Team) error {
		// By name: a mistyped number would be some other team.
		name, err := text(r, "from", "The team to merge into "+into.Name, true)
		if err != nil {
			return err
		}

		from, err := q.GetTeamByKey(ctx, quiz.Key(name))
		if errors.Is(err, sql.ErrNoRows) {
			return inputError("No team is called " + name + ".")
		}

		if err != nil {
			return err
		}

		if from.ID == into.ID {
			return inputError("A team cannot be merged into itself.")
		}

		if r.PostForm.Get("confirm") != "1" {
			return inputError("Tick the box to merge " + from.Name + " into " + into.Name + ".")
		}

		shared, err := q.SharedNights(ctx, dbsqlc.SharedNightsParams{One: into.ID, Other: from.ID})
		if err != nil {
			return err
		}

		if len(shared) > 0 {
			return inputError(from.Name + " and " + into.Name + " both played on " + strings.Join(shared, ", ") +
				". Fix the scores of those nights first.")
		}

		ids := func(id int64) sql.NullInt64 { return sql.NullInt64{Int64: id, Valid: true} }
		steps := []func() error{
			func() error { return q.MoveResults(ctx, dbsqlc.MoveResultsParams{Into: into.ID, From: from.ID}) },
			func() error { return q.MoveAliases(ctx, dbsqlc.MoveAliasesParams{Into: into.ID, From: from.ID}) },
			func() error {
				return q.MoveTiebreak(ctx, dbsqlc.MoveTiebreakParams{Into: ids(into.ID), From: ids(from.ID)})
			},
			func() error { return q.DeleteTeam(ctx, from.ID) },
			func() error {
				return q.InsertAlias(ctx, dbsqlc.InsertAliasParams{Spelling: from.NameKey, TeamID: into.ID})
			},
		}
		for _, step := range steps {
			if err := step(); err != nil {
				return err
			}
		}

		return nil
	})
}
