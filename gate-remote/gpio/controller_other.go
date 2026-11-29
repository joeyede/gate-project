//go:build !linux

package gpio

import "errors"

// The real controller drives Raspberry Pi pins and only works on linux. On other
// platforms use MockController (-mock-gpio).
var errUnsupported = errors.New("real GPIO is only supported on linux; use -mock-gpio")

type Controller struct{}

func NewController() (*Controller, error) { return nil, errUnsupported }

func (c *Controller) PressFullOpen() error   { return errUnsupported }
func (c *Controller) PressPedestrian() error { return errUnsupported }
func (c *Controller) PressInnerRight() error { return errUnsupported }
func (c *Controller) PressInnerLeft() error  { return errUnsupported }
func (c *Controller) Cleanup() error         { return errUnsupported }
