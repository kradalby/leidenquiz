# Quiz score upload API

Upload one quiz night's scores, per team and per round. Everything is JSON
under `{admin}/admin/api/` and only reachable on the tailnet.

## Flow

1. Read this page: `curl -s {admin}/admin/api`.
2. Fetch the known teams: `curl -s {admin}/admin/api/teams`.
3. Match every team in the file to a known team (see "Matching policy") and
   build the upload body.
4. Dry run: `PUT {admin}/admin/api/nights/{date}/results?dry_run=1`. Nothing
   is saved. The response has the night's current `version`.
5. Show the user a short table: name in the file → team, round scores,
   total, and anything new or unclear.
6. Only after the user says yes, PUT the same body without `dry_run`, with
   `"version"` set to the version from the dry run.
7. On 409 `stale`, the night changed in between: dry-run again, show the
   new table, and ask again.

The night's public page is `{base}/rounds/{date}` once it is published.

## Routes

| Route                                  | Does                                                                                |
| -------------------------------------- | ----------------------------------------------------------------------------------- |
| `GET /admin/api`                       | This page.                                                                          |
| `GET /admin/api/teams`                 | `[{id, name, aliases, nights, last_played}]`. Aliases are stored spellings.         |
| `GET /admin/api/nights/{date}`         | `{date, version, released, caps, results}`. 404 `no_night` if none.                 |
| `PUT /admin/api/nights/{date}/results` | Replaces the night's whole result set in one transaction. `?dry_run=1` checks only. |

`{date}` is `YYYY-MM-DD`. Send `Content-Type: application/json`.

## Upload body

The qlimaster file as-is, plus an optional `match` on each team, plus
`version` (from the dry run) and, when asked for, `tiebreak_team_id`:

```json
{
  "version": "k3j9…",
  "config": {
    "rounds": 8,
    "questions_per_round": 10,
    "max_points": 15,
    "round_max_points": { "8": 11 }
  },
  "teams": [
    {
      "name": "Geen Idee",
      "players": "4",
      "scores": {
        "1": 9,
        "2": 8,
        "3": 10,
        "4": 5,
        "5": 7.5,
        "6": 6,
        "7": 8.5,
        "8": 9
      }
    },
    {
      "name": "Top 9 or nothing",
      "scores": { "1": 7 },
      "match": { "team_id": 14, "remember": true }
    },
    {
      "name": "Brand New Team",
      "scores": { "1": 4 },
      "match": { "new": true }
    },
    { "name": "Old Sheet Team", "total": 54.5 }
  ]
}
```

Name resolution for each team, in order:

1. `match.team_id` → that team. `remember: true` also adds the spelling as
   an alias. Aliases are a high bar (see "Matching policy").
2. `match.new` → a new team with this display name.
3. The name key (NFC, trim, case-fold) equals a team's name or an alias →
   that team. "dark horse" becomes "Dark Horse" with no action.
4. Otherwise → error `unmatched_name`. The whole upload is refused.

Other rules:

- `scores` keys are round numbers from `"1"` to `"30"`. A missing key means
  unrecorded. An explicit `0` means zero. At most one decimal; 0 to 1000.
- `total` is allowed only without `scores` (totals-only archive rows), at
  most 1000 per round (30 rounds when the night has no round count).
  Otherwise the total is the sum of the rounds.
- `config.rounds` is 0 to 30. A cap is at most 1000; 0 or less means unset.
- `players` is optional, a number or a string. More than 6 marks a big team.
- Two rows that resolve to the same team → `duplicate_team`.
- A future or cancelled date → `not_played`. An unknown past date creates
  the night.
- Published night: the stored tiebreak stays only if that team still ties
  for first. A tie for first with no valid tiebreak → `tiebreak_needed`;
  ask the user who won and send `"tiebreak_team_id"`. A brand-new team has
  no id until saved, so a tie for first with one on a published night needs
  two uploads: ask the user to unpublish the night, upload, then upload
  again with that row's `match.team_id` and `tiebreak_team_id` set to the
  new id from the response, and ask the user to publish.

