package httpapi

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/ldndrc/control-panel/internal/auth"
	"github.com/ldndrc/control-panel/internal/nodes"
	"github.com/ldndrc/control-panel/internal/sessions"
)

type fakeMinter struct {
	calls int
}

func (f *fakeMinter) MintToken(context.Context, string, string) (string, string, error) {
	f.calls++
	return fmt.Sprintf("K10fakehash::token%d.secret%d", f.calls, f.calls), fmt.Sprintf("token%d", f.calls), nil
}

func nodesHandler(t *testing.T, minter nodes.Minter) (http.Handler, *nodes.Store) {
	t.Helper()
	authService := auth.NewService([]byte("test-secret"), time.Hour)
	store, err := nodes.NewStore(filepath.Join(t.TempDir(), "nodes.json"))
	if err != nil {
		t.Fatal(err)
	}
	return NewRouter(Deps{
		Auth:          authService,
		Authenticator: auth.AllowAll{},
		Sessions:      sessions.NewStore(),
		Nodes:         store,
		Minter:        minter,
	}), store
}

func postNodeJSON(t *testing.T, handler http.Handler, method, path, token, body string) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest(method, path, strings.NewReader(body))
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	recorder := httptest.NewRecorder()
	handler.ServeHTTP(recorder, req)
	return recorder
}

func registerNode(t *testing.T, handler http.Handler, hostname string) string {
	t.Helper()
	reg := postNodeJSON(t, handler, http.MethodPost, "/api/nodes/register", "",
		fmt.Sprintf(`{"hostname":%q,"os":"linux","arch":"amd64","cpu":12,"ram_gb":32}`, hostname))
	if reg.Code != http.StatusCreated {
		t.Fatalf("register %s status = %d: %s", hostname, reg.Code, reg.Body.String())
	}
	var body struct {
		ID string `json:"id"`
	}
	if err := json.NewDecoder(reg.Body).Decode(&body); err != nil {
		t.Fatal(err)
	}
	return body.ID
}

func TestNodesRegisterApprovePollFlow(t *testing.T) {
	t.Setenv("K3S_JOIN_URL", "https://master:6443")
	minter := &fakeMinter{}
	handler, _ := nodesHandler(t, minter)
	authService := auth.NewService([]byte("test-secret"), time.Hour)
	operator := issueTestToken(t, authService, "operator")

	reg := postNodeJSON(t, handler, http.MethodPost, "/api/nodes/register", "",
		`{"hostname":"laptop-a","os":"linux","arch":"amd64","cpu":12,"ram_gb":32,"gpu":"NVIDIA RTX"}`)
	if reg.Code != http.StatusCreated {
		t.Fatalf("register status = %d, want 201: %s", reg.Code, reg.Body.String())
	}
	var regBody struct {
		ID     string `json:"id"`
		Status string `json:"status"`
	}
	if err := json.NewDecoder(reg.Body).Decode(&regBody); err != nil {
		t.Fatal(err)
	}

	list := postNodeJSON(t, handler, http.MethodGet, "/api/nodes", "", "")
	if list.Code != http.StatusUnauthorized {
		t.Fatalf("anon list status = %d, want 401", list.Code)
	}

	approve := postNodeJSON(t, handler, http.MethodPost, "/api/nodes/"+regBody.ID+"/approve", operator, "{}")
	if approve.Code != http.StatusOK {
		t.Fatalf("approve status = %d: %s", approve.Code, approve.Body.String())
	}

	poll := postNodeJSON(t, handler, http.MethodGet, "/api/nodes/"+regBody.ID, "", "")
	var pollBody struct {
		Status   string `json:"status"`
		K3sToken string `json:"k3s_token"`
		K3sURL   string `json:"k3s_url"`
		NodeName string `json:"node_name"`
	}
	if err := json.NewDecoder(poll.Body).Decode(&pollBody); err != nil {
		t.Fatal(err)
	}
	if pollBody.Status != "approved" || pollBody.K3sToken == "" || pollBody.NodeName == "" {
		t.Fatalf("poll missing token payload: %#v", pollBody)
	}
	if minter.calls != 1 {
		t.Fatalf("minter calls = %d, want 1", minter.calls)
	}

	again := postNodeJSON(t, handler, http.MethodGet, "/api/nodes/"+regBody.ID, "", "")
	var againBody struct {
		Status   string `json:"status"`
		K3sToken string `json:"k3s_token"`
	}
	if err := json.NewDecoder(again.Body).Decode(&againBody); err != nil {
		t.Fatal(err)
	}
	// Re-polls serve the stored token — a laptop that missed the minting
	// response joins without fresh approval — but the minter must run once.
	if againBody.K3sToken != pollBody.K3sToken || minter.calls != 1 {
		t.Fatalf("re-poll must serve the stored token unchanged: %#v calls=%d", againBody, minter.calls)
	}
}

