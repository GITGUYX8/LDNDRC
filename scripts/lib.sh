#!/usr/bin/env bash
# lib.sh — helpers shared by the LDNDRC scripts in this directory.
#
# Source it, do not run it:
#   . "$(dirname "${BASH_SOURCE[0]}")/lib.sh"
#
# Every helper is bash-only and safe under `set -euo pipefail`. None of them
# escalates privileges on its own: they run the same thing the caller would
# run, so a script already running as root stays root and a script started as
# a normal user gets sudo only for the step that needs it.
#
# Functions here print to stdout so callers keep their own log format; fatal
# messages go to stderr.

# detect_lan_ip — print the LAN address that carries the default route.
# Reads the routing table only (`ip route get` sends no packets, unlike a
# ping-based probe). Returns 1 when there is no default route; callers decide
# whether that is fatal.
detect_lan_ip() {
  ip -4 route get 1.1.1.1 2>/dev/null | grep -oP 'src \K\S+' || return 1
}

# need_cmd <cmd...> — fail fast, with the fix, when a required command is
# missing from PATH.
need_cmd() {
  local cmd
  local missing=()
  for cmd in "$@"; do
    command -v "$cmd" >/dev/null 2>&1 || missing+=("$cmd")
  done
  if [ "${#missing[@]}" -ne 0 ]; then
    echo "ERROR: missing required command(s): ${missing[*]}" >&2
    echo "Install them with your package manager (or add them to PATH), then re-run." >&2
    exit 1
  fi
}

# restart_k3s_and_wait <node> — restart the local k3s service, then block
# until <node> reports Ready (240s budget).
# Uses sudo only when not already root. Falls back to `k3s kubectl` because a
# sudo run often loses the invoking user's PATH (mise/kubectl installs), while
# k3s ships kubectl plus its own kubeconfig.
restart_k3s_and_wait() {
  local node=${1:?usage: restart_k3s_and_wait <node>}
  local sudo=""
  if [ "$(id -u)" -ne 0 ]; then
    sudo="sudo"
  fi
  $sudo systemctl restart k3s
  if command -v kubectl >/dev/null 2>&1; then
    kubectl wait --for=condition=Ready "node/$node" --timeout=240s
  else
    k3s kubectl wait --for=condition=Ready "node/$node" --timeout=240s
  fi
}
