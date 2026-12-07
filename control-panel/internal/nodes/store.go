// Package nodes tracks Host-laptop join requests for zero-touch onboarding.
//
// A laptop registers itself (pending), an operator approves or denies it,
// and on approval the laptop polls until it receives a short-lived K3s
// bootstrap token. A watcher promotes nodes to joined once they appear
// Ready in the cluster. Tokens are never persisted — only their IDs.
package nodes

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sync"
	"time"
)

// Status is the lifecycle state of a join request.
type Status string

const (
	StatusPending  Status = "pending"
	StatusApproved Status = "approved"
	StatusDenied   Status = "denied"
	StatusJoined   Status = "joined"
	StatusExpired  Status = "expired"
)

// TokenTTL matches the design report: long enough to download the k3s
// installer, short enough to limit replay value.
const TokenTTL = 15 * time.Minute

// PullState tracks the LAN registry image pre-pull reported by a joining
// host. The zero value means the host has not reported anything yet.
type PullState string

const (
	PullPulling PullState = "pulling"
	PullWarm    PullState = "warm"
	PullFailed  PullState = "failed"
)

// Pull events accepted by MarkPull (the wire values of the pull-status API).
const (
	PullEventStarted   = "started"
	PullEventProgress  = "progress"
	PullEventDone      = "done"
	PullEventFailed    = "failed"
)

// PullStaleAfter is how long a "pulling" report stays active. A host that
// stops reporting (crashed installer, closed laptop) must not hold a slot
// forever, so stale pullers no longer count and effectively re-enter the
// queue. Exposed as a var so tests can shorten it.
var PullStaleAfter = 30 * time.Minute

// Role is what the machine joins as: hosts run the k3s agent (and may
// serve session pods); guests are browser-only members. It is requested
// at registration (hostname prefix) and granted by the operator.
type Role string

const (
	RoleHost  Role = "host"
	RoleGuest Role = "guest"
)

// RequestedRole derives the role a laptop is asking for from its
// hostname prefix ("guest*" laptops enrol as guests).
func RequestedRole(hostname string) Role {
	if len(hostname) >= 5 && (hostname[:5] == "guest" || hostname[:5] == "Guest") {
		return RoleGuest
	}
	return RoleHost
}

// Node is one laptop's join request.
type Node struct {
	ID         string    `json:"id"`
	Hostname   string    `json:"hostname"`
	OS         string    `json:"os"`
	Arch       string    `json:"arch"`
	CPU        int       `json:"cpu"`
	RAMGB      float64   `json:"ram_gb"`
	GPU        string    `json:"gpu"`
	Status     Status    `json:"status"`
	Role       Role      `json:"role,omitempty"`
	NodeName   string    `json:"node_name"`
	Reason     string    `json:"reason,omitempty"`
	Requested  time.Time `json:"requested_at"`
	ApprovedAt time.Time `json:"approved_at,omitempty"`
	TokenID    string    `json:"token_id,omitempty"`
	// Token is the minted join credential. It stays inside the store
	// (json:"-") so it never leaks into admin listings; the poll endpoint
	// serves it explicitly so a laptop that missed the minting response
	// (script killed, timeout, rate-limit) can re-run without fresh
	// approval, and it is overwritten on each re-mint.
	Token     string    `json:"-"`
	MintedAt  time.Time `json:"minted_at,omitempty"`
	PullState PullState `json:"pull_state,omitempty"`
	PullAt    time.Time `json:"pull_at,omitempty"`
	// PullProgress is the image-transfer fraction (0-100) the joining
	// script parsed from the pull output; 0 when unknown (indeterminate).
	PullProgress int `json:"pull_progress,omitempty"`
	// Resources is the laptop's onboarding checklist: what was already
	// present (idempotent skips) vs what is installing/done/failed now.
	Resources []ResourceCheck `json:"resources,omitempty"`
}

// ResourceCheck is one onboarding resource on the joining laptop.
type ResourceCheck struct {
	Name      string    `json:"name"`
	State     string    `json:"state"`
	Detail    string    `json:"detail,omitempty"`
	UpdatedAt time.Time `json:"updated_at,omitempty"`
}

