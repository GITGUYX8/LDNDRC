# Checkpoint 48 — LAN Image Pre-Pull (the big 10GB picture finally ships itself)

## The big picture first

The onboarding portal could register a laptop and get it approved, but the
*actual point* — moving the huge robot-simulation image (~2.4 GB compressed,
~10.8 GB unpacked) onto new Host laptops — was still done by hand, with a
tarball lying around. This checkpoint closes that gap: a tiny image shop runs
on the master, and every joining laptop pulls the image over the classroom LAN
as part of joining. No USB sticks, no manual file handling, no student-visible
"decompression step".

The rule for tonight's design: the student experience should be *one script,
one yes/no, one silent wait*. Everything else is the machine's job.

## What got built

| File | Friendly name | What it does |
|---|---|---|
| `scripts/registry-up.sh` | The Corner Shop | Sets up a small image shop on the master and stocks it with the current session image, so laptops fetch locally instead of from the internet |
| `joining-cluster.sh` (pre-pull part) | The Delivery Step | Approved Hosts now pull the session image as part of joining — queued, resumable, decompressed automatically |
| `joining-cluster.sh` (mirror part) | The Signpost | Tells the laptop's container runtime "for anything labeled docker.io, shop at the master's corner shop instead" |
| `internal/nodes/store.go` + `httpapi/router.go` | The Ticket Dispenser | Hands out pull slots (2 laptops download at a time), tracks who's pulling/ready/failed, and lets a laptop that missed its ticket re-run without new paperwork |
| `manifests/control-panel-deployment.yaml` | The Plumbing Fix | Points the panel at the healthy door of the cluster brain and stops hardcoding the master's address |
| `internal/discovery/lanip.go` | The Address Reader | The panel reads its own *current* LAN address at startup, so a router IP change can't silently break onboarding |
| `README.md`, `docs/lan-onboarding-portal.md` | The Instruction Card | How the instructor sets it up and what students actually experience |

## How each piece works

### The Corner Shop — `scripts/registry-up.sh`
Think of it as opening a tiny convenience store on the master laptop that
stocks exactly one product: the session image. The instructor runs it once;
it starts a standard image-shop container, copies the image in from docker,
and pushes it out. One wrinkle it handles: the shop only speaks plain local
network talk (no certificates on a classroom LAN), and the tool that ships
copies *into* it needs the cluster's own keychain — the script picks the right
mover (`k3s ctr`) so docker never has to be reconfigured. It also retries
pushes, because we discovered the shipping clerk (containerd) gives up after
30 seconds even when the shop is still carefully shelving a 2.3 GB box.

### The Delivery Step + Signpost — `joining-cluster.sh`
After the student says "yes, join", the script writes a small note
(`/etc/rancher/k3s/registries.yaml` — a redirect sign for the container
runtime) and installs the cluster agent. Then it asks the panel "is it my
turn to download?" and pulls the image. Decompression is automatic and
invisible — it's the tail end of the same pull. If the laptop already joined
earlier but the image never landed (a failed download), re-running the script
now recognizes "already a Host" and simply retries the missing image.

### The Ticket Dispenser — panel store + router
Like a bakery during rush hour: take a number, two customers get served at
once, everyone else sees "position 3 in the queue" instead of ten laptops
trampling the Wi-Fi at the same time. Each laptop reports started/done/failed,
and a laptop stuck "pulling" for over 30 minutes loses its slot so the queue
never jams. The panel also keeps each laptop's join ticket and re-shows it —
so if the student's terminal died mid-join, re-running picks up where it left
off with no re-approval.

### The Address Reader — `discovery/lanip.go`
The master's router-assigned address changes (it drifted 4 times already:
.37 → .65 → .42 → .12). Instead of hardcoding it, the panel looks at the
routing table at startup — a trick that sends no network packets — and uses
whatever its address is *right now* for both the join URL and the image shop.

## How it all connects

1. Instructor runs `scripts/registry-up.sh` → the shop opens, stocked.
2. Student laptop joins the onboarding Wi-Fi, downloads one script, runs it.
3. Hardware check → register → instructor clicks Approve.
4. Script: yes/no prompt → sudo → signpost written → agent installed.
5. Script: "is it my turn?" → panel ticket → image streams over the LAN →
   decompressed automatically → node goes Ready → instructor console shows
   the laptop as a warm Host.

## Proof it works

- All panel tests pass: `go build && go vet && go test` → clean (multiple
  runs, including new tests for the pull queue, token re-serving, and the
  joined-retry response).
- Web build passes (`npm run build` exit 0).
- Script syntax checks clean; the hardware-detection regression (`test-join.sh`)
  passes 4/4.
- **Live, on a real second laptop (8 GB, role-playing a Host with test
  overrides):** registered → approved → join prompt → agent installed →
  cluster shows `ldndrc-411135ae… Ready, role` — a genuine Host node.
- **The image pull itself**: registry logs show the laptop's container runtime
  fetching through the mirror (200s, blob after blob), and the laptop now
  reports `ldndrc/ros2-gz jazzy-harmonic-10f1f10c 2.54GB` cached — decompressed
  automatically, nothing manual.
- Instructor console badge flipped `image: failed → ready` for that node.

**Watch out for (learned live, fixed tonight):** six real bugs surfaced during
the live test, each now fixed and committed — the panel couldn't reach the
cluster brain (pointed it at the healthy local door), a stale hardcoded master
address, join tickets shown only once, a crash when a timeout variable wasn't
exported, a silent loop for laptops without `jq` (a trailing space made
"approved " never match "approved"), and a missing folder before writing the
signpost. Every one was caught by watching real laptops fail, not by tests.

## The one-liner version

| Piece | One-liner |
|---|---|
| `scripts/registry-up.sh` | Opens the local image shop on the master, once. |
| `joining-cluster.sh` | Students run one script; joining now includes the big download. |
| Panel pull queue | Two laptops pull at a time; everyone else sees their queue position. |
| `discovery/lanip.go` | The master always knows its own current address. |
| The six live-fire fixes | Real laptops broke it in six new ways; all six are fixed. |

## What's next

- [ ] Deploy the last built image (elapsed-heartbeat messaging during pulls) — one `k3s ctr images import` + pod restart.
- [ ] Investigate the dead in-cluster service VIP (`10.43.0.1` from the host network) and the mDNS advertisement failure — likely the nftables/onboarding rig.
- [ ] Allow denying an approved-but-never-joined node (store transition gap) and auto-expiring stale ones.
- [ ] Image slimming (~1–1.5 GB candidates already measured) — halves every download number above.
- [ ] Real transfer-speed timing over classroom Wi-Fi vs wired, and then the zero-touch TUI (`ldndrc-join`) as the presentable face.
