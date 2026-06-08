FROM node:22-slim

WORKDIR /app

# onnxruntime-node (captcha CNN) links libgomp at runtime; slim lacks it.
RUN apt-get update && apt-get install -y --no-install-recommends libgomp1 \
    && rm -rf /var/lib/apt/lists/*

ENV PLAYWRIGHT_BROWSERS_PATH=/opt/pw-browsers
ENV PLAYWRIGHT_SKIP_BROWSER_DOWNLOAD=1

COPY package*.json ./
RUN npm ci

RUN npx playwright install --with-deps chromium && \
    chmod -R 755 /opt/pw-browsers

COPY tsconfig.json ./
COPY cli.ts bot.ts check-slots.ts seed.ts ./
COPY src/ src/

ENV NODE_ENV=production

RUN chown node:node /app

USER node

# Hard wall-clock cap: SIGTERM at 600s, SIGKILL 30s later if it ignores it.
ENTRYPOINT ["timeout", "-k", "30", "600", "npx", "tsx", "cli.ts"]
CMD ["book"]
