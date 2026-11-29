package main

import (
	"errors"
	"fmt"
	"strings"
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
	if err := validatePrefix(prefix); err != nil {
		return err
	}
	if clientID == "" {
		return errors.New("-client-id must not be empty")
	}
	if prefix == prodPrefix && mock {
		return fmt.Errorf("refusing -mock-gpio on the production prefix %q: a mock would ack real commands alongside the Pi (use -prefix gate/test)", prodPrefix)
	}
	// Real GPIO presses the physical gate, which only the production prefix may do: a
	// test prefix exists so the apps' DRY RUN never moves the gate.
	if prefix != prodPrefix && !mock {
		return fmt.Errorf("refusing real GPIO with prefix %q: only the production prefix %q may drive the gate (add -mock-gpio)", prefix, prodPrefix)
	}
	if clientID == prodClientID && prefix != prodPrefix {
		return fmt.Errorf("refusing client ID %q with prefix %q: the same client ID makes the broker disconnect the real Pi", prodClientID, prefix)
	}
	return nil
}

// validatePrefix rejects prefixes that are not a plain topic path: wildcards would
// subscribe to (and act on) other topics, and leading/trailing or doubled slashes give
// empty levels that no app publishes to.
func validatePrefix(prefix string) error {
	if prefix == "" {
		return errors.New("-prefix must not be empty")
	}
	if strings.ContainsAny(prefix, "+#") {
		return fmt.Errorf("-prefix %q must not contain MQTT wildcards (+ or #)", prefix)
	}
	for _, level := range strings.Split(prefix, "/") {
		if level == "" {
			return fmt.Errorf("-prefix %q must not have a leading or trailing / or empty levels", prefix)
		}
	}
	return nil
}
