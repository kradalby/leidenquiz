package server

import (
	"encoding/json"
	"errors"
	"net/http"
	"strconv"
	"time"

	"github.com/kradalby/leidenquiz/db/dbsqlc"
	"github.com/kradalby/leidenquiz/ui"
)

func (s *Server) roundJSON(w http.ResponseWriter, r *http.Request) {
	t, err := time.Parse(time.DateOnly, r.PathValue("date"))
	if err != nil {
		http.NotFound(w, r)
		return
	}
	var night ui.Round
	ctx := r.Context()
	err = s.db.Read(ctx, func(q *dbsqlc.Queries) error {
		night, err = roundData(ctx, q, t.Format(time.DateOnly))
		return err
	})
	if errors.Is(err, errNotFound) {
		http.NotFound(w, r)
		return
	}
	if err != nil {
		s.log.ErrorContext(ctx, "public night JSON", "error", err)
		http.Error(w, "Could not read quiz results.", http.StatusInternalServerError)
		return
	}
	type result struct {
		Name      string             `json:"name"`
		Place     int                `json:"place"`
		Total     float64            `json:"total"`
		Scores    map[string]float64 `json:"scores,omitempty"`
		Winner    bool               `json:"winner"`
		LargeTeam bool               `json:"large_team"`
	}
	caps := make(map[string]float64)
	for i, limit := range night.Caps {
		if limit != nil {
			caps[strconv.Itoa(i+1)] = float64(*limit) / 10
		}
	}
	teams := make([]result, 0, len(night.Results))
	for _, row := range night.Results {
		entry := result{Name: row.Name, Place: row.Place, Total: float64(row.Tenths) / 10, Winner: row.Winner, LargeTeam: row.Big}
		if len(row.Scores) > 0 {
			entry.Scores = make(map[string]float64)
			for i, points := range row.Scores {
				if points != nil {
					entry.Scores[strconv.Itoa(i+1)] = float64(*points) / 10
				}
			}
		}
		teams = append(teams, entry)
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(struct {
		Date  string             `json:"date"`
		Teams []result           `json:"teams"`
		Caps  map[string]float64 `json:"round_max_points,omitempty"`
		Music *ui.MusicRound     `json:"music,omitempty"`
	}{night.Date, teams, caps, night.Music})
}
