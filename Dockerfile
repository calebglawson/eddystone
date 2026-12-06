# eddystone-api for the "full" compose profile. The UI is built in deploy/docker/ui.Dockerfile.
FROM golang:1.27 AS build
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY . .
RUN CGO_ENABLED=0 go build -o /eddystone-api ./cmd/eddystone-api

FROM debian:trixie-slim
RUN apt-get update && apt-get install -y --no-install-recommends poppler-utils tesseract-ocr tesseract-ocr-eng ffmpeg ca-certificates && rm -rf /var/lib/apt/lists/*
WORKDIR /opt/eddystone
COPY --from=build /eddystone-api /usr/local/bin/eddystone-api
COPY library ./library
COPY deploy/docker/eddystone_config.json /etc/eddystone/eddystone_config.json
VOLUME /var/lib/eddystone
CMD ["eddystone-api", "-config", "/etc/eddystone/eddystone_config.json"]
