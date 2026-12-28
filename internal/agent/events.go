package agent

import "sync"

// ChatEvent represents an incremental event emitted during a chat turn or task run.
// Type is one of: "meta", "delta", "tool_start", "tool_result", "approval_required", "done", "error".
type ChatEvent struct {
	Type string         `json:"type"`
	Data map[string]any `json:"data,omitempty"`
}

// RunEventBroker is a thread-safe pub/sub broker for live task run SSE streams.
type RunEventBroker struct {
	mu   sync.RWMutex
	subs map[string]map[chan ChatEvent]struct{}
}

// NewRunEventBroker creates a new RunEventBroker.
func NewRunEventBroker() *RunEventBroker {
	return &RunEventBroker{
		subs: make(map[string]map[chan ChatEvent]struct{}),
	}
}

// Publish sends evt to all active subscribers for runID without blocking.
func (b *RunEventBroker) Publish(runID string, evt ChatEvent) {
	if b == nil || runID == "" {
		return
	}
	b.mu.RLock()
	defer b.mu.RUnlock()
	for ch := range b.subs[runID] {
		select {
		case ch <- evt:
		default:
		}
	}
}

// Subscribe registers a listener channel for runID and returns the channel along with an unsubscribe function.
func (b *RunEventBroker) Subscribe(runID string) (<-chan ChatEvent, func()) {
	ch := make(chan ChatEvent, 64)
	b.mu.Lock()
	if b.subs[runID] == nil {
		b.subs[runID] = make(map[chan ChatEvent]struct{})
	}
	b.subs[runID][ch] = struct{}{}
	b.mu.Unlock()

	var once sync.Once
	unsub := func() {
		once.Do(func() {
			b.mu.Lock()
			if m := b.subs[runID]; m != nil {
				delete(m, ch)
				if len(m) == 0 {
					delete(b.subs, runID)
				}
			}
			b.mu.Unlock()
			close(ch)
		})
	}
	return ch, unsub
}
