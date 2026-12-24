// Package decisiontest provides a scriptable decision.Model for tests and
// offline prototyping.
package decisiontest

import (
	"context"
	"fmt"
	"maps"
	"sync"

	"github.com/JasperEssien2/voxkit/decision"
)

// Model is a fake decision.Model. Decide delegates to DecideFunc and records
// every request. Safe for concurrent use.
type Model struct {
	DecideFunc func(ctx context.Context, request decision.Request) (decision.Response, error)

	mu       sync.Mutex
	requests []decision.Request
}

var _ decision.Model = (*Model)(nil)

// Fixed returns a Model that always responds with answers.
func Fixed(answers map[string]decision.Answer) *Model {
	return &Model{DecideFunc: func(context.Context, decision.Request) (decision.Response, error) {
		return decision.Response{Answers: maps.Clone(answers)}, nil
	}}
}

// Decide records request and runs DecideFunc.
func (m *Model) Decide(ctx context.Context, request decision.Request) (decision.Response, error) {
	m.mu.Lock()
	m.requests = append(m.requests, request)
	m.mu.Unlock()
	if m.DecideFunc == nil {
		return decision.Response{}, fmt.Errorf("decisiontest: Decide is not scripted")
	}
	return m.DecideFunc(ctx, request)
}

// Requests returns a copy of every request received, in order.
func (m *Model) Requests() []decision.Request {
	m.mu.Lock()
	defer m.mu.Unlock()
	return append([]decision.Request(nil), m.requests...)
}

// LastRequest returns the most recent request, or the zero value.
func (m *Model) LastRequest() decision.Request {
	m.mu.Lock()
	defer m.mu.Unlock()
	if len(m.requests) == 0 {
		return decision.Request{}
	}
	return m.requests[len(m.requests)-1]
}
