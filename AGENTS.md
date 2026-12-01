# Agents

Read `~/git/dotfiles/docs/conventions/README.md`, then `go.md` and `nix.md`.

- Every query is sqlc: add it to `db/queries/*.sql`, run `sqlc generate`.
- Classes are Tailwind; `static/input.css` scans `ui/`. Rebuild with
  `go generate ./static` after adding classes.
- Golden pages: `UPDATE_GOLDEN=1 go test ./server/`, then read the diff.
- Admin GET handlers never write; every write ends with `Changed()`.
- `nix flake check` is the gate; prek runs the same hooks before a commit.
