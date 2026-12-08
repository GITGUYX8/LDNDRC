package join

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"time"
)

// Client talks to the control panel nodes API.
type Client struct {
	BaseURL string // e.g. http://192.168.1.50:8082
	HTTP    *http.Client
}

// NewClient builds a client with sane timeouts.
func NewClient(baseURL string) *Client {
	return &Client{BaseURL: baseURL, HTTP: &http.Client{Timeout: 10 * time.Second}}
}

// Fingerprint is the laptop's hardware profile for registration.
type Fingerprint struct {
	Hostname string
	OS       string
	Arch     string
	CPU      int
	RAMGB    float64
	GPU      string
	JoinKey  string
}

// PollResult is one status poll. Token fields appear exactly once, on the
// first poll after approval; the token lives in memory only.
type PollResult struct {
	Status   string
	Reason   string
	Role     string `json:"role"`
	K3sURL   string `json:"k3s_url"`
	K3sToken string `json:"k3s_token"`
	NodeName string `json:"node_name"`
}

// do performs one request against the nodes API. body may be nil. The
// caller owns closing the response body.
func (c *Client) do(ctx context.Context, method, path string, body []byte) (*http.Response, error) {
	var r io.Reader
	if body != nil {
		r = bytes.NewReader(body)
	}
	req, err := http.NewRequestWithContext(ctx, method, c.BaseURL+path, r)
	if err != nil {
		return nil, err
	}
	return c.HTTP.Do(req)
}

// Register posts the fingerprint; idempotent server-side on re-run.
func (c *Client) Register(ctx context.Context, fp Fingerprint) (id string, err error) {
	body, _ := json.Marshal(map[string]any{
		"hostname": fp.Hostname, "os": fp.OS, "arch": fp.Arch,
		"cpu": fp.CPU, "ram_gb": fp.RAMGB, "gpu": fp.GPU, "join_key": fp.JoinKey,
	})
	resp, err := c.do(ctx, http.MethodPost, "/api/nodes/register", body)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusCreated && resp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("register: status %d", resp.StatusCode)
	}
	var out struct {
		ID string `json:"id"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&out); err != nil {
		return "", err
	}
	return out.ID, nil
}

// Poll fetches the current join status once.
func (c *Client) Poll(ctx context.Context, id string) (PollResult, error) {
	var out PollResult
	resp, err := c.do(ctx, http.MethodGet, "/api/nodes/"+id, nil)
	if err != nil {
		return out, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return out, fmt.Errorf("poll: status %d", resp.StatusCode)
	}
	if err := json.NewDecoder(resp.Body).Decode(&out); err != nil {
		return out, err
	}
	return out, nil
}

// waitFor polls every 5s until pred accepts a result or the timeout elapses.
// Transient poll errors are tolerated; only the deadline fails the wait.
func (c *Client) waitFor(ctx context.Context, id string, timeout time.Duration, pred func(PollResult) bool) (PollResult, error) {
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	t := time.NewTicker(5 * time.Second)
	defer t.Stop()
	for {
		res, err := c.Poll(ctx, id)
		if err == nil && pred(res) {
			return res, nil
		}
		select {
		case <-ctx.Done():
			return PollResult{}, ctx.Err()
		case <-t.C:
		}
	}
}

// WaitApproval polls every 5s until approved/denied/joined or timeout.
func (c *Client) WaitApproval(ctx context.Context, id string, timeout time.Duration) (PollResult, error) {
	res, err := c.waitFor(ctx, id, timeout, func(r PollResult) bool {
		return r.Status != "pending"
	})
	if err != nil {
		return PollResult{}, fmt.Errorf("approval wait timed out")
	}
	return res, nil
}

// WaitJoined polls every 5s until the record flips to joined (the server
// watcher verifies the k3s node turned Ready) or the timeout elapses.
func (c *Client) WaitJoined(ctx context.Context, id string, timeout time.Duration) error {
	if _, err := c.waitFor(ctx, id, timeout, func(r PollResult) bool {
		return r.Status == "joined"
	}); err != nil {
		return fmt.Errorf("join confirm timed out")
	}
	return nil
}

// ConfirmJoin tells the master the guest admission was accepted on the
// laptop. Guests never appear as k3s nodes, so the server-side watcher
// cannot verify them — the confirmation itself flips the record to
// joined (guests only).
func (c *Client) ConfirmJoin(ctx context.Context, id string) error {
	resp, err := c.do(ctx, http.MethodPost, "/api/nodes/"+id+"/confirm-join", nil)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("join confirm: status %d", resp.StatusCode)
	}
	return nil
}

// UploadDiagnostics posts a bundle file; the server caps it at 1MB.
func (c *Client) UploadDiagnostics(ctx context.Context, id string, bundle []byte) error {
	resp, err := c.do(ctx, http.MethodPost, "/api/nodes/"+id+"/diagnostics", bundle)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusCreated {
		return fmt.Errorf("upload: status %d", resp.StatusCode)
	}
	return nil
}
