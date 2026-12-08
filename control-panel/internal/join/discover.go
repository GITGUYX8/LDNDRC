package join

import (
	"fmt"
	"net"
	"os"
	"os/exec"
	"strings"
	"time"

	"github.com/hashicorp/mdns"
)

// Master is a discovered (or configured) control panel endpoint.
type Master struct {
	Host string
	Port int
}

// Addr returns host:port for HTTP calls.
func (m Master) Addr() string {
	return fmt.Sprintf("%s:%d", m.Host, m.Port)
}

// DiscoverMaster finds the master via mDNS, falling back to MASTER_IP env,
// the -master flag value, the cluster-network panel domain, or the onboarding
// hotspot's default gateway (the master hosts the AP). Every failure is
// silent — the TUI shows its manual-entry card when all probes miss.
func DiscoverMaster(flagMaster string, port int) Master {
	if flagMaster != "" {
		return Master{Host: flagMaster, Port: port}
	}
	if env := os.Getenv("MASTER_IP"); env != "" {
		return Master{Host: env, Port: port}
	}
	if host, ok := browseMDNS(port); ok {
		return Master{Host: host, Port: port}
	}
	// Cluster-network panel domain: works when the laptop is already on
	// the cluster Wi-Fi (control.ros-platform.local resolves there).
	if probeHTTP("control.ros-platform.local", 8082) || probeHTTP("control.ros-platform.local", 443) {
		return Master{Host: "control.ros-platform.local", Port: port}
	}
	// Onboarding hotspot: the master hosts the AP, so the default gateway
	// is the master itself.
	if gw := defaultGateway(); gw != "" && gw != "192.168.1.1" {
		return Master{Host: gw, Port: port}
	}
	return Master{Port: port}
}

// probeHTTP checks the panel answers on host:port.
func probeHTTP(host string, port int) bool {
	conn, err := net.DialTimeout("tcp", net.JoinHostPort(host, fmt.Sprint(port)), 3*time.Second)
	if err != nil {
		return false
	}
	return conn.Close() == nil
}

// defaultGateway returns the first default-route gateway.
func defaultGateway() string {
	out, err := exec.Command("ip", "route", "show", "default").Output()
	if err != nil {
		return ""
	}
	for _, line := range strings.Split(string(out), "\n") {
		f := strings.Fields(line)
		for i, w := range f {
			if w == "via" && i+1 < len(f) {
				return f[i+1]
			}
		}
	}
	return ""
}

func browseMDNS(port int) (string, bool) {
	entries := make(chan *mdns.ServiceEntry, 4)
	done := make(chan string, 1)
	go func() {
		for e := range entries {
			if e.Port == port || port == 0 {
				done <- e.Host
				return
			}
		}
	}()
	params := mdns.DefaultParams("_ldndrc-master._tcp")
	params.Timeout = 3 * time.Second
	params.Entries = entries
	if err := mdns.Query(params); err != nil {
		return "", false
	}
	close(entries)
	select {
	case host := <-done:
		return host, true
	default:
		return "", false
	}
}

// ProbeMaster dials master:6443 with a short timeout for the reachability
// gate and the fix card's ufw guidance.
func ProbeMaster(host string) error {
	conn, err := net.DialTimeout("tcp", net.JoinHostPort(host, "6443"), 5*time.Second)
	if err != nil {
		return err
	}
	return conn.Close()
}
