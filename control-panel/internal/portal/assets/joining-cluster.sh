#!/usr/bin/env bash
# joining-cluster.sh — LDNDRC enrollment agent.
#
# Downloaded from the master laptop's onboarding portal
# (http://<master-ip>:8082/portal) while on the onboarding Wi-Fi.
#
# What it does:
#   1. Profiles this laptop — same hardware gates as ldndrc-join
#      (control-panel/internal/join/hardware.go):
#      >= 8 cores, >= 16 GB RAM, NVIDIA GPU => Host, otherwise Guest.
#   2. Finds the control panel: PANEL_URL env, then mDNS browse
#      (_ldndrc-master._tcp), then an interactive prompt.
#   3. Registers the device with the panel (POST /api/nodes/register).
#      Re-running is safe — the server deduplicates registrations by
#      hardware fingerprint, so you always get the same join request.
#   4. Polls GET /api/nodes/{id} until the instructor approves or
#      denies the request (status comes only from the server; this
#      script has no way to approve itself).
#   5. Approved Hosts are offered the K3s agent install (needs sudo +
#      internet for get.k3s.io — override K3S_INSTALL_URL for a local
#      mirror). Before the agent starts, the panel's LAN registry is
#      written into /etc/rancher/k3s/registries.yaml (docker.io mirror).
#   6. Approved Hosts pre-pull the session image from the LAN registry
#      while still on the onboarding Wi-Fi. The panel decides what to
#      pull (image + registry URL) and when the host's turn is
#      (can_pull / queue_position, IMAGE_PULL_CONCURRENCY slots), so a
#      classroom queues instead of stampeding the airtime. Decompress
#      happens inside containerd — the student never handles a file.
#      Best-effort: an older panel or no registry skips this cleanly.
#   7. All approved laptops are switched to the cluster Wi-Fi when
#      possible (nmcli), else given manual instructions.
#
# Network access itself is controlled by the gateway/cluster router —
# approval in the panel is the paperwork, not the firewall.
#
# Usage:
#   joining-cluster.sh              full enrollment flow
#   joining-cluster.sh --detect-only  print the detection lines and exit
#                                     (CI regression check, no network)
#
# Environment:
#   PANEL_URL       e.g. http://192.168.4.1:8082 (skips mDNS/prompt)
#   JOIN_KEY        shared enrollment key, if the panel requires one
#   CLUSTER_SSID    cluster Wi-Fi network to switch to after approval
#   ENROLL_TIMEOUT  seconds to wait for approval (default 600)
#   K3S_INSTALL_URL k3s installer (default https://get.k3s.io)
#   IMAGE_PULL_TIMEOUT  max seconds for the session image pull (default 3600)
#   IMAGE_PULL_WAIT     max seconds to wait for a pull slot (default 1800)
# Testing on one machine (see test-joining.sh): TEST_CPU TEST_RAM TEST_GPU
# TEST_HOSTNAME (different fingerprint → separate join request)
set -euo pipefail

TAG="[joining-cluster]"

JOINED=0   # set to 1 once the K3s agent is installed
# Defaults for env the user may not set (set -u makes bare references fatal).
ENROLL_TIMEOUT="${ENROLL_TIMEOUT:-600}"

log() { printf '%s %s\n' "$TAG" "$*"; }
die() { log "ERROR: $*"; exit 1; }

# --- JSON helpers (jq when present, flat-JSON fallback otherwise) -------
json_str() {
    # json_str <json> <key>: value of a flat JSON field; empty when absent.
    local json=$1 key=$2 v="" line
    if command -v jq >/dev/null 2>&1; then
        v=$(printf '%s' "$json" | jq -r --arg k "$key" '.[$k] // empty' 2>/dev/null || true)
        if [ -n "$v" ]; then
            printf '%s\n' "$v"
            return 0
        fi
        # jq parsed the document fine and the key is absent/empty — do
        # not let a malformed response fall through to the weak parser.
        if printf '%s' "$json" | jq -e . >/dev/null 2>&1; then
            return 0
        fi
    fi
    line=$(printf '%s' "$json" | tr ',{}' '\n\n ' | tr -d '"' | grep -E "^${key}:" | head -n 1 || true)
    # Trim trailing whitespace: the key may be the LAST one in the flat JSON
    # (Go sorts map keys alphabetically), and the closing brace becomes a
    # trailing space — "approved " never matched "approved)" (seen live).
    [ -n "$line" ] && printf '%s\n' "$line" | cut -d: -f2- | sed 's/[[:space:]]*$//'
    return 0
}

