// LAN address self-detection for the control panel.
//
// The onboarding join URL and the LAN registry URL both name the master's
// address — which changes under them on every DHCP lease change (CP-42:
// .37 → .65 → .42 → .12 broke hardcoded values repeatedly). Instead of
// hardcoding, the panel derives the CURRENT address at startup. Explicit
// env values (K3S_JOIN_URL / IMAGE_REGISTRY_URL) still win when set.
package discovery

import (
	"net"
	"strings"
	"time"
)

// virtualIfacePrefixes are infrastructure interfaces whose addresses must
// never be advertised as the master's LAN address (cni/docker/flannel/
// overlay VPNs). Only used by the interface-walk fallback.
var virtualIfacePrefixes = []string{
	"lo", "docker", "veth", "cni", "flannel", "tailscale", "kube", "br-", "zt",
}

// LANIP returns the local source address the default route would use — the
// master's CURRENT LAN address, robust against DHCP drift. The UDP connect
// sends no packets; it only consults the routing table, so it also works on
// an offline classroom LAN as long as a default route exists. Returns ""
// when no usable address is found (explicit env remains the fallback).
func LANIP() string {
	conn, err := net.DialTimeout("udp", "1.1.1.1:80", 2*time.Second)
	if err == nil {
		host, _, err := net.SplitHostPort(conn.LocalAddr().String())
		if err == nil && usableIP(host) {
			return host
		}
	}
	// Fallback: first usable global IPv4 on a non-virtual interface.
	return lanIPFromInterfaces()
}

// lanIPFromInterfaces walks the interfaces and returns the first usable
// IPv4 whose interface is not known-virtual.
func lanIPFromInterfaces() string {
	ifaces, err := net.Interfaces()
	if err != nil {
		return ""
	}
	for _, iface := range ifaces {
		if virtualIface(iface.Name) {
			continue
		}
		addrs, err := iface.Addrs()
		if err != nil {
			continue
		}
		for _, addr := range addrs {
			host, _, err := net.SplitHostPort(addr.String())
			if err != nil {
				host = addr.String()
			}
			if usableIP(host) {
				return host
			}
		}
	}
	return ""
}

func virtualIface(name string) bool {
	lower := strings.ToLower(name)
	for _, prefix := range virtualIfacePrefixes {
		if strings.HasPrefix(lower, prefix) {
			return true
		}
	}
	return false
}

func usableIP(host string) bool {
	ip := net.ParseIP(host)
	return ip != nil && !ip.IsLoopback() && !ip.IsLinkLocalUnicast() && ip.To4() != nil
}
