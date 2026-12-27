# Mr. Robot workspace

## Separate automation from normal work

`Worktree.origin == auto_fix` is the ownership boundary for automation. All
sessions in that worktree belong to its Mr. Robot view, including manually
created follow-up sessions. Do not classify ownership from names, issue
numbers, or session status.

- `matchesCanvasFilterTab` permits automation worktrees only in `auto_fix`.
  This applies before session search, and includes pending and failed creation.
- Project canvas label tabs exclude automation worktrees from their labels and
  counts.
- `ProjectTreeItem` removes automation worktrees before sidebar search,
  counts, and row rendering.
- `get_recent_worktrees` excludes automation before sorting and pagination.
  The frontend also filters responses from older servers. Explicit pins do not
  override this boundary.
- Keep the complete worktree query cache intact. Mr. Robot, deletion,
  chat recovery, and background jobs still need those resources.

## Status and actions

Desktop and mobile share the Mr. Robot tab in `ProjectCanvasView`. It uses the
same list parts as the other canvas tabs (`worktree/compact-list.tsx`), from top
to bottom:

- `MrRobotStatusBar`: status, next scan, last scan, daily count, and the buttons
  to scan and pause. Limits and the last error are warning rows below it. Counts
  use all Mr. Robot worktrees, independent of canvas search.
- `CanvasWorktreeRow`: one row per worktree. The step from
  `getRobotWorktreeState` replaces the branch name (not for "Idle"), and also selects the group
  (Needs input, Running, Idle). A click opens the session that needs attention.
- `MrRobotQueue`: issues without a worktree, grouped by `groupRobotIssues` into
  Failed to start, Up next, and Not eligible, plus Recent activity. The issue
  list loads when the tab opens. A click opens `GitHubItemPanel`.

Queries and mutations resolve the owning project server. Existing plan approval
and chat controls remain inside the session, so the tab does not add a second
approval path.

Pause uses the existing persisted `auto_fix_settings.enabled` switch. It stops
future scans and automatic plan approval; it does not cancel active sessions.
Resume preserves the other settings. An unconfigured project opens setup
instead of choosing a model silently.

`AutoFixPane` (project settings) saves each change at once, like the other
panes: numbers on blur or Enter, labels when the list closes. Each save sends
the whole `auto_fix_settings` object, so `useAutoFixSettings` runs one save at a
time and sends the newest values after it. The pane shows no runtime status;
that is only in the tab.

## Which issues can start

Anyone can write an issue or a comment on a public repository, and the text goes
into the agent's prompt. `isEligible` in `selection.go` is the only gate:

- The author is an owner, member, or collaborator, or an included label is
  confirmed. `CONTRIBUTOR` is not trusted: one merged pull request gives it.
- A label is confirmed when a person other than the author added it after the
  author's last change of the title or text. Labels from bots, GitHub Actions,
  and issue templates do not count, because the author controls what triggers
  them. `openIssueNode.issue()` in `internal/integrations/github/issues.go`
  reads this from the issue timeline. An automation that uses the token of a
  person looks like that person.
- `startIssueAutoFix` reads the text first and then checks the issue again, so
  an edit between the scan and the start stops the start. It also removes
  comments from all other users.
- An issue that stops being eligible also stops its planning and is never
  approved automatically.
- An issue with a linked open pull request does not start. It does not stop an
  existing worktree, because Mr. Robot's own pull request also links the issue.

The agent can still open the issue on GitHub and read the removed comments.

`Project.auto_fix_skipped_issues` holds the issues that the user skipped. It is
not part of `auto_fix_settings`, because clients save that object as a whole.

## Order and manual start

`startOrder` in `start.go` sorts by the first matching label in
`priority_labels`, then oldest first. The preview has the same order.

`start_auto_fix_issue` starts one issue that the user chose. It ignores the
order, the active hours, the capacity, and the daily limit. It does not ignore
the label and author rules, because the next scan would stop the issue again.
Mr. Robot must be on, and a usage or rate limit still blocks the start.

`planning_effort` and `yolo_effort` set the reasoning effort. Without a value,
planning uses the default of the backend and the build uses `medium`. A
continued turn and the fix turn use the effort of the earlier turn.

## Capacity

`projectCapacity` in `capacity.go` puts each live worktree in one group:

- Working: it runs, has queued or scheduled work, waits for the user, or is on
  its way to a pull request. The limit is `max_parallel_worktrees`.
- Finished: everything else, and plans that automatic approval holds for the
  user. New work stops at `max_unreviewed_worktrees`
  (default 5).

Worktrees of closed, ineligible, and skipped issues count in neither group.

