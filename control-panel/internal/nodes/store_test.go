package nodes

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func testStore(t *testing.T) *Store {
	t.Helper()
	s, err := NewStore(filepath.Join(t.TempDir(), "nodes.json"))
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func TestRegisterIsIdempotent(t *testing.T) {
	s := testStore(t)
	first, created, err := s.Register("laptop-a", "linux", "amd64", 12, 32, "NVIDIA RTX 4060")
	if err != nil || !created {
		t.Fatalf("register = %v, %v, %v", first, created, err)
	}
	if first.Status != StatusPending || first.NodeName != "ldndrc-"+first.ID {
		t.Fatalf("unexpected record: %#v", first)
	}
	second, created, err := s.Register("laptop-a", "linux", "amd64", 12, 32, "NVIDIA RTX 4060")
	if err != nil || created || second.ID != first.ID {
		t.Fatalf("re-register = %v, %v, %v", second, created, err)
	}
}

// The node ID doubles as the enrollment bearer capability (polls,
// diagnostics, portal re-checks authenticate by knowing it — never by
// IP or MAC), so fresh IDs must carry real entropy: 16 random bytes,
// 32 hex chars.
func TestFreshNodeIDIsEnrollmentTokenStrength(t *testing.T) {
	s := testStore(t)
	first, _, err := s.Register("laptop-a", "linux", "amd64", 12, 32, "NVIDIA RTX 4060")
	if err != nil {
		t.Fatal(err)
	}
	if len(first.ID) != 32 {
		t.Fatalf("node ID length = %d, want 32 (128-bit enrollment token)", len(first.ID))
	}
	second, _, err := s.Register("laptop-b", "linux", "amd64", 8, 16, "none")
	if err != nil {
		t.Fatal(err)
	}
	if second.ID == first.ID {
		t.Fatal("distinct laptops must get distinct enrollment tokens")
	}
}

func TestRegisterRejectsBadInput(t *testing.T) {
	s := testStore(t)
	for _, tc := range [][6]any{
		{"", "linux", "amd64", 12, 32.0, ""},
		{"laptop", "linux", "amd64", 0, 32.0, ""},
		{"laptop", "linux", "amd64", 12, 0.0, ""},
	} {
		_, _, err := s.Register(tc[0].(string), tc[1].(string), tc[2].(string), tc[3].(int), tc[4].(float64), tc[5].(string))
		if err == nil {
			t.Fatalf("expected error for %#v", tc)
		}
	}
}

func TestApproveDenyTransitions(t *testing.T) {
	s := testStore(t)
	n, _, _ := s.Register("laptop-a", "linux", "amd64", 12, 32, "")
	if _, err := s.Approve(n.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Approve(n.ID); err == nil {
		t.Fatal("double approve should fail")
	}
	m, _, _ := s.Register("laptop-b", "linux", "amd64", 12, 32, "")
	if _, err := s.Deny(m.ID, "unknown hardware"); err != nil {
		t.Fatal(err)
	}
	got, _ := s.Get(m.ID)
	if got.Status != StatusDenied || got.Reason != "unknown hardware" {
		t.Fatalf("unexpected denied record: %#v", got)
	}
}

func TestExpiryAndReapproval(t *testing.T) {
	s := testStore(t)
	n, _, _ := s.Register("laptop-a", "linux", "amd64", 12, 32, "")
	if _, err := s.Approve(n.ID); err != nil {
		t.Fatal(err)
	}
	if err := s.MarkMinted(n.ID, "abc123", "K10ca::abc.secret"); err != nil {
		t.Fatal(err)
	}
	changed, err := s.ExpireIfElapsed(n.ID, time.Now().Add(TokenTTL+time.Minute))
	if err != nil || !changed {
		t.Fatalf("expected expiry: %v %v", changed, err)
	}
	if _, err := s.Approve(n.ID); err != nil {
		t.Fatalf("re-approve after expiry: %v", err)
	}
	got, _ := s.Get(n.ID)
	if got.Status != StatusApproved || got.TokenID != "" {
		t.Fatalf("re-approve should reset mint: %#v", got)
	}
}

func TestPersistenceRoundTrip(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "nodes.json")
	s, err := NewStore(path)
	if err != nil {
		t.Fatal(err)
	}
	n, _, err := s.Register("laptop-a", "linux", "amd64", 12, 32, "")
	if err != nil {
		t.Fatal(err)
	}
	reloaded, err := NewStore(path)
	if err != nil {
		t.Fatal(err)
	}
	got, err := reloaded.Get(n.ID)
	if err != nil || got.Hostname != "laptop-a" {
		t.Fatalf("reload = %#v, %v", got, err)
	}
}

func TestMarkPullLifecycle(t *testing.T) {
	s := testStore(t)
	n, _, err := s.Register("laptop-a", "linux", "amd64", 12, 32, "")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.Approve(n.ID); err != nil {
		t.Fatal(err)
	}

	started, err := s.MarkPull(n.ID, PullEventStarted, 0)
	if err != nil || started.PullState != PullPulling || started.PullAt.IsZero() {
		t.Fatalf("started = %#v, %v", started, err)
	}
	firstAt := started.PullAt

	// A repeated "started" report refreshes the timestamp so a slow pull
	// keeps its slot.
	time.Sleep(2 * time.Millisecond)
	restarted, err := s.MarkPull(n.ID, PullEventStarted, 0)
	if err != nil || restarted.PullState != PullPulling || !restarted.PullAt.After(firstAt) {
		t.Fatalf("restarted = %#v, %v (want PullAt after %v)", restarted, err, firstAt)
	}

	done, err := s.MarkPull(n.ID, PullEventDone, 0)
	if err != nil || done.PullState != PullWarm {
		t.Fatalf("done = %#v, %v", done, err)
	}
	failed, err := s.MarkPull(n.ID, PullEventFailed, 0)
	if err != nil || failed.PullState != PullFailed {
		t.Fatalf("failed = %#v, %v", failed, err)
	}

	progress, err := s.MarkPull(n.ID, PullEventProgress, 43)
	if err != nil || progress.PullState != PullPulling || progress.PullProgress != 43 {
		t.Fatalf("progress = %#v, %v", progress, err)
	}
	if _, err := s.MarkPull(n.ID, PullEventProgress, 101); err == nil {
		t.Fatal("progress 101 must be rejected")
	}

	if _, err := s.MarkPull(n.ID, "bogus", 0); err != ErrInvalidPullEvent {
		t.Fatalf("invalid event err = %v, want %v", err, ErrInvalidPullEvent)
	}
	if _, err := s.MarkPull("doesnotexist", PullEventStarted, 0); err != ErrNotFound {
		t.Fatalf("unknown id err = %v, want %v", err, ErrNotFound)
	}
}

func TestFreshPullersStaleness(t *testing.T) {
	s := testStore(t)
	a, _, _ := s.Register("laptop-a", "linux", "amd64", 12, 32, "")
	b, _, _ := s.Register("laptop-b", "linux", "amd64", 12, 32, "")
	pending, _, _ := s.Register("laptop-c", "linux", "amd64", 12, 32, "")
	for _, id := range []string{a.ID, b.ID} {
		if _, err := s.Approve(id); err != nil {
			t.Fatal(err)
		}
	}
	for _, id := range []string{a.ID, b.ID, pending.ID} {
		if _, err := s.MarkPull(id, PullEventStarted, 0); err != nil {
			t.Fatal(err)
		}
	}
	// Only approved nodes hold slots: the pending reporter is ignored.
	if got := s.FreshPullers(); len(got) != 2 {
		t.Fatalf("fresh pullers = %v, want 2 approved nodes", got)
	}

	// Age node a past the staleness window: its slot frees up.
	s.mu.Lock()
	s.nodes[a.ID].PullAt = time.Now().UTC().Add(-PullStaleAfter - time.Minute)
	s.mu.Unlock()
	got := s.FreshPullers()
	if len(got) != 1 || got[0] != b.ID {
		t.Fatalf("fresh pullers after staleness = %v, want [%s]", got, b.ID)
	}

	// A completed pull no longer holds a slot.
	if _, err := s.MarkPull(b.ID, PullEventDone, 0); err != nil {
		t.Fatal(err)
	}
	if got := s.FreshPullers(); len(got) != 0 {
		t.Fatalf("fresh pullers after done = %v, want none", got)
	}
}

func TestPullStatePersistenceRoundTrip(t *testing.T) {
	path := filepath.Join(t.TempDir(), "nodes.json")
	s, err := NewStore(path)
	if err != nil {
		t.Fatal(err)
	}
	n, _, err := s.Register("laptop-a", "linux", "amd64", 12, 32, "")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.Approve(n.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := s.MarkPull(n.ID, PullEventStarted, 0); err != nil {
		t.Fatal(err)
	}

	reloaded, err := NewStore(path)
	if err != nil {
		t.Fatal(err)
	}
	got, err := reloaded.Get(n.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got.PullState != PullPulling || got.PullAt.IsZero() {
		t.Fatalf("reloaded pull state = %#v, want pulling with timestamp", got)
	}
}

func TestRequestedRoleFromHostname(t *testing.T) {
	for hostname, want := range map[string]Role{
		"guest2":   RoleGuest,
		"Guest-x":  RoleGuest,
		"laptop-a": RoleHost,
	} {
		if got := RequestedRole(hostname); got != want {
			t.Fatalf("RequestedRole(%q) = %s, want %s", hostname, got, want)
		}
	}
}

func TestAdmitAsGuest(t *testing.T) {
	s, err := NewStore(filepath.Join(t.TempDir(), "nodes.json"))
	if err != nil {
		t.Fatal(err)
	}
	n, _, err := s.Register("guest-x", "linux", "amd64", 12, 32, "")
	if err != nil {
		t.Fatal(err)
	}
	got, err := s.AdmitAsGuest(n.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got.Status != StatusApproved || got.Role != RoleGuest {
		t.Fatalf("rejected node = %s/%s, want approved/guest", got.Status, got.Role)
	}
	// A guest poll must NOT mint k3s credentials: MarkMinted is never
	// called for guests, so the store keeps TokenID empty.
	if got.TokenID != "" || got.Token != "" {
		t.Fatal("guest admission must not carry a mint")
	}
	// Guests confirm their admission directly.
	if err := s.MarkJoined(n.ID); err != nil {
		t.Fatalf("guest join confirm: %v", err)
	}
	final, _ := s.Get(n.ID)
	if final.Status != StatusJoined || final.Role != RoleGuest {
		t.Fatalf("confirmed guest = %s/%s, want joined/guest", final.Status, final.Role)
	}
}

func TestLegacyRecordsDeriveRole(t *testing.T) {
	path := filepath.Join(t.TempDir(), "nodes.json")
	s, err := NewStore(path)
	if err != nil {
		t.Fatal(err)
	}
	n, _, _ := s.Register("guest-9", "linux", "amd64", 12, 32, "")
	if _, err := s.AdmitAsGuest(n.ID); err != nil {
		t.Fatal(err)
	}
	// Hand-rewind Role to simulate a pre-role database record.
	raw, _ := os.ReadFile(path)
	rewound := strings.Replace(string(raw), `"role":"guest"`, ``, 1)
	if err := os.WriteFile(path, []byte(rewound), 0o600); err != nil {
		t.Fatal(err)
	}
	reloaded, err := NewStore(path)
	if err != nil {
		t.Fatal(err)
	}
	got, _ := reloaded.Get(n.ID)
	if got.Role != RoleGuest {
		t.Fatalf("legacy record role = %q, want guest (derived from hostname)", got.Role)
	}
}

func TestReplaceResourcesSnapshot(t *testing.T) {
	s, err := NewStore(filepath.Join(t.TempDir(), "nodes.json"))
	if err != nil {
		t.Fatal(err)
	}
	n, _, _ := s.Register("laptop-r", "linux", "amd64", 12, 32, "nvidia")
	got, err := s.ReplaceResources(n.ID, []ResourceCheck{
		{Name: "nvidia-driver", State: ResourcePresent, Detail: "550.54"},
		{Name: "nvidia-container-toolkit", State: ResourceInstalling},
		{Name: "k3s-agent", State: ResourceDone},
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(got.Resources) != 3 || got.Resources[0].State != ResourcePresent {
		t.Fatalf("resources = %#v", got.Resources)
	}
	if got.Resources[0].UpdatedAt.IsZero() {
		t.Fatal("updated_at must be stamped")
	}
	// idempotent snapshot: the second replace wins wholesale
	second, err := s.ReplaceResources(n.ID, []ResourceCheck{
		{Name: "nvidia-container-toolkit", State: ResourceDone},
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(second.Resources) != 1 || second.Resources[0].State != ResourceDone {
		t.Fatalf("second snapshot = %#v", second.Resources)
	}
	// validation: unknown state, empty name, unknown node
	if _, err := s.ReplaceResources(n.ID, []ResourceCheck{{Name: "x", State: "maybe"}}); err == nil {
		t.Fatal("unknown state must be rejected")
	}
	if _, err := s.ReplaceResources(n.ID, []ResourceCheck{{Name: "", State: ResourceDone}}); err == nil {
		t.Fatal("empty name must be rejected")
	}
	if _, err := s.ReplaceResources("nope", nil); err == nil {
		t.Fatal("unknown node must be rejected")
	}
}
