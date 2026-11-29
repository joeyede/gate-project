package mqtt

import (
	"context"
	"encoding/json"
	"errors"
	"net/url"
	"sync"
	"testing"
	"time"

	"github.com/eclipse/paho.golang/autopaho"
	"github.com/eclipse/paho.golang/packets"
	"github.com/eclipse/paho.golang/paho"
)

// Compile-time checks that the real types satisfy the seams.
var (
	_ connection    = (*autopaho.ConnectionManager)(nil)
	_ managedClient = (*autopaho.ConnectionManager)(nil)
	_ publisher     = (*paho.Client)(nil)
)

// fakeConn records everything a (re)connect does, in order.
type fakeConn struct {
	mu         sync.Mutex
	events     []string // "subscribe", "publish:<topic>", "terminate", "disconnect"
	subs       []*paho.Subscribe
	pubs       []*paho.Publish
	suback     *paho.Suback
	subErr     error
	terminated int
}

func (f *fakeConn) Subscribe(_ context.Context, s *paho.Subscribe) (*paho.Suback, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.events = append(f.events, "subscribe")
	f.subs = append(f.subs, s)
	if f.suback == nil && f.subErr == nil {
		return &paho.Suback{Reasons: []byte{1}}, nil // granted QoS 1
	}
	return f.suback, f.subErr
}

func (f *fakeConn) Publish(_ context.Context, p *paho.Publish) (*paho.PublishResponse, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.events = append(f.events, "publish:"+p.Topic)
	f.pubs = append(f.pubs, p)
	return &paho.PublishResponse{}, nil
}

func (f *fakeConn) TerminateConnectionForTest() {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.events = append(f.events, "terminate")
	f.terminated++
}

func (f *fakeConn) Disconnect(context.Context) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.events = append(f.events, "disconnect")
	return nil
}

func (f *fakeConn) eventList() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]string(nil), f.events...)
}

func equal(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

func presenceState(t *testing.T, p *paho.Publish) PresenceMessage {
	t.Helper()
	var m PresenceMessage
	if err := json.Unmarshal(p.Payload, &m); err != nil {
		t.Fatal(err)
	}
	return m
}

func TestClientConfigNeverResumesSession(t *testing.T) {
	u, _ := url.Parse("tls://broker.example:8883")
	cfg := newClientConfig(u, "gate-test", newMQTTHandler("gate", &fakeActions{}))
	if !cfg.CleanStartOnInitialConnection {
		t.Error("CleanStartOnInitialConnection must be true")
	}
	if cfg.SessionExpiryInterval != 0 {
		t.Errorf("session expiry = %d, want 0", cfg.SessionExpiryInterval)
	}
	if cfg.ConnectPacketBuilder == nil {
		t.Fatal("no ConnectPacketBuilder: autopaho would reconnect with Clean Start = false")
	}
	// What autopaho builds for a reconnect (CleanStart false), with a session expiry
	// someone might add later.
	exp := uint32(60)
	cp, err := cfg.ConnectPacketBuilder(&paho.Connect{
		ClientID:   "gate-test",
		CleanStart: false,
		Properties: &paho.ConnectProperties{SessionExpiryInterval: &exp},
	}, u)
	if err != nil {
		t.Fatal(err)
	}
	if !cp.CleanStart {
		t.Error("reconnect CONNECT has Clean Start = false")
	}
	if cp.Properties.SessionExpiryInterval != nil {
		t.Errorf("session expiry still set: %d", *cp.Properties.SessionExpiryInterval)
	}
	if cp.ClientID != "gate-test" {
		t.Errorf("builder changed client id: %q", cp.ClientID)
	}
	// No properties at all (what autopaho sends for expiry 0) must not panic.
	if cp, err := cfg.ConnectPacketBuilder(&paho.Connect{}, u); err != nil || !cp.CleanStart {
		t.Errorf("nil properties: cp=%+v err=%v", cp, err)
	}
	if cfg.OnClientError == nil || cfg.OnServerDisconnect == nil || cfg.OnConnectionUp == nil {
		t.Error("connection callbacks not configured")
	}
}

func TestOnConnectionUpSubscribesThenAnnounces(t *testing.T) {
	for _, prefix := range []string{"gate", "gate/test"} {
		t.Run(prefix, func(t *testing.T) {
			Version = "test-build"
			h := newMQTTHandler(prefix, &fakeActions{})
			c := &fakeConn{}
			h.onConnectionUp(c)

			tp := topicsFor(prefix)
			want := []string{"subscribe", "publish:" + tp.Presence, "publish:" + tp.Status}
			if got := c.eventList(); !equal(got, want) {
				t.Fatalf("events = %v, want %v", got, want)
			}
			s := c.subs[0].Subscriptions
			if len(s) != 1 || s[0].Topic != tp.Control || s[0].QoS != 1 {
				t.Errorf("subscriptions = %+v", s)
			}
			if p := c.pubs[0]; !p.Retain || presenceState(t, p).State != "online" {
				t.Errorf("presence publish = %+v", p)
			}
			if c.pubs[1].Retain {
				t.Error("heartbeat must not be retained")
			}
			if !h.ready.Load() {
				t.Error("not ready after successful subscribe")
			}
		})
	}
}

func TestOnConnectionUpSubscribeFailureReconnects(t *testing.T) {
	cases := map[string]*fakeConn{
		"error":              {subErr: errors.New("not authorized")},
		"reason code":        {suback: &paho.Suback{Reasons: []byte{0x87}}},
		"empty suback":       {suback: &paho.Suback{}},
		"error, with suback": {suback: &paho.Suback{Reasons: []byte{0x80}}, subErr: errors.New("failed")},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			h := newMQTTHandler("gate", &fakeActions{})
			h.ready.Store(true) // left over from a previous connection
			h.onConnectionUp(c)
			if got := c.eventList(); !equal(got, []string{"subscribe", "terminate"}) {
				t.Errorf("events = %v: must not announce online, must drop the connection", got)
			}
			if h.ready.Load() {
				t.Error("ready after failed subscribe")
			}
			// And the heartbeat loop must stay quiet until a good reconnect.
			h.beat(c)
			if len(c.pubs) != 0 {
				t.Errorf("published while deaf: %d", len(c.pubs))
			}
		})
	}
}

