package nodes

import (
	"context"
	"encoding/json"
	"fmt"
	"log"
	"time"

	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/client-go/kubernetes"
)

// Watcher polls approved join requests, labels nodes that turned Ready, and
// marks them joined. Labeling is also done by the joining agent itself, so
// the watcher is the verifier, not the only path.
type Watcher struct {
	store    *Store
	client   kubernetes.Interface
	interval time.Duration
}

// NewWatcher builds a watcher that ticks every interval.
func NewWatcher(store *Store, client kubernetes.Interface, interval time.Duration) *Watcher {
	return &Watcher{store: store, client: client, interval: interval}
}

// Run loops until ctx is done.
func (w *Watcher) Run(ctx context.Context) {
	t := time.NewTicker(w.interval)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			if err := w.RunOnce(ctx); err != nil {
				log.Printf("nodes watcher: %v", err)
			}
		}
	}
}

// RunOnce reconciles every approved Host a single time. One Nodes().List
// answers for the whole tick; a single node's failure is logged and skipped
// so it cannot stall the others until the next tick.
func (w *Watcher) RunOnce(ctx context.Context) error {
	nodeList, err := w.client.CoreV1().Nodes().List(ctx, metav1.ListOptions{})
	if err != nil {
		return fmt.Errorf("list nodes: %w", err)
	}
	byName := make(map[string]*corev1.Node, len(nodeList.Items))
	for i := range nodeList.Items {
		byName[nodeList.Items[i].Name] = &nodeList.Items[i]
	}
	for _, n := range w.store.List() {
		// Guests join browser-only — they never become cluster nodes, so
		// labeling them host (or at all) would be wrong.
		if n.Status != StatusApproved || n.Role != RoleHost {
			continue
		}
		node, ok := byName[n.NodeName]
		if !ok || !nodeReady(node) {
			continue // not joined/Ready yet; try next tick
		}
		labels := map[string]string{
			"node-role.kubernetes.io/role": "host",
			"ldndrc/host":                  "true",
		}
		if n.GPU != "" {
			// Marks the node for the NVIDIA device plugin DaemonSet
			// (manifests/nvidia-device-plugin.yaml nodeSelector) so GPUs
			// are actually advertised to session pods.
			labels["ldndrc/gpu"] = "true"
		}
		patch, _ := json.Marshal(map[string]any{"metadata": map[string]any{"labels": labels}})
		if _, err := w.client.CoreV1().Nodes().Patch(ctx, n.NodeName, types.MergePatchType, patch, metav1.PatchOptions{}); err != nil {
			log.Printf("nodes watcher: label node %s: %v (retrying next tick)", n.NodeName, err)
			continue
		}
		if err := w.store.MarkJoined(n.ID); err != nil {
			log.Printf("nodes watcher: mark joined %s: %v", n.ID, err)
			continue
		}
		log.Printf("nodes watcher: %s joined", n.NodeName)
	}
	return nil
}

func nodeReady(node *corev1.Node) bool {
	for _, c := range node.Status.Conditions {
		if c.Type == corev1.NodeReady && c.Status == corev1.ConditionTrue {
			return true
		}
	}
	return false
}
