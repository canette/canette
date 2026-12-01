# ---- Base image with Bun ----
FROM oven/bun:1.4.0-slim AS base
WORKDIR /app

# ---- Install dependencies (with caching) ----
FROM base AS build

# Copy root files
COPY bun.lock package.json ./

# Copy workspace package manifests
COPY apps/api/package.json apps/api/package.json
COPY apps/ui/package.json apps/ui/package.json
COPY apps/docs/package.json apps/docs/package.json
COPY packages/types/package.json packages/types/package.json

# Install dependencies
RUN bun install --frozen-lockfile --production --ignore-scripts

COPY apps/api/migrations ./apps/api/migrations
COPY apps/api/scripts ./apps/api/scripts
COPY apps/api/src ./apps/api/src
COPY apps/api/tests ./apps/api/tests
COPY apps/api/.env.test ./apps/api/.env.test
# Raw docs pages: the MCP docs tools bake them into the binary at build time
# (src/docs/load.ts is a Bun macro), so they aren't needed in the runner image.
COPY apps/docs/content ./apps/docs/content
# Generated canette.yaml JSON Schemas, baked in the same way (src/docs/load-schemas.ts).
COPY apps/docs/public/schema ./apps/docs/public/schema
# Example templates, checked against the template parser by tests/examples/templates.test.ts.
COPY examples/templates ./examples/templates

RUN bun run test:api
RUN bun run build:api
RUN bun run build:api:migrate

# ---- Production image ----
FROM debian:13.4-slim AS runner
WORKDIR /app

ENV NODE_ENV=production

# Copy only necessary files
COPY --from=build /app/apps/api/api-server ./api-server
COPY --from=build /app/apps/api/db-migrate ./db-migrate
COPY --from=build /app/apps/api/migrations ./migrations

EXPOSE 3000

CMD [ "./api-server" ]
