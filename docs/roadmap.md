# LDNDRC Roadmap — What Is Built, What Is Left (Plain-English Tracker)

> Companion to `docs/project-journey-report.md` (the friendly front door:
> final-vs-now, mind-map, architecture with brackets, decision graph) and
> `local_dev_docs/detailed-project-report.md` (technical appendix).
> **§1 is the map** (green = works today, amber = half-ready, red = left).
> **§2 explains each leftover** in build order, in simple words.
> **§3 is the suggested order** with sizes. Mermaid renders on GitHub/GitLab;
> a plain-text fallback follows each diagram.
>
> **Last updated:** 2026-11-28 · `main@758cfdf` + this refresh
> (R1–R6 shipped; login fix, full-disk memory, onboarding portal and
> captive-portal rig all live; CP01–CP44).

## 1. The Map

### 1a. Journey (how we got here — plain names)

```mermaid
flowchart LR
    classDef done fill:#1d5c2e,stroke:#3ecf8e,color:#fff
    classDef next fill:#6b4e12,stroke:#f5b86c,color:#fff
    classDef later fill:#3a3f4b,stroke:#8b93a7,color:#fff

    START["Start<br/>(idea + scripts)"]:::done
    BOX["One box per student<br/>(CP05-06)"]:::done
    DOOR["Doors<br/>(guard + names, old paths gone)"]:::done
    PROOF["Proof<br/>(tests + live + glass wall)"]:::done
    WELCOME["Welcoming<br/>(ask/approve/ticket)"]:::done
    REAL["Real organizer<br/>(CP20 hari live)"]:::done
    SAFE["Safe + memory<br/>(R3 + R2, then R2-final)"]:::done
    SITE["Website<br/>(R4 Login..Admin live)"]:::done
    WORLD["Real world<br/>(R6 10.8GB live)"]:::done
    ONE["One line<br/>(CP39 merge)"]:::done
    FIX["Login fix + full memory<br/>(CP40 + CP42 live)"]:::done
    PORTAL["Onboarding portal<br/>(CP41/43 live + counter)"]:::done
    YOU["YOU ARE HERE<br/>Nov 2026 main"]:::next

    GPU["GPU sharing<br/>(CP45: runtime + plugin live,<br/>sessions get the RTX 4050)"]:::done
    SIM["Second-laptop join<br/>simulated on one laptop"]:::next
    VIEW["Pretty 3D viewer<br/>(sim frame today)"]:::next
    STURDY["Sturdy: encryption,<br/>limits, dashboards (R7)<br/>+ Windows + docs"]:::later

    START --> BOX --> DOOR --> PROOF --> WELCOME --> REAL --> SAFE --> SITE --> WORLD --> ONE --> FIX --> PORTAL --> YOU
    YOU --> GPU --> SIM --> VIEW --> STURDY
```

```text
ASCII fallback:

idea → one-box-per-student → doors → proof → welcoming → real organizer
  → safe+memory → website → real world → one line → login fix + full memory
  → onboarding portal => YOU ARE HERE
  => GPU sharing (done CP45) => simulated second-laptop join => pretty viewer => sturdy.
```

### 1b. System (what works vs what is missing — same brackets as the journey doc)

```mermaid
flowchart TB
    classDef done fill:#1d5c2e,stroke:#3ecf8e,color:#fff
    classDef missing fill:#6b4e12,stroke:#f5b86c,color:#fff

    Browser(["Your browser + website<br/>(Login/Launch/Workspace/Admin)<br/>✅ Live"]):::done
    Door["Front door Traefik (:80/:443)<br/>(reads the address, forwards)<br/>✅ Live"]:::done
    Desk["Reception desk (Go)<br/>(login + boxes + guard)<br/>✅ Live"]:::done
    Notebook["Notebook sessions.json<br/>(remembers boxes)<br/>✅ Live"]:::done
    Disk["Full memory on a PVC<br/>(pod redeploys + reboots safe)<br/>✅ Live CP42"]:::done
    Portal["Onboarding portal<br/>(/portal + download counter)<br/>✅ Live CP41/43"]:::done
    Org["Organizer hari :6443<br/>(decides what runs where)<br/>✅ Live"]:::done
    World["Robot world 10.8GB<br/>(editor 200 + desktop 200 + sim data)<br/>✅ Live"]:::done
    Viewer["Pretty 3D viewer<br/>(🔴 next, data frame today)"]:::missing
    GPU["GPU sharing<br/>(✅ Live CP45: sessions get the GPU)"]:::done
    Join["Second laptop installs<br/>(🔴 simulate on this laptop first)"]:::missing
    Glass["Glass wall Headlamp<br/>✅ Live"]:::done

    Browser --> Door --> Desk
    Desk --> Notebook
    Desk --> Disk
    Desk --> Portal
    Desk --> Org --> World
    World -.-> Viewer
    World -.-> GPU
    Browser --> Glass
    Desk -.-> Join
```