## Matching policy

- **Typos and case are matched, not aliased.** "dark horse", "Geen ide" and
  "Quiz Queen" go to the existing team with `match.team_id`, no `remember`.
  The agent does this on its own and does not ask. `raw_name` keeps what
  was written.
- **An alias is only for a team that plays under a different name on
  purpose** ("Top 9 or nothing" → "Top 10 or nothing"). The agent sets
  `remember: true` only when it is confident, and lists it in the summary
  table. If unsure whether it is the same team, it asks.
- **New team** only when nothing in the list is a plausible match.

## Round caps

A cap is the most a round can score. A round at or above its cap is a
perfect round (11/10 counts). Send caps in `config`, without asking:

1. qlimaster file → its `config` as-is.
2. Spreadsheet that states a max per round → that max, as
   `round_max_points` (`{"3": 12}`) or `max_points`.
3. Otherwise → 10, raised to the highest score any team got in that round
   (an 11 means the round was out of 11).

Per round the server takes `round_max_points[r]`, else `max_points`, else
`questions_per_round`, else 10. Without `config` the night keeps its stored
caps, and a night with none gets 10 per round.

## Response

Dry run and real upload answer the same shape:

```json
{
  "saved": false,
  "version": "k3j9…",
  "rows": [
    {
      "name": "geen idee",
      "team_id": 3,
      "team": "Geen Idee",
      "how": "name",
      "total": 63,
      "players": 4,
      "big_team": false,
      "perfect_rounds": [3]
    }
  ],
  "caps": [15, 15, 15, 15, 15, 15, 15, 11],
  "new_teams": ["Brand New Team"],
  "new_aliases": [{ "spelling": "top 9 or nothing", "team_id": 14 }],
  "errors": [{ "row": 4, "code": "unmatched_name", "name": "Top 9 or nothng" }]
}
```

`how` is `name`, `alias`, `match` or `new`. A new team's `team_id` is 0 in a
dry run and its new id once saved.
`row` in an error is 1-based; 0 means the whole upload.

## Codes

| HTTP | Code                | Means                                                    |
| ---- | ------------------- | -------------------------------------------------------- |
| 200  |                     | Dry run passed, or saved (`saved: true`, new `version`). |
| 400  | `bad_json`          | The body is not JSON of this shape.                      |
| 404  | `no_night`          | GET of a night that does not exist.                      |
| 409  | `stale`             | `version` is not the night's current one. Dry-run again. |
| 415  | `content_type`      | Send `Content-Type: application/json`.                   |
| 422  | `not_played`        | Future or cancelled night.                               |
| 422  | `unmatched_name`    | No team has this name or alias. Add `match`.             |
| 422  | `unknown_team`      | `match.team_id` is not a team.                           |
| 422  | `duplicate_team`    | Two rows are one team, or a new name or alias is taken.  |
| 422  | `empty_name`        | A row has no name.                                       |
| 422  | `no_teams`          | `teams` is empty.                                        |
| 422  | `no_scores`         | A row has neither `scores` nor `total`.                  |
| 422  | `total_with_scores` | A row has both.                                          |
| 422  | `bad_score`         | Out of range, more than one decimal, or a bad round key. |
| 422  | `bad_config`        | `config.rounds` over 30 or below 0, or a cap over 1000.  |
| 422  | `bad_players`       | `players` is not a whole number from 1.                  |
| 422  | `tiebreak_needed`   | Published night, tie for first: send `tiebreak_team_id`. |

On any 422 nothing is saved.

## curl

```sh
curl -s {admin}/admin/api/teams
curl -s {admin}/admin/api/nights/2026-06-09

curl -s -X PUT -H 'Content-Type: application/json' \
  --data @upload.json '{admin}/admin/api/nights/2026-06-09/results?dry_run=1'

# after the user says yes, with "version" from the dry run in upload.json
curl -s -X PUT -H 'Content-Type: application/json' \
  --data @upload.json {admin}/admin/api/nights/2026-06-09/results
```
