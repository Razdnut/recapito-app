// Package hub fans stored messages out to connected event streams.
package hub

import "sync"

// Event is one frame for a stream subscriber.
type Event struct {
	Kind    string // "message", "message_deleted", "messages_cleared", "integration_deleted"
	Cursor  int64
	Payload []byte // JSON for the frame's data line
}

// Hub broadcasts events. Delivery to a slow subscriber never blocks the publisher:
// a full buffer closes that subscriber, and the client resumes by cursor on reconnect.
type Hub struct {
	mu   sync.Mutex
	subs map[*Subscriber]struct{}
}

// Subscriber receives events until Done is closed.
type Subscriber struct {
	C        chan Event
	Done     chan struct{}
	DeviceID string // empty for admin streams
	once     sync.Once
}

// New creates an empty hub.
func New() *Hub { return &Hub{subs: map[*Subscriber]struct{}{}} }

// Subscribe registers a subscriber; deviceID is empty for admin sessions.
func (h *Hub) Subscribe(deviceID string) *Subscriber {
	s := &Subscriber{C: make(chan Event, 64), Done: make(chan struct{}), DeviceID: deviceID}
	h.mu.Lock()
	h.subs[s] = struct{}{}
	h.mu.Unlock()
	return s
}

// Unsubscribe removes s.
func (h *Hub) Unsubscribe(s *Subscriber) {
	h.mu.Lock()
	delete(h.subs, s)
	h.mu.Unlock()
	s.close()
}

func (s *Subscriber) close() { s.once.Do(func() { close(s.Done) }) }

// Publish sends e to every subscriber.
func (h *Hub) Publish(e Event) {
	h.mu.Lock()
	defer h.mu.Unlock()
	for s := range h.subs {
		select {
		case s.C <- e:
		default:
			delete(h.subs, s)
			s.close()
		}
	}
}

// DisconnectDevice closes every stream of a device, used on revocation.
func (h *Hub) DisconnectDevice(deviceID string) {
	h.mu.Lock()
	defer h.mu.Unlock()
	for s := range h.subs {
		if s.DeviceID == deviceID {
			delete(h.subs, s)
			s.close()
		}
	}
}

// Connected reports whether a device has an open stream.
func (h *Hub) Connected(deviceID string) bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	for s := range h.subs {
		if s.DeviceID == deviceID {
			return true
		}
	}
	return false
}