`max_issues_per_day` (0 = no limit) also limits the automatic starts of one day
in the server's local time. `Project.auto_fix_daily` holds the count. Each start
reserves its place under the projects file lock before any work, and gives it
back when no worktree was created. Manual starts count, but the limit does not
stop them.

## Plan verdict

The planning prompt asks the agent to end the plan with
`MR_ROBOT_VERDICT: ready`, `needs-info`, or `too-large` (`verdict.go`).
Automatic approval starts only a `ready` plan. Every other plan, also one
without a verdict, waits for the user. After the user answers, the next scan
approves the new plan if it is `ready`. `get_auto_fix_status` returns these
plans as `heldPlans`, and the worktree row shows the reason. This also applies
when the agent gives the verdict as text without a plan.

## Models

Without a model in the Mr. Robot settings, planning and building use the model
of a new session: the one from the preferences (`inheritedModel`).

## From the build to a draft pull request

`auto_pr_enabled` (off by default) needs automatic plan approval. `pipeline.go`
then moves each automatically started build through these stages:

1. `building`: the Full access turn, which also runs the project's checks.
2. `reviewing`: `run_review_with_ai` with the Code Review magic prompt settings.
3. `fixing`: only for blocking findings that the change introduced. One turn in
   the same session. There is no second review.
4. `opening_pr`: `create_pr_with_ai_content` with `draft: true`. It commits,
   pushes, and links the issue.
5. `done`, or `stopped` with a reason. A stopped worktree waits for the user.

The stage is saved in `Worktree.auto_fix_run`, and each step starts from it, so
the work continues after a server restart. The scheduler tick starts the steps.
A usage limit keeps the stage and pauses the project. Stages 2 and 4 check the
issue again. The checks in stage 1 are the agent's own report: the CI of the
draft pull request is the real check.

## Usage limits and login errors

A usage limit pauses the project (`quota.go`). The pause ends at the reset time
that the Claude or Codex account reports, or after 30 minutes. The next scan
then sends the interrupted prompts again. The pause and the interrupted prompts
are saved, so this also works after a server restart.
A login error needs the user, so it switches Mr. Robot off.

## Backend commands

The commands are registered once with `core.Register` in `internal/autofix`
(`commands.go`), and the scheduler starts from `core.OnStart`. The same
registry serves the desktop bridge and Web Access.

- `get_auto_fix_status`: scan state, timing, failures, scan summary, and recent
  activity. `activeNow` uses the owning server's local clock.
- `request_auto_fix_scan`: schedules a scan on the next scheduler tick. It
  rejects disabled projects, inactive hours, an active scan, and GitHub
  rate-limit backoff. Normal capacity, label, and duplicate-start guards remain.
- `start_auto_fix_issue`: starts one issue now.
- `preview_auto_fix_issues`: reads up to 1,000 open GitHub issue numbers,
  titles, and labels without starting work. The preview uses the scheduler's label
  normalization and issue selection. It explains exclusions, existing
  worktrees, in-progress starts, exhausted retries, capacity, and scan limits.
- `clear_auto_fix_failures`: clears failed starts for a later scheduler retry
  and ends a usage limit pause.
- `set_auto_fix_issue_skipped`: saves or removes a skipped issue. Skipping stops
  the planning of its worktree, but not a Full access turn.

The scheduler records at most 30 events per project, newest first. It records
scans, planning/build starts, turn completion/cancellation, and errors.

## Saved state

`persist.go` saves the activity, failed issues, last error, last scan, rate
limit and usage limit pauses, and interrupted prompts in `auto-fix-state.json`
in the app data directory. The scheduler tick (10 seconds) writes the file only
when the state changed, and the stop hook writes it at exit. A crash can lose
the last tick. An issue that gave up stays that way until the user retries it.

Not saved: the next scan time, so Mr. Robot scans soon after a start, and
pending plan approvals, which that scan finds again. The start drops the state
of deleted projects.

A scan guard releases runtime scan state on every exit, including errors and
full capacity. Manual scan requests cannot clear rate-limit backoff.

## Verification

- Unit tests: `bun run test:run src/components/dashboard/canvas-worktree-filters.test.ts src/components/dashboard/mr-robot-state.test.ts src/services/recent-worktrees.test.ts`
- Go scheduler: `go test ./internal/autofix/...`
- Browser: `bunx playwright test e2e/tests/mr-robot.spec.ts --config e2e/playwright.config.ts`
  Uses the repository E2E mock backend at `http://localhost:1421`, on desktop
  and mobile viewports. Real GitHub/AI execution still needs a configured Jean
  instance.

References:

- [TanStack Query mutations](https://tanstack.com/query/latest/docs/framework/react/guides/mutations)