func TestNodesDiagnosticsUpload(t *testing.T) {
	handler, _ := nodesHandler(t, &fakeMinter{})

	reg := postNodeJSON(t, handler, http.MethodPost, "/api/nodes/register", "",
		`{"hostname":"laptop-d","os":"linux","arch":"amd64","cpu":12,"ram_gb":32}`)
	var regBody struct {
		ID string `json:"id"`
	}
	if err := json.NewDecoder(reg.Body).Decode(&regBody); err != nil {
		t.Fatal(err)
	}
	up := postNodeJSON(t, handler, http.MethodPost, "/api/nodes/"+regBody.ID+"/diagnostics", "",
		"OS: linux\nchecks: ok\n")
	if up.Code != http.StatusCreated {
		t.Fatalf("upload status = %d: %s", up.Code, up.Body.String())
	}
	missing := postNodeJSON(t, handler, http.MethodPost, "/api/nodes/doesnotexist/diagnostics", "", "x")
	if missing.Code != http.StatusNotFound {
		t.Fatalf("unknown id status = %d, want 404", missing.Code)
	}
	big := postNodeJSON(t, handler, http.MethodPost, "/api/nodes/"+regBody.ID+"/diagnostics", "",
		strings.Repeat("x", nodes.MaxDiagnosticsBytes+1))
	if big.Code != http.StatusRequestEntityTooLarge {
		t.Fatalf("oversize status = %d, want 413", big.Code)
	}
}

func TestNodesDenyAndUnknown(t *testing.T) {
	handler, _ := nodesHandler(t, &fakeMinter{})
	authService := auth.NewService([]byte("test-secret"), time.Hour)
	operator := issueTestToken(t, authService, "operator")

	reg := postNodeJSON(t, handler, http.MethodPost, "/api/nodes/register", "",
		`{"hostname":"laptop-b","os":"linux","arch":"amd64","cpu":12,"ram_gb":32}`)
	var regBody struct {
		ID string `json:"id"`
	}
	if err := json.NewDecoder(reg.Body).Decode(&regBody); err != nil {
		t.Fatal(err)
	}
	deny := postNodeJSON(t, handler, http.MethodPost, "/api/nodes/"+regBody.ID+"/deny", operator, `{"reason":"nope"}`)
	if deny.Code != http.StatusOK {
		t.Fatalf("deny status = %d", deny.Code)
	}
	poll := postNodeJSON(t, handler, http.MethodGet, "/api/nodes/"+regBody.ID, "", "")
	if !strings.Contains(poll.Body.String(), "denied") {
		t.Fatalf("expected denied status: %s", poll.Body.String())
	}
	missing := postNodeJSON(t, handler, http.MethodGet, "/api/nodes/doesnotexist", "", "")
	if missing.Code != http.StatusNotFound {
		t.Fatalf("unknown id status = %d, want 404", missing.Code)
	}
}

func TestNodesPullStatusLifecycle(t *testing.T) {
	handler, _ := nodesHandler(t, &fakeMinter{})
	id := registerNode(t, handler, "laptop-pull")

	missing := postNodeJSON(t, handler, http.MethodPost,
		"/api/nodes/doesnotexist/pull-status", "", `{"event":"started"}`)
	if missing.Code != http.StatusNotFound {
		t.Fatalf("unknown id status = %d, want 404", missing.Code)
	}
	badEvent := postNodeJSON(t, handler, http.MethodPost,
		"/api/nodes/"+id+"/pull-status", "", `{"event":"bogus"}`)
	if badEvent.Code != http.StatusBadRequest {
		t.Fatalf("invalid event status = %d, want 400", badEvent.Code)
	}
	badBody := postNodeJSON(t, handler, http.MethodPost,
		"/api/nodes/"+id+"/pull-status", "", `not json`)
	if badBody.Code != http.StatusBadRequest {
		t.Fatalf("invalid body status = %d, want 400", badBody.Code)
	}

	for _, tc := range []struct{ event, want string }{
		{"started", "pulling"},
		{"started", "pulling"}, // repeated started refreshes, stays pulling
		{"done", "warm"},
		{"failed", "failed"},
	} {
		res := postNodeJSON(t, handler, http.MethodPost,
			"/api/nodes/"+id+"/pull-status", "", fmt.Sprintf(`{"event":%q}`, tc.event))
		if res.Code != http.StatusOK {
			t.Fatalf("%s status = %d: %s", tc.event, res.Code, res.Body.String())
		}
		var body struct {
			ID   string `json:"id"`
			Pull string `json:"pull"`
		}
		if err := json.NewDecoder(res.Body).Decode(&body); err != nil {
			t.Fatal(err)
		}
		if body.ID != id || body.Pull != tc.want {
			t.Fatalf("%s response = %#v, want pull %q", tc.event, body, tc.want)
		}
	}
}

