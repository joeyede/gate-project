package gpio

import "log"

// MockController logs button presses instead of driving GPIO pins. It builds on every
// platform and is used for emulator mode (-mock-gpio).
type MockController struct{}

func NewMockController() *MockController { return &MockController{} }

func (m *MockController) press(name string) error {
	log.Printf("MOCK press: %s", name)
	return nil
}

func (m *MockController) PressFullOpen() error   { return m.press("full") }
func (m *MockController) PressPedestrian() error { return m.press("pedestrian") }
func (m *MockController) PressInnerRight() error { return m.press("right") }
func (m *MockController) PressInnerLeft() error  { return m.press("left") }

// Cleanup is a no-op; there are no pins to release.
func (m *MockController) Cleanup() error { return nil }
