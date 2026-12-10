package main

import (
	"encoding/json"
	"log"
	"net/http"
	"os"
	"sync/atomic"
	"time"
)

var active atomic.Int64

func main() {
	addr := os.Getenv("PAYLOAD_LISTEN")
	if addr == "" {
		addr = ":9100"
	}
	started := time.Now()
	mux := http.NewServeMux()
	mux.HandleFunc("/health", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(map[string]any{"status": "ok", "uptime_seconds": int(time.Since(started).Seconds())})
	})
	mux.HandleFunc("/work", func(w http.ResponseWriter, r *http.Request) {
		active.Add(1)
		defer active.Add(-1)
		time.Sleep(250 * time.Millisecond)
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(map[string]any{"message": "payload response", "host": hostname(), "active_requests": active.Load()})
	})
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(map[string]any{"service": "demo", "status": "running", "active_requests": active.Load()})
	})
	log.Printf("payload listening on %s", addr)
	log.Fatal(http.ListenAndServe(addr, mux))
}
func hostname() string { h, _ := os.Hostname(); return h }