// Resource states reported by the joining laptop. "present" means the
// resource was already on the laptop (the step is skipped); "done" means
// freshly completed this run.
const (
	ResourcePresent    = "present"
	ResourceInstalling = "installing"
	ResourceDone       = "done"
	ResourceFailed     = "failed"
	ResourceWaiting    = "waiting"
	ResourceSkipped    = "skipped"
)

var (
	ErrNotFound         = errors.New("node not found")
	ErrInvalidStatus    = errors.New("invalid node status transition")
	ErrInvalidInput     = errors.New("hostname, cpu and ram_gb are required")
	ErrInvalidPullEvent = errors.New("invalid pull event")
)

// Store persists join requests as a JSON file with atomic writes.
type Store struct {
	mu            sync.RWMutex
	path          string
	nodes         map[string]*Node
	byFingerprint map[string]string
}

// NewStore loads the store from path, starting empty when the file is absent.
func NewStore(path string) (*Store, error) {
	s := &Store{path: path, nodes: make(map[string]*Node), byFingerprint: make(map[string]string)}
	data, err := os.ReadFile(path)
	if err != nil {
		if os.IsNotExist(err) {
			return s, nil
		}
		return nil, fmt.Errorf("read nodes db: %w", err)
	}
	var saved struct {
		Nodes map[string]*Node `json:"nodes"`
	}
	if err := json.Unmarshal(data, &saved); err != nil {
		return nil, fmt.Errorf("parse nodes db: %w", err)
	}
	for id, n := range saved.Nodes {
		if n.Role == "" {
			n.Role = RequestedRole(n.Hostname)
		}
		s.nodes[id] = n
		s.byFingerprint[fingerprint(n)] = id
	}
	return s, nil
}

// Register creates a pending request, or returns the existing record when
// the same laptop re-registers (idempotent on hostname+fingerprint).
func (s *Store) Register(hostname, osName, arch string, cpu int, ramGB float64, gpu string) (Node, bool, error) {
	if hostname == "" || cpu <= 0 || ramGB <= 0 {
		return Node{}, false, ErrInvalidInput
	}
	fp := fingerprint(&Node{Hostname: hostname, OS: osName, Arch: arch, CPU: cpu, RAMGB: ramGB, GPU: gpu})

	s.mu.Lock()
	defer s.mu.Unlock()
	if id, ok := s.byFingerprint[fp]; ok {
		return *s.nodes[id], false, nil
	}
	id, err := newID()
	if err != nil {
		return Node{}, false, err
	}
	now := time.Now().UTC()
	n := &Node{
		ID: id, Hostname: hostname, OS: osName, Arch: arch,
		CPU: cpu, RAMGB: ramGB, GPU: gpu,
		Status: StatusPending, Role: RequestedRole(hostname),
		NodeName: "ldndrc-" + id, Requested: now,
	}
	s.nodes[id] = n
	s.byFingerprint[fp] = id
	if err := s.saveLocked(); err != nil {
		delete(s.nodes, id)
		delete(s.byFingerprint, fp)
		return Node{}, false, err
	}
	return *n, true, nil
}

// Get returns a copy of the node record.
func (s *Store) Get(id string) (Node, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	n, ok := s.nodes[id]
	if !ok {
		return Node{}, ErrNotFound
	}
	return *n, nil
}

// List returns all records, oldest first.
func (s *Store) List() []Node {
	s.mu.RLock()
	defer s.mu.RUnlock()
	out := make([]Node, 0, len(s.nodes))
	for _, n := range s.nodes {
		out = append(out, *n)
	}
	return out
}

