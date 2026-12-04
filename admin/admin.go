// Package admin is the tailnet-only admin: settings and nights. GET never
// writes; every write is a POST, is logged with who made it, and ends with
// Changed, so the public cache drops what it showed.
package admin

import (
	"context"
	"crypto/rand"
	"database/sql"
	"errors"
	"fmt"
	"log/slog"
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
	m.HandleFunc("GET /admin/api", a.apiGuide)
	m.HandleFunc("POST /admin/api/prompt", a.posted("upload-prompt", a.saveUploadPrompt))
	m.HandleFunc("GET /admin/teams", a.teams)
	m.HandleFunc("POST /admin/teams", a.changeTeam)
	m.HandleFunc("GET /admin/settings", a.settings)
	m.HandleFunc("POST /admin/settings", a.posted("settings", a.saveSettings))
	m.HandleFunc("GET /admin/nights", a.lookup)
	m.HandleFunc("GET /admin/nights/{date}", a.night)
	m.HandleFunc("GET /admin/nights/{date}/scores", a.scores)
	m.HandleFunc("GET /admin/nights/{date}/import", a.importPage)
	m.HandleFunc("POST /admin/nights/{date}/import", a.postImport)
	m.HandleFunc("POST /admin/nights/{date}/scores", a.posted("scores", a.postScores))
	m.HandleFunc("POST /admin/nights/{date}/schedule", a.posted("schedule", a.saveSchedule))
	m.HandleFunc("POST /admin/nights/{date}/info", a.posted("info", a.saveInfo))
	m.HandleFunc("POST /admin/nights/{date}/played", a.posted("played", a.savePlayed))
	m.HandleFunc("POST /admin/nights/{date}/publish", a.posted("publish", a.publish))
	m.HandleFunc("POST /admin/nights/{date}/tiebreak", a.posted("tiebreak", a.saveTiebreak))
	m.HandleFunc("POST /admin/nights/{date}/delete-results", a.posted("delete-results", a.deleteResults))
	m.HandleFunc("POST /admin/nights/{date}/delete", a.posted("delete", a.deleteNight))

	return m
}

// maxForm bounds a form body; including whole-night score entry.
const maxForm = 64 << 10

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

