# Checkpoint 48 — LAN Image Pre-Pull (the big 10GB picture finally ships itself)

> Extended checkpoint report — this was the milestone where the platform's
> founding promise ("students' laptops become the cluster, with a few clicks")
> gained its missing piece: getting the huge robot-simulation image onto every
> Host laptop without a USB stick, a shared drive, or anyone typing a single
> manual command.

## The big picture first

The onboarding portal could already register a laptop and get it approved, but
the *actual point* — moving the huge robot-simulation image (~2.4 GB
compressed, ~10.8 GB unpacked) onto new Host laptops — was still done by hand,
with a tarball lying around on the master's disk. That works for one laptop
standing next to the instructor; it collapses for a classroom of unknown size.

This checkpoint closes that gap with a three-part design: a tiny image shop
runs on the master, the join flow pulls from it automatically, and the panel
paces the room so twenty laptops don't stampede the Wi-Fi at once. The rule
for the whole design: **the student experience is one script, one yes/no, one
silent wait** — decompression, queueing, and mirror plumbing are the
machine's job, never the student's.

### Why the alternatives were ruled out (and recorded)

Four candidate mechanisms were evaluated before building:

| Option | Verdict | Why |
|---|---|---|
| **LAN registry on the master** | ✅ Chosen | Content-addressed and deduplicated (pull once per host, ever), resumable per layer, honors `imagePullPolicy`, works fully offline. The only option that integrates with the cluster runtime natively. |
| **Docker Hub pull** | Fallback only | Requires classroom internet; pulls N× 2.4 GB through the venue uplink (the cold-pull storm); exposes the image publicly; a demo-time external dependency the project explicitly avoids. Legitimate secondary use: push it the night before from a fast connection as a backup source. |
| **NFS shared storage** | ❌ Ruled out | NFS shares a *filesystem*; the container runtime needs OCI content in its own store. Best case it degrades into "copy a tarball, then still import manually" — with an extra server as a bonus failure mode. Legit later for shared datasets/worlds, never for images. |
| **Torrent / P2P** | ❌ (for now) | Right instinct (avoid a master bottleneck), wrong scale: under ~30 hosts the master serving ~36 GB once over gigabit is a non-problem, and hand-rolled torrent adds a tracker plus the same manual-import problem. The polished version of this idea (CNCF Dragonfly) is the revisit trigger if hosts ever exceed ~30 or the only link is Wi-Fi. |

One deliberate simplification inside the chosen design: the mirror is
configured as a **`docker.io` rewrite**, so pod manifests keep the pretty name
`ldndrc/ros2-gz:jazzy-harmonic-<sha>` and containerd silently shops at the
master. If the shop is down, a host that already cached the image still works
(`IfNotPresent`) — the mirror is a delivery accelerator, not a dependency.

## What got built

| File | Friendly name | What it does |
|---|---|---|
| `scripts/registry-up.sh` | The Corner Shop | Sets up a small image shop on the master and stocks it with the current session image, so laptops fetch locally instead of from the internet |
| `joining-cluster.sh` (pre-pull part) | The Delivery Step | Approved Hosts pull the session image as part of joining — queued, layer-resumable, decompressed automatically |
| `joining-cluster.sh` (mirror part) | The Signpost | Writes `/etc/rancher/k3s/registries.yaml`: "for anything labeled docker.io, shop at the master's corner shop instead" |
| `joining-cluster.sh` (joined-retry part) | The Second Visit | A laptop that joined earlier but missed its image now re-runs cleanly: repairs the signpost, retries the missing pull |
| `internal/nodes/store.go` | The Ledger | Remembers each laptop's pull progress (pulling / warm / failed) and — crucially — keeps each minted join ticket so a re-run never needs re-approval |
| `internal/httpapi/router.go` | The Ticket Dispenser | Hands out pull slots (`IMAGE_PULL_CONCURRENCY`, default 2), answers "is it my turn?" with can_pull / queue_position, records started/done/failed reports |
| `internal/discovery/lanip.go` | The Address Reader | The panel reads its own *current* LAN address at startup, so router IP drift can't silently break onboarding |
| `manifests/control-panel-deployment.yaml` | The Plumbing Fix | Points the panel at the healthy door of the cluster brain; stops hardcoding the master's address |
| `internal/sessions/kubernetes.go` | The Shared Truth | One constant (`DefaultSessionImage`) guarantees the panel's poll and the session provisioner always agree on which image to pull |
| `web/src/api.ts`, `web/src/pages/Admin.tsx` | The Instructor's Status Board | Each Host card shows `image: pulling / ready / pull failed` live |
| `README.md`, `docs/lan-onboarding-portal.md` | The Instruction Card | Instructor runbook + what students actually experience |

