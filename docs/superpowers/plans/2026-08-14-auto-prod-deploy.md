# Automatic Production Deploy Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** A merge to `main` tags the commit and then deploys that tag to production without a manual step, and a booking window blocks the deploy.

**Architecture:** `3-prd-deploy.yml` becomes a reusable workflow with a `tag` input and two triggers: `workflow_call` and `workflow_dispatch`. A `deploy` job in `2-mr-tag.yml` calls it with `uses:` at job level, so the tag job and the four deploy jobs run inside one workflow run. A new shell script stops a deploy inside the two booking windows, and the `validate` job runs that script before Terraform starts.

**Tech Stack:** GitHub Actions (reusable workflows, OIDC), Bash 3.2, Terraform, AWS ECR/ECS/SSM, `gh` CLI, Make.

**Spec:** `docs/superpowers/specs/2026-08-14-auto-prod-deploy-design.md`

## Global Constraints

- **Git workflow: one branch, one pull request, four commits.** The branch is
  `feat/auto-prod-deploy`, and each task ends in its own commit. A reviewer therefore reads the four
  tasks one at a time inside one pull request. Do **not** use Graphite for this change, although the
  global `CLAUDE.md` prefers it. The repository was never on Graphite; a check on 2026-08-14 wrote
  the Graphite files into `.git/` and set the trunk to `main`, but the user chose plain git for this
  work. Do not use `gt c`, `gt m`, or `gt ss`.
- **`docs/` is in `.gitignore`, but its files are tracked.** Line 25 of `.gitignore` holds `docs/`.
  `docs/RUNBOOK.md` and each earlier plan entered the repository before that rule, so they stay
  tracked. A **new** file under `docs/` therefore needs `git add -f`. A change to `docs/RUNBOOK.md`
  needs a plain `git add`.
- **Bash 3.2 compatibility.** The macOS default shell is `GNU bash, version 3.2.57`. Do not use
  `declare -A`, `${var^^}`, or `mapfile`. Do not use GNU-only flags such as `date -d`.
- **No new dependencies.** No new GitHub secret, no new GitHub App, no new Go module, and no new
  Python package.
- **Never pad a number in shell arithmetic.** Bash reads `08` inside `$(( ))` as octal and fails
  with `value too great for base`. Pass `8`, not `08`.
- **Exact values, copied from the spec.**
  - Booking windows, Asia/Singapore: `08:45`–`09:15` and `11:45`–`12:15`, both ends inclusive.
  - Singapore offset: `UTC+8`, fixed, with no daylight saving time.
  - Concurrency group: `prd-deploy`, `cancel-in-progress: false`.
  - Semver pattern for a tag: `^v[0-9]+\.[0-9]+\.[0-9]+$`.
- **Documentation style.** `docs/RUNBOOK.md` uses the existing dense prose of the repository. Match
  the surrounding text. Do not rewrite the neighboring sections.
- **Do not change the job sequence in `3-prd-deploy.yml`.** `app` must stay after `infra`, because
  Terraform registers a revision with the `:latest` image and `app` must then register the later
  revision with the exact tag.

---

## File Structure

| File | Action | Responsibility |
|---|---|---|
| `scripts/deploy_window_guard.sh` | Create | It exits 1 when a given time is inside a booking window. It takes the time as an argument, so a test can control the clock. |
| `scripts/deploy_window_guard_test.sh` | Create | It runs the guard against fixed clock times and reports each failure. |
| `Makefile` | Modify | It gains `guard-test`, it gains `lint-actions`, and its `deploy` target moves from `--ref` to `-f tag=`. |
| `.github/workflows/1-feature-branch-ci.yml` | Modify | It runs the guard test on each pull request. |
| `.github/workflows/3-prd-deploy.yml` | Modify | It becomes the reusable deploy workflow. It takes `tag` and `force`, it holds the concurrency group, and its `validate` job runs the guard. |
| `.github/workflows/2-mr-tag.yml` | Modify | It publishes `new_tag` as a job output and calls the deploy workflow. |
| `docs/RUNBOOK.md` | Modify | It documents the automatic deploy, the guard, and the rollback command. |

---

## Task 1: The booking-window guard

**Files:**
- Create: `scripts/deploy_window_guard.sh`
- Test: `scripts/deploy_window_guard_test.sh`
- Modify: `Makefile` (add the `guard-test` target)
- Modify: `.github/workflows/1-feature-branch-ci.yml` (add a step after `Test`)

**Interfaces:**
- Consumes: nothing from an earlier task.
- Produces: `scripts/deploy_window_guard.sh [EPOCH_SECONDS]`. With no argument it reads the current
  time. Exit `0` means no window is open. Exit `1` means a window is open, and the script prints a
  `::error::` line. Exit `2` means the argument is not a decimal integer. Task 2 calls this script
  from the `validate` job.

- [ ] **Step 1: Write the failing test**

Create `scripts/deploy_window_guard_test.sh`:

