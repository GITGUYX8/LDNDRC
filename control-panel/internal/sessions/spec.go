package sessions

import (
	"context"
	"fmt"
	"time"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/fields"
	"k8s.io/apimachinery/pkg/labels"
	"k8s.io/apimachinery/pkg/runtime/schema"
)

// Spec describes the fixed shape of every session pod this provisioner
// creates. The student record page surfaces it so a student can see what
// their workspace runs on without touching kubectl.
type Spec struct {
	Image    string `json:"image"`
	CPULimit string `json:"cpu"`
	MemLimit string `json:"memory"`
	GPU      string `json:"gpu,omitempty"`
	Storage  string `json:"storage"`
}

// Spec reports the constants this provisioner stamps into every session
// Deployment. Mirrors resources() — keep the two in sync.
func (p *KubernetesProvisioner) Spec() Spec {
	gpu := p.gpuLimit
	if gpu == "0" {
		gpu = ""
	}
	return Spec{
		Image:    p.image,
		CPULimit: "2",
		MemLimit: "8Gi",
		GPU:      gpu,
		Storage:  p.storageSize,
	}
}

// podGVR is the core pods resource for the dynamic client.
var podGVR = schema.GroupVersionResource{Group: "", Version: "v1", Resource: "pods"}

// SessionPodsOnNode lists session IDs of pods currently scheduled on the
// given node. Used by the student record page to show how many workspaces
// a Host laptop is serving for others.
func (p *KubernetesProvisioner) SessionPodsOnNode(nodeName string) ([]string, error) {
	if nodeName == "" {
		return nil, nil
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	list, err := p.client.Resource(podGVR).Namespace(p.namespace).List(ctx, metav1.ListOptions{
		LabelSelector: labels.Set{"app.kubernetes.io/name": "ldndrc-ros2-session"}.AsSelector().String(),
		FieldSelector: fields.Set{"spec.nodeName": nodeName}.AsSelector().String(),
	})
	if err != nil {
		return nil, fmt.Errorf("list session pods on %s: %w", nodeName, err)
	}
	ids := make([]string, 0, len(list.Items))
	for i := range list.Items {
		id, _, _ := unstructured.NestedString(list.Items[i].Object, "metadata", "labels", "ldndrc/session-id")
		if id != "" {
			ids = append(ids, id)
		}
	}
	return ids, nil
}
