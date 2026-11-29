package mqtt

import (
	"encoding/json"
	"testing"
	"time"
)

func TestPresencePayload(t *testing.T) {
	Version = "test-build"
	since := time.Date(2026, 11, 29, 16, 0, 0, 0, time.FixedZone("x", 3600))

	var online PresenceMessage
	if err := json.Unmarshal(presencePayload("online", since), &online); err != nil {
		t.Fatal(err)
	}
	if online.State != "online" || online.Since != "2026-11-29T15:00:00Z" || online.Version != "test-build" {
		t.Errorf("online payload = %+v", online)
	}

	// The offline Will is fixed at connect time, so it must not carry a stale timestamp
	// or version: apps derive "offline since" from when they observed it.
	if got := string(presencePayload("offline", since)); got != `{"state":"offline"}` {
		t.Errorf("offline payload = %s", got)
	}
}
