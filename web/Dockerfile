# syntax=docker/dockerfile:1

# The build output is plain JavaScript and therefore arch-independent, so the
# build stage always runs natively; only the runtime stage is multi-arch.
FROM --platform=$BUILDPLATFORM oven/bun:1 AS build
WORKDIR /app

COPY package.json bun.lock ./
RUN bun install --frozen-lockfile

COPY . .
RUN bun run build

FROM node:24-alpine
WORKDIR /app
ENV NODE_ENV=production PORT=3000

# adapter-node bundles everything the server needs into build/; package.json
# is only required for its "type": "module" flag. No node_modules at all.
COPY --from=build /app/build ./build
COPY package.json ./

USER node
EXPOSE 3000
CMD ["node", "build/index.js"]