func TestNodesPullQueueConcurrency(t *testing.T) {
	t.Setenv("K3S_JOIN_URL", "https://master:6443")
	t.Setenv("SESSION_IMAGE", "ldndrc/ros2-gz:test")
	t.Setenv("IMAGE_REGISTRY_URL", "http://192.168.4.1:5000")
	t.Setenv("IMAGE_PULL_CONCURRENCY", "2")

	handler, _ := nodesHandler(t, &fakeMinter{})
	authService := auth.NewService([]byte("test-secret"), time.Hour)
	operator := issueTestToken(t, authService, "operator")

	ids := make([]string, 0, 3)
	for _, host := range []string{"laptop-q1", "laptop-q2", "laptop-q3"} {
		id := registerNode(t, handler, host)
		approve := postNodeJSON(t, handler, http.MethodPost, "/api/nodes/"+id+"/approve", operator, "{}")
		if approve.Code != http.StatusOK {
			t.Fatalf("approve %s status = %d: %s", host, approve.Code, approve.Body.String())
		}
		ids = append(ids, id)
	}
	for _, id := range ids[:2] {
		res := postNodeJSON(t, handler, http.MethodPost,
			"/api/nodes/"+id+"/pull-status", "", `{"event":"started"}`)
		if res.Code != http.StatusOK {
			t.Fatalf("pull start status = %d: %s", res.Code, res.Body.String())
		}
	}

	type pollBody struct {
		Status        string `json:"status"`
		Image         string `json:"image"`
		Registry      string `json:"registry"`
		CanPull       bool   `json:"can_pull"`
		QueuePosition int    `json:"queue_position"`
		K3sToken      string `json:"k3s_token"`
	}
	poll := func(id string) pollBody {
		t.Helper()
		res := postNodeJSON(t, handler, http.MethodGet, "/api/nodes/"+id, "", "")
		if res.Code != http.StatusOK {
			t.Fatalf("poll %s status = %d: %s", id, res.Code, res.Body.String())
		}
		var body pollBody
		if err := json.NewDecoder(res.Body).Decode(&body); err != nil {
			t.Fatal(err)
		}
		return body
	}

	// Two slots are held by the first two hosts, so a third approved
	// node waits behind both of them.
	third := poll(ids[2])
	if third.Status != "approved" || third.Image != "ldndrc/ros2-gz:test" ||
		third.Registry != "http://192.168.4.1:5000" ||
		third.CanPull || third.QueuePosition != 2 {
		t.Fatalf("third node poll = %#v, want queued at position 2", third)
	}

	// A host that is already pulling may keep pulling, on both the
	// first-mint branch and the already-minted branch.
	first := poll(ids[0])
	if first.K3sToken == "" {
		t.Fatalf("first poll must mint a token: %#v", first)
	}
	if !first.CanPull || first.QueuePosition != 0 ||
		first.Image != "ldndrc/ros2-gz:test" || first.Registry != "http://192.168.4.1:5000" {
		t.Fatalf("own-pulling node poll = %#v", first)
	}
	firstAgain := poll(ids[0])
	// The already-minted branch serves the STORED token (no re-mint), so a
	// laptop that missed the minting response can still join on re-run.
	if firstAgain.K3sToken != first.K3sToken {
		t.Fatalf("second poll must serve the stored token, got %#v want %#v", firstAgain.K3sToken, first.K3sToken)
	}
	if !firstAgain.CanPull || firstAgain.QueuePosition != 0 ||
		firstAgain.Image != "ldndrc/ros2-gz:test" {
		t.Fatalf("already-minted node poll = %#v", firstAgain)
	}
}

func TestNodesJoinedPollCarriesPullFields(t *testing.T) {
	t.Setenv("K3S_JOIN_URL", "https://master:6443")
	t.Setenv("SESSION_IMAGE", "ldndrc/ros2-gz:test")
	t.Setenv("IMAGE_REGISTRY_URL", "http://192.168.4.1:5000")

	handler, store := nodesHandler(t, &fakeMinter{})
	id := registerNode(t, handler, "laptop-rejoin")
	if _, err := store.Approve(id); err != nil {
		t.Fatal(err)
	}
	if err := store.MarkMinted(id, "tok1", "K10fake::tok.secret"); err != nil {
		t.Fatal(err)
	}
	if err := store.MarkJoined(id); err != nil {
		t.Fatal(err)
	}

	res := postNodeJSON(t, handler, http.MethodGet, "/api/nodes/"+id, "", "")
	if res.Code != http.StatusOK {
		t.Fatalf("joined poll status = %d: %s", res.Code, res.Body.String())
	}
	var body struct {
		Status        string `json:"status"`
		Image         string `json:"image"`
		Registry      string `json:"registry"`
		CanPull       bool   `json:"can_pull"`
		QueuePosition int    `json:"queue_position"`
		K3sToken      string `json:"k3s_token"`
	}
	if err := json.NewDecoder(res.Body).Decode(&body); err != nil {
		t.Fatal(err)
	}
	if body.Status != "joined" || body.Image != "ldndrc/ros2-gz:test" ||
		body.Registry != "http://192.168.4.1:5000" || !body.CanPull {
		t.Fatalf("joined poll = %#v, want status joined + pull fields", body)
	}
	if body.K3sToken != "" {
		t.Fatalf("joined poll must not mint a token: %#v", body)
	}
}
