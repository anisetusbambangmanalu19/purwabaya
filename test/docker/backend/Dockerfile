# syntax=docker/dockerfile:1

# Simulated "real server": sshd + a tiny HTTP responder, so the e2e test
# can forward two distinct services (ports 22 and 80) through the same
# purwabaya gateway. Test-only credentials (see entrypoint.sh) -- this image
# is only ever attached to the private_net, which docker-compose.yml
# marks `internal: true`, so it is never reachable except through the
# gateway even if someone reused this image elsewhere on the same host.
FROM debian:bookworm-slim
RUN apt-get update && apt-get install -y --no-install-recommends \
      openssh-server python3 iproute2 \
    && rm -rf /var/lib/apt/lists/* \
    && mkdir -p /var/run/sshd /var/www \
    && useradd -m -s /bin/bash demo && echo 'demo:demo123' | chpasswd \
    && useradd -m -s /bin/bash equnix && echo 'equnix:demo123' | chpasswd \
    && sed -i 's/^#\?PermitRootLogin.*/PermitRootLogin no/' /etc/ssh/sshd_config \
    && sed -i 's/^#\?PasswordAuthentication.*/PasswordAuthentication yes/' /etc/ssh/sshd_config
COPY entrypoint.sh /usr/local/bin/entrypoint.sh
RUN chmod +x /usr/local/bin/entrypoint.sh
EXPOSE 22 80
ENTRYPOINT ["/usr/local/bin/entrypoint.sh"]
