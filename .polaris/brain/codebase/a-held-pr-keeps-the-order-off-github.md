Back to [[index]]

# A Held PR Keeps the Order Off GitHub

`OrderDeliveryNode.HoldPR` (the UI's "Raise PR" switch, off) keeps an order's work local. While it is on and the order has no PR (`Offline()`), no draft PR opens, stage commits aren't pushed, a rebase stays local (`RebaseOrderPayload.Local`), and the `resolve` skill skips its push when the branch isn't on the remote. Finishing the pipeline enters review without publishing, so the issue stays In Progress, and Approve (from the UI or Linear's Merging) is refused, because land needs a published PR. Request changes, with no PR to comment on, steers the driver instead, and marking the issue done finishes the order with its branch kept ([[codebase/drivers-stay-open-in-review]]).

The diff and proof come from the local worktree and manifest, so the issue page shows held work in full. Releasing the hold (`pr_hold_set`, hold false) publishes an order in review, or opens the draft PR for one mid-pipeline with commits. A hold applies only until the PR is published (`CanHoldPR`).

An issue filed with the `no-pr` label (`tracker.HoldPRLabel`; the New issue dialog's switch adds it) starts its order held. The label only sets the starting value; from then on, the switch is the source of truth.
