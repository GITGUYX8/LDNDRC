#!/usr/bin/env bash
# Bring the LDNDRC cluster stack up after a reboot or a LAN/IP change.
#
# Usage:
#   ./scripts/cluster-up.sh
#
# Idempotent: safe to run repeatedly. Requires sudo for /etc/hosts and the
# k3s restart (only when the node IP is stale).
set -euo pipefail

# shellcheck source=scripts/lib.sh
. "$(dirname "${BASH_SOURCE[0]}")/lib.sh"

NS=ldndrc
# Node name follows this host unless overridden (the master is `hari`).
NODE="${NODE:-$(hostname -s)}"
DOMAINS=(control editor desktop gazebo)
TLS_DIR="$HOME/.config/ldndrc/tls"

log() { printf '\n\033[1;36m==> %s\033[0m\n' "$*"; }
warn() { printf '\033[1;33mWARN: %s\033[0m\n' "$*"; }

# ---------------------------------------------------------------- 0. detect IP
IP=$(detect_lan_ip || true)
[ -n "$IP" ] || { echo "Could not detect LAN IP"; exit 1; }
log "Detected LAN IP: $IP"

# ---------------------------------------------- 1. hosts file (sudo, idempotent)
WANT="$IP $(printf '%s.ros-platform.local ' "${DOMAINS[@]}")"
if ! grep -qF "$WANT" /etc/hosts; then
  log "Updating /etc/hosts -> $IP"
  sudo sed -i '/ros-platform\.local/d' /etc/hosts
  echo "$WANT" | sudo tee -a /etc/hosts >/dev/null
else
  log "/etc/hosts already correct"
fi

# ------------------------------------ 2. k3s must advertise the current address
NODEIP=$(kubectl get node "$NODE" -o jsonpath='{range .status.addresses[?(@.type=="InternalIP")]}{.address}{"\n"}{end}' 2>/dev/null | head -1)
if [ "$NODEIP" != "$IP" ]; then
  log "Node advertises '$NODEIP' but LAN is '$IP' -> restarting k3s (needs sudo)"
  log "Waiting for node to become Ready..."
  restart_k3s_and_wait "$NODE"
else
  log "Node IP already correct ($NODEIP)"
fi
# The apiserver endpoint and Traefik ingress address follow the node IP.
for _ in $(seq 1 60); do
  EP=$(kubectl get endpointslice -n default -l kubernetes.io/service-name=kubernetes -o jsonpath='{.items[0].endpoints[0].addresses[0]}' 2>/dev/null || true)
  [ "$EP" = "$IP" ] && break
  sleep 2
done
[ "${EP:-}" = "$IP" ] || warn "kubernetes service endpoint is '${EP:-none}', expected $IP"

# ------------------------------------------------------- 3. TLS certs + secret
if [ ! -f "$TLS_DIR/ca.crt" ] || [ ! -f "$TLS_DIR/leaf.crt" ]; then
  log "Generating local CA + wildcard cert in $TLS_DIR"
  mkdir -p "$TLS_DIR"; chmod 700 "$TLS_DIR"
  (
    cd "$TLS_DIR"
    openssl req -x509 -newkey rsa:2048 -nodes -days 825 -keyout ca.key -out ca.crt \
      -subj "/CN=LDNDRC Local CA/O=LDNDRC" -addext "basicConstraints=critical,CA:TRUE" 2>/dev/null
    openssl req -newkey rsa:2048 -nodes -keyout leaf.key -out leaf.csr \
      -subj "/CN=control.ros-platform.local" 2>/dev/null
    cat > leaf.ext <<'EOF'
basicConstraints=CA:FALSE
keyUsage=digitalSignature,keyEncipherment
extendedKeyUsage=serverAuth
subjectAltName=DNS:control.ros-platform.local,DNS:editor.ros-platform.local,DNS:desktop.ros-platform.local,DNS:gazebo.ros-platform.local,DNS:*.ros-platform.local
EOF
    openssl x509 -req -in leaf.csr -CA ca.crt -CAkey ca.key -CAcreateserial \
      -out leaf.crt -days 825 -extfile leaf.ext 2>/dev/null
    chmod 600 ca.key leaf.key
  )
fi
log "Applying TLS secret $NS/ldndrc-tls"
kubectl -n "$NS" create secret tls ldndrc-tls \
  --cert="$TLS_DIR/leaf.crt" --key="$TLS_DIR/leaf.key" \
  --dry-run=client -o yaml | kubectl apply -f - >/dev/null

# ------------------------------------------------ 4. trust CA in browser stores
if command -v certutil >/dev/null; then
  for db in "$HOME/.pki/nssdb" "$HOME/.local/share/pki/nssdb"; do
    [ -d "$db" ] || continue
    certutil -d "sql:$db" -D -n "LDNDRC Local CA" >/dev/null 2>&1 || true
    certutil -d "sql:$db" -A -t "C,," -n "LDNDRC Local CA" -i "$TLS_DIR/ca.crt" >/dev/null 2>&1 || true
  done
  log "CA trusted in NSS stores (restart the browser to pick it up)"
else
  warn "certutil not found; browsers will show a certificate warning"
fi

# -------------------------------- 5. recreate hostNetwork pod after IP change
PODIP=$(kubectl -n "$NS" get pods -l app.kubernetes.io/name=ldndrc-control-panel \
  -o jsonpath='{.items[0].status.podIP}' 2>/dev/null || true)
if [ "$PODIP" != "$IP" ]; then
  log "Control panel pod reports '$PODIP' -> recreating so it binds $IP"
  kubectl -n "$NS" delete pod -l app.kubernetes.io/name=ldndrc-control-panel --wait=false || true
fi
kubectl -n "$NS" rollout status deploy/ldndrc-control-panel --timeout=240s

# ------------------------------------------------ 6. Headlamp port-forward
if ss -ltn 2>/dev/null | grep -q ':8081 '; then
  log "Headlamp already listening on :8081"
else
  log "Starting Headlamp on :8081"
  setsid nohup kubectl -n "$NS" port-forward svc/ldndrc-headlamp 8081:80 \
    --address 0.0.0.0 >/tmp/headlamp-pf.log 2>&1 < /dev/null &
  sleep 4
fi

# ------------------------------------------------------------- 7. verify
log "Verification"
code() { curl -s -o /dev/null -w '%{http_code}' --cacert "$TLS_DIR/ca.crt" --max-time 8 "$1"; }
printf '  control  https://control.ros-platform.local/  -> %s\n' "$(code https://control.ros-platform.local/)"
for h in editor desktop gazebo; do
  printf '  %-8s https://%s.ros-platform.local/ -> %s (401 expected until login)\n' "$h" "$h" "$(code "https://$h.ros-platform.local/")"
done
printf '  headlamp http://%s:8081/                    -> %s\n' "$IP" "$(curl -s -o /dev/null -w '%{http_code}' --max-time 8 "http://$IP:8081/")"

log "Headlamp token:"
kubectl -n "$NS" create token ldndrc-headlamp --duration=24h