func TestBeatRepublishesOnlinePresence(t *testing.T) {
	h := newMQTTHandler("gate", &fakeActions{})
	c := &fakeConn{}
	h.onConnectionUp(c)
	first := presenceState(t, c.pubs[0]).Since

	c2 := &fakeConn{}
	h.beat(c2)
	tp := topicsFor("gate")
	if got := c2.eventList(); !equal(got, []string{"publish:" + tp.Presence, "publish:" + tp.Status}) {
		t.Fatalf("events = %v", got)
	}
	p := c2.pubs[0]
	m := presenceState(t, p)
	if !p.Retain || p.QoS != 1 || m.State != "online" {
		t.Errorf("presence = %+v %+v", p, m)
	}
	if m.Since != first {
		t.Errorf("since changed on beat: %q -> %q (must stay the connection's start)", first, m.Since)
	}
}

func TestBeatSkippedWhenConnectionLost(t *testing.T) {
	u, _ := url.Parse("tls://broker.example:8883")
	h := newMQTTHandler("gate", &fakeActions{})
	cfg := newClientConfig(u, "x", h)
	h.onConnectionUp(&fakeConn{})

	cfg.OnClientError(errors.New("EOF"))
	c := &fakeConn{}
	h.beat(c)
	if len(c.pubs) != 0 {
		t.Errorf("beat after connection loss published %d", len(c.pubs))
	}

	h.onConnectionUp(&fakeConn{})
	cfg.OnServerDisconnect(&paho.Disconnect{ReasonCode: 0x8b})
	h.beat(c)
	if len(c.pubs) != 0 {
		t.Errorf("beat after server disconnect published %d", len(c.pubs))
	}
}

