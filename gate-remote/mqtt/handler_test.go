package mqtt

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/url"
	"testing"
	"time"

	"github.com/eclipse/paho.golang/paho"
)

type fakePublisher struct {
	pubs []*paho.Publish
	err  error
}

func (f *fakePublisher) Publish(_ context.Context, p *paho.Publish) (*paho.PublishResponse, error) {
	f.pubs = append(f.pubs, p)
	return nil, f.err
}

type fakeActions struct {
	calls []string
	err   error
}

func (f *fakeActions) PressFullOpen() error   { f.calls = append(f.calls, "full"); return f.err }
func (f *fakeActions) PressPedestrian() error { f.calls = append(f.calls, "pedestrian"); return f.err }
func (f *fakeActions) PressInnerRight() error { f.calls = append(f.calls, "right"); return f.err }
func (f *fakeActions) PressInnerLeft() error  { f.calls = append(f.calls, "left"); return f.err }

func TestClientConfigWill(t *testing.T) {
	u, _ := url.Parse("tls://broker.example:8883")
	cfg := newClientConfig(u, "gate-test", &MQTTHandler{topics: topicsFor("gate")})

	w := cfg.WillMessage
	if w == nil {
		t.Fatal("no will configured")
	}
	if w.Topic != "gate/presence" || !w.Retain || w.QoS != 1 {
		t.Errorf("will = topic %q retain %v qos %d", w.Topic, w.Retain, w.QoS)
	}
	if string(w.Payload) != `{"state":"offline"}` {
		t.Errorf("will payload = %s", w.Payload)
	}
	if cfg.WillProperties == nil || cfg.WillProperties.WillDelayInterval == nil || *cfg.WillProperties.WillDelayInterval != 0 {
		t.Errorf("will delay interval not explicitly 0: %+v", cfg.WillProperties)
	}
	if cfg.KeepAlive != 20 {
		t.Errorf("keepalive = %d", cfg.KeepAlive)
	}
	if cfg.ClientID != "gate-test" {
		t.Errorf("client id = %q", cfg.ClientID)
	}
	if len(cfg.ServerUrls) != 1 || cfg.ServerUrls[0] != u {
		t.Errorf("server urls = %v", cfg.ServerUrls)
	}
	if len(cfg.OnPublishReceived) != 1 {
		t.Errorf("expected one publish handler, got %d", len(cfg.OnPublishReceived))
	}
}

func TestPublishPresenceOnline(t *testing.T) {
	Version = "test-build"
	f := &fakePublisher{}
	since := time.Date(2026, 11, 29, 12, 0, 0, 0, time.UTC)
	if err := publishPresence(f, topicsFor("gate"), "online", since); err != nil {
		t.Fatal(err)
	}
	if len(f.pubs) != 1 {
		t.Fatalf("publishes = %d", len(f.pubs))
	}
	p := f.pubs[0]
	if p.Topic != "gate/presence" || !p.Retain || p.QoS != 1 {
		t.Errorf("publish = topic %q retain %v qos %d", p.Topic, p.Retain, p.QoS)
	}
	var m PresenceMessage
	if err := json.Unmarshal(p.Payload, &m); err != nil {
		t.Fatal(err)
	}
	if m.State != "online" || m.Version != "test-build" {
		t.Errorf("payload = %+v", m)
	}
	if m.Since != "2026-11-29T12:00:00Z" {
		t.Errorf("since = %q", m.Since)
	}
}

func TestPublishPresenceOffline(t *testing.T) {
	f := &fakePublisher{}
	_ = publishPresence(f, topicsFor("gate"), "offline", time.Now())
	if len(f.pubs) != 1 || !f.pubs[0].Retain || f.pubs[0].Topic != "gate/presence" ||
		string(f.pubs[0].Payload) != `{"state":"offline"}` {
		t.Errorf("publishes = %+v", f.pubs)
	}
}

func TestPublishErrorsDoNotPanic(t *testing.T) {
	f := &fakePublisher{err: errors.New("down")}
	if err := publishPresence(f, topicsFor("gate"), "online", time.Now()); err == nil {
		t.Error("expected error")
	}
	publishHeartbeat(f, topicsFor("gate"))
}

func TestPublishHeartbeat(t *testing.T) {
	f := &fakePublisher{}
	publishHeartbeat(f, topicsFor("gate"))
	if len(f.pubs) != 1 {
		t.Fatalf("publishes = %d", len(f.pubs))
	}
	p := f.pubs[0]
	if p.Topic != "gate/status" || p.Retain || p.QoS != 1 {
		t.Errorf("publish = topic %q retain %v qos %d", p.Topic, p.Retain, p.QoS)
	}
	var m HeartbeatMessage
	if err := json.Unmarshal(p.Payload, &m); err != nil {
		t.Fatal(err)
	}
	if _, err := time.Parse(time.RFC3339, m.Heartbeat); err != nil {
		t.Errorf("hb %q: %v", m.Heartbeat, err)
	}
}

func cmdPacket(payload string, props *paho.PublishProperties) *paho.Publish {
	return &paho.Publish{Topic: "gate/control", Payload: []byte(payload), Properties: props}
}

