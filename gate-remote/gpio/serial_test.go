package gpio

import (
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

// overlapDetector records whether two presses were ever in progress at once.
type overlapDetector struct {
	active, maxActive atomic.Int32
}

func (o *overlapDetector) press() error {
	n := o.active.Add(1)
	for {
		m := o.maxActive.Load()
		if n <= m || o.maxActive.CompareAndSwap(m, n) {
			break
		}
	}
	time.Sleep(5 * time.Millisecond)
	o.active.Add(-1)
	return nil
}

func (o *overlapDetector) PressFullOpen() error   { return o.press() }
func (o *overlapDetector) PressPedestrian() error { return o.press() }
func (o *overlapDetector) PressInnerRight() error { return o.press() }
func (o *overlapDetector) PressInnerLeft() error  { return o.press() }
func (o *overlapDetector) Cleanup() error         { return nil }

func TestSerializedNeverOverlaps(t *testing.T) {
	d := &overlapDetector{}
	s := Serialize(d)
	presses := []func() error{s.PressFullOpen, s.PressPedestrian, s.PressInnerRight, s.PressInnerLeft}
	var wg sync.WaitGroup
	for i := 0; i < 16; i++ {
		wg.Add(1)
		go func(f func() error) {
			defer wg.Done()
			_ = f()
		}(presses[i%len(presses)])
	}
	wg.Wait()
	if got := d.maxActive.Load(); got != 1 {
		t.Fatalf("max concurrent presses = %d, want 1", got)
	}
}
