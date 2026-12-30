# Leiden Pub Quiz

The website of the weekly Leiden Pub Quiz: when and where the next quiz is,
the season leaderboard, the results of each night and the music rounds.
Public pages are rendered in Go with elem-go and cached in memory; the admin
is reachable on the tailnet only.

## Run it

```sh
nix develop
go generate ./static          # stylesheet and fonts into static/dist
go run ./cmd/leidenquiz serve --dev
```

`--dev` serves everything on `localhost:56670`, admin included, without a
tailnet. Open <http://localhost:56670/admin/> to set the venue and nights.

## Layout

| Package          | What                                                                    |
| ---------------- | ----------------------------------------------------------------------- |
| `quiz`           | the rules: schedule, places, winner, standings, score upload checks     |
| `db`             | SQLite: `schema.sql` (squibble), `queries/` (sqlc)                      |
| `ui`             | every page, elem-go                                                     |
| `server`         | public handlers through the `kra/render` cache, robots/sitemap/llms.txt |
| `admin`          | tailnet admin behind `kra/tsauth`: nights, scores, teams, upload API    |
| `static`         | Tailwind input and font build                                           |
| `cmd/leidenquiz` | the `serve` command                                                     |

The venue is data (admin › Settings), so the quiz can move without a code
change.

## Access

Public pages are on the local listener only; a reverse proxy puts them on the
internet. The tailnet node serves `/admin/`, `/static/` and the ops endpoints.

- `/admin/` needs the grant `kradalby.no/cap/leidenquiz` with `{"admin": true}`.
  That covers the score upload API under `/admin/api/` (described at
  `/admin/api`), so the machine an LLM agent uploads from needs the grant
  too.
- `/metrics`, `/debug/` and the rest need `kradalby.no/cap/ops`; see
  `kra/web/README.md`.

## Checks

`nix flake check` builds, tests (race, shuffle), lints, checks formatting,
and regenerates sqlc. htmx comes from `kra/htmxjs`.