func TestHandleCommandDispatch(t *testing.T) {
	// Mapping is as written in production: right -> PressInnerRight, left -> PressInnerLeft.
	for _, action := range []string{"full", "pedestrian", "right", "left"} {
		t.Run(action, func(t *testing.T) {
			a, f := &fakeActions{}, &fakePublisher{}
			props := &paho.PublishProperties{ResponseTopic: "resp/1", CorrelationData: []byte("corr")}
			handleCommand(cmdPacket(`{"action":"`+action+`"}`, props), a, f)

			if len(a.calls) != 1 || a.calls[0] != action {
				t.Fatalf("calls = %v", a.calls)
			}
			if len(f.pubs) != 1 {
				t.Fatalf("replies = %d", len(f.pubs))
			}
			r := f.pubs[0]
			if r.Topic != "resp/1" || r.QoS != 1 || r.Retain {
				t.Errorf("reply = topic %q qos %d retain %v", r.Topic, r.QoS, r.Retain)
			}
			if r.Properties == nil || !bytes.Equal(r.Properties.CorrelationData, []byte("corr")) {
				t.Errorf("correlation data not echoed: %+v", r.Properties)
			}
			var ack map[string]string
			if err := json.Unmarshal(r.Payload, &ack); err != nil {
				t.Fatal(err)
			}
			if len(ack) != 2 || ack["status"] != "success" || ack["action"] != action {
				t.Errorf("ack = %v", ack)
			}
		})
	}
}

func TestHandleCommandGPIOError(t *testing.T) {
	a, f := &fakeActions{err: errors.New("pin stuck")}, &fakePublisher{}
	props := &paho.PublishProperties{ResponseTopic: "resp", CorrelationData: []byte("c")}
	handleCommand(cmdPacket(`{"action":"full"}`, props), a, f)

	if len(f.pubs) != 1 {
		t.Fatalf("replies = %d", len(f.pubs))
	}
	var ack map[string]string
	if err := json.Unmarshal(f.pubs[0].Payload, &ack); err != nil {
		t.Fatal(err)
	}
	if ack["status"] != "failed" || ack["error"] != "pin stuck" || ack["action"] != "full" {
		t.Errorf("ack = %v", ack)
	}
}

func TestHandleCommandNoResponseTopic(t *testing.T) {
	a, f := &fakeActions{}, &fakePublisher{}
	handleCommand(cmdPacket(`{"action":"left"}`, &paho.PublishProperties{}), a, f)
	if len(a.calls) != 1 || a.calls[0] != "left" {
		t.Errorf("calls = %v", a.calls)
	}
	if len(f.pubs) != 0 {
		t.Errorf("unexpected replies: %d", len(f.pubs))
	}
}

func TestHandleCommandIgnored(t *testing.T) {
	for name, payload := range map[string]string{
		"unknown action": `{"action":"explode"}`,
		"empty action":   `{}`,
		"bad json":       `not json`,
	} {
		t.Run(name, func(t *testing.T) {
			a, f := &fakeActions{}, &fakePublisher{}
			props := &paho.PublishProperties{ResponseTopic: "resp"}
			handleCommand(cmdPacket(payload, props), a, f)
			if len(a.calls) != 0 || len(f.pubs) != 0 {
				t.Errorf("calls = %v, replies = %d", a.calls, len(f.pubs))
			}
		})
	}
}

func TestHandleCommandReplyPublishErrorIsLogged(t *testing.T) {
	a, f := &fakeActions{}, &fakePublisher{err: errors.New("down")}
	handleCommand(cmdPacket(`{"action":"full"}`, &paho.PublishProperties{ResponseTopic: "r"}), a, f)
	if len(a.calls) != 1 {
		t.Errorf("calls = %v", a.calls)
	}
}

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

func TestTopicsFor(t *testing.T) {
	if got := topicsFor("gate"); got != (Topics{"gate/control", "gate/status", "gate/presence"}) {
		t.Errorf("prod topics changed: %+v", got)
	}
	if got := topicsFor("gate/test"); got != (Topics{"gate/test/control", "gate/test/status", "gate/test/presence"}) {
		t.Errorf("test topics: %+v", got)
	}
}

func TestWillUsesConfiguredPresenceTopic(t *testing.T) {
	u, _ := url.Parse("ssl://example.invalid:8883")
	cfg := newClientConfig(u, "gate-remote-test", &MQTTHandler{topics: topicsFor("gate/test")})
	if cfg.WillMessage.Topic != "gate/test/presence" {
		t.Errorf("will topic = %q", cfg.WillMessage.Topic)
	}
}

// Each broker connects with its own credentials (from Broker), not shared env vars.
func TestClientConfigUsesHandlerCredentials(t *testing.T) {
	u, _ := url.Parse("ssl://example.invalid:8883")
	h := newMQTTHandler("gate", nil)
	h.username, h.password = "user-b2", "secret-b2"
	cfg := newClientConfig(u, "gate-remote", h)
	if cfg.ConnectUsername != "user-b2" || string(cfg.ConnectPassword) != "secret-b2" {
		t.Fatalf("got username %q password %q", cfg.ConnectUsername, cfg.ConnectPassword)
	}
}
