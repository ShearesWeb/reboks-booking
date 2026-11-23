# Automatic production deploy — design

**Status:** approved (2026-08-14)
**Plan:** `docs/superpowers/plans/2026-08-14-auto-prod-deploy.md`

## 1. The problem

The path from a merge to production has a manual step. The three workflows do this:

1. A pull request to `main` starts `1-feature-branch-ci.yml`. It makes a build, a vet, a test, and a
   Docker build. It does not deploy.
2. A push to `main` starts `2-mr-tag.yml`. It uses `mathieudutour/github-tag-action` with
   `default_bump: patch`, makes the tag `vX.Y.Z`, and pushes the tag. Then it stops.
3. A person then gives `make deploy TAG=vX.Y.Z`. That command gives
   `gh workflow run 3-prd-deploy.yml --ref vX.Y.Z`.

`3-prd-deploy.yml` has only the `workflow_dispatch` trigger. No event starts it. Therefore each
tag waits for a person. A tag with no deploy is a silent difference between the repository and
production.

## 2. The two obstacles

**A tag from `GITHUB_TOKEN` starts no workflow.** `2-mr-tag.yml` makes the tag with
`secrets.GITHUB_TOKEN`. GitHub does not start a workflow from an event that `GITHUB_TOKEN` makes.
If you add `on: push: tags: ['v*']` to `3-prd-deploy.yml`, the workflow does not start, and GitHub
gives no error message.

**The `validate` job reads `GITHUB_REF_NAME`.** For each trigger except a dispatch on a tag
reference, that value is `main`, and the job fails. The tag must become an input.

**An approval gate is not available.** The `ShearesWeb` organization has a free plan, and the
repository is private. Therefore Environment protection rules (a required reviewer, a wait timer)
cannot be used.

## 3. The decision

Change `3-prd-deploy.yml` into a reusable workflow. It keeps `workflow_dispatch` and gains
`workflow_call`. Both triggers take one `tag` input. A `deploy` job in `2-mr-tag.yml` calls the file
with `uses:` at job level, so the tag job and the four deploy jobs appear in one workflow run:

```
Run "Merge Request CI"  (trigger: push to main)
├── tag
└── deploy            → calls 3-prd-deploy.yml
    ├── validate
    ├── infra
    ├── secrets
    └── app
```

Reasons for this decision:

- It needs no new credential. A GitHub App token or a personal access token needs creation,
  storage, and rotation.
- The automatic path and the manual path share one definition. A copy of the deploy jobs in
  `2-mr-tag.yml` would drift.
- The rollback path stays. `make deploy TAG=v2.6.0` still deploys an earlier tag.

## 4. The rejected options

| Option | Reason for rejection |
|---|---|
| Put the deploy jobs inside `2-mr-tag.yml` | It removes the separate deploy, so a rollback to an earlier tag needs a second copy of the jobs. |
| Tag with a GitHub App token, then use `on: push: tags` | It needs a new credential and its rotation. Two separate runs hide the path from the merge to production. Any `v*` tag then deploys. |
| `repository_dispatch` | It needs the same new credential and more payload data. It gives no advantage. |
| `workflow_run` | The workflow reference is the default branch, and the tag must travel in an artifact. The result is complex. |

## 5. The booking-window guard

The EventBridge schedules start the real `book` task at 08:55 and 11:55 Asia/Singapore time, with
fire times of 09:00 and 12:00. A run needs several minutes. A deploy in those minutes applies
Terraform changes and registers a new ECS task-definition revision while a real booking runs. This
can lose bookings.

A guard script therefore stops a deploy inside two closed windows: 08:45–09:15 SGT and 11:45–12:15
SGT. Each window starts 10 minutes before the schedule and ends 15 minutes after the fire time.

Decisions about the guard:

- **It fails; it does not wait.** A wait of up to 30 minutes uses the GitHub Actions minutes of a
  free plan. A failed run is visible, and a person gives `make deploy TAG=vX.Y.Z` after the window.