// Approve moves pending (or expired) requests to approved, granting the
// requested role and resetting any prior mint so a fresh token is issued
// on the next poll.
func (s *Store) Approve(id string) (Node, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	n, ok := s.nodes[id]
	if !ok {
		return Node{}, ErrNotFound
	}
	if n.Status != StatusPending && n.Status != StatusExpired {
		return Node{}, fmt.Errorf("%w: cannot approve from %s", ErrInvalidStatus, n.Status)
	}
	n.Status = StatusApproved
	n.ApprovedAt = time.Now().UTC()
	n.TokenID = ""
	n.Token = ""
	n.MintedAt = time.Time{}
	n.Reason = ""
	return *n, s.saveLocked()
}

// Reject downgrades a pending request: the machine still joins the
// cluster, but as a guest (browser-only member) instead of a host.
func (s *Store) Reject(id string) (Node, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	n, ok := s.nodes[id]
	if !ok {
		return Node{}, ErrNotFound
	}
	if n.Status != StatusPending && n.Status != StatusExpired {
		return Node{}, fmt.Errorf("%w: cannot reject from %s", ErrInvalidStatus, n.Status)
	}
	n.Status = StatusApproved
	n.Role = RoleGuest
	n.ApprovedAt = time.Now().UTC()
	n.TokenID = ""
	n.Token = ""
	n.MintedAt = time.Time{}
	n.Reason = ""
	return *n, s.saveLocked()
}

// Deny moves a pending request to denied with an operator reason.
func (s *Store) Deny(id, reason string) (Node, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	n, ok := s.nodes[id]
	if !ok {
		return Node{}, ErrNotFound
	}
	if n.Status != StatusPending {
		return Node{}, fmt.Errorf("%w: cannot deny from %s", ErrInvalidStatus, n.Status)
	}
	n.Status = StatusDenied
	n.Reason = reason
	return *n, s.saveLocked()
}

// MarkMinted records that a token was issued, storing the credential so
// later approved polls can serve it without re-minting (TTL-guarded).
func (s *Store) MarkMinted(id, tokenID, token string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	n, ok := s.nodes[id]
	if !ok {
		return ErrNotFound
	}
	n.TokenID = tokenID
	n.Token = token
	n.MintedAt = time.Now().UTC()
	return s.saveLocked()
}

// MarkJoined records that the node is Ready and labeled in the cluster.
func (s *Store) MarkJoined(id string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	n, ok := s.nodes[id]
	if !ok {
		return ErrNotFound
	}
	if n.Status != StatusApproved {
		return fmt.Errorf("%w: cannot join from %s", ErrInvalidStatus, n.Status)
	}
	n.Status = StatusJoined
	return s.saveLocked()
}

// MarkPull records a pull-status report from the joining host. "started"
// moves the node into the active queue (repeating it refreshes the
// timestamp so a stalled pull keeps its slot); "done" marks the image
// warm; "failed" records a failed pull; "progress" carries the transfer
// fraction (0-100) the joining script parsed from the pull output — the
// console rings it around the node while the image is in flight.
func (s *Store) MarkPull(id, event string, progress int) (Node, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	n, ok := s.nodes[id]
	if !ok {
		return Node{}, ErrNotFound
	}
	switch event {
	case PullEventStarted:
		n.PullState = PullPulling
		n.PullAt = time.Now().UTC()
	case PullEventProgress:
		if progress < 0 || progress > 100 {
			return Node{}, ErrInvalidPullEvent
		}
		n.PullState = PullPulling
		n.PullAt = time.Now().UTC()
		n.PullProgress = progress
	case PullEventDone:
		n.PullState = PullWarm
		n.PullProgress = 100
	case PullEventFailed:
		n.PullState = PullFailed
		n.PullProgress = 0
	default:
		return Node{}, ErrInvalidPullEvent
	}
	return *n, s.saveLocked()
}

// FreshPullers returns the IDs of approved nodes holding an active pull
// slot. Stale "pulling" reports (older than PullStaleAfter) are ignored so
// abandoned pulls free their concurrency slot.
func (s *Store) FreshPullers() []string {
	s.mu.RLock()
	defer s.mu.RUnlock()
	now := time.Now().UTC()
	out := make([]string, 0, len(s.nodes))
	for id, n := range s.nodes {
		if n.freshPulling(now) {
			out = append(out, id)
		}
	}
	return out
}

