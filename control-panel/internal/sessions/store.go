// Package sessions owns the control-plane session contract. Kubernetes
// provisioning is deliberately behind the Provisioner seam so this package
// can be tested without a cluster.
package sessions

import (
	"crypto/rand"
	"errors"
	"fmt"
	"os"
	"sync"
	"time"

	"github.com/ldndrc/control-panel/internal/jsonstore"
)

type Status string

const (
	StatusProvisioning Status = "provisioning"
	StatusReady        Status = "ready"
	StatusStopped      Status = "stopped"
	StatusError        Status = "error"
)

// Active reports whether the session is live — provisioned or on its way
// there. Stopped and errored records are terminal history, not a current
// session. This is the single definition of "active"; nothing should
// re-type the terminal test by hand.
func (s Status) Active() bool {
	switch s {
	case StatusProvisioning, StatusReady:
		return true
	default:
		return false
	}
}

// Ready reports whether the session is provisioned and able to serve
// traffic.
func (s Status) Ready() bool { return s == StatusReady }

// Session identifies one private workspace owned by one user.
type Session struct {
	ID           string    `json:"id"`
	Username     string    `json:"username"`
	WorkloadName string    `json:"workloadName"`
	ServiceName  string    `json:"serviceName"`
	RosDomainID  int       `json:"rosDomainId"`
	Status       Status    `json:"status"`
	NodeName     string    `json:"nodeName,omitempty"`
	Error        string    `json:"error,omitempty"`
	CreatedAt    time.Time `json:"createdAt"`
	UpdatedAt    time.Time `json:"updatedAt"`
}

// Active reports whether the session is live. See Status.Active.
func (s Session) Active() bool { return s.Status.Active() }

var (
	ErrSessionExists = errors.New("user already has an active session")
	ErrNotFound      = errors.New("session not found")
	ErrForbidden     = errors.New("session does not belong to user")
	ErrInvalidStatus = errors.New("invalid session status transition")
)

// Provisioner creates and removes the Kubernetes resources for a session.
type Provisioner interface {
	Apply(Session) error
	Delete(Session) error
}

// StatusProvider lets a Kubernetes-backed provisioner reconcile workload
// readiness before the gateway accepts browser traffic.
type StatusProvider interface {
	Ready(Session) (bool, error)
}

// Store tracks session ownership and lifecycle. With a path set, every
// mutation is saved to a JSON file (same crash-safe-ish pattern as the
// nodes store: write the whole map under lock); without a path the store
// is purely in-memory. Production persistence can be added without
// changing the API.
type Store struct {
	mu          sync.RWMutex
	path        string
	sessions    map[string]Session
	provisioner Provisioner
}

func NewStore() *Store {
	return NewStoreWithProvisioner(nil)
}

func NewStoreWithProvisioner(provisioner Provisioner) *Store {
	return &Store{
		sessions:    make(map[string]Session),
		provisioner: provisioner,
	}
}

// NewStoreWithPath loads prior sessions from path (absent file starts
// empty) and persists every mutation there. A corrupt file is a hard
// error: silently starting empty would orphan live workloads.
func NewStoreWithPath(path string) (*Store, error) {
	return NewStoreWithProvisionerAndPath(nil, path)
}

// NewStoreWithProvisionerAndPath combines a provisioner with file persistence.
func NewStoreWithProvisionerAndPath(provisioner Provisioner, path string) (*Store, error) {
	s := &Store{
		path:        path,
		sessions:    make(map[string]Session),
		provisioner: provisioner,
	}
	if path == "" {
		return s, nil
	}
	var saved struct {
		Sessions map[string]Session `json:"sessions"`
	}
	if err := jsonstore.Load(path, &saved); err != nil {
		if os.IsNotExist(err) {
			return s, nil
		}
		var pathErr *os.PathError
		if errors.As(err, &pathErr) {
			return nil, fmt.Errorf("read sessions db: %w", err)
		}
		return nil, fmt.Errorf("parse sessions db: %w", err)
	}
	for id, session := range saved.Sessions {
		s.sessions[id] = session
	}
	return s, nil
}