func TestHeartbeatLoopAndClose(t *testing.T) {
	h := newMQTTHandler("gate", &fakeActions{})
	c := &fakeConn{}
	h.client = c
	h.onConnectionUp(c)
	h.hbDone.Add(1)
	go func() {
		defer h.hbDone.Done()
		h.startHeartbeat(5 * time.Millisecond)
	}()
	deadline := time.Now().Add(2 * time.Second)
	for len(c.eventList()) < 7 && time.Now().Before(deadline) { // connect (3) + two beats (4)
		time.Sleep(5 * time.Millisecond)
	}
	h.Close()
	h.Close() // idempotent

	ev := c.eventList()
	if len(ev) < 7 {
		t.Fatalf("heartbeat loop did not run: %v", ev)
	}
	tp := topicsFor("gate")
	if ev[len(ev)-1] != "disconnect" || ev[len(ev)-2] != "publish:"+tp.Presence {
		t.Fatalf("close must publish presence then disconnect: %v", ev)
	}
	last := c.pubs[len(c.pubs)-1]
	if !last.Retain || string(last.Payload) != `{"state":"offline"}` {
		t.Errorf("close presence = %+v", last)
	}
	// Nothing after Close: the loop has exited.
	n := len(c.eventList())
	time.Sleep(20 * time.Millisecond)
	if len(c.eventList()) != n {
		t.Error("heartbeat still running after Close")
	}
}

func TestHandlePublishDropsDuplicateFlag(t *testing.T) {
	a, f := &fakeActions{}, &fakePublisher{}
	h := newMQTTHandler("gate", a)
	pkt := paho.PublishFromPacketPublish(&packets.Publish{
		QoS: 1, Duplicate: true, Topic: "gate/control", Payload: []byte(`{"action":"full"}`),
		Properties: &packets.Properties{ResponseTopic: "resp", CorrelationData: []byte("c1")},
	})
	if !pkt.Duplicate() {
		t.Fatal("test packet lacks DUP")
	}
	h.handlePublish(pkt, f)
	if len(a.calls) != 0 || len(f.pubs) != 0 {
		t.Errorf("DUP message acted on: calls %v replies %d", a.calls, len(f.pubs))
	}
}

func TestHandlePublishDedupesCorrelationData(t *testing.T) {
	a, f := &fakeActions{}, &fakePublisher{}
	h := newMQTTHandler("gate", a)
	send := func(corr, resp string) {
		h.handlePublish(cmdPacket(`{"action":"full"}`, &paho.PublishProperties{ResponseTopic: resp, CorrelationData: []byte(corr)}), f)
	}
	send("abc", "gate/responses/app1")
	send("abc", "gate/responses/app1") // repeat: dropped, no second press, no second ack
	send("def", "gate/responses/app1")
	send("abc", "gate/responses/app2") // same id from another client is a different command
	if len(a.calls) != 3 || len(f.pubs) != 3 {
		t.Errorf("calls %v replies %d, want 3 and 3", a.calls, len(f.pubs))
	}
}

func TestHandlePublishWithoutCorrelationAlwaysRuns(t *testing.T) {
	a, f := &fakeActions{}, &fakePublisher{}
	h := newMQTTHandler("gate", a)
	h.handlePublish(cmdPacket(`{"action":"left"}`, nil), f)
	h.handlePublish(cmdPacket(`{"action":"left"}`, nil), f)
	h.handlePublish(cmdPacket(`{"action":"left"}`, &paho.PublishProperties{}), f)
	if len(a.calls) != 3 {
		t.Errorf("calls = %v", a.calls)
	}
}

func TestRecentIDsBoundsAndExpiry(t *testing.T) {
	r := newRecentIDs(3, time.Minute)
	t0 := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	for _, k := range []string{"a", "b", "c"} {
		if r.seen(k, t0) {
			t.Fatalf("%s seen on first sight", k)
		}
	}
	if !r.seen("a", t0.Add(time.Second)) {
		t.Error("a forgotten too early")
	}
	r.seen("d", t0.Add(time.Second)) // evicts the oldest (a)
	if len(r.order) != 3 {
		t.Errorf("size = %d", len(r.order))
	}
	if r.seen("a", t0.Add(2*time.Second)) {
		t.Error("a should have been evicted by size")
	}
	// After the TTL everything from t0 is gone.
	later := t0.Add(2 * time.Minute)
	if r.seen("c", later) {
		t.Error("c should have expired")
	}
}
