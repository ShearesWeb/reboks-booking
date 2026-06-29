# REBOKS booking bot — dev + ops commands.
# Secrets come from .env (auto-loaded by the bot via godotenv). Copy .env.example
# -> .env and fill in. `aws`/`gh` targets use your AWS/GitHub auth, not .env.

SHELL          := /bin/bash
BIN            := reboks
PKG            := ./cmd/reboks
CATALOG        := config/reboks-catalog.json
SETTINGS       := config/settings.yaml
BOOKINGS       := config/bookings.yaml
IMAGE          := reboks-booking-bot:dev

# --- AWS / GitHub (prod) ---
AWS_REGION     := ap-southeast-1
LOG_GROUP      := /ecs/prd-app-loggroup-reboks-booking-bot
CLUSTER        := prd-app-ecscluster-reboks-booking-bot
TASK_FAMILY    := prd-app-ecstask-reboks-booking-bot
DEPLOY_WF      := 3-prd-deploy.yml
BOOTSTRAP_WF   := 4-bootstrap-data.yml

.DEFAULT_GOAL := help

## ----------------------------------------------------------------------------
## Help
## ----------------------------------------------------------------------------

.PHONY: help
help: ## Show this help
	@grep -E '^[a-zA-Z0-9_-]+:.*?## ' $(MAKEFILE_LIST) \
	  | sort | awk 'BEGIN{FS=":.*?## "}{printf "  \033[36m%-18s\033[0m %s\n",$$1,$$2}'

## ----------------------------------------------------------------------------
## Build / test
## ----------------------------------------------------------------------------

.PHONY: build
build: ## Build the bot binary -> ./reboks
	go build -o $(BIN) $(PKG)

.PHONY: test
test: ## Run unit tests (DB tests spin their own throwaway postgres)
	go test ./... -count=1

.PHONY: vet
vet: ## go vet
	go vet ./...

.PHONY: fmt
fmt: ## gofmt -w the tree
	gofmt -w .

.PHONY: tidy
tidy: ## go mod tidy
	go mod tidy

.PHONY: check
check: vet test ## vet + test

## ----------------------------------------------------------------------------
## Run subcommands locally (reads secrets from .env)
## ----------------------------------------------------------------------------

.PHONY: catalog
catalog: ## Scrape live REBOKS catalog -> $(CATALOG) (NUS login; no DB)
	go run $(PKG) catalog --out $(CATALOG)

.PHONY: reconcile-plan
reconcile-plan: $(CATALOG) ## Reconcile facilities, PLAN only (no DB writes)
	go run $(PKG) reconcile --catalog $(CATALOG)

.PHONY: reconcile-apply
reconcile-apply: $(CATALOG) ## Reconcile facilities, APPLY (writes DB)
	go run $(PKG) reconcile --catalog $(CATALOG) --apply

.PHONY: seed
seed: ## Seed booking_schedules from $(BOOKINGS) (writes DB)
	go run $(PKG) seed-schedules --file $(BOOKINGS)

.PHONY: ocr-test
ocr-test: ## Run a local captcha image through OCR.space:  make ocr-test IMG=captcha.png
	@[ -n "$(IMG)" ] || { echo "usage: make ocr-test IMG=path/to/captcha.png"; exit 1; }
	go run $(PKG) ocr-test $(IMG)

.PHONY: book-dry
book-dry: $(CATALOG) ## Live booking flow, DRY-RUN (no cart clear/checkout/DB write)
	go run $(PKG) book --dry-run

.PHONY: book
book: $(CATALOG) ## !! REAL booking — clears cart, checks out, writes DB. Waits until fire_time.
	@read -p "REAL bookings against prod REBOKS + DB. Type 'fire' to continue: " a; \
	  [ "$$a" = "fire" ] || { echo "aborted"; exit 1; }
	go run $(PKG) book

# Catalog is generated, not committed. Auto-scrape it if missing.
$(CATALOG):
	@echo "$(CATALOG) missing — scraping..."; $(MAKE) catalog

## ----------------------------------------------------------------------------
## Docker (mirrors the prod image)
## ----------------------------------------------------------------------------

.PHONY: docker-build
docker-build: ## Build the runtime image
	docker build -t $(IMAGE) .

.PHONY: docker-book-dry
docker-book-dry: docker-build ## Run book --dry-run in the container (.env injected)
	docker run --rm --env-file .env $(IMAGE) book --dry-run

## ----------------------------------------------------------------------------
## Prod ops (needs `gh` auth; logs need `aws` auth)
## ----------------------------------------------------------------------------

.PHONY: bootstrap-plan
bootstrap-plan: ## Run bootstrap workflow, PLAN (scrape + reconcile preview, no writes)
	gh workflow run $(BOOTSTRAP_WF)

.PHONY: bootstrap-apply
bootstrap-apply: ## Run bootstrap workflow, APPLY (reconcile --apply + seed)
	gh workflow run $(BOOTSTRAP_WF) -f apply=true

.PHONY: deploy
deploy: ## Trigger prod deploy for a tag:  make deploy TAG=v1.1.8  (tag must exist & be pushed)
	@[ -n "$(TAG)" ] || { echo "usage: make deploy TAG=vX.Y.Z"; exit 1; }
	gh workflow run $(DEPLOY_WF) --ref $(TAG)

.PHONY: runs
runs: ## List recent prod-deploy runs
	gh run list --workflow=$(DEPLOY_WF) --limit 10

.PHONY: watch
watch: ## Watch the latest run to completion
	gh run watch $$(gh run list --limit 1 --json databaseId -q '.[0].databaseId')

.PHONY: logs
logs: ## Tail the ECS task logs live (needs AWS creds)
	aws logs tail $(LOG_GROUP) --region $(AWS_REGION) --follow

.PHONY: logs-last
logs-last: ## Show the last 10m of ECS task logs (needs AWS creds)
	aws logs tail $(LOG_GROUP) --region $(AWS_REGION) --since 10m

## ----------------------------------------------------------------------------
## Clean
## ----------------------------------------------------------------------------

.PHONY: clean
clean: ## Remove built binary + generated catalog
	rm -f $(BIN) $(CATALOG)
