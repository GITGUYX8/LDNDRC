# Checkpoint 46 — simulated guest joined; nested-cluster warnings fixed

## Result

The simulated second laptop is live as a real k3s agent inside Docker:

```text
ldndrc-1d307f47   Ready   role   172.17.0.2   v1.37.2+k3s1
```

The guest was registered through the panel, approved, received a short-lived
k3s ticket, installed `k3s-agent` inside the privileged Ubuntu container, and
was labeled by the panel watcher with:

```text
node-role.kubernetes.io/role=host
ldndrc/host=true
```

## Warnings investigated

### NVIDIA device plugin on the guest

The plugin was previously scheduled on every node. On the CPU-only guest it
reported:

```text
Incompatible strategy detected auto
No devices found. Waiting indefinitely.
```

The manifest now selects only `ldndrc/gpu=true` nodes. The real host `hari` is
labeled with that value; the guest is not. The host plugin is `1/1 Running`,
and the guest plugin pod is gone.

### Nested ServiceLB / Traefik

k3s ServiceLB tried to run its host-port 80/443 proxy on the Docker guest.
That produced `svclb-traefik` CrashLoopBackOff because nested iptables and
host-port ownership are not a useful ingress path for this simulation.

ServiceLB is now in allow-list mode: only `hari` has
`svccontroller.k3s.cattle.io/enablelb=true`. The guest no longer receives an
`svclb-traefik` pod; the host Traefik pod is `2/2 Running`.

### Metrics-server

The host could reach the guest kubelet directly, but a normal pod could not
cross Docker's bridge isolation to `172.17.0.2:10250`. UFW route rules alone
did not fix that nested path.

The packaged metrics-server manifest was durably adjusted on the k3s host:

- `hostNetwork: true`
- `dnsPolicy: ClusterFirstWithHostNet`
- scheduled on `hari`
- serving port changed from `10250` to `4443` to avoid the host kubelet

Proof:

```text
$ kubectl top nodes
NAME              CPU(cores)   CPU(%)   MEMORY(bytes)   MEMORY(%)
hari              1724m        14%      8273Mi          52%
ldndrc-1d307f47   1760m        14%      8263Mi          52%
```

Headlamp can now show resource metrics for both nodes.

## Current cluster state

- `hari`: Ready, GPU plugin Running, ServiceLB host
- `ldndrc-1d307f47`: Ready, CPU-only simulated guest
- no current CrashLoopBackOff, Error, or Pending pods
- the old warning events remain in Kubernetes event history; they are stale
  records from before the fixes, not current failures

## Code changes

- `manifests/nvidia-device-plugin.yaml`: GPU node selector
- `control-panel/internal/portal/assets/joining-cluster.sh`: passes the
  panel-issued `--node-name`, allowing the watcher to label the joined node
- `scripts/simulated-guest.sh` and `images/simulated-guest/Dockerfile`:
  reproducible systemd-enabled guest harness
- `docs/simulation-second-laptop.md`: status updated to live simulation

The host-local k3s metrics-server manifest and node labels are live-machine
configuration, not repository manifests.