```bash
#!/usr/bin/env bash
# Tests scripts/deploy_window_guard.sh against fixed clock times.
#
# `set -e` is absent on purpose: the guard exits 1 for a closed window, and that
# is an expected result here.
set -uo pipefail

GUARD="$(dirname "$0")/deploy_window_guard.sh"
failures=0

# epoch_at HOUR MINUTE -> epoch seconds for that clock time in Singapore.
# The base is 2026-01-01T00:00:00Z. The guard reduces the value modulo one day,
# so the date carries no meaning. Pass unpadded hours (8, not 08) — bash reads a
# leading zero as octal.
epoch_at() {
  echo $(( 1767225600 + ($1 * 60 + $2 - 480) * 60 ))
}

# expect WANTED_EXIT HOUR MINUTE
expect() {
  local want="$1" hour="$2" minute="$3" got
  "$GUARD" "$(epoch_at "$hour" "$minute")" >/dev/null 2>&1
  got=$?
  if [ "$got" -ne "$want" ]; then
    printf 'FAIL %02d:%02d SGT: wanted exit %s, got %s\n' "$hour" "$minute" "$want" "$got"
    failures=$(( failures + 1 ))
  else
    printf 'ok   %02d:%02d SGT -> exit %s\n' "$hour" "$minute" "$got"
  fi
}

# Outside every window.
expect 0 0 0
expect 0 8 44
expect 0 9 16
expect 0 11 44
expect 0 12 16
expect 0 23 59

# The morning window, 08:45-09:15 SGT, both ends inclusive.
expect 1 8 45
expect 1 8 55
expect 1 9 0
expect 1 9 15

# The afternoon window, 11:45-12:15 SGT, both ends inclusive.
expect 1 11 45
expect 1 12 0
expect 1 12 15

# A bad argument.
"$GUARD" "not-a-number" >/dev/null 2>&1
got=$?
if [ "$got" -ne 2 ]; then
  printf 'FAIL bad argument: wanted exit 2, got %s\n' "$got"
  failures=$(( failures + 1 ))
else
  printf 'ok   bad argument -> exit 2\n'
fi

if [ "$failures" -ne 0 ]; then
  printf '%s test(s) failed\n' "$failures"
  exit 1
fi
echo "all tests passed"
```

Make it executable:

```bash
chmod +x scripts/deploy_window_guard_test.sh
```

- [ ] **Step 2: Run the test to confirm that it fails**

Run: `./scripts/deploy_window_guard_test.sh`

Expected: each `expect 0` line reports `FAIL ... wanted exit 0, got 127`, because
`deploy_window_guard.sh` does not exist. The final line reports the failure count, and the exit
status is 1.

- [ ] **Step 3: Write the guard script**

Create `scripts/deploy_window_guard.sh`:

```bash
#!/usr/bin/env bash
# Stops a production deploy inside a booking window.
#
# The EventBridge schedules start the real `book` task at 08:55 and 11:55 SGT
# (fire times 09:00 and 12:00), and a run needs several minutes. A deploy in
# those minutes applies Terraform changes and registers a new ECS task-definition
# revision while a real booking runs, which can lose bookings.
#
# Usage: scripts/deploy_window_guard.sh [EPOCH_SECONDS]
#   EPOCH_SECONDS defaults to the current time. The argument makes the script
#   testable — see scripts/deploy_window_guard_test.sh.
#
# Exit 0: no window is open.
# Exit 1: a window is open.
# Exit 2: the argument is not a decimal integer.
set -euo pipefail

# Singapore is UTC+8 for every date and has no daylight saving time. A fixed
# offset keeps this script free of the `date -d` (GNU) and `date -r` (BSD)
# difference, so it behaves the same on a laptop and on a runner.
SGT_OFFSET_MINUTES=480

# Closed windows, as minutes after midnight SGT, both ends inclusive.
# 525-555 = 08:45-09:15. 705-735 = 11:45-12:15.
WINDOWS="525-555 705-735"

now_epoch="${1:-$(date -u +%s)}"

if ! printf '%s' "$now_epoch" | grep -Eq '^[0-9]+$'; then
  echo "usage: $0 [EPOCH_SECONDS]" >&2
  exit 2
fi

minutes=$(( (now_epoch / 60 + SGT_OFFSET_MINUTES) % 1440 ))
clock=$(printf '%02d:%02d' $(( minutes / 60 )) $(( minutes % 60 )))

for window in $WINDOWS; do
  start="${window%-*}"
  end="${window#*-}"
  if [ "$minutes" -ge "$start" ] && [ "$minutes" -le "$end" ]; then
    printf '::error::A booking window is open (%s SGT, window %02d:%02d-%02d:%02d SGT). The deploy stops. Re-run it after the window with: make deploy TAG=<tag>\n' \
      "$clock" $(( start / 60 )) $(( start % 60 )) $(( end / 60 )) $(( end % 60 ))
    exit 1
  fi
done

printf 'No booking window is open (%s SGT). The deploy continues.\n' "$clock"
```

