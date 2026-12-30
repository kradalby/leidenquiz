package ui

import (
	"fmt"
	"math"
	"strconv"
	"time"
)

// Points writes tenths as points: 715 is "71.5", 28415 is "2,841.5", 700 is "70".
func Points(tenths int64) string {
	whole := strconv.FormatInt(tenths/10, 10)
	for i := len(whole) - 3; i > 0; i -= 3 {
		whole = whole[:i] + "," + whole[i:]
	}

	if d := tenths % 10; d != 0 {
		return whole + "." + strconv.FormatInt(d, 10)
	}

	return whole
}

// Avg writes an average of tenths as points with one decimal, halves rounded
// up: FormatFloat rounds them to even.
func Avg(tenths float64) string { return strconv.FormatFloat(math.Round(tenths)/10, 'f', 1, 64) }

// Fee writes cents as euros: 350 is "€3.50".
func Fee(cents int64) string { return "€" + price(cents) }

func price(cents int64) string { return fmt.Sprintf("%d.%02d", cents/100, cents%100) }

func itoa(n int) string { return strconv.Itoa(n) }

func parse(date string) (time.Time, bool) {
	t, err := time.Parse(time.DateOnly, date)

	return t, err == nil
}

// LongDate is "Tuesday 1 December".
func LongDate(date string) string {
	t, ok := parse(date)
	if !ok {
		return date
	}

	return t.Format("Monday 2 January")
}

// FullDate is "Tuesday 1 December 2026".
func FullDate(date string) string {
	t, ok := parse(date)
	if !ok {
		return date
	}

	return t.Format("Monday 2 January 2006")
}

// DayMonth is "Tue 24 Nov 2026".
func DayMonth(date string) string {
	t, ok := parse(date)
	if !ok {
		return date
	}

	return t.Format("Mon 2 Jan 2006")
}

// ShortDate is "Tue 24 Nov".
func ShortDate(date string) string {
	t, ok := parse(date)
	if !ok {
		return date
	}

	return t.Format("Mon 2 Jan")
}