# --- Hardware detection (mirrors the ldndrc-join gate table, TEST_* overridable) ---
CPU=0 RAM_GB=0 HAS_GPU=0 IS_HOST=0
OS=$(uname -s 2>/dev/null || echo linux)
ARCH=$(uname -m 2>/dev/null || echo unknown)

if [ -n "${TEST_CPU:-}" ]; then CPU=$TEST_CPU
elif command -v nproc >/dev/null 2>&1; then CPU=$(nproc)
elif command -v sysctl >/dev/null 2>&1; then CPU=$(sysctl -n hw.ncpu 2>/dev/null || echo 0)
fi

if [ -n "${TEST_RAM:-}" ]; then RAM_GB=$TEST_RAM
elif [ -r /proc/meminfo ]; then
    RAM_GB=$(( $(grep MemTotal /proc/meminfo | awk '{print $2}') / 1024 / 1024 ))
elif command -v sysctl >/dev/null 2>&1; then
    RAM_GB=$(( $(sysctl -n hw.memsize 2>/dev/null || echo 0) / 1024 / 1024 / 1024 ))
fi

if [ -n "${TEST_GPU:-}" ]; then
    if [ "$TEST_GPU" = "none" ]; then HAS_GPU=0; else HAS_GPU=1; fi
elif command -v lspci >/dev/null 2>&1; then
    HAS_GPU=$(lspci 2>/dev/null | grep -c -i -E 'vga|3d|nvidia' || true)
    [ -n "$HAS_GPU" ] || HAS_GPU=0
fi

if [ "$CPU" -ge 8 ] && [ "$RAM_GB" -ge 16 ] && [ "$HAS_GPU" -ge 1 ]; then
    IS_HOST=1
fi

detected_line() {
    log "Detected: CPU=${CPU} cores, RAM=${RAM_GB}GB, GPU=$([ "$HAS_GPU" -ge 1 ] && echo yes || echo no)"
}
decision_line() {
    if [ "$IS_HOST" -eq 1 ]; then
        log "High-end laptop detected. Profile: HOST (compute contributor)."
    else
        log "Profile: GUEST (browser-only thin client). Registering anyway — the instructor sees every laptop."
    fi
}

# --- Find the control panel ---------------------------------------------
# Probes a candidate panel URL: the panel answers /healthz with 200.
probe_panel() {
    [ -n "$1" ] || return 1
    # -k: the panel serves the locally-issued CA; the probe is only a
    # reachability check, and joining laptops do not have the CA yet.
    curl -sk -m 3 -o /dev/null -w '%{http_code}' "$1/healthz" 2>/dev/null | grep -q '^200$'
}

discover_master() {
    if [ -n "${PANEL_URL:-}" ]; then
        printf '%s\n' "${PANEL_URL%/}"
        return 0
    fi
    if command -v avahi-browse >/dev/null 2>&1; then
        local out ip port
        out=$(avahi-browse -r -t _ldndrc-master._tcp 2>/dev/null || true)
        ip=$(printf '%s\n' "$out" | sed -n 's/.*address = \[\([0-9.]*\)\].*/\1/p' | head -n 1)
        port=$(printf '%s\n' "$out" | sed -n 's/.*port = \[\([0-9]*\)\].*/\1/p' | head -n 1)
        if [ -n "$ip" ]; then
            printf 'http://%s:%s\n' "$ip" "${port:-8082}"
            return 0
        fi
    fi
    # Layered fallbacks (each verified against /healthz) so the script
    # never has to ask on the networks it is designed for:
    # 1. the cluster-network domain (works after the Wi-Fi switch)
    # 2. the onboarding hotspot's default gateway — the master hosts the AP
    # 3. the master's mDNS hostname
    local gw cand
    for cand in "https://control.ros-platform.local" \
        "http://$(ip route 2>/dev/null | awk '/default/ {print $3; exit}'):8082" \
        "http://ldndrc-master.local:8082"; do
        [ -n "$cand" ] || continue
        if probe_panel "$cand"; then
            log "Panel found at $cand"
            printf '%s\n' "$cand"
            return 0
        fi
    done
    return 1
}

