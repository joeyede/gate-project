package main

import "testing"

func TestDefaultClientID(t *testing.T) {
	if got := defaultClientID("gate"); got != "gate-remote" {
		t.Errorf("got %q", got)
	}
	if got := defaultClientID("gate/test"); got != "gate-remote-test" {
		t.Errorf("got %q", got)
	}
}

func TestValidateConfig(t *testing.T) {
	tests := []struct {
		name     string
		prefix   string
		clientID string
		mock     bool
		wantErr  bool
	}{
		{"production", "gate", "gate-remote", false, false},
		{"emulator", "gate/test", "gate-remote-test", true, false},
		{"test prefix real gpio", "gate/test", "gate-remote-test", false, true},
		{"other prefix real gpio", "gate/dev", "x", false, true},
		{"other prefix mock", "gate/dev", "x", true, false},
		{"plus wildcard", "gate/+", "x", true, true},
		{"hash wildcard", "gate/#", "x", true, true},
		{"embedded wildcard", "ga+te", "x", true, true},
		{"leading slash", "/gate", "x", true, true},
		{"trailing slash", "gate/test/", "x", true, true},
		{"empty level", "gate//test", "x", true, true},
		{"only slash", "/", "x", true, true},
		{"mock on prod prefix", "gate", "gate-remote", true, true},
		{"mock on prod prefix, other id", "gate", "x", true, true},
		{"prod client id on test prefix", "gate/test", "gate-remote", true, true},
		{"empty prefix", "", "x", false, true},
		{"empty client id", "gate", "", false, true},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			err := validateConfig(tc.prefix, tc.clientID, tc.mock)
			if (err != nil) != tc.wantErr {
				t.Errorf("err = %v, wantErr %v", err, tc.wantErr)
			}
		})
	}
}

func TestBrokersFromEnv(t *testing.T) {
	base := map[string]string{
		"MQTT_BROKER_URL": "ssl://one.example:8883",
		"MQTT_USERNAME":   "u1",
		"MQTT_PASSWORD":   "p1",
	}
	with := func(extra map[string]string) func(string) string {
		m := map[string]string{}
		for k, v := range base {
			m[k] = v
		}
		for k, v := range extra {
			m[k] = v
		}
		return func(k string) string { return m[k] }
	}
	second := map[string]string{
		"MQTT_BROKER_URL_2": "ssl://two.example:8883",
		"MQTT_USERNAME_2":   "u2",
		"MQTT_PASSWORD_2":   "p2",
	}

	t.Run("one broker", func(t *testing.T) {
		got, err := brokersFromEnv(with(nil))
		if err != nil || len(got) != 1 || got[0].URL != base["MQTT_BROKER_URL"] || got[0].Username != "u1" || got[0].Password != "p1" {
			t.Fatalf("got %+v, %v", got, err)
		}
	})
	t.Run("two brokers", func(t *testing.T) {
		got, err := brokersFromEnv(with(second))
		if err != nil || len(got) != 2 || got[1].URL != second["MQTT_BROKER_URL_2"] || got[1].Username != "u2" || got[1].Password != "p2" {
			t.Fatalf("got %+v, %v", got, err)
		}
		if got[0].Name == got[1].Name {
			t.Fatalf("brokers need distinct names, got %q twice", got[0].Name)
		}
	})

	bad := map[string]func(string) string{
		"no first URL":             func(string) string { return "" },
		"second same as first":     with(map[string]string{"MQTT_BROKER_URL_2": base["MQTT_BROKER_URL"], "MQTT_USERNAME_2": "u2", "MQTT_PASSWORD_2": "p2"}),
		"second without user":      with(map[string]string{"MQTT_BROKER_URL_2": "ssl://two.example:8883", "MQTT_PASSWORD_2": "p2"}),
		"second without password":  with(map[string]string{"MQTT_BROKER_URL_2": "ssl://two.example:8883", "MQTT_USERNAME_2": "u2"}),
		"second creds without URL": with(map[string]string{"MQTT_USERNAME_2": "u2", "MQTT_PASSWORD_2": "p2"}),
	}
	for name, getenv := range bad {
		t.Run(name, func(t *testing.T) {
			if got, err := brokersFromEnv(getenv); err == nil {
				t.Fatalf("expected an error, got %+v", got)
			}
		})
	}
}