## How each piece works

### The Corner Shop — `scripts/registry-up.sh`
Think of it as opening a tiny convenience store on the master laptop that
stocks exactly one product: the session image. The instructor runs it once.
Mechanically it: starts a standard `registry:2` container (data persists in
`/var/lib/ldndrc-registry`, ~2.4 GB), copies the image out of docker into the
cluster's own containerd, retags it to the LAN address, and pushes it.

Three hard-won details inside:

- **The right mover.** The shop only speaks plain local-network HTTP (no
  certificates on a classroom LAN). Pushing into it with docker would require
  editing the master's `daemon.json` and restarting docker (which hosts the
  dev cluster!). Instead the script uses `k3s ctr images push --plain-http`
  — the cluster's own toolchain, zero docker reconfiguration.
- **The name hunt.** Containerd registers docker-save imports under a
  *normalized* name (`docker.io/ldndrc/…`), so the script never guesses:
  it imports with output visible, then resolves the stored name by matching
  literal / normalized / fragment forms before tagging.
- **The 30-second clerk.** containerd ≥ 2.3 hardcodes a 30 s
  ResponseHeaderTimeout on blob-commit requests (upstream PR #13164). A
  multi-GB blob takes the registry longer than that to checksum and shelve —
  and, importantly, the registry *finishes the commit in the background* even
  after the client gives up. So the script retries up to 5 times (later
  attempts see "blob exists" and only push manifests), then verifies the tag
  actually landed in the catalog, and only on total failure suggests `skopeo`
  with the ready-made command.

It also pre-flights the advertised IP: if `192.168.4.1` (the onboarding-AP
address) isn't bound to the machine (hotspot down), it refuses early with the
list of actually-usable addresses instead of dialing into nothing.

### The Delivery Step + Signpost — `joining-cluster.sh`
After the student says "yes, join":

1. **Signpost first, agent second.** The mirror note is written *before* the
   k3s agent's first start — the agent only reads it at boot (re-runs on an
   already-running agent trigger a `k3s-agent` restart). The directory
   `/etc/rancher/k3s/` is created explicitly first — on a fresh laptop it
   doesn't exist yet (the installer creates it later), and `tee` cannot
   mkdir (this exact bug cost us the first live pull).
2. **Ask for a turn.** The script polls the panel: `can_pull` true → go;
   false → show "position N in the queue" and wait. An older panel without
   these fields degrades gracefully (pull attempted anyway) — never a hard
   stop.
3. **The silent pull, made honest.** `crictl pull` renders no progress bars —
   the original "progress appears below" promise read as a hang. Now the pull
   runs in the background with a `still pulling… Ns elapsed` heartbeat every
   30 s, and the Instructor console badge (`image: pulling`) is the real
   progress light.
4. **Self-healing failures.** Pull fails → the laptop reports `failed` and
   the flow continues (the join still stands). Re-running the script on a
   joined laptop now takes a dedicated path: "Already joined — ensuring the
   registry mirror and image cache…", repairs the signpost, restarts the
   agent if needed, and retries the missing image.

### The Ticket Dispenser — panel store + router
Like a bakery during rush hour: take a number, two customers get served at
once, everyone else sees "position 3" instead of twenty laptops trampling the
shared Wi-Fi airtime simultaneously. Semantics, precisely:

- `POST /api/nodes/{id}/pull-status` with `started|done|failed` (auth =
  knowledge of the unguessable node id, same model as diagnostics).
- A "pulling" slot older than 30 minutes (`PullStaleAfter`) auto-frees, so an
  abandoned laptop never jams the queue.
