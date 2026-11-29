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
