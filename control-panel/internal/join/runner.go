package join

import (
	"context"
	"fmt"
	"os/exec"
	"time"
)

// RunConfig drives one end-to-end join. Installers are injected so tests
// run the full flow against a fake server without touching the machine.
type RunConfig struct {
	Client      *Client
	Hostname    string
	OS          string
	Arch        string
	HW          Hardware
	JoinKey     string
	Master      Master
	ControlURL  string // http://master:8082 for approval messages
	NeedToolkit bool
	ToolkitFn   func() error
	// SkipNote records why a toolkit install was skipped (test-GPU
	// override or user decline); emitted to the step log so the skip
	// is visible, never silent.
	SkipNote string
	AgentFn  func(k3sURL, token, nodeName string) error
	// AgentPresentFn reports that a k3s agent is already installed and
	// running on this laptop (a previous session). When true the installer
	// is skipped entirely — no get.k3s.io fetch, no re-run over an active
	// agent — and the flow goes straight to verifying with the master.
	AgentPresentFn func() bool
	Timeout        time.Duration
	Emit           func(string)
	BundleDir      string
}

// AgentPresent is the default presence probe: the k3s-agent service is
// installed AND active.
func AgentPresent() bool {
	return exec.Command("systemctl", "is-active", "--quiet", "k3s-agent").Run() == nil
}

func (c RunConfig) emit(s string) {
	if c.Emit != nil {
		c.Emit(s)
	}
}

// OutcomeKind classifies how a join run ended.
type OutcomeKind int

const (
	OutcomeFailed OutcomeKind = iota
	OutcomeHostJoined
	OutcomeGuestJoined
)

// Outcome is the terminal result of a join run. ID and NodeName come from
// the master (the ldndrc- prefix is minted server-side); NodeName is empty
// for guests, which never become k3s nodes. NetworkHealthy records whether
// the approval poll proved the master reachable, which is what gates
// diagnostics upload.
type Outcome struct {
	Kind           OutcomeKind
	Err            error // failure cause; non-nil only when Kind == OutcomeFailed
	ID             string
	NodeName       string
	NetworkHealthy bool
}

// stepLog is the single journal: every line is appended to Steps (for the
// diagnostics bundle) and emitted to the TUI at the same time.
type stepLog struct {
	cfg   RunConfig
	steps []string
}

func (l *stepLog) step(format string, args ...any) {
	msg := fmt.Sprintf(format, args...)
	l.steps = append(l.steps, msg)
	l.cfg.emit(msg)
}

// RunJoin executes register → approval wait → install → join confirm, then
// reports the outcome: the diagnostics bundle is always written locally and
// uploaded whenever the master proved reachable. It returns the Done-screen
// message and, on failure, the cause.
func RunJoin(ctx context.Context, cfg RunConfig) (string, error) {
	log := &stepLog{cfg: cfg}
	outcome := run(ctx, cfg, log)
	return report(cfg, log.steps, outcome)
}