# --- Register (retries; server-side idempotency makes re-runs safe) -----
# Sets REG_BODY (global) to the registration JSON; diagnostics go to
# stdout — never capture log() output with command substitution.
register() {
    local attempt resp code body hn
    hn="${TEST_HOSTNAME:-$(hostname 2>/dev/null || echo laptop)}"  # RFC 952 hostnames are JSON-safe; keep it that way
    hn=$(printf '%s' "$hn" | tr -c 'A-Za-z0-9._-' '_')
    local payload
    payload=$(printf '{"hostname":"%s","os":"%s","arch":"%s","cpu":%d,"ram_gb":%d,"gpu":"%s","join_key":"%s"}' \
        "$hn" "$OS" "$ARCH" "$CPU" "$RAM_GB" \
        "$([ "$HAS_GPU" -ge 1 ] && echo nvidia || echo none)" "${JOIN_KEY:-}")

    for attempt in 1 2 3; do
        resp=$(curl -sS $CURL_TLS -m 10 -w '\n%{http_code}' -X POST \
            -H 'Content-Type: application/json' -d "$payload" \
            "$PANEL_URL/api/nodes/register" 2>&1) || {
            log "register attempt $attempt failed: $(printf '%s' "$resp" | head -n 1)"
            sleep "$((attempt * 2))"
            continue
        }
        code=$(printf '%s\n' "$resp" | tail -n 1)
        body=$(printf '%s\n' "$resp" | sed '$d')
        case "$code" in
            200 | 201)
                REG_BODY=$body
                return 0
                ;;
            403) die "join key rejected — ask the instructor for the JOIN_KEY value" ;;
            429) log "rate limited, waiting 10s"; sleep 10 ;;
            *) log "register attempt $attempt: HTTP $code"; sleep "$((attempt * 2))" ;;
        esac
    done
    log "ERROR: could not register after 3 attempts — check the panel URL ($PANEL_URL)"
    return 1
}

# --- Wait for the instructor's decision ---------------------------------
# Sets POLL_BODY (global) on success. Polls parse every response body —
# an approved node answers 503 while the join/token service is not
# wired (e.g. K3S_JOIN_URL unset), and dropping `-f` errors would mean
# never noticing the approval at all.
wait_approval() {
    local deadline=$((SECONDS + ENROLL_TIMEOUT)) code status resp
    while [ "$SECONDS" -lt "$deadline" ]; do
        if ! resp=$(curl -sS $CURL_TLS -m 10 -w '\n%{http_code}' "$PANEL_URL/api/nodes/$NODE_ID" 2>/dev/null); then
            sleep 5
            continue
        fi
        code=$(printf '%s\n' "$resp" | tail -n 1)
        POLL_BODY=$(printf '%s\n' "$resp" | sed '$d')
        case "$code" in
            200)
                status=$(json_str "$POLL_BODY" status)
                case "$status" in
                    pending)
                        log "Waiting for instructor approval… (Ctrl-C keeps the request pending)"
                        sleep 5
                        ;;
                    approved | joined)
                        return 0
                        ;;
                    denied)
                        log "DENIED by the instructor: $(json_str "$POLL_BODY" reason)"
                        return 1
                        ;;
                    expired)
                        log "Request expired — run this script again to re-request access."
                        return 1
                        ;;
                    *) sleep 5 ;;
                esac
                ;;
            404)
                log "Request no longer exists — run this script again to re-register."
                return 1
                ;;
            *)
                # 429 rate limit, 5xx transient panel trouble: keep polling.
                # Exception: an approved node answers 503 with one of these
                # bodies while the join/token service is not wired up
                # (minter missing or K3S_JOIN_URL unset). The approval
                # itself is real — proceed with the network switch and
                # tell the student what is missing.
                case "$(json_str "$POLL_BODY" error)" in
                    "join service unavailable" | "join URL not configured")
                        log "APPROVED — but the panel cannot mint a join token yet (join service not configured). The instructor should check K3S_JOIN_URL."
                        return 0
                        ;;
                    *) log "Panel: HTTP $code ($(json_str "$POLL_BODY" error)) — retrying…"; sleep 5 ;;
                esac
                ;;
        esac
    done
    log "Timed out after ${ENROLL_TIMEOUT}s — your request stays pending; re-run this script to check again."
    return 1
}