Make it executable:

```bash
chmod +x scripts/deploy_window_guard.sh
```

- [ ] **Step 4: Run the test to confirm that it passes**

Run: `./scripts/deploy_window_guard_test.sh`

Expected: 14 `ok` lines, then `all tests passed`, and exit status 0.

- [ ] **Step 5: Confirm that the no-argument path works**

Run: `./scripts/deploy_window_guard.sh; echo "exit=$?"`

Expected: one line that starts with `No booking window is open (` and gives the current Singapore
clock time, then `exit=0`. If you run this inside a real window, the output is the `::error::` line
and `exit=1`. Both results are correct.

- [ ] **Step 6: Add the `guard-test` target to the Makefile**

In `Makefile`, find this block:

```make
.PHONY: check
check: vet test ## vet + test
```

Replace it with:

```make
.PHONY: guard-test
guard-test: ## Run the deploy booking-window guard tests
	./scripts/deploy_window_guard_test.sh

.PHONY: check
check: vet test guard-test ## vet + test + guard tests
```

- [ ] **Step 7: Run the new target**

Run: `make guard-test`

Expected: the same 14 `ok` lines and `all tests passed`.

- [ ] **Step 8: Run the guard test in the pull-request CI**

In `.github/workflows/1-feature-branch-ci.yml`, find this block:

```yaml
      - name: Test
        run: go test ./... -count=1
```

Replace it with:

```yaml
      - name: Test
        run: go test ./... -count=1

      - name: Deploy guard tests
        run: ./scripts/deploy_window_guard_test.sh
```

- [ ] **Step 9: Create the branch and commit**

`git checkout -b` carries the uncommitted work to the new branch, so the branch can be made here.
Confirm that you start from `main`: `git branch --show-current`.

```bash
git checkout -b feat/auto-prod-deploy
git add scripts/deploy_window_guard.sh scripts/deploy_window_guard_test.sh Makefile .github/workflows/1-feature-branch-ci.yml
git commit -m "feat(ci): add booking-window guard for prod deploys

The EventBridge schedules fire the real book task at 08:55 and 11:55 SGT. A
deploy during those runs applies Terraform and registers a new ECS task-def
revision mid-booking, which can lose bookings. The guard exits 1 inside
08:45-09:15 and 11:45-12:15 SGT.

The script takes an epoch argument so the tests can pin the clock, and uses a
fixed UTC+8 offset to stay portable between GNU and BSD date."
```

---

## Task 2: The reusable deploy workflow

**Files:**
- Modify: `.github/workflows/3-prd-deploy.yml` (the `on` block, the `permissions` block, a new `concurrency` block, and the `validate`, `infra`, and `app` jobs)
- Modify: `Makefile` (the `deploy` target, and a new `lint-actions` target)

**Interfaces:**
- Consumes: `scripts/deploy_window_guard.sh` from Task 1.
- Produces: `3-prd-deploy.yml` with a `workflow_call` trigger. Its inputs are
  `tag` (`type: string`, required) and `force` (`type: boolean`, not required, default `false`). Its
  `validate` job still gives the output `tag`. Task 3 calls this file with
  `uses: ./.github/workflows/3-prd-deploy.yml`.

- [ ] **Step 1: Replace the trigger block and add the concurrency group**

In `.github/workflows/3-prd-deploy.yml`, find this block:

```yaml
on:
  workflow_dispatch:

permissions:
  id-token: write
  contents: read
```

Replace it with:

```yaml
# This workflow is both callable and dispatchable. `2-mr-tag.yml` calls it after
# it pushes a new tag; a person dispatches it to re-deploy or to roll back to an
# earlier tag. Both paths take the tag as an input — never as the git ref — so
# `GITHUB_REF_NAME` is not read anywhere below.
on:
  workflow_call:
    inputs:
      tag:
        description: "Semver tag to deploy, e.g. v2.6.1"
        type: string
        required: true
      force:
        description: "Skip the booking-window guard"
        type: boolean
        required: false
        default: false
  workflow_dispatch:
    inputs:
      tag:
        description: "Semver tag to deploy, e.g. v2.6.1"
        type: string
        required: true
      force:
        description: "Skip the booking-window guard"
        type: boolean
        required: false
        default: false

permissions:
  id-token: write
  contents: read

# One deploy at a time. Two concurrent runs would race on the Terraform state
# lock and on the ECR pushes. Queued runs wait; they are never cancelled,
# because a half-finished deploy leaves the task definition behind the image.
concurrency:
  group: prd-deploy
  cancel-in-progress: false
```

- [ ] **Step 2: Rewrite the `validate` job**

In the same file, find this block:

```yaml
  validate:
    runs-on: ubuntu-latest
    timeout-minutes: 2
    outputs:
      tag: ${{ steps.check.outputs.tag }}
    steps:
      - name: Validate semver tag
        id: check
        run: |
          TAG="${GITHUB_REF_NAME}"
          if [[ ! "$TAG" =~ ^v[0-9]+\.[0-9]+\.[0-9]+$ ]]; then
            echo "::error::Not a semver tag: $TAG. Run this workflow from a v*.*.* tag."
            exit 1
          fi
          echo "tag=$TAG" >> "$GITHUB_OUTPUT"
          echo "Deploying tag: $TAG"
```

