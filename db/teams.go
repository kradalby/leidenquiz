package db

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

	"golang.org/x/text/cases"
	"golang.org/x/text/unicode/norm"

	"github.com/kradalby/leidenquiz/db/dbsqlc"
)

type DirectoryTeam struct {
	ID      int64    `json:"id"`
	Name    string   `json:"name"`
	Aliases []string `json:"aliases"`
}

type TeamChange struct {
	Action string `json:"action"`
	TeamID int64  `json:"team_id"`
	Name   string `json:"name"`
}

var ErrTeamChange = errors.New("invalid team change")

func teamKey(name string) string {
	return cases.Fold().String(norm.NFC.String(strings.TrimSpace(name)))
}

func (d *DB) TeamDirectory(ctx context.Context) ([]DirectoryTeam, error) {
	out := []DirectoryTeam{}
	err := d.Read(ctx, func(q *dbsqlc.Queries) error {
		teams, err := q.ListTeams(ctx)
		if err != nil {
			return err
		}
		aliases, err := q.ListAliases(ctx)
		if err != nil {
			return err
		}
		byTeam := map[int64][]string{}
		for _, alias := range aliases {
			byTeam[alias.TeamID] = append(byTeam[alias.TeamID], alias.Spelling)
		}
		for _, team := range teams {
			names := byTeam[team.ID]
			slices.Sort(names)
			out = append(out, DirectoryTeam{ID: team.ID, Name: team.Name, Aliases: append([]string{}, names...)})
		}
		return nil
	})
	return out, err
}

func (d *DB) ChangeTeam(ctx context.Context, c TeamChange) error {
	return d.InTx(ctx, func(q *dbsqlc.Queries) error {
		state, err := loadScoreState(ctx, q, "")
		if err != nil {
			return err
		}
		name := strings.TrimSpace(c.Name)
		if c.Action != "delete" && (name == "" || !utf8.ValidString(c.Name) || strings.ContainsFunc(c.Name, unicode.IsControl) || utf8.RuneCountInString(name) > 200) {
			return fmt.Errorf("%w: enter a name up to 200 characters", ErrTeamChange)
		}
		key := teamKey(name)
		if c.Action != "create" {
			if _, ok := state.byID[c.TeamID]; !ok {
				return fmt.Errorf("%w: select an existing team", ErrTeamChange)
			}
		}
		canonical, alias := state.keys[key], state.aliases[key]
		switch c.Action {
		case "create":
			if canonical != 0 || alias != 0 {
				return fmt.Errorf("%w: name already belongs to a team", ErrTeamChange)
			}
			_, err = q.CreateTeam(ctx, dbsqlc.CreateTeamParams{Name: name, NameKey: key})
			return err
		case "rename":
			if canonical != 0 && canonical != c.TeamID || alias != 0 && alias != c.TeamID {
				return fmt.Errorf("%w: name already belongs to a different team", ErrTeamChange)
			}
			if alias == c.TeamID {
				if _, err := q.DeleteAlias(ctx, dbsqlc.DeleteAliasParams{TeamID: c.TeamID, Spelling: key}); err != nil {
					return err
				}
			}
			team := state.byID[c.TeamID]
			if _, err := q.RenameTeam(ctx, dbsqlc.RenameTeamParams{ID: c.TeamID, Name: name, NameKey: key}); err != nil {
				return err
			}
			if team.NameKey != key {
				return q.CreateAlias(ctx, dbsqlc.CreateAliasParams{TeamID: c.TeamID, Spelling: team.NameKey})
			}
			return nil
		case "add_alias":
			if canonical != 0 || alias != 0 {
				return fmt.Errorf("%w: spelling already belongs to a team", ErrTeamChange)
			}
			return q.CreateAlias(ctx, dbsqlc.CreateAliasParams{TeamID: c.TeamID, Spelling: key})
		case "remove_alias":
			n, err := q.DeleteAlias(ctx, dbsqlc.DeleteAliasParams{TeamID: c.TeamID, Spelling: key})
			return teamChanged(n, err, "alias was not found")
		case "delete":
			n, err := q.DeleteTeam(ctx, c.TeamID)
			return teamChanged(n, err, "team has recorded results")
		default:
			return fmt.Errorf("%w: unknown action", ErrTeamChange)
		}
	})
}

func teamChanged(rows int64, err error, message string) error {
	if err == nil && rows == 0 {
		return fmt.Errorf("%w: %s", ErrTeamChange, message)
	}
	return err
}