# --- Approved Hosts: install the K3s agent ------------------------------
join_k3s() {
    # The approving poll carries k3s_url + k3s_token once the panel
    # mints them (server-side; the script never fabricates them).
    local k3s_url k3s_token node_name answer
    # Already joined (re-run on a joined laptop): no token payload comes
    # with the joined response — but the image may still be missing (a
    # failed pre-pull), so fix the mirror and let pre_pull retry.
    if [ "$(json_str "$POLL_BODY" status)" = joined ]; then
        log "Already joined as a Host — ensuring the registry mirror and image cache…"
        write_registries_yaml
        JOINED=1
        return 0
    fi
    # Rejected as host but admitted as a guest: the poll carries role=guest
    # and deliberately NO k3s credentials. Confirm the admission so the
    # console shows the machine joined, and stop before any k3s install.
    if [ "$(json_str "$POLL_BODY" role)" = guest ]; then
        log "Admitted as a GUEST (browser-only) — the host role was not granted."
        curl -sS $CURL_TLS -m 10 -X POST "$PANEL_URL/api/nodes/$NODE_ID/confirm-join" >/dev/null 2>&1 || true
        log "You are on the cluster as a Guest — open the control panel in your browser."
        return 0
    fi
    # Idempotency guards, before any installer download:
    # - this laptop already runs the k3s SERVER → it is the master
    #   itself; never put an agent on top of it.
    # - a previous session left the agent running → do not re-run the
    #   k3s installer over an active agent.
    if systemctl is-active --quiet k3s 2>/dev/null; then
        log "This laptop already runs the k3s server (the cluster master) — skipping the agent install."
        sig_resource "k3s-agent" present "k3s server running (this is the master)"
        write_registries_yaml
        JOINED=1
        return 0
    fi
    if systemctl is-active --quiet k3s-agent 2>/dev/null; then
        log "K3s agent already running from a previous session — skipping the installer."
        sig_resource "k3s-agent" present "agent already running (install skipped)"
        write_registries_yaml
        JOINED=1
        return 0
    fi
    k3s_url=$(json_str "$POLL_BODY" k3s_url)
    k3s_token=$(json_str "$POLL_BODY" k3s_token)
    # The panel watches for its own node name (ldndrc-<id>) before it can
    # label the node role=host. Without --node-name the agent would use the
    # laptop hostname and the watcher would never match it.
    node_name=$(json_str "$POLL_BODY" node_name)
    if [ -z "$k3s_url" ] || [ -z "$k3s_token" ]; then
        log "Join token not minted yet — re-run this script in a minute to join."
        return 0
    fi
    printf '%s Join the K3s cluster as a compute Host now? [y/N] ' "$TAG" >&2
    if [ -t 0 ] && read -r answer && printf '%s' "$answer" | grep -qi '^y'; then
        write_registries_yaml
        sig_resource "registry-mirror" done "mirror configured"
        sig_resource "k3s-agent" installing "installing k3s agent"
        log "Installing K3s agent from ${K3S_INSTALL_URL:-https://get.k3s.io} (needs sudo)…"
        if [ "$(id -u)" -eq 0 ]; then
            curl -fsSL "${K3S_INSTALL_URL:-https://get.k3s.io}" | K3S_URL="$k3s_url" K3S_TOKEN="$k3s_token" sh -s - agent --node-name "$node_name"
        else
            curl -fsSL "${K3S_INSTALL_URL:-https://get.k3s.io}" | sudo -E K3S_URL="$k3s_url" K3S_TOKEN="$k3s_token" sh -s - agent --node-name "$node_name"
        fi
        JOINED=1
        sig_resource "k3s-agent" done "agent installed and running"
        log "K3s agent installed — the instructor console will show this laptop as joined."
    else
        log "Skipped cluster join. Re-run this script later, or use the ldndrc-join tool."
    fi
}

# --- LAN registry: mirror config + queued image pre-pull -----------------
# The panel tells the host what to pull (image + registry) and when its
# turn is. Everything here is best-effort: an older panel (fields absent)
# or a missing registry degrades to the old behavior, never a hard stop.