Replace it with:

```yaml
  validate:
    runs-on: ubuntu-latest
    timeout-minutes: 2
    outputs:
      tag: ${{ steps.check.outputs.tag }}
    steps:
      # No `ref:` here, on purpose. This job needs the guard script, which only
      # exists on recent commits — a rollback to an older tag must still be able
      # to run the guard. fetch-depth: 0 brings the tags for the existence check.
      - uses: actions/checkout@v4
        with:
          fetch-depth: 0

      - name: Check the booking window
        if: ${{ inputs.force != true }}
        run: ./scripts/deploy_window_guard.sh

      - name: Validate the tag
        id: check
        env:
          TAG: ${{ inputs.tag }}
        run: |
          if [[ ! "$TAG" =~ ^v[0-9]+\.[0-9]+\.[0-9]+$ ]]; then
            echo "::error::Not a semver tag: $TAG"
            exit 1
          fi
          if ! git rev-parse -q --verify "refs/tags/$TAG" >/dev/null; then
            echo "::error::Tag does not exist in this repo: $TAG"
            exit 1
          fi
          echo "tag=$TAG" >> "$GITHUB_OUTPUT"
          echo "Deploying tag: $TAG"
```

- [ ] **Step 3: Check out the tag in the `infra` job**

In the `infra` job, find its checkout step:

```yaml
    steps:
      - uses: actions/checkout@v4

      - name: Configure AWS credentials
        uses: aws-actions/configure-aws-credentials@v4
        with:
          role-to-assume: ${{ vars.AWS_DEPLOY_ROLE_ARN }}
          aws-region: ${{ env.AWS_REGION }}

      - uses: hashicorp/setup-terraform@v3
```

Replace it with:

```yaml
    steps:
      # Under workflow_call, github.ref is the caller's ref (main), so an
      # explicit ref is required. Without it a rollback would apply main's
      # Terraform, not the tag's.
      - uses: actions/checkout@v4
        with:
          ref: ${{ inputs.tag }}

      - name: Configure AWS credentials
        uses: aws-actions/configure-aws-credentials@v4
        with:
          role-to-assume: ${{ vars.AWS_DEPLOY_ROLE_ARN }}
          aws-region: ${{ env.AWS_REGION }}

      - uses: hashicorp/setup-terraform@v3
```

- [ ] **Step 4: Check out the tag in the `app` job**

In the `app` job, find its checkout step:

```yaml
    steps:
      - uses: actions/checkout@v4

      - name: Configure AWS credentials
        uses: aws-actions/configure-aws-credentials@v4
        with:
          role-to-assume: ${{ vars.AWS_DEPLOY_ROLE_ARN }}
          aws-region: ${{ env.AWS_REGION }}

      - name: Login to ECR
```

Replace it with:

```yaml
    steps:
      # Same reason as the infra job: the image must be built from the tag's
      # tree, not from whatever main points at.
      - uses: actions/checkout@v4
        with:
          ref: ${{ inputs.tag }}

      - name: Configure AWS credentials
        uses: aws-actions/configure-aws-credentials@v4
        with:
          role-to-assume: ${{ vars.AWS_DEPLOY_ROLE_ARN }}
          aws-region: ${{ env.AWS_REGION }}

      - name: Login to ECR
```

- [ ] **Step 5: Confirm that `GITHUB_REF_NAME` is gone**

Run: `grep -n "GITHUB_REF_NAME" .github/workflows/3-prd-deploy.yml`

Expected: exactly one match, and it is inside the explanatory comment of the `on:` block from Step 1.
A match anywhere else — in a `run:` script, an `env:` value, or an `if:` expression — means Step 2 is
incomplete.

- [ ] **Step 6: Confirm that each checkout in a build job pins the tag**

Run: `grep -n -A2 "actions/checkout" .github/workflows/3-prd-deploy.yml`

Expected: three checkout steps. The first, in `validate`, carries `fetch-depth: 0`. The second and
third, in `infra` and `app`, each carry `ref: ${{ inputs.tag }}`.

- [ ] **Step 7: Add the `lint-actions` target to the Makefile**

`actionlint` is not installed on this machine, and the Global Constraints forbid a new dependency.
Run it through Docker instead, which the repository already needs for `docker-build`.

In `Makefile`, find this block:

```make
.PHONY: guard-test
guard-test: ## Run the deploy booking-window guard tests
	./scripts/deploy_window_guard_test.sh
```

Replace it with:

```make
.PHONY: guard-test
guard-test: ## Run the deploy booking-window guard tests
	./scripts/deploy_window_guard_test.sh

.PHONY: lint-actions
lint-actions: ## Lint the GitHub Actions workflows (needs docker; no local install)
	docker run --rm -v "$(PWD):/repo" -w /repo rhysd/actionlint:latest -color
```

