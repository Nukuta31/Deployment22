package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"log"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"time"

	"cluster-platform/internal/api"
)

type child struct {
	report api.ReplicaReport
	cmd    *exec.Cmd
}
type Agent struct {
	id, controller, listen string
	basePort               int
	mu                     sync.Mutex
	children               map[string]*child
}

func main() {
	a := &Agent{id: env("AGENT_ID", hostname()), controller: strings.TrimRight(env("CONTROLLER_URL", "http://127.0.0.1:8080"), "/"),
		listen: env("AGENT_LISTEN", ":8090"), basePort: envInt("PAYLOAD_BASE_PORT", 9100), children: map[string]*child{}}
	go a.heartbeatLoop()
	mux := http.NewServeMux()
	mux.HandleFunc("/internal/start", a.start)
	mux.HandleFunc("/internal/stop", a.stop)
	mux.HandleFunc("/health", func(w http.ResponseWriter, r *http.Request) { w.Write([]byte("ok")) })
	log.Printf("agent %s listening on %s; controller=%s", a.id, a.listen, a.controller)
	log.Fatal(http.ListenAndServe(a.listen, mux))
}
func (a *Agent) start(w http.ResponseWriter, r *http.Request) {
	var req api.StartRequest
	if json.NewDecoder(r.Body).Decode(&req) != nil || req.ID == "" || req.Service == "" {
		http.Error(w, "invalid request", 400)
		return
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	if _, ok := a.children[req.ID]; ok {
		w.WriteHeader(http.StatusAccepted)
		return
	}
	port := req.Port
	if port == 0 {
		port = a.basePort + len(a.children)
	}
	exe, err := os.Executable()
	if err != nil {
		http.Error(w, err.Error(), 500)
		return
	}
	payloadPath := filepath.Join(filepath.Dir(exe), "payload"+exeExt())
	if _, err = os.Stat(payloadPath); err != nil {
		// Development mode: launch current Go toolchain from project directory.
		payloadPath = ""
	}
	var cmd *exec.Cmd
	if payloadPath != "" {
		cmd = exec.Command(payloadPath)
	} else {
		cmd = exec.Command("go", "run", "./cmd/payload")
	}
	cmd.Env = append(os.Environ(), "PAYLOAD_LISTEN="+net.JoinHostPort("0.0.0.0", strconv.Itoa(port)))
	if err = cmd.Start(); err != nil {
		http.Error(w, err.Error(), 500)
		return
	}
	rep := api.ReplicaReport{ID: req.ID, Service: req.Service, Port: port, PID: cmd.Process.Pid, StartedAt: time.Now(), Healthy: true}
	a.children[req.ID] = &child{report: rep, cmd: cmd}
	go func(id string, c *exec.Cmd) { _ = c.Wait(); a.mu.Lock(); delete(a.children, id); a.mu.Unlock() }(req.ID, cmd)
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(rep)
}
func (a *Agent) stop(w http.ResponseWriter, r *http.Request) {
	var req api.StopRequest
	if json.NewDecoder(r.Body).Decode(&req) != nil {
		http.Error(w, "invalid request", 400)
		return
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	c := a.children[req.ID]
	if c == nil {
		w.WriteHeader(204)
		return
	}
	if c.cmd.Process != nil {
		_ = c.cmd.Process.Kill()
	}
	delete(a.children, req.ID)
	w.WriteHeader(204)
}
func (a *Agent) heartbeatLoop() {
	ticker := time.NewTicker(3 * time.Second)
	defer ticker.Stop()
	for {
		reps := a.snapshot()
		b, _ := json.Marshal(api.HeartbeatRequest{ID: a.id, Address: env("AGENT_ADVERTISE", localAddress(a.listen)), Replicas: reps})
		resp, err := http.Post(a.controller+"/internal/heartbeat", "application/json", bytes.NewReader(b))
		if err == nil {
			resp.Body.Close()
		} else {
			log.Printf("heartbeat: %v", err)
		}
		<-ticker.C
	}
}
func (a *Agent) snapshot() []api.ReplicaReport {
	a.mu.Lock()
	defer a.mu.Unlock()
	out := make([]api.ReplicaReport, 0, len(a.children))
	for _, c := range a.children {
		c.report.Healthy = true
		u := fmt.Sprintf("http://127.0.0.1:%d/health", c.report.Port)
		resp, err := http.Get(u)
		if err != nil {
			c.report.Healthy = false
		} else {
			resp.Body.Close()
			c.report.Healthy = resp.StatusCode == 200
		}
		out = append(out, c.report)
	}
	return out
}
func env(k, d string) string {
	if v := os.Getenv(k); v != "" {
		return v
	}
	return d
}
func envInt(k string, d int) int {
	v, e := strconv.Atoi(os.Getenv(k))
	if e != nil {
		return d
	}
	return v
}
func hostname() string { h, _ := os.Hostname(); return h }
func localAddress(listen string) string {
	port := listen
	if !strings.Contains(port, ":") {
		port = ":" + port
	}
	return "http://" + net.JoinHostPort("127.0.0.1", strings.TrimPrefix(port, ":"))
}
func exeExt() string {
	if runtime.GOOS == "windows" {
		return ".exe"
	}
	return ""
}
