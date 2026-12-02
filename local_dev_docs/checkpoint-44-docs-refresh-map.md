# Checkpoint 44 — Docs refresh to the Nov 2026 reality (map + simulation design)

## Why this chunk

`docs/roadmap.md` and `docs/project-journey-report.md` were last refreshed
on 2026-10-13 (`main@299702f`, CP39) and still showed the login fix and
R2-final as *left*. Both are live, the onboarding portal shipped after
the doc was written, and the hardware picture changed (the laptop has a
working RTX 4050). This chunk brings the done-vs-left map up to date and
records the new next step: a **simulated second laptop**.

## What the map says now (verified against the repo + live cluster)

| Item | Before (Oct 13) | Now |
|---|---|---|
| R3 login fix | 🔴 next | ✅ live (CP40, live matrix) |
| R2-final disk memory | 🔴 next | ✅ live (CP42; survived pod-delete *and* full reboot) |
| Onboarding portal | not in doc | ✅ live (CP41/43; counter proven on a real laptop) |
| Probes / restart storm | not in doc | ✅ root-caused + fixed (loopback pinning, 141-restart storm) |
| GPU sharing | 🔴 "later" | 🔴 **next** — RTX 4050 present, toolkit + plugin missing |
| Second-laptop join | 🔴 blocked on 2 laptops | 🟡 simulated design (`docs/simulation-second-laptop.md`) |
| Pretty 3D viewer | 🔴 next | 🔴 still next |

## Local investigation recorded

Hardware inventory (read-only): **NVIDIA RTX 4050 Max-Q (AD107M)**,
driver 615.78.08, CUDA 13.4; 12 cores; 15GB RAM (~7GB free); 359GB disk
free; `/dev/kvm` present but no qemu/libvirt; Docker installed; **no
nvidia-container-toolkit**, no device plugin; sessions select nodes via
`node-role.kubernetes.io/role: host`.

Also observed: the repo history was rewritten between sessions (same
commits, new hashes: `e5e9e68` CSRF, `ada72e1` R2-final, `734cd35`
portal), the portal deploy + captive-portal rig landed (CP43,
`tools/captive-portal`), and `README.md` holds an uncommitted
checkpoint-count/Contributing update from another session — left
untouched, not committed here.

## Files in this chunk

- `docs/roadmap.md` — full refresh: journey + system mermaid maps,
  R2/R3 marked done, portal added, GPU section (hardware + missing
  pieces), R5 simulation pointer, ops checklist (k3s disabled, DHCP
  reservation, orphan cleanup, session-status bug), new suggested order.
- `docs/project-journey-report.md` — header, now-vs-final table, system
  diagram (Fix/Memory green, Portal node, GPU node, Join amber), mind-map
  (portal + GPU), journey flowchart (CP40/42/43 inserted, YOU ARE HERE →
  Nov 2026), glossary (PVC, probe pinning, GPU sharing).
- `docs/simulation-second-laptop.md` — new: container-guest design, why
  not a VM, resource math, the three-link GPU chain, run book,
  acceptance criteria, risks.
- This checkpoint.

## What was *not* done here

No code, manifests, or live-stack changes. No push. The uncommitted
`README.md` and `control-panel/web/vite.config.ts` (temporary preview
proxy) were left alone.

## Next

1. GPU enablement (toolkit → device plugin → `SESSION_GPU_LIMIT=1` proof).
2. Build the simulated guest (`docs/simulation-second-laptop.md`).
3. Pretty 3D viewer slice.
4. Ops: `systemctl enable k3s`, DHCP reservation, orphan cleanup.