- **A `force` input skips the guard.** This keeps an emergency deploy possible.
- **The guard runs in the `validate` job.** Each later job needs `validate`, so one check stops the
  full chain before Terraform starts.
- **The guard takes the time as an argument.** Therefore a test can give it fixed clock times.
- **The guard uses a fixed UTC+8 offset.** Singapore has no daylight saving time. A fixed offset
  keeps the script free of the `date -d` and `date -r` difference between GNU and BSD userlands.

## 6. Other decisions

- **A concurrency group.** `group: prd-deploy`, `cancel-in-progress: false`. This makes the deploys
  sequential and prevents a conflict between two Terraform runs or two ECR pushes.
- **The caller must grant `id-token: write`.** A called workflow cannot get more permission than
  its caller. `2-mr-tag.yml` has only `contents: write` today. Without the addition, the AWS OIDC
  login fails in the automatic path only.
- **The `infra` and `app` jobs check out the tag.** For `workflow_call`, `github.ref` is the
  reference of the caller, which is `main`. Without `ref: ${{ inputs.tag }}`, a rollback builds the
  code of `main`.
- **The `validate` job does not check out the tag.** It needs the guard script, and an earlier tag
  does not contain that script. It checks out the default reference with `fetch-depth: 0`, which
  also gives the tags for an existence check.
- **The job sequence stays.** `local.container_image` is `:latest`. Terraform registers a revision
  with `:latest`, and the `app` job then registers a later revision with the exact tag. The
  sequence `app` after `infra` makes the exact tag the newest revision, and the EventBridge
  schedules use the newest revision.

## 7. The accepted risks

- **`terraform apply` runs at each merge to `main`.** Today the workflow applies its own plan
  without a review, so the behavior does not change. Only the frequency increases. A split of the
  `infra` job is out of scope for this change.
- **A merge that changes only documents also makes a tag and a deploy.** The cause is
  `default_bump: patch`. This change keeps that behavior.
- **A failed automatic deploy is silent, and no person is waiting for it.** Section 1 names the
  problem as "a tag with no deploy is a silent difference between the repository and production".
  The automation converts that into "a tag with a failed deploy", which is the same divergence with
  less attention on it. Two cases will occur. The guard blocks a deploy, which is correct, but a
  person must then run `make deploy TAG=vX.Y.Z` after the window, and nothing prompts them. Or the
  `app` job fails after `infra` succeeded: if it dies before its `docker push`, the newest task
  definition is Terraform's, pinned to `:latest`, so the schedules keep the previous image; if it
  dies after the push but before `register-task-definition`, the schedules run the new code through
  the mutable `:latest` tag with no revision pinning it. Neither state is broken, and neither was
  chosen. GitHub's "failed workflows only" email is the only alert today. The repository already
  holds `TELEGRAM_BOT_TOKEN` and `TELEGRAM_CHAT_ID`, so an `if: failure()` step that posts to
  Telegram is about five lines and needs no new dependency. That is deliberately out of scope here,
  because it posts into a live team chat, and it is the first follow-up to consider.
- **Registering a task-definition revision does not disturb a task that already runs.** A scheduled
  `RunTask` keeps the revision it launched with. The guard's real value is therefore narrower than
  "a mid-run revision": it prevents `terraform apply` and the `secrets` job from changing SSM
  parameters or networking under a live booking run. The windows stay, because they are cheap and
  correctly placed.
- **The afternoon window may be too short.** It ends 15 minutes after the fire time, and the
  afternoon schedule carries `catchup_days = 7`, which books 8 dates newest-first. If that run
  routinely passes 12:15, the guard reopens while a booking is still in flight. Measure the real
  duration in CloudWatch before changing the window.
- **Branch protection is not available.** The repository is private on a free organization plan, so
  `main` cannot require a status check. The `verify` job in `2-mr-tag.yml` therefore carries that
  duty: it builds, vets, tests, runs the guard tests, and builds the image before the tag job runs.
  It duplicates `1-feature-branch-ci.yml` on purpose, because the pull-request check runs against
  the merge ref and not against the commit that lands.
