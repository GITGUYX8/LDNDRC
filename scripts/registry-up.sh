#!/usr/bin/env bash
# registry-up.sh — publish the session image to the LAN from the master.
#
# Runs a plain registry:2 container on the master and pushes the current
# session image into it, so joining Hosts pre-pull it over the onboarding
# Wi-Fi (see joining-cluster.sh step 6) instead of the internet — and
# instead of a USB stick.
#
# What it does:
#   1. Starts the registry container (idempotent; layer data persists in
#      /var/lib/ldndrc-registry, ~2.4 GB for the workspace image).
#   2. Copies the image from docker into the master's k3s containerd
#      (namespace k8s.io), resolves the name containerd actually stored
#      (docker-save imports normalize refs to docker.io/...), retags it
#      to the LAN address and pushes it (plain HTTP — fine on a classroom
#      LAN; never expose port 5000 to the internet).
#   3. Verifies the push and prints the panel env to set:
#        IMAGE_REGISTRY_URL=http://<REGISTRY_IP>:5000
#
# Why k3s ctr: pushing plain-HTTP with docker would require an
# insecure-registries entry (and a docker restart) in the master's
# daemon.json; k3s ctr push --plain-http avoids touching docker entirely.
#
# Permissions: the k3s containerd socket is root-only on most installs,
# so the ctr steps run under sudo (they will prompt for a password).
#
# Re-runs: if a previous attempt aborted after `docker save`, pass
# REUSE_TARBALL=1 to skip the ~2-minute save. Tagging an already-tagged
# destination is skipped automatically.
#
# Env:
#   IMAGE         image to publish (default $SESSION_IMAGE, else the
#                 frozen workspace tag)
#   REGISTRY_IP   advertised address (REQUIRED — no default: Wi-Fi subnets
#                 change, and a stale default fails confusingly). Use the
#                 onboarding hotspot's 192.168.4.1 while the hotspot is up,
#                 or the cluster-side IP for cluster-network pulls.
#   REGISTRY_PORT default 5000
#   TARBALL       override the docker-save tarball path
#   KEEP_TARBALL  1 keeps the tarball (default: removed after a successful push)
#   REUSE_TARBALL 1 reuses an existing tarball instead of re-saving
set -euo pipefail

# shellcheck source=scripts/lib.sh
. "$(dirname "${BASH_SOURCE[0]}")/lib.sh"

TAG="[registry-up]"
log() { printf '%s %s\n' "$TAG" "$*"; }
die() { log "ERROR: $*"; exit 1; }

if [ -z "${REGISTRY_IP:-}" ]; then
    log "ERROR: REGISTRY_IP is required."
    log "Find this machine's LAN address with:"
    log "  ip -4 addr show scope global | grep inet"
    log "Then re-run with the address to advertise, e.g.:"
    log "  REGISTRY_IP=<this-machine-lan-ip> $0"
    log "(-- the onboarding hotspot's AP address 192.168.4.1 only while the hotspot is up)"
    exit 2
fi

# Session image tag: keep in sync with manifests/control-panel-deployment.yaml;
# bump both or the panel pulls a tag that was never pushed.
IMAGE="${IMAGE:-${SESSION_IMAGE:-ldndrc/ros2-gz:jazzy-harmonic-10f1f10c}}"
REGISTRY_PORT="${REGISTRY_PORT:-5000}"
DEST="${REGISTRY_IP}:${REGISTRY_PORT}/${IMAGE#docker.io/}"

# The registry publisher runs on the master (needs docker + k3s).
need_cmd docker k3s curl

# --- Advertised IP must exist on this machine (pre-flight, pre-sudo) --------
# 192.168.4.1 is the onboarding-AP address; when the hotspot is down it is
# not bound locally and a push to it dials out the default gateway into
# nothing (i/o timeout). Fail early with the real options instead.
LAN_IP=$(detect_lan_ip || true)
if [ "$REGISTRY_IP" != "127.0.0.1" ] && [ "$REGISTRY_IP" != "${LAN_IP:-}" ] \
    && ! ip -o -4 addr show 2>/dev/null | grep -qw "$REGISTRY_IP"; then
    log "Address ${REGISTRY_IP} is NOT bound to this machine (onboarding hotspot down?)."
    log "Currently usable addresses:"
    ip -o -4 addr show scope global 2>/dev/null | awk '{print "  "$2": "$4}' | sed 's/\/[0-9]*$//'
    log "Run again with one of them, e.g.:"
    log "  REUSE_TARBALL=1 REGISTRY_IP=${LAN_IP:-<that-address>} $0"
    die "REGISTRY_IP=${REGISTRY_IP} is not a local address — push would dial out the default gateway into nothing."
fi

# --- containerd access (root-only socket on most installs) ----------------
SUDO=""
[ "$(id -u)" -ne 0 ] && SUDO="sudo"
# ctrd always pins the k8s.io namespace — never rely on the wrapper default.
ctrd() { $SUDO k3s ctr -n k8s.io "$@"; }

if ! ctrd namespaces ls >/dev/null 2>&1; then
    if [ -n "$SUDO" ]; then
        die "cannot reach the k3s containerd socket (root-only) — sudo was refused; re-run and enter your password, or run the whole script with sudo."
    fi
    die "cannot reach the k3s containerd socket even as root — is k3s running? (systemctl status k3s)"
fi

