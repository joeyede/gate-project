package main

import (
	"errors"
	"fmt"
	"strings"

	"github.com/joeyede/gate-remote/mqtt"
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

// brokersFromEnv reads the broker(s) to connect to. MQTT_BROKER_URL / MQTT_USERNAME /
// MQTT_PASSWORD are required. MQTT_BROKER_URL_2 / MQTT_USERNAME_2 / MQTT_PASSWORD_2
// optionally add a second broker, served at the same time (used while moving brokers, so
// apps on either one can open the gate). Any _2 variable without MQTT_BROKER_URL_2 is
// refused (likely a typo), as is a second URL equal to the first: the same client ID
// twice on one broker would make the two connections kick each other off.
func brokersFromEnv(getenv func(string) string) ([]mqtt.Broker, error) {
	first := mqtt.Broker{
		Name:     "b1",
		URL:      getenv("MQTT_BROKER_URL"),
		Username: getenv("MQTT_USERNAME"),
		Password: getenv("MQTT_PASSWORD"),
	}
	if first.URL == "" {
		return nil, errors.New("MQTT_BROKER_URL environment variable must be set")
	}
	second := mqtt.Broker{
		Name:     "b2",
		URL:      getenv("MQTT_BROKER_URL_2"),
		Username: getenv("MQTT_USERNAME_2"),
		Password: getenv("MQTT_PASSWORD_2"),
	}
	if second.URL == "" {
		if second.Username != "" || second.Password != "" {
			return nil, errors.New("MQTT_USERNAME_2/MQTT_PASSWORD_2 are set but MQTT_BROKER_URL_2 is not")
		}
		return []mqtt.Broker{first}, nil
	}
	if second.URL == first.URL {
		return nil, errors.New("MQTT_BROKER_URL_2 is the same as MQTT_BROKER_URL: the two connections would disconnect each other")
	}
	if second.Username == "" || second.Password == "" {
		return nil, errors.New("MQTT_BROKER_URL_2 is set but MQTT_USERNAME_2 or MQTT_PASSWORD_2 is empty")
	}
	return []mqtt.Broker{first, second}, nil
}