write_registries_yaml() {
    # Must exist BEFORE the agent's first start — k3s only reads it at boot.
    # /etc/rancher/k3s does not exist on a fresh laptop (the k3s installer
    # creates it later), so create it — tee cannot (seen live 2026-12-06).
    local reg_url
    reg_url=$(json_str "$POLL_BODY" registry)
    [ -n "$reg_url" ] || return 0
    # Idempotency: an existing mirror pointing at the same URL is left alone.
    if [ -s /etc/rancher/k3s/registries.yaml ] \
        && grep -q "\"$reg_url\"" /etc/rancher/k3s/registries.yaml 2>/dev/null; then
        log "Registry mirror already configured for $reg_url — skipping."
        sig_resource "registry-mirror" present "already configured"
        return 0
    fi
    sudo mkdir -p /etc/rancher/k3s 2>/dev/null || true
    if printf 'mirrors:\n  docker.io:\n    endpoint:\n      - "%s"\n' "$reg_url" \
        | sudo tee /etc/rancher/k3s/registries.yaml >/dev/null 2>&1; then
        log "Registry mirror configured: docker.io -> $reg_url"
    else
        log "Could not write /etc/rancher/k3s/registries.yaml — the image will pull over the internet, or fail without the registry."
        return 0
    fi
    # Re-run on an already-joined laptop: the agent must restart to read it.
    if sudo systemctl is-active --quiet k3s-agent 2>/dev/null; then
        log "K3s agent already running — restarting it to pick up the registry mirror…"
        sudo systemctl restart k3s-agent 2>/dev/null \
            || log "Restart failed — run manually: sudo systemctl restart k3s-agent"
    fi
}

wait_pull_slot() {
    # Blocks until the panel grants a pull slot (can_pull) or the wait
    # budget runs out. No can_pull field (older panel) passes straight
    # through so the pull is attempted anyway.
    local deadline=$((SECONDS + ${IMAGE_PULL_WAIT:-1800})) resp code body can pos
    deadline=$(( deadline > 60 ? deadline : 60 ))
    while [ "$SECONDS" -lt "$deadline" ]; do
        if ! resp=$(curl -sS $CURL_TLS -m 10 -w '\n%{http_code}' "$PANEL_URL/api/nodes/$NODE_ID" 2>/dev/null); then
            sleep 5
            continue
        fi
        code=$(printf '%s\n' "$resp" | tail -n 1)
        body=$(printf '%s\n' "$resp" | sed '$d')
        [ "$code" = 200 ] || { sleep 5; continue; }
        can=$(json_str "$body" can_pull)
        case "$can" in
            "") log "Panel has no pull queue yet — attempting the pull anyway."; return 0 ;;
            true) return 0 ;;
            false)
                pos=$(json_str "$body" queue_position)
                log "Image pull queue busy — waiting for a slot (position ${pos:-?})…"
                sleep 10
                ;;
        esac
    done
    log "Waited ${IMAGE_PULL_WAIT}s for a pull slot — attempting the pull anyway."
}

report_pull() {
    curl -sS $CURL_TLS -m 10 -X POST -H 'Content-Type: application/json' \
        -d "{\"event\":\"$1\",\"progress\":${2:-0}}" \
        "$PANEL_URL/api/nodes/$NODE_ID/pull-status" >/dev/null 2>&1 || true
}

# --- Resource checklist: idempotent "already present vs installing" ------
# Every onboarding step reports what the laptop already had (present —
# the step is skipped) vs what is installing/done/failed right now, so
# the instructor watches exactly what is being distributed.

sig_resource() { # name state detail
    [ -f "$RES_FILE" ] || : > "$RES_FILE" 2>/dev/null || return 0
    awk -F'\t' -v n="$1" -v s="$2" -v d="$3" '
        $1 == n { print n "\t" s "\t" d; seen = 1; next }
        NF { print }
        END { if (!seen) print n "\t" s "\t" d }
    ' "$RES_FILE" > "$RES_FILE.tmp" 2>/dev/null && mv "$RES_FILE.tmp" "$RES_FILE" || true
    report_resources
}

