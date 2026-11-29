package main

import (
	"errors"
	"fmt"
)

const (
	prodPrefix   = "gate"
	prodClientID = "gate-remote"
	testClientID = "gate-remote-test"
)

// defaultClientID keeps the production client ID only for the production prefix.
func defaultClientID(prefix string) string {
	if prefix == prodPrefix {
		return prodClientID
	}
	return testClientID
}

// validateConfig refuses combinations that could interfere with the real gate.
func validateConfig(prefix, clientID string, mock bool) error {
	if prefix == "" {
		return errors.New("-prefix must not be empty")
	}
	if clientID == "" {
		return errors.New("-client-id must not be empty")
	}
	if prefix == prodPrefix && mock {
		return fmt.Errorf("refusing -mock-gpio on the production prefix %q: a mock would ack real commands alongside the Pi (use -prefix gate/test)", prodPrefix)
	}
	if clientID == prodClientID && prefix != prodPrefix {
		return fmt.Errorf("refusing client ID %q with prefix %q: the same client ID makes the broker disconnect the real Pi", prodClientID, prefix)
	}
	return nil
}
