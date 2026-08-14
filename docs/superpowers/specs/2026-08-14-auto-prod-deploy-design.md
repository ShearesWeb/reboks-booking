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