func settingsView(st dbsqlc.Setting) ui.AdminSettings {
	return ui.AdminSettings{
		Weekday: int(st.Weekday), Start: st.StartTime, Fee: fmt.Sprintf("%d.%02d", st.FeeCents/100, st.FeeCents%100),
		Arrive: st.ArriveNote, VenueName: st.VenueName, Address: st.VenueAddress, MapURL: st.MapUrl,
		BookingURL: st.BookingUrl, DefaultRoom: st.DefaultRoom,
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
	p, err := parseSettings(r)

	var bad inputError
	if errors.As(err, &bad) {
		f := r.PostForm
		v := ui.AdminSettings{
			Start: f.Get("start"), Fee: f.Get("fee"), Arrive: f.Get("arrive"), VenueName: f.Get("venue"),
			Address: f.Get("address"), MapURL: f.Get("map"), BookingURL: f.Get("booking"), DefaultRoom: f.Get("room"),
		}
		v.Weekday, _ = strconv.Atoi(f.Get("weekday"))
		a.render(w, http.StatusUnprocessableEntity, ui.AdminSettingsPage(a.site, v, "", string(bad)))

		return
	}

	if err != nil {
		a.fail(w, r, err)

		return
	}

	if err := a.db.UpdateSettings(r.Context(), p); err != nil {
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
	}
	for _, step := range steps {
		if err := step(); err != nil {
			return p, err
		}
	}

	return p, nil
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

func (a *Admin) nightView(ctx context.Context, date string) (ui.AdminNight, error) {
	var v ui.AdminNight

	err := a.db.Read(ctx, func(q *dbsqlc.Queries) error {
		st, err := q.GetSettings(ctx)
		if err != nil {
			return err
		}

		today := quiz.Today(a.now())
		v = ui.AdminNight{Date: date, Today: date == today, Future: date > today, Defaults: st.StartTime + ", " + st.DefaultRoom}

		n, err := q.GetNight(ctx, date)
		if errors.Is(err, sql.ErrNoRows) {
			return nil
		}

		if err != nil {
			return err
		}

		v.Stored = true
		v.Start, v.Room, v.Note, v.Cancelled, v.Released = n.StartTime.String, n.Room.String, n.Note.String, n.Cancelled != 0, n.Released != 0
		v.Quizmaster, v.Theme, v.Playlist = n.Quizmaster.String, n.MusicTheme.String, n.PlaylistUrl.String
		v.PlayedVenue, v.PlayedRoom, v.PlayedTime = n.PlayedVenue.String, n.PlayedRoom.String, n.PlayedTime.String
		v.Tiebreak = n.TiebreakTeamID.Int64

		results, err := q.ListNightResults(ctx, date)
		if err != nil {
			return err
		}

		v.Teams = len(results)

		nr := make([]quiz.Result, 0, len(results))
		for _, r := range results {
			nr = append(nr, quiz.Result{TeamID: r.TeamID, Team: r.TeamName, Tenths: r.ScoreTenths, Big: r.BigTeam != 0})
		}

		if leaders := quiz.Leaders(nr); len(leaders) > 1 {
			for _, r := range nr {
				if slices.Contains(leaders, r.TeamID) {
					v.Tied = append(v.Tied, ui.TeamChoice{ID: r.TeamID, Name: r.Team})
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

	return v, err
}

func (a *Admin) night(w http.ResponseWriter, r *http.Request) {
	date, ok := a.date(w, r)
	if !ok {
		return
	}

	v, err := a.nightView(r.Context(), date)
	if err != nil {
		a.fail(w, r, err)

		return
	}

	a.render(w, http.StatusOK, ui.AdminNightPage(a.site, v, flash(r), ""))
}

// typed puts what was submitted back into the form, so a refused save does
// not throw away the rest of what was typed.
func typed(v *ui.AdminNight, r *http.Request) {
	f := r.PostForm

	switch f.Get("form") {
	case "schedule":
		v.Start, v.Room, v.Note, v.Cancelled = f.Get("start"), f.Get("room"), f.Get("note"), f.Get("cancelled") == "1"
	case "info":
		for name, current := range map[string]*string{"quizmaster": &v.Quizmaster, "theme": &v.Theme, "playlist": &v.Playlist} {
			if f.Has(name) {
				*current = f.Get(name)
			}
		}
		if hasTrackFields(f) {
			for i := range v.Tracks {
				pos := strconv.Itoa(i + 1)
				v.Tracks[i] = ui.Track{Title: f.Get("title" + pos), Artist: f.Get("artist" + pos)}
			}
		}
	case "played":
		v.PlayedVenue, v.PlayedRoom, v.PlayedTime = f.Get("venue"), f.Get("room"), f.Get("time")
	}
}

// write runs fn on a night (created if new) in one transaction, then
// answers: back to the page, or the page again with the problem.
func (a *Admin) write(w http.ResponseWriter, r *http.Request, fn func(ctx context.Context, q *dbsqlc.Queries, date string) error) {
	a.writeNight(w, r, true, fn)
}

// change is write for actions on a night that must already exist.
func (a *Admin) change(w http.ResponseWriter, r *http.Request, fn func(ctx context.Context, q *dbsqlc.Queries, date string) error) {
	a.writeNight(w, r, false, fn)
}

var errNoNight = inputError("There is no such night yet.")

func (a *Admin) writeNight(w http.ResponseWriter, r *http.Request, create bool, fn func(ctx context.Context, q *dbsqlc.Queries, date string) error) {
	date, ok := a.date(w, r)
	if !ok {
		return
	}

	ctx := r.Context()

	err := a.db.InTx(ctx, func(q *dbsqlc.Queries) error {
		if create {
			if err := q.EnsureNight(ctx, dbsqlc.EnsureNightParams{Date: date, Version: rand.Text()}); err != nil {
				return err
			}
		} else if _, err := q.GetNight(ctx, date); errors.Is(err, sql.ErrNoRows) {
			return errNoNight
		} else if err != nil {
			return err
		}

		return fn(ctx, q, date)
	})

	var bad inputError
	if errors.As(err, &bad) {
		v, verr := a.nightView(ctx, date)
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
	htmx.Redirect(w, r, "/admin/nights/"+date+"?saved=1")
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
		n, err := q.GetNight(ctx, date)
		if err != nil {
			return err
		}
		p := dbsqlc.SetNightInfoParams{
			Date: date, Quizmaster: n.Quizmaster, MusicTheme: n.MusicTheme, PlaylistUrl: n.PlaylistUrl,
		}
		f := r.PostForm
		for _, field := range []struct {
			name, label string
			current     *sql.NullString
		}{{"quizmaster", "Quizmaster", &p.Quizmaster}, {"theme", "Music theme", &p.MusicTheme}} {
			if f.Has(field.name) {
				value, err := text(r, field.name, field.label, false)
				if err != nil {
					return err
				}
				*field.current = optional(value)
			}
		}
		if f.Has("playlist") {
			value, err := link(r, "playlist", "Playlist link")
			if err != nil {
				return err
			}
			p.PlaylistUrl = optional(value)
		}
		if err := q.SetNightInfo(ctx, p); err != nil {
			return err
		}

		if err := saveTracks(ctx, q, r, date); err != nil {
			return err
		}
		return q.BumpNightVersion(ctx, dbsqlc.BumpNightVersionParams{Date: date, Version: rand.Text()})
	})
}

func hasTrackFields(f url.Values) bool {
	for i := 1; i <= 10; i++ {
		pos := strconv.Itoa(i)
		if f.Has("title"+pos) || f.Has("artist"+pos) {
			return true
		}
	}

	return false
}

func saveTracks(ctx context.Context, q *dbsqlc.Queries, r *http.Request, date string) error {
	if !hasTrackFields(r.PostForm) {
		return nil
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
		id, err := strconv.ParseInt(r.PostForm.Get("team"), 10, 64)
		if err != nil {
			return inputError("Pick the winner.")
		}

		tied, err := leaders(ctx, q, date)
		if err != nil {
			return err
		}

		if len(tied) < 2 || !slices.Contains(tied, id) {
			return inputError("Pick one of the teams tied for first.")
		}

		if err := q.SetTiebreak(ctx, dbsqlc.SetTiebreakParams{Date: date, TiebreakTeamID: sql.NullInt64{Int64: id, Valid: true}}); err != nil {
			return err
		}

		return q.BumpNightVersion(ctx, dbsqlc.BumpNightVersionParams{Date: date, Version: rand.Text()})
	})
}

func leaders(ctx context.Context, q *dbsqlc.Queries, date string) ([]int64, error) {
	rows, err := q.ListNightResults(ctx, date)
	if err != nil {
		return nil, err
	}

	rs := make([]quiz.Result, 0, len(rows))
	for _, r := range rows {
		rs = append(rs, quiz.Result{TeamID: r.TeamID, Tenths: r.ScoreTenths, Big: r.BigTeam != 0})
	}

	return quiz.Leaders(rs), nil
}

func (a *Admin) publish(w http.ResponseWriter, r *http.Request) {
	a.change(w, r, func(ctx context.Context, q *dbsqlc.Queries, date string) error {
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

	tied, err := leaders(ctx, q, date)
	if err != nil {
		return err
	}

	if len(tied) > 1 && !slices.Contains(tied, n.TiebreakTeamID.Int64) {
		return inputError("Teams are tied for first. Pick the winner before you publish.")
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

	o := quiz.Resolve(defaults(st), date, map[string]quiz.Override{date: {Start: nullable(n.StartTime), Room: nullable(n.Room)}})

	fill := func(cur sql.NullString, v string) sql.NullString {
		if cur.Valid {
			return cur
		}

		return optional(v)
	}

	return q.SetPlayed(ctx, dbsqlc.SetPlayedParams{
		Date:        date,
		PlayedVenue: fill(n.PlayedVenue, st.VenueName),
		PlayedRoom:  fill(n.PlayedRoom, o.Room),
		PlayedTime:  fill(n.PlayedTime, o.Start),
	})
}

func confirmed(r *http.Request, box string) error {
	if r.PostForm.Get(box) != "1" {
		return inputError("Tick the box to confirm.")
	}

	return nil
}

func (a *Admin) deleteResults(w http.ResponseWriter, r *http.Request) {
	a.change(w, r, func(ctx context.Context, q *dbsqlc.Queries, date string) error {
		if err := confirmed(r, "confirm"); err != nil {
			return err
		}

		if err := q.DeleteResults(ctx, date); err != nil {
			return err
		}

		if err := q.SetTiebreak(ctx, dbsqlc.SetTiebreakParams{Date: date}); err != nil {
			return err
		}

		return q.BumpNightVersion(ctx, dbsqlc.BumpNightVersionParams{Date: date, Version: rand.Text()})
	})
}

func (a *Admin) deleteNight(w http.ResponseWriter, r *http.Request) {
	date, ok := a.date(w, r)
	if !ok {
		return
	}

	if err := confirmed(r, "confirm-night"); err != nil {
		v, verr := a.nightView(r.Context(), date)
		if verr != nil {
			a.fail(w, r, verr)

			return
		}

		a.render(w, http.StatusUnprocessableEntity, ui.AdminNightPage(a.site, v, "", err.Error()))

		return
	}

	if err := a.db.DeleteNight(r.Context(), date); err != nil {
		a.fail(w, r, err)

		return
	}

	a.audit(r, "delete night")
	a.changed()
	htmx.Redirect(w, r, "/admin/?saved=1")
}