- [ ] **Step 8: Lint the workflows**

Run: `make lint-actions`

Expected: no error for `3-prd-deploy.yml`. `actionlint` may report pre-existing findings in the
other two workflow files. Fix only a finding that names `3-prd-deploy.yml`. Leave every unrelated
finding untouched, and note it in the pull-request body.

- [ ] **Step 9: Move the `deploy` target from a ref to an input**

In `Makefile`, find this block:

```make
.PHONY: deploy
deploy: ## Trigger prod deploy for a tag:  make deploy TAG=v1.1.8  (tag must exist & be pushed)
	@[ -n "$(TAG)" ] || { echo "usage: make deploy TAG=vX.Y.Z"; exit 1; }
	gh workflow run $(DEPLOY_WF) --ref $(TAG)
```

Replace it with:

```make
.PHONY: deploy
deploy: ## Trigger prod deploy for a tag:  make deploy TAG=v1.1.8  (tag must exist & be pushed)
	@[ -n "$(TAG)" ] || { echo "usage: make deploy TAG=vX.Y.Z [FORCE=true]"; exit 1; }
	gh workflow run $(DEPLOY_WF) -f tag=$(TAG) -f force=$(if $(FORCE),$(FORCE),false)
```

- [ ] **Step 10: Confirm the dispatch inputs against the pushed workflow**

The `gh` CLI reads the input names from the copy of the workflow on the default branch, so a check
before the merge cannot be complete. Confirm the local YAML instead:

Run: `grep -n -A24 "^on:" .github/workflows/3-prd-deploy.yml`

Expected: a `workflow_call` block and a `workflow_dispatch` block. Each block declares `tag` and
`force`. Task 5 confirms the real dispatch after the merge.

- [ ] **Step 11: Commit**

```bash
git add .github/workflows/3-prd-deploy.yml Makefile
git commit -m "refactor(ci): make prod deploy a reusable workflow

The deploy took the tag from GITHUB_REF_NAME, so only a dispatch on a tag ref
could run it. It now takes a tag input via workflow_call and workflow_dispatch,
which lets 2-mr-tag.yml call it directly.

The infra and app jobs check out inputs.tag, since github.ref is the caller's
ref under workflow_call. The validate job stays on the default ref so an old-tag
rollback can still run the booking-window guard, and it now also verifies that
the tag exists. Adds the prd-deploy concurrency group and a docker-based
actionlint target."
```

---

## Task 3: The automatic call after a tag

**Files:**
- Modify: `.github/workflows/2-mr-tag.yml` (the `permissions` block, the `tag` job, and a new `deploy` job)

**Interfaces:**
- Consumes: `3-prd-deploy.yml` with its `workflow_call` trigger and its `tag` and `force` inputs, from Task 2.
- Produces: the `tag` job output `new_tag`, which holds a value such as `v2.6.2`, or an empty string
  when the action makes no tag.

- [ ] **Step 1: Grant `id-token: write` to the caller**

A called workflow cannot hold more permission than its caller. `3-prd-deploy.yml` needs
`id-token: write` for the AWS OIDC login. Without this change the manual path keeps working and the
automatic path fails inside `Configure AWS credentials`, which is hard to diagnose.

In `.github/workflows/2-mr-tag.yml`, find this block:

```yaml
permissions:
  contents: write
```

Replace it with:

```yaml
# contents: write pushes the tag. id-token: write is not used by this workflow
# itself — it is the ceiling for the called deploy workflow, which cannot hold
# more permission than its caller. Remove it and the OIDC login fails in the
# automatic path only.
permissions:
  contents: write
  id-token: write
```

- [ ] **Step 2: Publish the new tag as a job output**

In the same file, find this block:

```yaml
jobs:
  tag:
    runs-on: ubuntu-latest
    timeout-minutes: 5

    steps:
```

Replace it with:

```yaml
jobs:
  tag:
    runs-on: ubuntu-latest
    timeout-minutes: 5
    outputs:
      new_tag: ${{ steps.tag.outputs.new_tag }}

    steps:
```

- [ ] **Step 3: Add the `deploy` job**

The `Summary` step is the last step of the `tag` job. Find the end of the file:

```yaml
      - name: Summary
        run: |
          echo "### New tag: \`${{ steps.tag.outputs.new_tag }}\`" >> $GITHUB_STEP_SUMMARY
          echo "**Bump:** ${{ steps.tag.outputs.release_type }}" >> $GITHUB_STEP_SUMMARY
          echo "**Previous:** ${{ steps.tag.outputs.previous_tag }}" >> $GITHUB_STEP_SUMMARY
          echo "" >> $GITHUB_STEP_SUMMARY
          echo "#### Changelog" >> $GITHUB_STEP_SUMMARY
          echo "${{ steps.tag.outputs.changelog }}" >> $GITHUB_STEP_SUMMARY
```

