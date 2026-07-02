# syntax=docker/dockerfile:1

# ---- build stage ----
FROM golang:1.26-bookworm AS build
WORKDIR /src

# Cache module downloads.
COPY go.mod go.sum ./
RUN go mod download

# Build the static binary.
COPY . .
ENV CGO_ENABLED=0 GOOS=linux GOARCH=amd64
RUN go build -trimpath -ldflags="-s -w" -o /out/reboks ./cmd/reboks

# ---- runtime stage ----
FROM debian:bookworm-slim AS runtime

# Headless Chrome for chromedp (internal/auth), plus CA certs, fonts, tzdata.
RUN apt-get update && apt-get install --no-install-recommends -y \
      chromium \
      ca-certificates \
      fonts-liberation \
      tzdata \
    && rm -rf /var/lib/apt/lists/*

ENV TZ=Asia/Singapore
ENV CHROME_BIN=/usr/bin/chromium

# chromedp default exec path discovery also checks these:
ENV CHROMEDP_NO_SANDBOX=true

WORKDIR /app
COPY --from=build /out/reboks /usr/local/bin/reboks

# Baked-in config (catalog JSON + settings.yaml) produced by earlier phases.
COPY config/ ./config/

# Fail the build loudly if the generated catalog is absent/empty. It is NOT
# committed by default — run `make catalog` first. Without this guard a missing
# catalog only surfaces at runtime as `book`/`reconcile` exit 1 (the cause of the
# v1.1.7 deploy failure: "open config/reboks-catalog.json: no such file").
RUN test -s ./config/reboks-catalog.json \
    || { echo "ERROR: config/reboks-catalog.json missing/empty — run 'make catalog' before building"; exit 1; }

RUN test -s ./config/schedules/monday.csv \
    || { echo "ERROR: config/schedules/*.csv missing — generate weekday schedules before building"; exit 1; }

# Non-root.
RUN useradd --create-home --uid 10001 app && chown -R app:app /app
USER app

# Hard wall-clock cap: SIGTERM at 600s, SIGKILL 30s later if it ignores it.
ENTRYPOINT ["timeout", "-k", "30", "600", "/usr/local/bin/reboks"]
CMD ["book"]
