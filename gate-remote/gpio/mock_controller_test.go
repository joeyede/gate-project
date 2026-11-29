package gpio

import "testing"

func TestMockControllerReturnsNil(t *testing.T) {
	m := NewMockController()
	for name, f := range map[string]func() error{
		"full": m.PressFullOpen, "pedestrian": m.PressPedestrian,
		"right": m.PressInnerRight, "left": m.PressInnerLeft, "cleanup": m.Cleanup,
	} {
		if err := f(); err != nil {
			t.Errorf("%s: %v", name, err)
		}
	}
}
