# syntax=docker/dockerfile:1

FROM golang:1.25-alpine AS build
WORKDIR /src
COPY go.mod go.sum ./
COPY cmd ./cmd
COPY internal ./internal
RUN CGO_ENABLED=0 go build -o /out/nftool ./cmd/nftool

FROM debian:bookworm-slim
RUN apt-get update && apt-get install -y --no-install-recommends \
      nftables iproute2 iputils-ping curl ca-certificates \
    && rm -rf /var/lib/apt/lists/*
COPY --from=build /out/nftool /usr/local/bin/nftool
COPY test/docker/gateway/entrypoint.sh /usr/local/bin/entrypoint.sh
RUN chmod +x /usr/local/bin/entrypoint.sh
ENTRYPOINT ["/usr/local/bin/entrypoint.sh"]
