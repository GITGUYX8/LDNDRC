#!/usr/bin/env bash
# Simulated second laptop (see docs/simulation-second-laptop.md).
#
# A privileged Ubuntu container with its own systemd and its own k3s agent,
# which runs the REAL portal enrollment flow (joining-cluster.sh: register →
# instructor approval → short-lived ticket → agent install) and becomes the
# cluster node `guest`. Deleting the container is the "student unplugged
# their laptop" test.
#
#   scripts/simulated-guest.sh up       create + boot the container
#   scripts/simulated-guest.sh join     run the portal join flow (waits for approval)
#   scripts/simulated-guest.sh status   container + node + session view
#   scripts/simulated-guest.sh down     remove container + its k3s volume
#
# Env knobs:
#   MASTER_IP   master LAN IP (REQUIRED — no default; see the check below)
#   GUEST_NAME  container + node name (default guest)
#   GUEST_MEM   memory cap for the guest (default 16g; a cap, not a reservation)
#
# Why TEST_CPU/TEST_RAM/TEST_GPU: the enrollment script gates Hosts on
# >=8 cores, >=16GB RAM and an NVIDIA GPU. Inside a container /proc/meminfo
# is the host's (15GB), so the real numbers would route it to Guest mode.
# These are the script's documented single-machine test knobs; the GPU is
# genuinely visible (privileged container, host PCI bus).
set -euo pipefail

# REQUIRED — no default: Wi-Fi subnets change, and a stale default fails
# confusingly (same rule as acceptance-second-laptop.sh).
if [ -z "${MASTER_IP:-}" ]; then
    echo "[simulated-guest] MASTER_IP is required." >&2
    echo "Find the master's LAN IP on the master laptop with:" >&2
    echo "  ip -4 addr show scope global | grep inet" >&2
    echo "Then re-run with both machines on the same Wi-Fi:" >&2
    echo "  MASTER_IP=<master-lan-ip> $0 up" >&2
    exit 2
fi

GUEST="${GUEST_NAME:-guest}"
GUEST_MEM="${GUEST_MEM:-16g}"
VOL="ldndrc-guest-k3s"
IMAGE="ldndrc/simulated-guest:dev"
PANEL_URL="http://${MASTER_IP}:8082"
# kubectl comes from mise; pin the install path version here so a mise
# upgrade does not silently move the binary out from under PATH.
KUBECTL_VERSION="${KUBECTL_VERSION:-1.37.0}"
KUBECTL=(env KUBECONFIG="$HOME/.kube/k3s-real.yaml" PATH="$HOME/.local/share/mise/installs/kubectl/${KUBECTL_VERSION}:$PATH" kubectl)

usage() { sed -n '2,20p' "$0" | sed 's/^# \{0,1\}//'; exit 2; }

up() {
  docker volume inspect "$VOL" >/dev/null 2>&1 || docker volume create "$VOL" >/dev/null
  if docker inspect "$GUEST" >/dev/null 2>&1; then
    echo "container $GUEST already exists (use down to recreate)"; exit 1
  fi
  if ! docker image inspect "$IMAGE" >/dev/null 2>&1; then
    echo "== building $IMAGE (systemd-enabled Ubuntu guest)"
    docker build -q -t "$IMAGE" "$(dirname "$0")/../images/simulated-guest" >/dev/null
  fi
  echo "== starting $GUEST (privileged, systemd, its own k3s volume) =="
  docker run -d --name "$GUEST" \
    --privileged --hostname "$GUEST" \
    --cgroupns=host -v /sys/fs/cgroup:/sys/fs/cgroup:rw \
    -v "${VOL}:/var/lib/rancher/k3s" \
    --memory="$GUEST_MEM" \
    "$IMAGE" >/dev/null

  echo -n "== waiting for systemd"
  for _ in $(seq 1 30); do
    state=$(docker exec "$GUEST" systemctl is-system-running 2>/dev/null || true)
    case "$state" in running|degraded) echo " ($state)"; break;; esac
    echo -n "."; sleep 2
  done
  docker exec "$GUEST" systemctl is-system-running >/dev/null 2>&1 || {
    echo; echo "systemd did not come up; docker logs $GUEST:"; docker logs --tail=20 "$GUEST"; exit 1; }

  echo "== installing guest prerequisites"
  docker exec "$GUEST" bash -c '
    export DEBIAN_FRONTEND=noninteractive
    apt-get update -qq >/dev/null
    apt-get install -y -qq curl ca-certificates iptables iproute2 procps jq >/dev/null
  '
  echo "== guest is up. next: scripts/simulated-guest.sh join"
}

join() {
  docker inspect "$GUEST" >/dev/null 2>&1 || { echo "no $GUEST container; run: $0 up"; exit 1; }
  echo "== running the real enrollment flow inside $GUEST"
  echo "   (register → approve in Admin → ticket → k3s agent install)"
  # The script is the portal's embedded artifact (identical bytes). The
  # live panel image predates /portal routes, so copy it in rather than
  # downloading it; the API calls are the real ones either way.
  docker cp control-panel/internal/portal/assets/joining-cluster.sh \
    "$GUEST:/tmp/joining-cluster.sh" >/dev/null
  docker exec \
    -e PANEL_URL="$PANEL_URL" \
    -e TEST_CPU=8 -e TEST_RAM=16 -e TEST_GPU=nvidia -e TEST_HOSTNAME="$GUEST" \
    -e ENROLL_TIMEOUT="${ENROLL_TIMEOUT:-600}" \
    "$GUEST" bash /tmp/joining-cluster.sh
}

status() {
  docker ps --filter "name=^/${GUEST}$" --format 'container {{.Names}} {{.Status}}' 2>/dev/null || true
  "${KUBECTL[@]}" get nodes -o wide 2>&1 | grep -E "NAME|$GUEST" || true
  "${KUBECTL[@]}" -n ldndrc get pods -o wide 2>&1 | grep -E "NAME|ros2-session" | head -n 12 || true
}

down() {
  docker rm -f "$GUEST" >/dev/null 2>&1 || true
  docker volume rm "$VOL" >/dev/null 2>&1 || true
  echo "== removed $GUEST and $VOL"
  echo "   the k3s node object disappears on its own once the agent is gone"
}

case "${1:-}" in
  up) up ;;
  join) join ;;
  status) status ;;
  down) down ;;
  *) usage ;;
esac