// Reconcile compares loaded sessions against live workloads: records whose
// Deployment still exists are adopted as-is (readiness re-probes lazily on
// next Current), records whose workload is gone are tombstoned to stopped
// with a message — never silently deleted, never auto-reprovisioned.
// exists reports workload presence; it must fail open (true on error) so a
// transient API outage cannot mass-tombstone live sessions.
func (s *Store) Reconcile(exists func(Session) bool) (adopted, tombstoned int) {
	s.mu.RLock()
	live := make([]Session, 0, len(s.sessions))
	for _, session := range s.sessions {
		if session.Active() {
			live = append(live, session)
		}
	}
	s.mu.RUnlock()
	for _, session := range live {
		if exists(session) {
			adopted++
			continue
		}
		if _, err := s.setStatus(session.Username, session.ID, StatusStopped, "workload gone at restart"); err == nil {
			tombstoned++
		}
	}
	return adopted, tombstoned
}

// saveLocked writes the full session map, atomically replacing the file so a
// torn write can never leave a corrupt database. Caller must hold the lock,
// mirroring the nodes store pattern.
func (s *Store) saveLocked() error {
	if s.path == "" {
		return nil
	}
	return jsonstore.Save(s.path, struct {
		Sessions map[string]Session `json:"sessions"`
	}{Sessions: s.sessions})
}

func (s *Store) Create(username string) (Session, error) {
	if username == "" {
		return Session{}, errors.New("username is required")
	}

	s.mu.Lock()
	for _, existing := range s.sessions {
		if existing.Username == username && existing.Active() {
			s.mu.Unlock()
			return Session{}, ErrSessionExists
		}
	}
	id, err := newID()
	if err != nil {
		s.mu.Unlock()
		return Session{}, fmt.Errorf("generate session id: %w", err)
	}
	domainID, err := s.nextDomainIDLocked()
	if err != nil {
		s.mu.Unlock()
		return Session{}, err
	}
	now := time.Now().UTC()
	session := Session{
		ID:           id,
		Username:     username,
		WorkloadName: "ros2-session-" + id,
		ServiceName:  "ros2-session-" + id,
		RosDomainID:  domainID,
		Status:       StatusProvisioning,
		CreatedAt:    now,
		UpdatedAt:    now,
	}
	s.sessions[id] = session
	if err := s.saveLocked(); err != nil {
		delete(s.sessions, id)
		s.mu.Unlock()
		return Session{}, fmt.Errorf("persist session: %w", err)
	}
	provisioner := s.provisioner
	s.mu.Unlock()

	if provisioner != nil {
		if err := provisioner.Apply(session); err != nil {
			_, _ = s.setStatus(username, id, StatusError, err.Error())
			return Session{}, fmt.Errorf("provision session: %w", err)
		}
	}
	return session, nil
}

// List returns the user's active session — the same definition of "current"
// as Current. A terminal record is history, not a current session, so List
// and Current can never disagree. Users have at most one active session;
// the slice shape is kept for the API.
func (s *Store) List(username string) []Session {
	s.mu.RLock()
	defer s.mu.RUnlock()
	out := make([]Session, 0, 1)
	for _, sess := range s.sessions {
		if sess.Username == username && sess.Active() {
			out = append(out, sess)
		}
	}
	return out
}

// History returns every session record for a user across their lifetime —
// active, stopped and errored. Unlike List it does not collapse to the
// current session; the student record page renders this as an archive.
func (s *Store) History(username string) []Session {
	s.mu.RLock()
	defer s.mu.RUnlock()
	out := make([]Session, 0, 4)
	for _, sess := range s.sessions {
		if sess.Username == username {
			out = append(out, sess)
		}
	}
	// Newest first for the ledger.
	for i := 1; i < len(out); i++ {
		for j := i; j > 0 && out[j].CreatedAt.After(out[j-1].CreatedAt); j-- {
			out[j], out[j-1] = out[j-1], out[j]
		}
	}
	return out
}

// AllSessions returns every session record regardless of owner. The
// student record page uses it to attribute pods on a Host node to users.
func (s *Store) AllSessions() []Session {
	s.mu.RLock()
	defer s.mu.RUnlock()
	out := make([]Session, 0, len(s.sessions))
	for _, sess := range s.sessions {
		out = append(out, sess)
	}
	return out
}