```text
ASCII fallback:

browser --> front door --> desk --> notebook + PVC memory + portal (all live).
desk --> organizer --> robot world (editor + desktop + sim data live).
Left: simulated second-laptop join, pretty viewer.
Glass wall (Headlamp) live. Old paths removed (R1 done).
```

| Colour | Meaning |
|---|---|
| Green | Built and tested on real machines |
| Amber | Half-ready — works partly, needs the next step |
| Red | Missing — real remaining work |

## 2. What Is Left, In Build Order (simple words, with "done looks like")

### R1 — Old hallways removed (done, checkpoint-13)

Long ago the website used shared hallways (`/code`, `/sim`, `/stream`) into one shared room. We replaced them with named doors (`editor.`, `desktop.`, `gazebo.`) into private boxes and demolished the old hallways. Proof: only the desk's front door exists today; old `/code` answers `404` (not found, correct).

### R2 — Memory (**done**, shipped CP21, completed CP42)

**What it is:** the desk's notebook. Every time a box is created or stopped, the desk writes it in `sessions.json`. On restart it re-reads: box still running → keep (adopt); box gone → mark `stopped` (never pretend it still runs).

**Now complete:** the notebook and laptop approvals live on a **PVC** (`ldndrc-control-panel-data`, 1Gi, `local-path`), so **pod redeploys lose nothing**. Proven twice: deleting the panel pod mid-session (boot log `reconcile: 1 adopted`, session still listed) and a **full laptop reboot** (same adopt line, session restored). Rollouts use `maxSurge: 0 / maxUnavailable: 1` (delete-old-first, because the hostNetwork desk fits only one on `:8082`).

Known cost: swapping the old emptyDir away dropped the rehearsal `nodes.json`; laptops re-join via the TUI.

### R3 — Click safety (**done**, incl. login fix CP40)

**What it is:** proof each change-click came from our own website. Login hands the website a secret stamp (CSRF token). Every create/stop/approve must show it or get `403`. Reads need no stamp.

**Now complete:** the login door no longer demands a stamp it hasn't issued yet — stale-cookie re-login returns `200` (was `403` lockout). Live matrix: stale-cookie login 200; cookie POST without header 403; no-cookie Bearer request 202; valid cookie + wrong header 403.

### R4 — Student website (**done**, pretty viewer left)

**What it is:** the classroom site, built into the desk program (`embed.FS`). Pages: Login → Launch (stepper polls every 2s, Cancel = delete) → Workspace (Code / Sim / Split, both frames stay loaded) → Desktop (full-screen) → Admin (teacher cards).

**Left (viewer slice):** the Sim frame shows raw data today (bridge answers `404-with-data`: pipe alive, no pretty page). Put the `sim-web-app/` 3D viewer (gzweb: Three.js WebGL) into the page; smoke-test the `world`/`house` robots. Size: half a day.

### R5 — Welcoming laptops (**ask/approve/ticket/portal live**, install proof left)

**What it is:** zero-fuss joining. New laptop runs the pocket tool (`ldndrc-join`): it measures muscles (CPU/RAM/GPU/disk — 25GB free required), finds the organizer (mDNS shout, or typed `MASTER_IP`), asks to join, waits for approval, gets a 15-minute ticket, installs the agent (needs sudo, never silent). A **pre-approval onboarding portal** (`/portal`, CP41/43) serves the enrollment scripts and counts real downloads (requests vs served, unique devices) — proven live on a real laptop, and the captive-portal AP rig is promoted to `tools/captive-portal`.

**Left:** a real second-machine install proof. **Blocker replaced by simulation:** run a k3s agent inside a privileged Docker container on this laptop — it gets its own filesystem, containerd and node identity, runs the real join flow (typed `MASTER_IP` because NAT hides mDNS), gets approved, joins as `role=host`, and runs a session pod. Design + resource math: `docs/simulation-second-laptop.md`. Then encore with two physical laptops, the deny path, and avahi-browse from a guest.

