# Simulated second laptop: a systemd-capable Ubuntu that can run a real k3s
# agent inside a privileged container (see docs/simulation-second-laptop.md).
#
# Plain ubuntu:24.04 has no /sbin/init, and the portal join flow installs
# k3s as a systemd unit, so systemd + dbus are the only real additions.
FROM ubuntu:24.04

ENV DEBIAN_FRONTEND=noninteractive
RUN apt-get update \
 && apt-get install -y --no-install-recommends \
      systemd systemd-sysv dbus \
      curl ca-certificates \
      iptables iproute2 procps jq \
 && rm -rf /var/lib/apt/lists/*

# systemd wants to be PID 1 and handles the container stop signal itself.
STOPSIGNAL SIGRTMIN+3
CMD ["/sbin/init"]