Append this block after it, at the indentation of a job (two spaces):

```yaml

  # A tag pushed with GITHUB_TOKEN never triggers another workflow, so the
  # deploy cannot listen for `push: tags`. It is called here instead, and its
  # four jobs appear inside this run as `deploy / validate`, `deploy / infra`,
  # `deploy / secrets`, and `deploy / app`.
  deploy:
    needs: tag
    if: needs.tag.outputs.new_tag != ''
    uses: ./.github/workflows/3-prd-deploy.yml
    with:
      tag: ${{ needs.tag.outputs.new_tag }}
    secrets: inherit
```

- [ ] **Step 4: Confirm the structure of the calling job**

Run: `grep -n -A8 "^  deploy:" .github/workflows/2-mr-tag.yml`

Expected: the job holds `needs`, `if`, `uses`, `with`, and `secrets: inherit`. It holds no `steps`
key and no `runs-on` key. A job with `uses:` cannot hold either one.

- [ ] **Step 5: Lint the workflows**

Run: `make lint-actions`

Expected: no error for `2-mr-tag.yml`. A message about an unknown local reusable workflow is not
expected, because the called file exists in the same checkout.

- [ ] **Step 6: Commit**

```bash
git add .github/workflows/2-mr-tag.yml
git commit -m "feat(ci): deploy automatically after the tag job

The tag job now publishes new_tag as an output, and a deploy job calls
3-prd-deploy.yml with it. A tag pushed with GITHUB_TOKEN triggers no workflow,
so calling the deploy is the only way to chain it without a PAT or a GitHub App.

id-token: write is added to this workflow because a called workflow cannot hold
more permission than its caller; without it the OIDC login fails in the
automatic path only."
```

---

## Task 4: The runbook

**Files:**
- Modify: `docs/RUNBOOK.md` (a new `## Deploy` section before `## Rollback`, and one line in section 6)

**Interfaces:**
- Consumes: the behavior from Tasks 1 to 3.
- Produces: no code interface.

- [ ] **Step 1: Add the deploy section**

In `docs/RUNBOOK.md`, find this line (line 104):

```markdown
## Rollback
```

Insert this text immediately before it:

```markdown
## Deploy

Deploys are automatic. A merge to `main` runs `2-mr-tag.yml`, which bumps the patch version, pushes
`vX.Y.Z`, then **calls** `3-prd-deploy.yml` as a reusable workflow — the tag travels as an input, not
as a git ref (a tag pushed with `GITHUB_TOKEN` triggers nothing). One run shows `tag` plus
`deploy / validate|infra|secrets|app`. Watch it with `make runs` / `make watch`.

- **Booking-window guard.** `validate` runs `scripts/deploy_window_guard.sh` and fails the deploy
  inside **08:45–09:15** and **11:45–12:15 SGT** — the real `book` task fires at 08:55/11:55 and a
  mid-run task-def revision or `terraform apply` can lose bookings. Re-run after the window with
  `make deploy TAG=vX.Y.Z`, or override with `make deploy TAG=vX.Y.Z FORCE=true`. The window logic is
  covered by `make guard-test`.
- **Manual / rollback deploy.** `make deploy TAG=v2.6.0` dispatches the same four jobs with a `tag`
  input (no longer `--ref`). `infra` and `app` check out that tag; `validate` stays on `main` so the
  guard script exists even for an old tag.
- **Serialized.** The `prd-deploy` concurrency group queues a second deploy rather than cancelling
  it — a cancelled run can leave the task definition behind the pushed image.
- **Every merge applies Terraform** and bumps a patch version, including docs-only merges. Expected,
  not a fault.
```

- [ ] **Step 2: Correct the OCR instruction**

In section 6, find this line:

```markdown
      off). Re-tag + `make deploy TAG=vX.Y.Z`.
```

Replace it with:

```markdown
      off). Merge anything to `main` (the auto-deploy syncs them), or re-deploy the current tag with
      `make deploy TAG=vX.Y.Z`.
```

- [ ] **Step 3: Confirm the edits**

Run: `grep -n "Deploy\|make deploy\|guard" docs/RUNBOOK.md`

Expected: the new `## Deploy` heading appears before `## Rollback`. No line still reads
`Re-tag + `make deploy`.

- [ ] **Step 4: Commit**

The plan and the design file are new files under `docs/`, so they need `-f`. `docs/RUNBOOK.md` is
already tracked, so it needs a plain `git add`.

```bash
git add docs/RUNBOOK.md
git add -f docs/superpowers/plans/2026-08-14-auto-prod-deploy.md \
           docs/superpowers/specs/2026-08-14-auto-prod-deploy-design.md
git commit -m "docs(runbook): document the automatic prod deploy

