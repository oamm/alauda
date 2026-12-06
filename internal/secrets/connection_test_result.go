package secrets

import (
	"context"
	"sync"
	"time"
)

const (
	TestConfiguration = "Configuration validation"
	TestPolicy        = "Security policy"
	TestDNS           = "DNS resolution"
	TestTCP           = "TCP connectivity"
	TestTLS           = "TLS validation"
	TestAuth          = "Authentication"
	TestScope         = "Scope authorization"
)

type ConnectionStage struct {
	Name   string `json:"name"`
	Status string `json:"status"`
}

type ConnectionTest struct {
	Result      string            `json:"result"`
	Provider    string            `json:"provider"`
	Destination string            `json:"destination,omitempty"`
	Scope       string            `json:"executionScope"`
	DurationMS  int64             `json:"durationMs"`
	VerifiedAt  time.Time         `json:"verifiedAt"`
	Action      string            `json:"recommendedAction"`
	Stages      []ConnectionStage `json:"stages"`
}

type connectionTraceKey struct{}

type ConnectionTrace struct {
	mu     sync.Mutex
	stages []ConnectionStage
}

func NewConnectionTrace(ctx context.Context) (context.Context, *ConnectionTrace) {
	trace := &ConnectionTrace{}
	for _, name := range []string{TestConfiguration, TestPolicy, TestDNS, TestTCP, TestTLS, TestAuth, TestScope} {
		trace.stages = append(trace.stages, ConnectionStage{Name: name, Status: "Not executed"})
	}
	return context.WithValue(ctx, connectionTraceKey{}, trace), trace
}

func (trace *ConnectionTrace) Stages() []ConnectionStage {
	trace.mu.Lock()
	defer trace.mu.Unlock()
	return append([]ConnectionStage{}, trace.stages...)
}

func MarkConnectionStage(ctx context.Context, name, status string) {
	trace, _ := ctx.Value(connectionTraceKey{}).(*ConnectionTrace)
	if trace == nil {
		return
	}
	trace.mu.Lock()
	defer trace.mu.Unlock()
	for i := range trace.stages {
		if trace.stages[i].Name == name {
			trace.stages[i].Status = status
			return
		}
	}
}