func (s *Store) Get(username, id string) (Session, error) {
	s.mu.RLock()
	session, ok := s.sessions[id]
	if !ok {
		s.mu.RUnlock()
		return Session{}, ErrNotFound
	}
	if session.Username != username {
		s.mu.RUnlock()
		return Session{}, ErrForbidden
	}
	provisioner := s.provisioner
	needsProbe := session.Status == StatusProvisioning
	s.mu.RUnlock()
	// Same lazy readiness as Current: the launch stepper polls this
	// endpoint, so it must heal provisioning -> ready (R4 prerequisite).
	if needsProbe {
		if statusProvider, ok := provisioner.(StatusProvider); ok {
			ready, err := statusProvider.Ready(session)
			if err != nil {
				return Session{}, fmt.Errorf("check session readiness: %w", err)
			}
			if ready {
				return s.setStatus(username, id, StatusReady, "")
			}
		}
	}
	return session, nil
}

// Current returns the authenticated user's active session. There is no
// ownership index to drift: the map is scanned for an active record, the
// same predicate List uses.
func (s *Store) Current(username string) (Session, error) {
	s.mu.RLock()
	var session Session
	found := false
	for _, sess := range s.sessions {
		if sess.Username != username || !sess.Active() {
			continue
		}
		// Invariant: at most one active session per user. If a hand-edited
		// database ever holds more, pick the newest deterministically.
		if !found || sess.CreatedAt.After(session.CreatedAt) {
			session = sess
			found = true
		}
	}
	if !found {
		s.mu.RUnlock()
		return Session{}, ErrNotFound
	}
	id := session.ID
	provisioner := s.provisioner
	s.mu.RUnlock()
	if statusProvider, ok := provisioner.(StatusProvider); ok && session.Status == StatusProvisioning {
		ready, err := statusProvider.Ready(session)
		if err != nil {
			return Session{}, fmt.Errorf("check session readiness: %w", err)
		}
		if ready {
			session, err = s.setStatus(username, id, StatusReady, "")
			if err != nil {
				return Session{}, err
			}
		}
	}
	return session, nil
}

func (s *Store) SetStatus(username, id string, status Status, message string) (Session, error) {
	return s.setStatus(username, id, status, message)
}

func (s *Store) setStatus(username, id string, status Status, message string) (Session, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	session, ok := s.sessions[id]
	if !ok {
		return Session{}, ErrNotFound
	}
	if session.Username != username {
		return Session{}, ErrForbidden
	}
	if !validTransition(session.Status, status) {
		return Session{}, fmt.Errorf("%w: %s -> %s", ErrInvalidStatus, session.Status, status)
	}
	session.Status = status
	session.Error = message
	session.UpdatedAt = time.Now().UTC()
	s.sessions[id] = session
	// Durability is best-effort after the in-memory truth: on save failure
	// the mutation stands (callers see an error) and the next mutation
	// re-saves. Rolling back real state over a disk error would be worse.
	if err := s.saveLocked(); err != nil {
		return session, fmt.Errorf("persist session: %w", err)
	}
	return session, nil
}

func (s *Store) Delete(username, id string) (Session, error) {
	session, err := s.Get(username, id)
	if err != nil {
		return Session{}, err
	}
	if session.Status == StatusStopped {
		return session, nil
	}
	if s.provisioner != nil {
		if err := s.provisioner.Delete(session); err != nil {
			return Session{}, fmt.Errorf("delete session: %w", err)
		}
	}
	return s.setStatus(username, id, StatusStopped, "")
}

func (s *Store) nextDomainIDLocked() (int, error) {
	used := make(map[int]bool)
	for _, session := range s.sessions {
		if session.Active() {
			used[session.RosDomainID] = true
		}
	}
	for id := 100; id <= 232; id++ {
		if !used[id] {
			return id, nil
		}
	}
	return 0, errors.New("no ROS domain IDs available")
}

func validTransition(from, to Status) bool {
	switch from {
	case StatusProvisioning:
		return to == StatusReady || to == StatusError || to == StatusStopped
	case StatusReady:
		return to == StatusError || to == StatusStopped
	default:
		return false
	}
}

func newID() (string, error) {
	var bytes [6]byte
	if _, err := rand.Read(bytes[:]); err != nil {
		return "", err
	}
	return fmt.Sprintf("%x", bytes), nil
}