# --- Tarball path (survives `sudo`: use the invoking user's home) ----------
if [ -z "${TARBALL:-}" ]; then
    if [ -n "${SUDO_USER:-}" ]; then
        TARBALL="/home/${SUDO_USER}/ldndrc-registry-push.tar"
    else
        TARBALL="$HOME/ldndrc-registry-push.tar"
    fi
fi

# --- 1. Registry container ------------------------------------------------
if docker inspect ldndrc-registry >/dev/null 2>&1; then
    log "Registry container already running."
else
    log "Starting registry container (data: /var/lib/ldndrc-registry)…"
    docker run -d --name ldndrc-registry --restart unless-stopped \
        -p "${REGISTRY_PORT}:5000" \
        -v /var/lib/ldndrc-registry:/var/lib/registry \
        registry:2 >/dev/null
fi

waited=0
until curl -sf "http://127.0.0.1:${REGISTRY_PORT}/v2/" >/dev/null 2>&1; do
    [ "$waited" -lt 30 ] || die "registry did not answer on port ${REGISTRY_PORT} — check 'docker logs ldndrc-registry'"
    sleep 2
    waited=$((waited + 2))
done
log "Registry container answers on port ${REGISTRY_PORT}."

# --- 2. Copy docker image -> k3s containerd -> push ------------------------
docker image inspect "$IMAGE" >/dev/null 2>&1 \
    || die "image $IMAGE not in docker on this machine — 'docker pull $IMAGE' (or build) first."

if [ -f "$TARBALL" ] && [ "${REUSE_TARBALL:-0}" = 1 ]; then
    log "Reusing existing tarball $TARBALL"
else
    [ -f "$TARBALL" ] && log "$TARBALL exists — re-saving it (set REUSE_TARBALL=1 to reuse it)."
    log "Saving $IMAGE from docker (~2.4 GB, a minute or two)…"
    docker save -o "$TARBALL" "$IMAGE"
fi

log "Importing into k3s containerd (namespace k8s.io)…"
ctrd images import "$TARBALL"

# Resolve the name containerd actually stored — docker-save imports are
# normalized (ldndrc/x:tag may land as docker.io/ldndrc/x:tag).
stored=""
for cand in "$IMAGE" "docker.io/${IMAGE#docker.io/}" "docker.io/library/${IMAGE#docker.io/}"; do
    if ctrd images ls -q 2>/dev/null | grep -Fxq "$cand"; then
        stored=$cand
        break
    fi
done
if [ -z "$stored" ]; then
    stored=$(ctrd images ls -q 2>/dev/null | grep -F -- "${IMAGE%%:*}" | grep -F -- "${IMAGE##*:}" | head -n 1 || true)
fi
if [ -z "$stored" ]; then
    log "Available images mentioning the repo:"
    ctrd images ls -q 2>/dev/null | grep -F -- "$(printf '%s' "${IMAGE%%:*}" | cut -d/ -f2)" | head -n 10 || true
    die "imported image not found under any known name — inspect 'k3s ctr -n k8s.io images ls' and set IMAGE to the stored name."
fi
log "Imported as: $stored"

if ctrd images ls -q 2>/dev/null | grep -Fxq "$DEST"; then
    log "Tag $DEST already present — pushing it."
else
    log "Tagging $stored as $DEST (plain HTTP, LAN only; push follows)…"
    ctrd images tag "$stored" "$DEST"
fi

# containerd >= 2.3 hardcodes a 30s ResponseHeaderTimeout on the blob-commit
# PUT (containerd PR #13164); a multi-GB blob takes the registry longer than
# that to checksum and finalize. The server usually completes the commit in
# the background, so the retry finds the blob already present and only
# pushes manifests. Retries are cheap; a fresh full re-upload is not.
push_ok=0
attempt=1
while [ "$attempt" -le 5 ]; do
    log "Push attempt $attempt…"
    if ctrd images push --plain-http "$DEST"; then
        push_ok=1
        break
    fi
    log "Attempt $attempt aborted (30s header timeout on the big blob is expected) — waiting for the registry to finalize, then retrying…"
    attempt=$((attempt + 1))
    sleep 10
done
[ "$push_ok" -eq 1 ] || die "push failed after 5 attempts — install skopeo and push directly: skopeo copy --dest-tls-verify=false docker-archive:$TARBALL docker://$DEST"

if [ "${KEEP_TARBALL:-0}" != 1 ]; then
    rm -f "$TARBALL"
fi

# --- 3. Verify + print the panel env ---------------------------------------
repo_path="${IMAGE#docker.io/}"; repo_path="${repo_path%%:*}"
wanted_tag="${IMAGE##*:}"
if curl -sf "http://${REGISTRY_IP}:${REGISTRY_PORT}/v2/${repo_path}/tags/list" \
    | grep -q "\"${wanted_tag}\""; then
    log "Verified: registry serves ${repo_path}:${wanted_tag} at ${REGISTRY_IP}:${REGISTRY_PORT}."
else
    log "WARNING: tag ${wanted_tag} not found in the registry catalog — the push may not have completed. Check the push output above."
fi

cat <<EOF

Add to the panel's environment and restart it:
  export IMAGE_REGISTRY_URL=http://${REGISTRY_IP}:${REGISTRY_PORT}
  export SESSION_IMAGE=${IMAGE}            # if not already set

Joining Hosts then pre-pull this image automatically (queued, ${IMAGE_PULL_CONCURRENCY:-2} at a time).
EOF