func (n *Node) freshPulling(now time.Time) bool {
	return n.Status == StatusApproved &&
		n.PullState == PullPulling &&
		!n.PullAt.IsZero() &&
		now.Sub(n.PullAt) <= PullStaleAfter
}

// ExpireIfElapsed moves approved+minted records past the token TTL to
// expired. Returns true when the status changed.
func (s *Store) ExpireIfElapsed(id string, now time.Time) (bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	n, ok := s.nodes[id]
	if !ok {
		return false, ErrNotFound
	}
	if n.Status == StatusApproved && !n.MintedAt.IsZero() && now.Sub(n.MintedAt) > TokenTTL {
		n.Status = StatusExpired
		return true, s.saveLocked()
	}
	return false, nil
}

// ReplaceResources stores a full resource-checklist snapshot from the
// joining laptop. Snapshots are idempotent — the latest one wins — and
// each entry is validated (known state, non-empty name, sane count).
func (s *Store) ReplaceResources(id string, items []ResourceCheck) (Node, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	n, ok := s.nodes[id]
	if !ok {
		return Node{}, ErrNotFound
	}
	if len(items) > 24 {
		return Node{}, fmt.Errorf("%w: too many resources", ErrInvalidInput)
	}
	valid := make([]ResourceCheck, 0, len(items))
	for _, it := range items {
		switch it.State {
		case ResourcePresent, ResourceInstalling, ResourceDone, ResourceFailed, ResourceWaiting, ResourceSkipped:
		default:
			return Node{}, fmt.Errorf("%w: unknown resource state %q", ErrInvalidInput, it.State)
		}
		if it.Name == "" || len(it.Name) > 64 {
			return Node{}, fmt.Errorf("%w: resource name missing or too long", ErrInvalidInput)
		}
		if len(it.Detail) > 200 {
			it.Detail = it.Detail[:200]
		}
		it.UpdatedAt = time.Now().UTC()
		valid = append(valid, it)
	}
	n.Resources = valid
	return *n, s.saveLocked()
}

// MaxDiagnosticsBytes caps uploaded bundles (1MB — text only).
const MaxDiagnosticsBytes = 1 << 20

// SaveDiagnostics stores a laptop-uploaded diagnostics bundle next to the
// DB. Bundles contain no secrets by construction (the join binary excludes
// tokens), so file permissions mirror the DB file.
func (s *Store) SaveDiagnostics(id string, r io.Reader) error {
	s.mu.RLock()
	_, ok := s.nodes[id]
	s.mu.RUnlock()
	if !ok {
		return ErrNotFound
	}
	if err := os.MkdirAll(filepath.Dir(s.path), 0o755); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(filepath.Dir(s.path), "diag-*.tmp")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	defer os.Remove(tmpName)
	if _, err := io.Copy(tmp, r); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return os.Rename(tmpName, filepath.Join(filepath.Dir(s.path), id+".diagnostics.txt"))
}

func (s *Store) saveLocked() error {
	data, err := json.MarshalIndent(struct {
		Nodes map[string]*Node `json:"nodes"`
	}{s.nodes}, "", "  ")
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(s.path), 0o755); err != nil {
		return err
	}
	tmp := s.path + ".tmp"
	if err := os.WriteFile(tmp, data, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, s.path)
}

func fingerprint(n *Node) string {
	sum := sha256.Sum256([]byte(fmt.Sprintf("%s|%s|%s|%d|%f|%s",
		n.Hostname, n.OS, n.Arch, n.CPU, n.RAMGB, n.GPU)))
	return hex.EncodeToString(sum[:])
}

func newID() (string, error) {
	// 16 bytes (128 bits) of randomness: the node ID doubles as the
	// enrollment bearer capability — polls, diagnostics uploads, and
	// portal re-checks authenticate by knowing it, never by IP or MAC.
	// 4 bytes was "unguessable enough" only in the loosest LAN sense.
	var b [16]byte
	if _, err := rand.Read(b[:]); err != nil {
		return "", err
	}
	return hex.EncodeToString(b[:]), nil
}