report_resources() {
    payload=$(awk -F'\t' '
        NF >= 2 {
            d = $3
            gsub(/"/, "", d)
            row = "{\"name\":\"" $1 "\",\"state\":\"" $2 "\",\"detail\":\"" d "\"}"
            if (!first) { o = o ","; first = 0 }
            o = o row
        }
        END { print o }
        ' "$RES_FILE" 2>/dev/null)
    curl -sS $CURL_TLS -m 10 -X POST -H 'Content-Type: application/json' \
        -d "{\"resources\":[${payload}]}" \
        "$PANEL_URL/api/nodes/$NODE_ID/resources" >/dev/null 2>&1 || true
}

detect_resources() {
    : > "$RES_FILE" 2>/dev/null || return 0
    if command -v nvidia-smi >/dev/null 2>&1; then
        drv=$(nvidia-smi --query-gpu=driver_version --format=csv,noheader 2>/dev/null | head -1)
        sig_resource "nvidia-driver" present "driver ${drv:-detected}"
        if command -v nvidia-ctk >/dev/null 2>&1; then
            sig_resource "nvidia-container-toolkit" present "already configured"
        else
            sig_resource "nvidia-container-toolkit" waiting "not installed yet"
        fi
    else
        sig_resource "nvidia-driver" skipped "no NVIDIA hardware"
        sig_resource "nvidia-container-toolkit" skipped "no NVIDIA hardware"
    fi
    if command -v k3s >/dev/null 2>&1 && systemctl is-active k3s-agent >/dev/null 2>&1; then
        sig_resource "k3s-agent" present "agent already running"
    elif command -v k3s >/dev/null 2>&1 && systemctl is-active k3s >/dev/null 2>&1; then
        sig_resource "k3s-agent" present "k3s server running (this is the master)"
    else
        sig_resource "k3s-agent" waiting "not installed yet"
    fi
    if [ -s /etc/rancher/k3s/registries.yaml ]; then
        sig_resource "registry-mirror" present "mirror configured"
    else
        sig_resource "registry-mirror" waiting "not configured yet"
    fi
    if [ -n "$(nmcli -t -s general 2>/dev/null | head -1)" ] && nmcli connection show 2>/dev/null | grep -q "$CLUSTER_SSID"; then
        sig_resource "cluster-wifi" present "profile saved"
    else
        sig_resource "cluster-wifi" waiting "not configured yet"
    fi
    sig_resource "session-image" waiting "pull happens after the join"
}

# Live transparency: while anything is installing (transfers included),
# post the snapshot every 15s so the master watches it move.
res_poller_pid=""
start_resource_poller() {
    (
        while :; do
            sleep 15
            if grep -q "installing" "$RES_FILE" 2>/dev/null; then
                report_resources
            fi
        done
    ) & res_poller_pid=$!
}
stop_resource_poller() {
    [ -n "$res_poller_pid" ] && kill "$res_poller_pid" 2>/dev/null || true
    report_resources
}

pre_pull() {
    [ "$JOINED" -eq 1 ] || { log "Not joined to the cluster — skipping image pre-pull."; return 0; }
    local image reg_url waited
    image=$(json_str "$POLL_BODY" image)
    reg_url=$(json_str "$POLL_BODY" registry)
    if [ -z "$image" ] || [ -z "$reg_url" ]; then
        log "No image/registry announced by the panel — skipping pre-pull (the image can be pulled later)."
        return 0
    fi
    log "Session image to cache: $image (from $reg_url)"
    # Idempotency: skip the whole multi-GB download when a previous
    # session already cached the image. Checked BEFORE the slot wait so a
    # host that has the image never queues for a pull slot at all.
    if sudo k3s ctr -n k8s.io images ls 2>/dev/null | grep -q "$image"; then
        log "Session image already cached — skipping the download entirely."
        report_pull done
        sig_resource "session-image" present "already cached"
        return 0
    fi
    wait_pull_slot
    report_pull started
    sig_resource "session-image" installing "transferring"
    # containerd comes up with the agent; give it a minute.
    waited=0
    while [ ! -S /run/k3s/containerd/containerd.sock ] && [ "$waited" -lt 60 ]; do
        sleep 5
        waited=$((waited + 5))
    done
    if [ ! -S /run/k3s/containerd/containerd.sock ]; then
        log "containerd socket not found — cannot pre-pull now; the first session will pull instead."
        report_pull failed
        return 0
    fi
    log "Pulling $image — the Instructor console shows live progress. Expect minutes over Wi-Fi."
    pull_ok=0
    # ctr (unlike crictl) prints per-layer progress we can parse, so the
    # console's progress ring can fill while the image transfers.
    pull_log="${TMPDIR:-/tmp}/ldndrc-pull-${NODE_ID}.log"
    : > "$pull_log"
    if command -v timeout >/dev/null 2>&1; then
        sudo timeout "${IMAGE_PULL_TIMEOUT:-3600}" k3s ctr -n k8s.io images pull "$image" >"$pull_log" 2>&1 &
    else
        sudo k3s ctr -n k8s.io images pull "$image" >"$pull_log" 2>&1 &
    fi
    pull_pid=$!
    elapsed=0
    reported=-1
    while kill -0 "$pull_pid" 2>/dev/null; do
        sleep 10
        elapsed=$((elapsed + 10))
        # layer-weighted progress: digests seen vs digests marked done
        pct=$(awk '
            /layer-sha256:|manifest-sha256:|index-sha256:/ {
                dig = $1
                total[dig] = 1
                if ($0 ~ /done/) done[dig] = 1
            }
            END {
                t = 0; d = 0
                for (k in total) { t++; if (k in done) d++ }
                if (t > 0) printf "%d", (100 * d) / t
            }' "$pull_log")
        if [ -n "$pct" ] && [ "$pct" != "$reported" ]; then
            reported=$pct
            report_pull progress "$pct"
            log "pulling… ${pct}% of layers cached (${elapsed}s)"
        else
            log "still pulling… ${elapsed}s elapsed"
        fi
    done
    if wait "$pull_pid"; then
        pull_ok=1
    fi
    if [ "$pull_ok" -eq 1 ]; then
        report_pull done
        sig_resource "session-image" done "image cached"
        log "Image cached on this laptop — sessions start without downloading."
    else
        report_pull failed
        sig_resource "session-image" failed "pull failed or timed out"
        log "Image pull failed or timed out — re-run this script later, or let the first session pull it."
    fi
    return 0
}

# --- Switch to the cluster network --------------------------------------
switch_wifi() {
    local ssid="${CLUSTER_SSID:-}"
    if [ -z "$ssid" ] && [ -t 0 ]; then
        printf '%s Cluster Wi-Fi name (Enter to skip and switch manually): ' "$TAG" >&2
        read -r ssid
    fi
    if [ -z "$ssid" ]; then
        log "Manual step: switch Wi-Fi to the cluster network (ask the instructor for its name/password)."
        return 0
    fi
    if command -v nmcli >/dev/null 2>&1; then
        if nmcli --ask device wifi connect "$ssid"; then
            log "Connected to '$ssid'."
            return 0
        fi
        log "Could not switch automatically — connect to '$ssid' manually."
        return 1
    fi
    log "No nmcli found — connect to '$ssid' manually (e.g. desktop network menu)."
    return 0
}

main() {
    command -v curl >/dev/null 2>&1 || die "curl is required (sudo apt install curl)"
    detected_line
    decision_line

    if ! PANEL_URL=$(discover_master); then
        printf '%s Master panel URL (ask the instructor, e.g. http://192.168.4.1:8082): ' "$TAG" >&2
        read -r PANEL_URL
        [ -n "$PANEL_URL" ] || die "no panel URL given"
        PANEL_URL="${PANEL_URL%/}"
    fi
    # The panel serves the locally-issued CA (not in public trust stores);
    # joining laptops therefore opt out of TLS verification for the panel
    # API only when the panel URL is https.
    CURL_TLS=""
    case "$PANEL_URL" in
        https:*) CURL_TLS="-k" ;;
    esac
    log "Control panel: $PANEL_URL"

    if ! register; then
        exit 1
    fi
    NODE_ID=$(json_str "$REG_BODY" id)
    [ -n "$NODE_ID" ] || { log "ERROR: registration response had no node id: $REG_BODY"; exit 1; }
    log "Registered as node $NODE_ID (status: $(json_str "$REG_BODY" status))."

    # per-node scratch paths (set -u: only after NODE_ID exists)
    RES_FILE="${TMPDIR:-/tmp}/ldndrc-res-${NODE_ID}.tsv"

    detect_resources
    start_resource_poller

    if ! wait_approval; then
        exit 1
    fi
    log "APPROVED!"

    if [ "$IS_HOST" -eq 1 ]; then
        join_k3s
        # Pre-pull while still on the onboarding Wi-Fi — the master's
        # registry address is guaranteed reachable here; the cluster
        # network may be a different subnet.
        pre_pull
    fi
    switch_wifi || true

    stop_resource_poller
    log "Done. Once on the cluster network, open http://control.ros-platform.local"
}

case "${1:-}" in
    --detect-only)
        detected_line
        decision_line
        exit 0
        ;;
    "") main ;;
    *) die "usage: joining-cluster.sh [--detect-only]" ;;
esac
