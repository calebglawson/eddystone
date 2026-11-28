# Builds eddystone-ui and serves it with Caddy, which also proxies /api to eddystone-api with the token.
# Build context: the eddystone-ui checkout (see docker-compose.yml).
FROM node:22 AS build
WORKDIR /ui
COPY package.json package-lock.json ./
RUN npm ci
COPY . .
RUN npm run build

FROM caddy:2
COPY --from=build /ui/dist /srv/ui
