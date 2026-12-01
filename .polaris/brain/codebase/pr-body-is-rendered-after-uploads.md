Back to [[index]]

# The PR Body Is Rendered After Uploads

The PR body's shape is the one the ALE-1 review settled on (golden: `delivery/testdata/pr_body_ale1.md`): Summary, Ticket, Demo, Screenshots, Tests, Performance, Docs, Notes; one-word headings; no footer, only the `<!-- polaris:pr-body -->` marker; ASCII only; no agent names, work units, rounds, finding ids or `.polaris` paths (`delivery.Clean` strips them from agent text).

- **Why publish has three steps** (`loop/delivery_body.go`): `gh --attach` only rewrites markdown references (`![x](file)`), not `<img src>` in HTML tables, and commit links need the PR number. So media are uploaded first through a staging body (`pr-body.uploads.md`), in batches of 50 (gh's limit); URLs are read back and cached in `derived/uploads.json` (proof files never change). A new PR is opened as a draft for this, then marked ready. Then the final body is rendered with the real URLs, number and commit links, and replaces the staging body with no attachments. A pre-check render with worst-case links fails an oversized body before GitHub is touched.
- **Commit links** (`github.Client.CommitRefs`): a SHA links to `/pull/<n>/commits/<sha>` when the PR holds it, to `/commit/<sha>` when it is on the remote-tracking base, and to the PR commit with the same tree when Polaris rewrote its message after the proof was stamped ([[codebase/commit-attribution-sanitizing]]). Anything else is never shown.
- **Rows come from proof meta**, checked in `proof add`: screenshots `{screen, group, side|step, result, note, commit}` (`proof/shots.go`), tests `{group, name, check, note}`, perf `label` and `statistic`. The pilot writes them through `shots.json` and `register.sh`.
- **Superseding is per (kind, stage)**, and agents' stage is their skill, so a test row registered by the pilot and one by the tester don't replace each other; two tests items of the same agent at different commits do.
