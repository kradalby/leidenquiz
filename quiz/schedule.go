// Package quiz holds the rules of the quiz night: when it is, who won and how
// the season adds up. It knows nothing about storage or HTML.
package quiz

import (
	"fmt"
	"time"
	_ "time/tzdata" // the binary must not depend on the host's zoneinfo
)

// Amsterdam is where the quiz is played; dates and seasons are its days.
var Amsterdam = mustLoad("Europe/Amsterdam")

func mustLoad(name string) *time.Location {
	loc, err := time.LoadLocation(name)
	if err != nil {
		panic(fmt.Sprintf("quiz: %s: %v", name, err))
	}

	return loc
}

// MaxEligiblePlayers is the largest team that can win the prize.
const MaxEligiblePlayers = 6

// Defaults is the weekly schedule every night inherits.
type Defaults struct {
	Weekday time.Weekday
	Start   string // "20:00"
	Room    string
}

// Override is a stored night; a nil field inherits the default.
type Override struct {
	Start, Room, Note *string
	Cancelled         bool
}

// Occurrence is one scheduled night with every field resolved.
type Occurrence struct {
	Date      string // time.DateOnly
	Start     string
	Room      string
	Note      string
	Cancelled bool
}

// Today is the current date in Amsterdam.
func Today(now time.Time) string { return now.In(Amsterdam).Format(time.DateOnly) }

// Occurrences returns the next n scheduled nights from the date from
// (inclusive), cancelled ones included, with overrides applied.
//
// shortcut: only dates on the default weekday exist; a one-off move to
// another day needs a schedule model, add it when the group asks.
func Occurrences(d Defaults, overrides map[string]Override, from string, n int) ([]Occurrence, error) {
	day, err := time.Parse(time.DateOnly, from)
	if err != nil {
		return nil, fmt.Errorf("from date: %w", err)
	}

	day = day.AddDate(0, 0, (int(d.Weekday)-int(day.Weekday())+7)%7)

	out := make([]Occurrence, 0, n)
	for range n {
		out = append(out, Resolve(d, day.Format(time.DateOnly), overrides))
		day = day.AddDate(0, 0, 7)
	}

	return out, nil
}

// Resolve applies a date's override, if any, to the defaults.
func Resolve(d Defaults, date string, overrides map[string]Override) Occurrence {
	o := Occurrence{Date: date, Start: d.Start, Room: d.Room}

	ov, ok := overrides[date]
	if !ok {
		return o
	}

	if ov.Start != nil {
		o.Start = *ov.Start
	}

	if ov.Room != nil {
		o.Room = *ov.Room
	}

	if ov.Note != nil {
		o.Note = *ov.Note
	}

	o.Cancelled = ov.Cancelled

	return o
}

// Next is the first night on or after today that is not cancelled, among
// the next n.
func Next(d Defaults, overrides map[string]Override, today string, n int) (Occurrence, bool, error) {
	occ, err := Occurrences(d, overrides, today, n)
	if err != nil {
		return Occurrence{}, false, err
	}

	for _, o := range occ {
		if !o.Cancelled {
			return o, true, nil
		}
	}

	return Occurrence{}, false, nil
}

// Season is the calendar year of a date.
func Season(date string) int {
	t, err := time.Parse(time.DateOnly, date)
	if err != nil {
		return 0
	}

	return t.Year()
}