func run(ctx context.Context, cfg RunConfig, log *stepLog) Outcome {
	timeout := cfg.Timeout
	if timeout == 0 {
		timeout = 15 * time.Minute
	}

	log.step("registering with master %s", cfg.Master.Addr())
	id, err := cfg.Client.Register(ctx, Fingerprint{
		Hostname: cfg.Hostname, OS: cfg.OS, Arch: cfg.Arch,
		CPU: cfg.HW.CPU, RAMGB: cfg.HW.RAMGB, GPU: cfg.HW.GPU, JoinKey: cfg.JoinKey,
	})
	if err != nil {
		log.step("register failed: %v", err)
		return Outcome{Kind: OutcomeFailed, Err: err}
	}
	log.step("registered as %s", id)
	log.step("waiting for operator approval at %s (polling every 5s)", cfg.ControlURL)

	res, err := cfg.Client.WaitApproval(ctx, id, timeout)
	if err != nil {
		log.step("approval wait: %v", err)
		return Outcome{Kind: OutcomeFailed, Err: err, ID: id}
	}
	// The approval poll is the reachability proof that gates uploads. A
	// denial means the operator already made the call; don't ship a bundle
	// they did not ask for.
	networkHealthy := res.Status != "denied"
	out := Outcome{ID: id, NetworkHealthy: networkHealthy}

	switch res.Status {
	case "denied":
		msg := "operator denied the request"
		if res.Reason != "" {
			msg += ": " + res.Reason
		}
		log.step("%s", msg)
		out.Kind, out.Err = OutcomeFailed, fmt.Errorf("%s", msg)
		return out
	case "joined":
		log.step("already joined")
		out.Kind, out.NodeName = OutcomeHostJoined, res.NodeName
		return out
	}
	if res.Role == "guest" {
		// Rejected as a host but admitted as a guest: the machine joins
		// browser-only — no k3s agent, no NVIDIA toolkit, no workloads.
		log.step("admitted as guest (browser-only) — host role not granted")
		if err := cfg.Client.ConfirmJoin(ctx, id); err != nil {
			log.step("join confirm: %v", err)
			out.Kind, out.Err = OutcomeFailed, err
			return out
		}
		log.step("joined")
		out.Kind = OutcomeGuestJoined
		return out
	}
	if res.K3sToken == "" || res.K3sURL == "" || res.NodeName == "" {
		err := fmt.Errorf("approved but no token payload (is K3S_JOIN_URL set on the master?)")
		log.step("%v", err)
		out.Kind, out.Err = OutcomeFailed, err
		return out
	}
	log.step("short-lived token received (memory only, never shown)")

	toolkit := cfg.ToolkitFn
	if toolkit == nil {
		toolkit = InstallToolkit
	}
	if cfg.NeedToolkit {
		log.step("installing NVIDIA container toolkit (consented)")
		if err := toolkit(); err != nil {
			log.step("toolkit install: %v", err)
			out.Kind, out.Err = OutcomeFailed, err
			return out
		}
		log.step("toolkit installed")
	} else if cfg.SkipNote != "" {
		log.step("toolkit skipped (%s)", cfg.SkipNote)
	}
	agent := cfg.AgentFn
	if agent == nil {
		agent = InstallAgent
	}
	present := cfg.AgentPresentFn
	if present == nil {
		present = AgentPresent
	}
	if present() {
		log.step("k3s agent already running from a previous session — skipping the installer")
	} else {
		log.step("installing k3s agent as %s", res.NodeName)
		if err := agent(res.K3sURL, res.K3sToken, res.NodeName); err != nil {
			log.step("agent install: %v", err)
			out.Kind, out.Err = OutcomeFailed, err
			return out
		}
	}
	log.step("agent installed, waiting for the master to confirm Ready + label")
	if err := cfg.Client.WaitJoined(ctx, id, timeout); err != nil {
		log.step("%v", err)
		out.Kind, out.Err = OutcomeFailed, err
		return out
	}
	log.step("joined")
	out.Kind, out.NodeName = OutcomeHostJoined, res.NodeName
	return out
}

// report is the one terminal path: it writes the bundle locally, uploads it
// when the master was reachable (a failure is exactly when diagnostics
// matter most), and builds the Done-screen message from the outcome.
func report(cfg RunConfig, steps []string, out Outcome) (string, error) {
	bundle := Bundle{Hostname: cfg.Hostname, OS: cfg.OS, Steps: steps}
	path, werr := bundle.WriteLocal(cfg.BundleDir)
	if werr != nil {
		path = ""
	}

	attempted := out.ID != "" && out.NetworkHealthy
	uploaded := false
	if attempted {
		uploaded = cfg.Client.MaybeUpload(context.Background(), out.ID, bundle.Render(), true) == nil
	}

	var msg string
	switch out.Kind {
	case OutcomeHostJoined:
		msg = "joined! This laptop is now a cluster Host"
		if out.NodeName != "" {
			msg += " (node " + out.NodeName + ")"
		}
		msg += "." + diagnosticsNote(uploaded, attempted, path) + " Leave anytime with k3s-uninstall.sh."
	case OutcomeGuestJoined:
		msg = "admitted! This laptop joined as a cluster Guest (browser-only)." + diagnosticsNote(uploaded, attempted, path)
	default:
		err := out.Err
		if err == nil {
			err = fmt.Errorf("join failed")
		}
		msg = "failed: " + err.Error()
		if uploaded {
			msg += " diagnostics uploaded."
		} else if path != "" {
			msg += " diagnostics: " + path
		}
		return msg, err
	}
	return msg, nil
}

// diagnosticsNote describes where the bundle went. The local write is always
// attempted, so path is set unless the filesystem itself failed.
func diagnosticsNote(uploaded, attempted bool, path string) string {
	switch {
	case uploaded:
		return " diagnostics uploaded."
	case path == "":
		return ""
	case attempted:
		return " diagnostics kept locally (" + path + ") — upload failed, share it manually."
	default:
		return " diagnostics kept locally (" + path + ")."
	}
}