- Approved polls (both the fresh-mint and already-minted branches) carry
  `image`, `registry`, `can_pull`, `queue_position`; joined polls carry them
  too (that's the retry path).
- **Join tickets are kept and re-served.** The minted token used to be shown
  once; any re-run after the minting poll got "approved" with no credentials.
  Now the token lives in the store (marked `json:"-"` so it never leaks into
  admin listings) and is served on every approved poll, re-minted only when
  gone or past its 15-minute TTL. A laptop whose terminal died mid-join just
  re-runs.
- Approval expiry still works: an approved laptop that never joins ages out
  after 15 minutes, exactly as designed.

### The Address Reader — `discovery/lanip.go`
The master's router-assigned address has drifted four times (.37 → .65 →
.42 → .12), and a hardcoded join URL broke onboarding each time. Instead the
panel resolves its address at startup with the classic routing-table trick —
a UDP "connect" that sends no packets — so it works even on an offline
classroom LAN as long as a default route exists. A fallback walks interfaces,
skipping virtual ones (cni, docker0, flannel, tailscale…). Explicit env still
wins, so the registry can be pinned to the onboarding address `192.168.4.1`
when the hotspot is up. Honest limitation: this resolves at *panel startup* —
if the IP changes while running, restart the panel pod (the standing fix is a
router DHCP reservation).

### The Plumbing Fix — the deployment manifest
Live logs showed the panel failing every token mint with `dial tcp
10.43.0.1:443: no route to host` — the in-cluster service VIP is unreachable
from the host network (prime suspect: the nftables/onboarding rig). The
manifest now points the panel's in-cluster client at `127.0.0.1:6443` — the
node's own healthy apiserver — so minting works regardless.

## The six live-fire bugs (found on real laptops, all fixed)

This checkpoint earned its keep in the debugging; each entry is symptom →
root cause → fix, and all are regression-guarded or message-guarded now.

1. **The silent mint loop.** *Symptom:* laptop approved, script silent
   forever, no yes/no prompt. *Root cause:* panel couldn't reach the cluster
   brain (dead service VIP) → every poll's token mint failed with HTTP 500 →
   the script's wait loop only spoke up on two specific 503 bodies. *Fix:*
   the healthy local door (above) + the wait loop now logs every non-200
   ("Panel: HTTP 500 (token mint failed) — retrying…").
2. **The stale address.** *Symptom:* join credentials would have pointed the
   laptop at a dead IP. *Root cause:* `K3S_JOIN_URL` hardcoded to `.42`, the
   master had drifted to `.12` (fourth drift, CP-42). *Fix:* auto-derivation
   (Address Reader) + manifest comment.
3. **The one-show ticket.** *Symptom:* re-runs after the minting poll got
   "approved" but couldn't join. *Root cause:* token shown once, never
   stored. *Fix:* stored + served on re-polls (TTL-guarded re-mint).
4. **The booby-trapped default.** *Symptom:* `unbound variable` at line 180
   for anyone who didn't export `ENROLL_TIMEOUT`. *Root cause:* header
   documented a 600 s default that the code never had, under `set -u`.
   *Fix:* real default. This one masqueraded as "panel trouble" for hours.
5. **The invisible trailing space.** *Symptom:* laptops without `jq` polled
   forever on `approved` responses. *Root cause:* the no-`jq` fallback parser
   maps the closing `}` to a space, and Go marshals map keys alphabetically —
   `status` lands *last*, so the parser produced `approved `, which never
   matched `approved)` in the case chain. Every symptom of the night —
   including "waiting silently, no output" — traced back here. *Fix:* trim
   trailing whitespace in `json_str`, regression-tested with a mini case.
6. **The missing folder.** *Symptom:* first pull failed; `registries.yaml`
   absent on the laptop. *Root cause:* `/etc/rancher/k3s/` doesn't exist on a
   fresh laptop until the k3s installer runs (after the signpost write), and
   `sudo tee` can't mkdir. *Fix:* `sudo mkdir -p` first. The agent then
   joined without a mirror once — so the joined-retry path was added so one
   re-run repairs everything.

## How it all connects

1. Instructor (once): `scripts/registry-up.sh` → shop opens, stocked;
   panel env auto-derived; restart panel pod after any network change.
2. Student laptop joins the onboarding Wi-Fi → downloads one script from the
   portal → runs it.
3. Hardware check → register → instructor clicks Approve (console shows
   specs + queue position).
4. Script: yes/no → sudo → signpost written → agent installed → node Ready →
   watcher labels it `role=host`.
