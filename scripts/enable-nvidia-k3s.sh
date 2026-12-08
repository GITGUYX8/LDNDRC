#!/usr/bin/env bash
# Enable GPU sharing for k3s on this host (run with sudo).
#
#   1. installs the NVIDIA Container Toolkit (Arch/Omarchy: pacman)
#   2. drops a containerd v3 fragment that registers the nvidia runtime
#      and makes it the default, so sessions (which already carry
#      NVIDIA_VISIBLE_DEVICES=all) get the GPU with no code change
#   3. restarts k3s (all pods resync; panel DBs live on a PVC since CP42)
#
# Why a fragment and not config.toml.tmpl: k3s >=1.31 generates containerd
# config `version = 3` and imports /var/lib/rancher/k3s/agent/etc/
# containerd/config-v3.toml.d/*.toml. The old CRI plugin id
# "io.containerd.grpc.v1.cri" is ignored by containerd 2.x, so a copied
# template with that id silently does nothing. The fragment uses the real
# plugin id: io.containerd.cri.v1.runtime.
#
# After this: apply manifests/nvidia-device-plugin.yaml, then flip
# SESSION_GPU_LIMIT to "1" in manifests/control-panel-deployment.yaml.
#
# Idempotent: skips pacman if the package is present, rewrites the
# fragment every run, and removes the legacy (ignored) config.toml.tmpl.
set -euo pipefail

# shellcheck source=scripts/lib.sh
. "$(dirname "${BASH_SOURCE[0]}")/lib.sh"

AGENT_ETC=/var/lib/rancher/k3s/agent/etc/containerd
DROPIN_DIR="${AGENT_ETC}/config-v3.toml.d"
DROPIN="${DROPIN_DIR}/99-nvidia.toml"

if ! command -v nvidia-ctk >/dev/null 2>&1; then
  echo "== installing nvidia-container-toolkit =="
  pacman -S --noconfirm --needed nvidia-container-toolkit
else
  echo "== nvidia-container-toolkit already installed =="
fi

# Older runs of this script wrote a template with a plugin id that
# containerd 2.x ignores. Remove it so k3s regenerates the base config.
if [ -f "${AGENT_ETC}/config.toml.tmpl" ]; then
  echo "== removing legacy config.toml.tmpl (wrong CRI plugin id) =="
  rm -f "${AGENT_ETC}/config.toml.tmpl"
fi

echo "== writing containerd v3 fragment: ${DROPIN} =="
mkdir -p "$DROPIN_DIR"
cat >"$DROPIN" <<'EOF'
# Added by LDNDRC scripts/enable-nvidia-k3s.sh — GPU sharing for sessions.
# nvidia-container-runtime is runc + the libnvidia-container prestart hook;
# the hook is a no-op unless the container sets NVIDIA_VISIBLE_DEVICES.

[plugins.'io.containerd.cri.v1.runtime'.containerd]
  default_runtime_name = "nvidia"

[plugins.'io.containerd.cri.v1.runtime'.containerd.runtimes.nvidia]
  privileged_without_host_devices = false
  runtime_type = "io.containerd.runc.v2"

[plugins.'io.containerd.cri.v1.runtime'.containerd.runtimes.nvidia.options]
  BinaryName = "/usr/bin/nvidia-container-runtime"
EOF

echo "== restarting k3s (pods resync; wait ~60s) =="
# Node name follows this host; k3s has a single local node.
restart_k3s_and_wait "${NODE:-$(hostname -s)}"

echo "== containerd default runtime =="
# crictl info pretty-prints JSON ("defaultRuntimeName": "runc").
k3s crictl info 2>/dev/null | grep -o '"defaultRuntimeName": *"[^"]*"' || true
echo "== done. next: kubectl apply -f manifests/nvidia-device-plugin.yaml =="
