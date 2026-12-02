package main

import (
	"log"
	"net"

	"github.com/ldndrc/control-panel/internal/httpapi"
)

// lanResolver wraps the node IP index with one extra fact: the panel runs
// hostNetwork on the master, so requests made on the master itself hairpin
// through the cni0 bridge and show the bridge gateway as their source
// address. Mapping the gateway to the master node name keeps the master's
// own student classified as a Host.
type lanResolver struct {
	inner    httpapi.NodeIPResolver
	selfNode string
}

func (l *lanResolver) IPs() map[string]string {
	out := l.inner.IPs()
	if l.selfNode == "" {
		return out
	}
	if iface, err := net.InterfaceByName("cni0"); err != nil {
		log.Printf("lanResolver: cni0 lookup failed: %v", err)
	} else if addrs, err := iface.Addrs(); err != nil {
		log.Printf("lanResolver: cni0 addrs failed: %v", err)
	} else {
		for _, a := range addrs {
			if ipnet, ok := a.(*net.IPNet); ok {
				out[ipnet.IP.String()] = l.selfNode
			}
		}
	}
	return out
}
