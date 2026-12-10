package api

import "time"

type RegisterRequest struct {
	ID      string `json:"id"`
	Address string `json:"address"`
}
type HeartbeatRequest struct {
	ID       string          `json:"id"`
	Address  string          `json:"address"`
	Replicas []ReplicaReport `json:"replicas"`
}
type ReplicaReport struct {
	ID             string    `json:"id"`
	Service        string    `json:"service"`
	Port           int       `json:"port"`
	PID            int       `json:"pid"`
	StartedAt      time.Time `json:"started_at"`
	Healthy        bool      `json:"healthy"`
	ActiveRequests int64     `json:"active_requests"`
}
type StartRequest struct {
	ID      string `json:"id"`
	Service string `json:"service"`
	Port    int    `json:"port"`
}
type StopRequest struct {
	ID string `json:"id"`
}
type ScaleRequest struct {
	Service  string `json:"service"`
	Replicas int    `json:"replicas"`
}
type DeployRequest struct {
	Service     string `json:"service"`
	Replicas    int    `json:"replicas"`
	PayloadPort int    `json:"payload_port"`
}
type Node struct {
	ID       string    `json:"id"`
	Address  string    `json:"address"`
	LastSeen time.Time `json:"last_seen"`
	Healthy  bool      `json:"healthy"`
}
type ClusterStatus struct {
	DesiredReplicas int             `json:"desired_replicas"`
	Nodes           []Node          `json:"nodes"`
	Replicas        []ReplicaReport `json:"replicas"`
	UpdatedAt       time.Time       `json:"updated_at"`
}
