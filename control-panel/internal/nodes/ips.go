package nodes

import (
	"context"
	"time"

	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/kubernetes"
)

// IPIndex maps cluster node names to their LAN (InternalIP) addresses.
// The student record page uses it to answer "is the requester on a Host
// laptop?" by matching the client's source address.
type IPIndex struct {
	client kubernetes.Interface
}

func NewIPIndex(client kubernetes.Interface) *IPIndex {
	return &IPIndex{client: client}
}

// IPs returns LAN address -> node name for every node in the cluster
// (both IPv4 and IPv6). The student record page matches the request's
// source address against these keys; misses read as guest.
func (i *IPIndex) IPs() map[string]string {
	out := make(map[string]string)
	if i == nil || i.client == nil {
		return out
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	list, err := i.client.CoreV1().Nodes().List(ctx, metav1.ListOptions{})
	if err != nil {
		return out
	}
	for _, n := range list.Items {
		for _, addr := range n.Status.Addresses {
			if addr.Type == corev1.NodeInternalIP && addr.Address != "" {
				out[addr.Address] = n.Name
			}
		}
	}
	return out
}
