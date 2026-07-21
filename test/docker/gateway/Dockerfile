# syntax=docker/dockerfile:1

FROM golang:1.25-alpine AS build
WORKDIR /src
COPY go.mod go.sum ./
COPY cmd ./cmd
COPY internal ./internal
RUN CGO_ENABLED=0 go build -o /out/purwabaya ./cmd/purwabaya

FROM debian:bookworm-slim
RUN apt-get update && apt-get install -y --no-install-recommends \
      nftables iproute2 iputils-ping curl ca-certificates openssh-server sudo \
    && rm -rf /var/lib/apt/lists/* \
    && mkdir -p /var/run/sshd \
    && useradd -m -s /bin/bash demo && echo 'demo:demo123' | chpasswd \
    && useradd -m -s /bin/bash equnix && echo 'equnix:demo123' | chpasswd \
    && printf 'demo ALL=(ALL) NOPASSWD: ALL\nequnix ALL=(ALL) NOPASSWD: ALL\n' > /etc/sudoers.d/demo \
    && chmod 0440 /etc/sudoers.d/demo \
    && sed -i 's/^#\?PermitRootLogin.*/PermitRootLogin no/' /etc/ssh/sshd_config \
    && sed -i 's/^#\?PasswordAuthentication.*/PasswordAuthentication yes/' /etc/ssh/sshd_config
COPY --from=build /out/purwabaya /usr/local/bin/purwabaya
COPY test/docker/gateway/entrypoint.sh /usr/local/bin/entrypoint.sh
RUN chmod +x /usr/local/bin/entrypoint.sh
EXPOSE 22 8080
ENTRYPOINT ["/usr/local/bin/entrypoint.sh"]