Records the merge -> tag -> called-deploy chain, the booking-window guard and
its FORCE override, the tag-input rollback command, and the prd-deploy
concurrency group. Adds the plan and design docs."
```

- [ ] **Step 5: Confirm the four commits**

Run: `git log --oneline main..HEAD`

Expected: exactly four commits, in the task order — the guard, the reusable workflow, the automatic
deploy, and the documents.

- [ ] **Step 6: Push and open the pull request**

```bash
git push -u origin feat/auto-prod-deploy
gh pr create --base main --title "Automate the production deploy" --body "$(cat <<'EOF'
## What

A merge to `main` now tags the commit **and** deploys that tag. The manual `make deploy` step is
gone from the normal path, and it stays available for a rollback.

`3-prd-deploy.yml` becomes a reusable workflow with a `tag` input and two triggers (`workflow_call`,
`workflow_dispatch`). `2-mr-tag.yml` calls it after it pushes the tag, so one run holds `tag` plus
`deploy / validate|infra|secrets|app`.

## Why a call, and not `on: push: tags`

`2-mr-tag.yml` pushes the tag with `GITHUB_TOKEN`. GitHub starts no workflow from an event that
`GITHUB_TOKEN` makes, so a tag trigger would never run and would report no error. A call needs no
personal access token and no GitHub App.

## Commits

1. `feat(ci)` — the booking-window guard, its tests, `make guard-test`, and a step in the PR CI.
2. `refactor(ci)` — the reusable deploy workflow, the `prd-deploy` concurrency group, and the new
   `make deploy` command.
3. `feat(ci)` — the automatic call after the tag job.
4. `docs(runbook)` — the runbook, the plan, and the design.

## Notes for the reviewer

- The guard fails a deploy inside 08:45–09:15 and 11:45–12:15 SGT, because the real `book` task
  fires at 08:55 and 11:55. Override: `make deploy TAG=vX.Y.Z FORCE=true`.
- `2-mr-tag.yml` gains `id-token: write`. A called workflow cannot hold more permission than its
  caller, so the AWS OIDC login fails without it — in the automatic path only.
- `make deploy` moves from `--ref $(TAG)` to `-f tag=$(TAG)`.
- `infra` and `app` check out `inputs.tag`. `validate` stays on the default ref, so the guard script
  exists even for a rollback to an old tag.
EOF
)"
```

Expected: `gh` prints the pull-request URL. Give that URL to the user.

---

## Task 5: The live verification and the rollback drill

**Files:** none. This task only observes production.

**Interfaces:**
- Consumes: the merged pull request from Tasks 1 to 4.
- Produces: no code interface.

**Warning: this task deploys to production and it needs AWS credentials.** Do not start it inside a
booking window. Do not start it in the 30 minutes before 08:55 SGT or 11:55 SGT.

- [ ] **Step 1: Merge the pull request and note the tag**

Merge `feat/auto-prod-deploy` into `main`. The merge starts `2-mr-tag.yml`, and that run already
holds the automatic deploy, because the merge carries all four commits at once. Read the run:

Run: `gh run list --workflow=2-mr-tag.yml --limit 3`

Expected: a run for the merge commit. Note its ID.

- [ ] **Step 2: Watch the whole chain in one run**

Run: `gh run watch <run-id>`

Expected: the job list holds `tag`, then `deploy / validate`, `deploy / infra`, `deploy / secrets`,
and `deploy / app`. Every job reports success.

Common failures and their causes:

| Symptom | Cause |
|---|---|
| `deploy / infra` fails inside `Configure AWS credentials`, with a message about an OIDC token | Task 3 Step 1 is incomplete. `2-mr-tag.yml` has no `id-token: write`. |
| `deploy / validate` fails with `Tag does not exist in this repo` | The checkout in `validate` has no `fetch-depth: 0`, so it holds no tags. |
| `deploy / validate` fails with `no such file or directory` for the guard | Task 1 is not merged, or the `validate` checkout wrongly pins `ref:`. |
| The `deploy` job does not appear | The `tag` job gave an empty `new_tag`, or Task 3 Step 2 is incomplete. |

- [ ] **Step 3: Confirm that the ECS task definition points at the new tag**

Run:

```bash
aws ecs describe-task-definition \
  --task-definition prd-app-ecstask-reboks-booking-bot \
  --region ap-southeast-1 \
  --query 'taskDefinition.{revision:revision,image:containerDefinitions[0].image}'
