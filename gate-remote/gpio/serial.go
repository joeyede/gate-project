package gpio

import "sync"

// Buttons is what both controllers (real and mock) provide.
type Buttons interface {
	PressFullOpen() error
	PressPedestrian() error
	PressInnerRight() error
	PressInnerLeft() error
	Cleanup() error
}

// Serialized wraps a controller so only one press runs at a time. With two brokers,
// commands arrive on two connections concurrently; the physical remote must never get
// two buttons held at once, so a second press waits for the first to finish.
type Serialized struct {
	mu sync.Mutex
	b  Buttons
}

func Serialize(b Buttons) *Serialized { return &Serialized{b: b} }

func (s *Serialized) do(f func() error) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	return f()
}

func (s *Serialized) PressFullOpen() error   { return s.do(s.b.PressFullOpen) }
func (s *Serialized) PressPedestrian() error { return s.do(s.b.PressPedestrian) }
func (s *Serialized) PressInnerRight() error { return s.do(s.b.PressInnerRight) }
func (s *Serialized) PressInnerLeft() error  { return s.do(s.b.PressInnerLeft) }
func (s *Serialized) Cleanup() error         { return s.do(s.b.Cleanup) }
