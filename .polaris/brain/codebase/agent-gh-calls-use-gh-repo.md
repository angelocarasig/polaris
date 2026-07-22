# Agent gh Calls Use GH_REPO

- Symptom (gate 54): the delivery checkout had `origin` (the fork, where PRs live) and `upstream` (the real project). Agents' `gh pr view 1` and `gh api repos/{owner}/{repo}/pulls/1/comments` resolved to `upstream` and 404'd. With a matching PR number they would have commented on the real project.
- `github.Client` pins `--repo` for Polaris's own calls, but agent sessions ran bare `gh`.
- Fix: with GitHub delivery on, `cookSessionEnv` sets `GH_REPO=<owner>/<repo>` from `GitHub.Repository()`. gh reads it for `gh pr`, `gh run` and `{owner}/{repo}` in `gh api` endpoints (`gh help environment`, `gh api --help`).
- `gh api` field placeholders (`-F owner='{owner}'`) are documented as coming from the current directory only, so skills pass `$GH_REPO` explicitly instead: `repos/$GH_REPO/...` and `-F owner="${GH_REPO%/*}" -F repo="${GH_REPO#*/}"`.
- The land scripts' `need_gh` refuses to run without a well-formed `GH_REPO`. The fake gh in `library/skills/skills_test.go` 404s any other repository.

See also [[codebase/linear-request-budget]]