5. Script: ticket → image streams over the LAN → decompressed automatically
   → node record flips `image: pulling → ready` → the Host is warm; sessions
   schedule instantly with no download wait.

## Proof it works

- **Panel:** `go build && go vet && go test` → clean (run repeatedly through
  the night; includes new tests: pull lifecycle, queue concurrency with
  `IMAGE_PULL_CONCURRENCY=2` + queue_position, staleness, token persistence
  round-trip, re-poll serving the stored token unchanged, joined-poll pull
  fields).
- **Web:** `npm run build` exit 0 (badge compiles).
- **Scripts:** `bash -n` clean; `test-join.sh` hardware-detection regression
  4/4 PASS; a mini regression proves the parser now matches `"approved"`.
- **Live end-to-end (real second laptop, 8 GB, role-playing a Host via
  `TEST_CPU/TEST_RAM/TEST_GPU`):**
  - registered → approved → mint → yes/no → agent installed;
  - cluster: `ldndrc-411135ae… Ready, role` — a genuine Host node, onboarding
    end-to-end in minutes;
  - registry logs show the laptop (`192.168.1.9`, `containerd/v2.3.7-k3s1`)
    pulling through the mirror: steady 200s, 22 blob requests in one
    2-minute window, big blob in flight;
  - laptop ends with `ldndrc/ros2-gz jazzy-harmonic-10f1f10c 2.54GB` cached —
    decompressed automatically (unpacked ~10.8 GB in the snapshotter), zero
    manual file handling;
  - instructor badge flipped `image: failed → ready`.
- **Honest gaps:** the precise wall-clock transfer time wasn't captured (the
  silent `crictl` pull finished between checks); a formal Wi-Fi-vs-wired
  timing table is on the next-checkpoint list. The full 10.8 GB unpack cost
  also isn't separately timed yet.

## Operator runbook (what the instructor actually does)

```bash
# once, on the master:
./scripts/registry-up.sh                     # open + stock the shop
# if the onboarding hotspot is up and the panel should advertise it:
#   set IMAGE_REGISTRY_URL=http://192.168.4.1:5000 explicitly
# after any network change on the master:
k3s kubectl -n ldndrc delete pod -l app.kubernetes.io/name=ldndrc-control-panel
```

Students: one script download, one run, one yes/no. The console badge and the
queue position tell the truth at every step.

## The one-liner version

| Piece | One-liner |
|---|---|
| `scripts/registry-up.sh` | Opens the local image shop on the master, once, and keeps it stocked. |
| `joining-cluster.sh` | Students run one script; joining now includes the big download, queued and self-healing. |
| Panel pull queue | Two laptops pull at a time; everyone else sees their queue position. |
| Token ledger | A laptop that missed its ticket just re-runs — no re-approval inside 15 minutes. |
| `discovery/lanip.go` | The master always knows its own current address. |
| The six live-fire fixes | Real laptops broke it in six new ways; all six are fixed and guarded. |

## Watch out for (carried forward)

- `crictl pull` is silent — trust the console badge and the heartbeat, not
  the terminal.
- The 30 s blob-commit timeout is a *client-side* containerd behavior on
  pushes (host side); pulls from the local registry respond immediately, so
  students never hit it.
- Restart the panel pod after the master's IP changes; a DHCP reservation is
  the standing fix.
- The laptop disk, not the network, is the real cost: ~10.8 GB unpacked per
  Host is why the join gate wants ≥25 GB free.
- Pull-state badges update only via the join flow (or a manual API call) — a
  hand-run `crictl pull` caches the image but leaves the badge stale.

## What's next

- [ ] Deploy the last built image (elapsed-heartbeat messaging) — one `k3s ctr images import` + pod restart.
- [ ] Investigate the dead in-cluster service VIP (`10.43.0.1` from the host network) and the mDNS advertisement failure — likely the nftables/onboarding rig; anything else running hostNetwork will trip on it.
- [ ] Allow denying an approved-but-never-joined node (store transition gap) and auto-expiring stale ones.
- [ ] Capture formal transfer timings: Wi-Fi vs wired, unpack cost, N-laptop queue behavior.
- [ ] Image slimming (~1–1.5 GB candidates already measured) — halves every number above.
- [ ] The zero-touch TUI (`ldndrc-join`) as the presentable face of this now-proven flow.
