# Simulated Second Laptop — joining the cluster from inside the master

> **Status:** simulated join live (CP46); GPU passthrough and guest ingress
> remain intentionally out of scope for this CPU-only rehearsal.
> **Why:** R5's "install proof" is blocked on a second physical machine.
> This design fakes that machine on this same laptop, using Docker, so the
> whole join flow can be rehearsed end-to-end — scripts, TUI, approval,
> agent install, node label, session scheduling — before real hardware.

## The idea

The joining laptop becomes a **k3s agent running in a privileged Docker
container** on `hari`:

```
hari (master, 192.168.1.42)                docker bridge (172.x)
┌───────────────────────────────┐         ┌──────────────────────────┐
│ k3s server :6443              │◄──6443──│ "guest laptop" container │
│ control panel :8082           │         │  its own filesystem      │
│ containerd (host)             │         │  its own containerd      │
│ docker daemon                 │         │  runs ldndrc-join +      │
│                               │         │  installs k3s agent      │
└───────────────────────────────┘         └──────────────────────────┘
```

What this faithfully simulates:

| Real second laptop | Container guest |
|---|---|
| Its own disk/OS tree | Container image (ubuntu/arch base) |
| Its own kubelet + containerd | k3s agent inside the container (nested containerd) |
| Distinct node identity | Own node name (`ldndrc-guest`), own kubelet certs |
| Runs the real join flow | Same `ldndrc-join` / `join-cluster.sh`, registers, waits for approval |
| Schedules its own session pods | Pods run *inside* the container's containerd |
| Needs sudo for the agent | Container runs privileged — "sudo" is implicit |

What it does **not** simulate: mDNS hearing over the LAN (Docker NAT eats
multicast) — that is exactly why the join tool has the typed `MASTER_IP`
path. Also not simulated: Windows/WSL2, a flaky real Wi-Fi, and a truly
separate set of resources.

## Why a container, not a VM

- `/dev/kvm` exists, but qemu/libvirt are not installed; a VM adds ~1h of
  setup and a second network stack.
- The RTX 4050 is a **mobile dGPU with no vfio isolation set up** — GPU
  passthrough into a VM on a hybrid-graphics laptop is the risky dead end.
  A privileged container can reach the GPU through the host's driver stack.
- Docker is already installed and the k3s agent-in-container pattern is
  documented upstream (`rancher/k3s` image, `K3S_URL` + `K3S_TOKEN`).

## Resource math (this laptop today)

| Resource | Have | Guest needs | Verdict |
|---|---|---|---|
| CPU | 12 cores (8 in use by host+7 sessions) | 2–4 | OK |
| RAM | 15GB total, ~7GB free | agent ~0.5GB + session pod 2Gi request/4Gi limit | **Tight** — close 2–3 orphan sessions first |
| Disk | 359GB free | agent ~300MB + workspace image 10.8GB imported into guest containerd | Plenty |
| GPU | RTX 4050, driver 615.78, CUDA 13.4 | passthrough chain (see below) | **Blocked on toolkit** |
| Network | Wi-Fi `.42` | reach `:6443` + panel `:8082` | OK via bridge NAT + typed MASTER_IP |

## GPU chain (the real gap)

GPU inside the guest requires **three** links, none of which exist yet:

1. **NVIDIA Container Toolkit on the host** (`nvidia-ctk`) + containerd
   runtime config → Docker `--gpus all` works.
2. **The k3s agent's inner containerd** configured with the nvidia runtime
   → it can start GPU containers.
3. **NVIDIA device plugin** in the cluster → the node advertises
   `nvidia.com/gpu`, so `SESSION_GPU_LIMIT=1` pods can schedule.

Order of work: host toolkit → host k3s device plugin (GPU sessions on
`hari` itself) → guest chain → session-on-guest with GPU.

## Run book (when built)

```bash
# 1. guest "laptop" (privileged, own hostname, joins the LAN via NAT)
docker run -d --name ldndrc-guest --privileged --hostname guest \
  -v /sys/fs/cgroup:/sys/fs/cgroup:rw --cgroupns=host ubuntu:24.04 sleep infinity

# 2. run the REAL join flow inside it (typed MASTER_IP — the designed path)
docker exec -it ldndrc-guest bash
#   -> ldndrc-join  (or join-cluster.sh)  with MASTER_IP=192.168.1.42
#   -> register -> operator approves in Admin -> ticket -> agent install

# 3. verify the node and schedule onto it
kubectl get nodes -l node-role.kubernetes.io/role=host
kubectl -n ldndrc get pods -o wide          # session lands on ldndrc-guest
```

## Acceptance ("done looks like")

1. Container guest registers; Admin shows it; deny path returns a clean
   status-only message.
2. Approve → ticket → agent installs **inside the container** → node
   registers and is labeled `role=host`.
3. Launch a session → pod schedules **on the guest node**, reaches
   `Running`, editor 200 through the gateway.
4. (After GPU chain) same session with `SESSION_GPU_LIMIT=1` reports
   `nvidia-smi` inside the pod.

## Known risks

- Nested containerd + cgroup delegation is fiddly; expect one debugging
  round on `--cgroupns=host` + `systemd` inside the container.
- RAM pressure: a 10.8GB image × inner containerd snapshot + pod memory.
  Mitigation: close orphan sessions, or import a slim tag for the guest.
- The guest is ephemeral by design: deleting the container is the
  "student unplugged their laptop" test.
