package main

import (
	"bytes"
	"encoding/json"
	"log"
	"math"
	"net/http"
	"net/http/httputil"
	"net/url"
	"os"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"cluster-platform/internal/api"
)

type nodeState struct {
	api.Node
	replicas []api.ReplicaReport
}
type Controller struct {
	mu                 sync.Mutex
	nodes              map[string]*nodeState
	desired            int
	service            string
	payloadPort        int
	next               uint64
	scaleUp, scaleDown int64
}

type clusterConfig struct {
	Service     string `json:"service"`
	Replicas    int    `json:"replicas"`
	PayloadPort int    `json:"payload_port"`
	ScaleUp     int64  `json:"scale_up_active_requests"`
	ScaleDown   int64  `json:"scale_down_active_requests"`
}

func loadConfig(c *Controller) {
	path := env("CONFIG_FILE", "configs/cluster.json")
	data, err := os.ReadFile(path)
	if err != nil {
		log.Printf("config %s not loaded, using defaults: %v", path, err)
		return
	}
	var cfg clusterConfig
	if err = json.Unmarshal(data, &cfg); err != nil {
		log.Printf("invalid config: %v", err)
		return
	}
	if cfg.Service != "" {
		c.service = cfg.Service
	}
	if cfg.Replicas >= 0 {
		c.desired = cfg.Replicas
	}
	if cfg.PayloadPort > 0 {
		c.payloadPort = cfg.PayloadPort
	}
	if cfg.ScaleUp > 0 {
		c.scaleUp = cfg.ScaleUp
	}
	if cfg.ScaleDown >= 0 {
		c.scaleDown = cfg.ScaleDown
	}
}
func main() {
	c := &Controller{nodes: map[string]*nodeState{}, desired: 2, service: "demo", payloadPort: 9100, scaleUp: 5, scaleDown: 1}
	mux := http.NewServeMux()
	mux.HandleFunc("/health", func(w http.ResponseWriter, r *http.Request) { w.Write([]byte("ok")) })
	mux.HandleFunc("/internal/heartbeat", c.heartbeat)
	mux.HandleFunc("/status", c.status)
	mux.HandleFunc("/nodes", c.nodesHandler)
	mux.HandleFunc("/services", c.services)
	mux.HandleFunc("/scale", c.scale)
	mux.HandleFunc("/deploy", c.deploy)
	mux.HandleFunc("/proxy/", c.proxy)
	go c.reconcileLoop()
	addr := env("CONTROLLER_LISTEN", ":8080")
	log.Printf("controller listening on %s", addr)
	log.Fatal(http.ListenAndServe(addr, mux))
}
func (c *Controller) heartbeat(w http.ResponseWriter, r *http.Request) {
	var hb api.HeartbeatRequest
	if json.NewDecoder(r.Body).Decode(&hb) != nil || hb.ID == "" {
		http.Error(w, "invalid heartbeat", 400)
		return
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	n := c.nodes[hb.ID]
	if n == nil {
		n = &nodeState{}
		c.nodes[hb.ID] = n
	}
	n.ID = hb.ID
	n.Address = strings.TrimRight(hb.Address, "/")
	n.LastSeen = time.Now()
	n.Healthy = true
	n.replicas = hb.Replicas
	w.WriteHeader(204)
}
func (c *Controller) status(w http.ResponseWriter, r *http.Request) {
	c.mu.Lock()
	defer c.mu.Unlock()
	nodes := []api.Node{}
	reps := []api.ReplicaReport{}
	for _, n := range c.nodes {
		node := n.Node
		node.Healthy = time.Since(node.LastSeen) < 12*time.Second
		nodes = append(nodes, node)
		if node.Healthy {
			reps = append(reps, n.replicas...)
		}
	}
	sort.Slice(reps, func(i, j int) bool { return reps[i].ID < reps[j].ID })
	writeJSON(w, api.ClusterStatus{DesiredReplicas: c.desired, Nodes: nodes, Replicas: reps, UpdatedAt: time.Now()})
}
func (c *Controller) nodesHandler(w http.ResponseWriter, r *http.Request) {
	c.mu.Lock()
	defer c.mu.Unlock()
	out := []api.Node{}
	for _, n := range c.nodes {
		v := n.Node
		v.Healthy = time.Since(v.LastSeen) < 12*time.Second
		out = append(out, v)
	}
	writeJSON(w, out)
}
func (c *Controller) services(w http.ResponseWriter, r *http.Request) {
	c.mu.Lock()
	defer c.mu.Unlock()
	writeJSON(w, map[string]any{"service": c.service, "desired_replicas": c.desired, "payload_port": c.payloadPort})
}
func (c *Controller) scale(w http.ResponseWriter, r *http.Request) {
	var q api.ScaleRequest
	if json.NewDecoder(r.Body).Decode(&q) != nil || q.Replicas < 0 || q.Replicas > 100 {
		http.Error(w, "replicas must be between 0 and 100", 400)
		return
	}
	c.mu.Lock()
	if q.Service != "" {
		c.service = q.Service
	}
	c.desired = q.Replicas
	c.mu.Unlock()
	writeJSON(w, map[string]any{"accepted": true, "desired_replicas": q.Replicas})
}
func (c *Controller) deploy(w http.ResponseWriter, r *http.Request) {
	var q api.DeployRequest
	if json.NewDecoder(r.Body).Decode(&q) != nil || q.Replicas < 0 || q.Replicas > 100 {
		http.Error(w, "invalid deploy request", 400)
		return
	}
	c.mu.Lock()
	if q.Service != "" {
		c.service = q.Service
	}
	if q.PayloadPort > 0 {
		c.payloadPort = q.PayloadPort
	}
	c.desired = q.Replicas
	c.mu.Unlock()
	writeJSON(w, map[string]any{"accepted": true})
}
func (c *Controller) reconcileLoop() {
	t := time.NewTicker(5 * time.Second)
	defer t.Stop()
	for range t.C {
		c.reconcile()
	}
}
func (c *Controller) reconcile() {
	c.mu.Lock()
	now := time.Now()
	nodes := []*nodeState{}
	for _, n := range c.nodes {
		if now.Sub(n.LastSeen) < 12*time.Second {
			nodes = append(nodes, n)
		}
	}
	sort.Slice(nodes, func(i, j int) bool {
		if len(nodes[i].replicas) == len(nodes[j].replicas) {
			return nodes[i].ID < nodes[j].ID
		}
		return len(nodes[i].replicas) < len(nodes[j].replicas)
	})
	all := []struct {
		n *nodeState
		r api.ReplicaReport
	}{}
	active := int64(0)
	for _, n := range nodes {
		for _, rep := range n.replicas {
			if rep.Service == c.service && rep.Healthy {
				all = append(all, struct {
					n *nodeState
					r api.ReplicaReport
				}{n, rep})
				active += rep.ActiveRequests
			}
		}
	}
	desired := c.desired
	// Conservative demo autoscaling: bounded one-step adjustment per reconcile.
	if active >= c.scaleUp && desired < 100 {
		desired++
	} else if active <= c.scaleDown && desired > 1 && len(all) >= desired {
		desired--
	}
	c.desired = desired
	service, base := c.service, c.payloadPort
	// Keep desired number; scale down replicas from most-loaded nodes first.
	if len(all) > desired {
		excess := len(all) - desired
		sort.Slice(all, func(i, j int) bool { return len(all[i].n.replicas) > len(all[j].n.replicas) })
		for _, item := range all[:excess] {
			go post(item.n.Address+"/internal/stop", api.StopRequest{ID: item.r.ID})
		}
	} else if len(all) < desired && len(nodes) > 0 {
		need := desired - len(all)
		for i := 0; i < need; i++ {
			n := nodes[i%len(nodes)]
			c.next++
			id := strconv.FormatUint(c.next, 10)
			port := base + int(c.next)
			go post(n.Address+"/internal/start", api.StartRequest{ID: id, Service: service, Port: port})
		}
	}
	c.mu.Unlock()
}
func (c *Controller) proxy(w http.ResponseWriter, r *http.Request) {
	type candidate struct {
		rep     api.ReplicaReport
		address string
	}
	c.mu.Lock()
	candidates := []candidate{}
	for _, n := range c.nodes {
		if time.Since(n.LastSeen) < 12*time.Second {
			for _, rep := range n.replicas {
				if rep.Service == c.service && rep.Healthy {
					candidates = append(candidates, candidate{rep: rep, address: n.Address})
				}
			}
		}
	}
	c.mu.Unlock()
	if len(candidates) == 0 {
		http.Error(w, "no healthy replicas", 503)
		return
	}
	sort.Slice(candidates, func(i, j int) bool { return candidates[i].rep.ActiveRequests < candidates[j].rep.ActiveRequests })
	target := candidates[0]
	parsed, err := url.Parse(target.address)
	if err != nil {
		http.Error(w, "invalid agent address", 502)
		return
	}
	host := parsed.Hostname()
	targetURL, err := url.Parse("http://" + host + ":" + strconv.Itoa(target.rep.Port))
	if err != nil {
		http.Error(w, "invalid replica address", 502)
		return
	}
	prefix := "/proxy/" + c.service
	r.URL.Path = strings.TrimPrefix(r.URL.Path, prefix)
	if r.URL.Path == "" {
		r.URL.Path = "/"
	}
	httputil.NewSingleHostReverseProxy(targetURL).ServeHTTP(w, r)
}
func post(url string, v any) {
	b, _ := json.Marshal(v)
	client := http.Client{Timeout: 3 * time.Second}
	resp, err := client.Post(url, "application/json", bytes.NewReader(b))
	if err != nil {
		log.Printf("agent request %s: %v", url, err)
		return
	}
	resp.Body.Close()
}
func writeJSON(w http.ResponseWriter, v any) {
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(v)
}
func env(k, d string) string {
	if v := os.Getenv(k); v != "" {
		return v
	}
	return d
}

var _ = math.MaxInt
