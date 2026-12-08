package main

import (
	"context"
	"log"
	"net/http"
	"os"
	"strconv"
	"time"

	"github.com/ldndrc/control-panel/internal/auth"
	"github.com/ldndrc/control-panel/internal/discovery"
	"github.com/ldndrc/control-panel/internal/gateway"
	"github.com/ldndrc/control-panel/internal/httpapi"
	"github.com/ldndrc/control-panel/internal/nodes"
	"github.com/ldndrc/control-panel/internal/portal"
	"github.com/ldndrc/control-panel/internal/sessions"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/kubernetes"
	"k8s.io/client-go/rest"
)

func main() {
	port := os.Getenv("CONTROL_PANEL_PORT")
	if port == "" {
		port = "8082"
	}
	jwtSecret := os.Getenv("JWT_SECRET")
	if jwtSecret == "" {
		log.Fatal("JWT_SECRET must be set")
	}

	authSvc := auth.NewService([]byte(jwtSecret), 24*time.Hour)
	sessionsDB := os.Getenv("SESSIONS_DB")
	if sessionsDB == "" {
		sessionsDB = "/var/lib/ldndrc/sessions.json"
	}
	sessionStore, err := sessions.NewStoreWithPath(sessionsDB)
	if err != nil {
		log.Fatalf("load sessions db: %v", err)
	}
	nodeDB := os.Getenv("NODES_DB")
	if nodeDB == "" {
		nodeDB = "/var/lib/ldndrc/nodes.json"
	}
	nodeStore, err := nodes.NewStore(nodeDB)
	if err != nil {
		log.Fatalf("load nodes db: %v", err)
	}
	// LAN onboarding portal (downloads + counter). The counter is not
	// worth taking the control plane down over — an unreadable DB only
	// disables the portal routes (unlike JWT/nodes, which log.Fatal).
	portalDB := os.Getenv("DOWNLOADS_DB")
	if portalDB == "" {
		portalDB = "/var/lib/ldndrc/downloads.json"
	}
	var portalH *portal.Handler
	if downloadsStore, err := portal.NewStore(portalDB); err != nil {
		log.Printf("portal disabled: load downloads db: %v", err)
	} else {
		portalH = portal.NewHandler(downloadsStore)
	}
	var (
		k8sClient kubernetes.Interface
		minter    nodes.Minter
		// clusterLens + ipIndex power GET /api/overview (student record
		// page). Nil outside the cluster — the route degrades gracefully.
		clusterLens httpapi.ClusterLens
		ipIndex     httpapi.NodeIPResolver
	)
	if os.Getenv("KUBERNETES_SERVICE_HOST") != "" || os.Getenv("KUBERNETES_IN_CLUSTER") == "true" {
		namespace := os.Getenv("SESSION_NAMESPACE")
		if namespace == "" {
			namespace = "ldndrc"
		}
		image := os.Getenv("SESSION_IMAGE")
		if image == "" {
			image = sessions.DefaultSessionImage
		}
		provisioner, err := sessions.NewInClusterProvisioner(namespace, image)
		if err != nil {
			log.Fatalf("configure Kubernetes session provisioner: %v", err)
		}
		clusterLens = provisioner
		sessionStore, err = sessions.NewStoreWithProvisionerAndPath(provisioner, sessionsDB)
		if err != nil {
			log.Fatalf("load sessions db: %v", err)
		}
		adopted, tombstoned := sessionStore.Reconcile(provisioner.WorkloadExists)
		log.Printf("sessions reconcile: %d adopted, %d tombstoned", adopted, tombstoned)
		config, err := rest.InClusterConfig()
		if err != nil {
			log.Fatalf("load in-cluster Kubernetes config: %v", err)
		}
		k8sClient, err = kubernetes.NewForConfig(config)
		if err != nil {
			log.Fatalf("create Kubernetes client: %v", err)
		}
		minter = nodes.NewBootstrapMinter(k8sClient)
		// The panel itself runs hostNetwork on the master. Requests made on
		// the master hairpin through cni0 and arrive with the bridge
		// gateway as their source, so map that gateway to the master node
		// as well — otherwise the master's own student reads as "guest".
		selfNode := os.Getenv("NODENAME")
		if selfNode == "" {
			// hostNetwork fallback: the pod name is NOT the node name, so
			// only trust the hostname when it matches a k8s node we know.
			hostname, err := os.Hostname()
			if err == nil {
				if nodes, nerr := k8sClient.CoreV1().Nodes().List(context.Background(), metav1.ListOptions{}); nerr == nil {
					for _, n := range nodes.Items {
						if n.Name == hostname {
							selfNode = hostname
							break
						}
					}
				}
			}
		}
		if selfNode == "" {
			log.Print("lanResolver: NODENAME empty — master self-role detection off")
		}
		ipIndex = &lanResolver{inner: nodes.NewIPIndex(k8sClient), selfNode: selfNode}
		go nodes.NewWatcher(nodeStore, k8sClient, 5*time.Second).Run(context.Background())
	}
	portNum, err := strconv.Atoi(port)
	if err != nil {
		log.Fatalf("invalid CONTROL_PANEL_PORT %q: %v", port, err)
	}
	// The LAN IP is resolved from the routing table first so the mDNS
	// advertiser can pin it — inside the pod netns the lib cannot
	// enumerate host interfaces on its own (seen live 2026-12-08).
	lanIP := discovery.LANIP()
	if advertiseMDNS() {
		adv, err := discovery.Start("", portNum, discovery.TXTRecords(), lanIP)
		if err != nil {
			// Discovery degrades to MASTER_IP fallback — never crash the
			// control plane over mDNS (e.g. pod netns without multicast).
			log.Printf("discovery: advertise unavailable, clients must use MASTER_IP: %v", err)
		} else {
			defer adv.Shutdown()
		}
	}
	// K3S_JOIN_URL / IMAGE_REGISTRY_URL default to the master's CURRENT
	// LAN address, resolved from the routing table at startup — DHCP
	// drift (CP-42) broke hardcoded values on every lease change. An
	// explicit env value still wins.
	if lanIP != "" {
		if os.Getenv("K3S_JOIN_URL") == "" {
			os.Setenv("K3S_JOIN_URL", "https://"+lanIP+":6443")
			log.Printf("K3S_JOIN_URL auto-derived from LAN address %s", lanIP)
		}
		if os.Getenv("IMAGE_REGISTRY_URL") == "" {
			os.Setenv("IMAGE_REGISTRY_URL", "http://"+lanIP+":5000")
			log.Printf("IMAGE_REGISTRY_URL auto-derived from LAN address %s", lanIP)
		}
	} else {
		log.Print("lanResolver: LAN address unknown — set K3S_JOIN_URL/IMAGE_REGISTRY_URL explicitly for onboarding")
	}
	apiHandler := httpapi.NewRouter(httpapi.Deps{
		Auth:          authSvc,
		Authenticator: auth.AllowAll{},
		Sessions:      sessionStore,
		Nodes:         nodeStore,
		Minter:        minter,
		Portal:        portalH,
		Overview: httpapi.OverviewDeps{
			History:  sessionStore,
			Lens:     clusterLens,
			Registry: sessionStore,
			IPs:      ipIndex,
		},
	})
	gatewayHandler := gateway.NewSessionHandler(authSvc, sessionStore, apiHandler)

	server := &http.Server{
		Addr:              ":" + port,
		Handler:           gatewayHandler,
		ReadHeaderTimeout: 5 * time.Second,
	}

	log.Printf("control-panel listening on :%s", port)
	if err := server.ListenAndServe(); err != nil {
		log.Fatal(err)
	}
}

// advertiseMDNS reports whether to announce on the LAN. Default true per
// the onboarding report; the k3d demo manifest sets false because a pod
// network namespace cannot reach LAN multicast anyway.
func advertiseMDNS() bool {
	v, ok := os.LookupEnv("ADVERTISE_MDNS")
	if !ok {
		return true
	}
	return v == "true" || v == "1"
}
