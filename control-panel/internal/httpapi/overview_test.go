package httpapi

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/ldndrc/control-panel/internal/auth"
	"github.com/ldndrc/control-panel/internal/sessions"
)

// fakeLens satisfies ClusterLens without touching a cluster.
type fakeLens struct{}

func (fakeLens) Spec() sessions.Spec {
	return sessions.Spec{Image: "img:test", CPULimit: "2", MemLimit: "8Gi", GPU: "1", Storage: "5Gi"}
}

func (fakeLens) SessionPodsOnNode(nodeName string) ([]string, error) {
	if nodeName == "hari" {
		return []string{"s1", "s2", "s3"}, nil
	}
	return nil, nil
}

// fakeIPs satisfies NodeIPResolver with LAN address -> node name.
type fakeIPs struct{}

func (fakeIPs) IPs() map[string]string { return map[string]string{"10.0.0.7": "hari"} }

func TestOverviewRoute(t *testing.T) {
	dir := t.TempDir()
	store, err := sessions.NewStoreWithPath(dir + "/sessions.json")
	if err != nil {
		t.Fatalf("store: %v", err)
	}
	if _, err := store.Create("bob"); err != nil {
		t.Fatalf("create: %v", err)
	}
	// A second owner so pod attribution can distinguish others.
	if _, err := store.Create("alice"); err != nil {
		t.Fatalf("create alice: %v", err)
	}
	// Retro-tag bob's session onto node hari so history shows nodeName.
	bobCur, err := store.Current("bob")
	if err != nil {
		t.Fatalf("current: %v", err)
	}
	if _, err := store.SetStatus("bob", bobCur.ID, sessions.StatusReady, ""); err != nil {
		t.Fatalf("status: %v", err)
	}
	all := store.AllSessions()
	var bobID string
	for _, s := range all {
		if s.Username == "bob" {
			bobID = s.ID
		}
	}

	svc := auth.NewService([]byte("test-secret"), time.Hour)
	handler := NewRouter(Deps{
		Auth:          svc,
		Authenticator: auth.AllowAll{},
		Sessions:      store,
		Overview: OverviewDeps{
			History:  store,
			Lens:     fakeLens{},
			Registry: store,
			IPs:      fakeIPs{},
		},
	})

	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPost, "/api/auth/login", nil)
	req.Body = io.NopCloser(strings.NewReader(`{"username":"bob","password":"x"}`))
	handler.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("login: %d", rec.Code)
	}
	var login struct {
		Token string `json:"token"`
	}
	_ = json.Unmarshal(rec.Body.Bytes(), &login)

	rec = httptest.NewRecorder()
	req = httptest.NewRequest(http.MethodGet, "/api/overview", nil)
	req.Header.Set("Authorization", "Bearer "+login.Token)
	req.Header.Set("X-Forwarded-For", "10.0.0.7")
	handler.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("overview: %d %s", rec.Code, rec.Body.String())
	}
	var got struct {
		Username string `json:"username"`
		Sessions []struct {
			ID string `json:"id"`
		} `json:"sessions"`
		Spec struct {
			Image string `json:"image"`
			GPU   string `json:"gpu"`
		} `json:"spec"`
		Device struct {
			Role       string `json:"role"`
			PodsOnNode *struct {
				Total   int      `json:"total"`
				Others  int      `json:"others"`
				Members []string `json:"members"`
			} `json:"podsOnNode"`
		} `json:"device"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if got.Username != "bob" {
		t.Errorf("username = %q", got.Username)
	}
	if len(got.Sessions) != 1 || got.Sessions[0].ID != bobID {
		t.Errorf("history = %+v, want bob's session %q", got.Sessions, bobID)
	}
	if got.Spec.Image != "img:test" || got.Spec.GPU != "1" {
		t.Errorf("spec = %+v", got.Spec)
	}
	if got.Device.Role != "host" {
		t.Errorf("role = %q, want host (XFF matches node IP)", got.Device.Role)
	}
	if got.Device.PodsOnNode == nil || got.Device.PodsOnNode.Total != 3 {
		t.Errorf("podsOnNode = %+v", got.Device.PodsOnNode)
	}
}