```

Expected: `image` ends with the new tag, for example `:v2.6.2`. It must not end with `:latest`. A
`:latest` value means the `app` job did not run after the `infra` job.

- [ ] **Step 4: Confirm that the guard blocks a deploy**

Do not wait for a real window. Give the guard a time inside the morning window:

Run: `./scripts/deploy_window_guard.sh 1767228900; echo "exit=$?"`

Expected: the `::error::` line names `08:55 SGT` and the window `08:45-09:15 SGT`, then `exit=1`.

- [ ] **Step 5: Confirm the manual dispatch and the rollback path**

Deploy the previous tag, then deploy the newest tag again. Replace the two tags with real values
from `git tag --sort=-v:refname | head -3`.

```bash
make deploy TAG=<previous-tag>
make watch
```

Expected: the four deploy jobs succeed, and Step 3 now reports the previous tag as the image.

```bash
make deploy TAG=<newest-tag>
make watch
```

Expected: the four deploy jobs succeed, and Step 3 reports the newest tag again.

- [ ] **Step 6: Confirm that `FORCE=true` really skips the guard**

The `if:` expression accepts both the boolean and the string form, so the override no longer depends
on GitHub's coercion. Confirm it once by reading the step conclusion, which needs no booking window:

```bash
make deploy TAG=<newest-tag> FORCE=true
gh run list --workflow=3-prd-deploy.yml --limit 1
gh run view <run-id> --json jobs --jq '.jobs[] | select(.name=="validate") | .steps[] | {name, conclusion}'
```

Expected: the step `Check the booking window` reports the conclusion `skipped`.

- [ ] **Step 7: Report the result**

Report each command that you ran and its real output. Report the state of the task definition and
its revision number at the end of the drill. Do not report success for a step that you did not run.

The concurrency group is deliberately not drilled. A drill costs two real production deploys to
observe documented platform behavior. Observe it instead the next time two merges land together, and
remember that a *pending* deploy can be superseded while a *started* one cannot.

---

## Self-Review

**1. Spec coverage.**

| Spec section | Task |
|---|---|
| 3. The decision: `workflow_call` plus `workflow_dispatch`, one `tag` input | Task 2, Steps 1 and 2 |
| 3. The decision: the `deploy` job in `2-mr-tag.yml` | Task 3, Step 3 |
| 5. The guard: windows, failure, and no wait | Task 1, Step 3 |
| 5. The guard: the `force` input | Task 2, Steps 1 and 2; Task 2, Step 9 for `FORCE=` |
| 5. The guard: it runs in `validate` | Task 2, Step 2 |
| 5. The guard: the time is an argument, and a test controls it | Task 1, Steps 1 and 3 |
| 5. The guard: a fixed UTC+8 offset | Task 1, Step 3 |
| 6. The concurrency group | Task 2, Step 1 |
| 6. The caller grants `id-token: write` | Task 3, Step 1 |
| 6. `infra` and `app` check out the tag | Task 2, Steps 3 and 4 |
| 6. `validate` does not check out the tag | Task 2, Step 2 |
| 6. The job sequence stays | Global Constraints; Task 5, Step 3 confirms it |
| 7. The accepted risks | Task 4, Step 1 records them in the runbook |

No gap remains. The `Makefile` change is not in the spec, but the dispatch interface changes in Task
2, so `make deploy` must change with it.

**2. Placeholder scan.** Each code step holds real content. The only unfilled values are the real
tag names in Task 5, and Step 5 gives the command that produces them.

**3. Type consistency.** The input name is `tag` in Task 2 and in Task 3. The output name is
`new_tag` in Task 3, Steps 2 and 3. The script path is `scripts/deploy_window_guard.sh` in Task 1,
Task 2, and Task 5. The concurrency group is `prd-deploy` in Task 2 and in Task 4. The exit codes 0,
1, and 2 agree between Task 1 Step 1, Task 1 Step 3, and Task 5 Step 4.

---

## Amendments after the final review

The final whole-branch review found items the plan did not anticipate. The branch carries these
changes on top of the four task commits; the task bodies above are the original plan, left as the
record.

- **`3-prd-deploy.yml`** — the guard's `if:` is now
  `${{ inputs.force != true && inputs.force != 'true' }}`. `make deploy` sends `force` as a string,
  and the override must not depend on GitHub coercing it.
- **`3-prd-deploy.yml`** — the concurrency comment no longer claims a queued run is never cancelled.
  GitHub keeps one *pending* entry per group, and a newer arrival supersedes it.
- **`scripts/deploy_window_guard.sh`** — the argument is forced to base 10 (`10#`), because `08`
  would otherwise abort the script with exit 1, the same code that means "a window is open". An
  explicitly empty argument is now rejected with exit 2 instead of falling back to the real clock.
  Two tests cover both, so the suite has 16 assertions.
- **`Makefile` and `1-feature-branch-ci.yml`** — `make lint-actions` passes `-shellcheck=`, so it
  gates on the workflow and expression checks and not on pre-existing SC2086/SC2129 findings in the
  untouched ECR/ECS shell steps. The pull-request CI now runs it.
- **`2-mr-tag.yml`** — a `verify` job builds, vets, tests, runs the guard tests, and builds the
  image, and the `tag` job needs it. Nothing waited for a human after the tag, and the pull-request
  check runs against the merge ref, not against the commit that lands. Branch protection cannot
  cover the gap: `main` cannot require a status check on a private repository on a free plan.
- **`docs/RUNBOOK.md` and the design's section 7** — the runbook warns against `--ref <tag>` on a
  dispatch, states the concurrency behavior accurately, and points a `## Rollback` reader at the
  image rollback. Section 7 records the missing failure alert, the true scope of the guard, the
  afternoon window's duration risk, and the absence of branch protection.