### R6 — Real robot world (**done**, GPU + share-faster follow-ups left)

**What it is:** the sealed-box picture. Base (8.25GB: Ubuntu + ROS 2 Jazzy + Gazebo Harmonic + TurtleBot3) → world (code-server + sim bridge + Selkies 2.0) → pre-packed Fuel models (`Ground Plane`, `Sun`) → frozen tags (`:jazzy-harmonic-<sha>`, never `:latest`).

**Shipped (CP27–CP38):** boots as student 1000, editor OK, desktop OK, sim pipe alive, TurtleBot3 `empty` at full speed on CPU, zero Fuel errors.

**Done — GPU sharing (CP45):** the laptop's **RTX 4050 Max-Q** is now shared by every session. k3s containerd 2.x uses the NVIDIA runtime as its default (drop-in `config-v3.toml.d/99-nvidia.toml`), the device plugin advertises `nvidia.com/gpu: 1`, and `SESSION_GPU_LIMIT=1` makes each session request the GPU. Proven inside a panel-launched session: `nvidia-smi` reports *NVIDIA GeForce RTX 4050 Laptop GPU, 615.78.08, 6141 MiB*. Gotcha recorded: containerd 1.x-style `io.containerd.grpc.v1.cri` sections are silently ignored on containerd 2.x.

**Left (parallel, optional):** local registry mirror (worth it at ~5 laptops), wake-up pre-load during join, optional image slimming (~1–1.5GB candidates measured). zstd/stargz parked with reasons.

### R7 + P5/P6 — Sturdy + Windows + tidy docs (the last track)

Encrypted traffic (TLS), per-box walls (NetworkPolicy), per-student limits (quotas), watch screens (Prometheus/Grafana), log collection. Plus: prove a Windows/WSL2 laptop joins, retire `join-cluster.sh` (done — the Go `ldndrc-join` binary and portal-served `joining-cluster.sh` are the canonical paths), refresh `plan.md`. Start with encryption + limits when leaving the trusted-classroom stage.

### Operations (small, do anytime)

- `sudo systemctl enable k3s` — the service is still **disabled**, so every reboot leaves the whole platform dark until someone starts it by hand (this caused a 3-week "everything down" scare).
- **DHCP reservation** for this laptop's MAC in the router — the LAN IP has drifted `.37 → .65 → .42`; hosts entries and `K3S_JOIN_URL` chase it each time.
- Cleanup: one `svccheck` Completed pod + six orphan session pods/PVCs not tracked by the panel (pre-R2 leftovers, ~30Gi of disks).
- Small bug: session status can stay `provisioning` in the API while the pod is `1/1 Ready` (the UI stepper advance is what flips it).

## 3. Suggested Order

| Step | Item | Why here | Size |
|---|---|---|---|
| 1 | ~~R1 old hallways~~ done | Gone | < 1h |
| 2 | ~~R3 login fix~~ done (CP40) | Returning logins work | ✅ |
| 3 | ~~R2 full disk memory~~ done (CP42) | Lost-box incidents ended | ✅ |
| 4 | ~~Onboarding portal~~ done (CP41/43) | Enrollment + counter live | ✅ |
| 5 | ~~GPU sharing~~ done (CP45) | Sessions get the RTX 4050 | ✅ |
| 6 | **Simulated second-laptop join** (`docs/simulation-second-laptop.md`) | Proves R5 without a second machine | 1–2 days |
| 7 | Pretty 3D viewer (R4 leftover) | Last website slice | 0.5 day |
| 8 | R6 share-faster follow-ups (registry mirror, pre-load, slimming) | Parallel, optional | 0.5 day each |
| 9 | Two physical laptops (R5 encore) + Windows/WSL2 | Needs real hardware | days |
| 10 | R7 sturdy (encryption first) + ops hardening | As real classes approach | ongoing |

How to contribute: take the top unfinished row → read its checkpoints in `local_dev_docs/` newest-first → build → prove with the listed "done looks like" → write `checkpoint-NN-*.md` in CP style → move YOU ARE HERE. Desk updates on the organizer: delete the old copy first (hostNetwork door `:8082` fits one; `maxSurge: 0` now enforces this).
