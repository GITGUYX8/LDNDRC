// Package discovery advertises the control panel on the LAN via mDNS so
// joining laptops find the master without typing IP addresses.
//
// A pod cannot do LAN multicast from its own network namespace — on real
// masters the Deployment runs with hostNetwork (see
// manifests/control-panel-hostnetwork-patch.yaml). Without it the
// advertiser starts, serves nothing reachable, and logs the fact.
package discovery

import (
	"fmt"
	"log"
	"net"
	"os"
	"strings"

	"github.com/hashicorp/mdns"
)

// ServiceType is the mDNS service laptops browse for.
const ServiceType = "_ldndrc-master._tcp"

// Advertiser wraps an mDNS server with a shutdown handle.
type Advertiser struct {
	server *mdns.Server
	addr   string
}

// Start begins advertising instance on port with TXT records. Callers must
// call Shutdown. An error starting (e.g. no multicast route) is returned
// for the caller to log — discovery degrades to MASTER_IP fallback.
//
// ip pins the advertised address: inside a container netns the mDNS lib
// often cannot enumerate host interfaces ("could not determine host IP
// addresses"), so callers pass the LAN IP resolved from the routing table.
func Start(instance string, port int, txt []string, ip string) (*Advertiser, error) {
	if instance == "" {
		host, err := os.Hostname()
		if err != nil {
			return nil, fmt.Errorf("mdns instance name: %w", err)
		}
		instance = host
	}
	// Pin the advertised address: inside the pod netns the lib's own
	// interface enumeration fails ("could not determine host IP
	// addresses"), so callers pass the LAN IP resolved from the routes.
	var ips []net.IP
	if ip != "" {
		if parsed := net.ParseIP(ip); parsed != nil {
			ips = []net.IP{parsed}
		}
	}
	// hostName must be a FQDN (hashicorp/mdns validates the trailing
	// dot); the instance hostname is bare, so give it a .local. suffix.
	hostName := instance
	if !strings.HasSuffix(hostName, ".") {
		hostName = hostName + ".local."
	}
	service, err := mdns.NewMDNSService(instance, ServiceType, "", hostName, port, ips, txt)
	if err != nil {
		return nil, fmt.Errorf("mdns service: %w", err)
	}
	server, err := mdns.NewServer(&mdns.Config{Zone: service})
	if err != nil {
		return nil, fmt.Errorf("mdns server: %w", err)
	}
	log.Printf("discovery: advertising %s on %s:%d", ServiceType, instance, port)
	return &Advertiser{server: server, addr: fmt.Sprintf("%s:%d", instance, port)}, nil
}

// Shutdown stops advertisement.
func (a *Advertiser) Shutdown() error {
	return a.server.Shutdown()
}

// TXTRecords returns the standard announcement payload.
func TXTRecords() []string {
	return []string{"cluster=ldndrc", "version=1", "path=/api/nodes/register"}
}
