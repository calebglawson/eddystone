# eddy-api for the "full" compose profile. The UI is built in deploy/docker/ui.Dockerfile.
FROM golang:1.27 AS build
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY . .
RUN CGO_ENABLED=0 go build -o /eddy-api ./cmd/eddy-api

FROM debian:trixie-slim
RUN apt-get update && apt-get install -y --no-install-recommends poppler-utils ca-certificates && rm -rf /var/lib/apt/lists/*
WORKDIR /opt/eddy
COPY --from=build /eddy-api /usr/local/bin/eddy-api
COPY library ./library
COPY deploy/docker/eddy_config.json /etc/eddy/eddy_config.json
VOLUME /var/lib/eddy
CMD ["eddy-api", "-config", "/etc/eddy/eddy_config.json"]
