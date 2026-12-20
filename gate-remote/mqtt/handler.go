package mqtt

import (
	"context"
	"crypto/tls"
	"encoding/json"
	"fmt"
	"log"
	"net/url"
	"sync"
	"sync/atomic"
	"time"

	"github.com/eclipse/paho.golang/autopaho"
	"github.com/eclipse/paho.golang/paho"
)

const (
	QosLevel = 1
	// DefaultPrefix is the production topic prefix.
	DefaultPrefix = "gate"

	// Heartbeat (and retained online presence refresh) period.
	heartbeatInterval = time.Minute
	// How long OnConnectionUp waits for the SUBACK before giving up on the connection.
	subscribeTimeout = 10 * time.Second
	// Commands already acted on, remembered by correlation data to drop repeats.
	dedupeMax = 64
	dedupeTTL = 2 * time.Minute
)

// Topics are the MQTT topics derived from a prefix.
type Topics struct {
	// Commands from the apps.
	Control string
	// Heartbeat every minute, not retained. Existing app versions treat ANY message on
	// this topic as "gate alive", so it must only ever carry heartbeats; presence
	// (including the offline Will) goes on its own topic below.
	Status string
	// Retained online/offline state. Apps get the current value the moment they
	// subscribe; the broker publishes the offline Will if this process drops off
	// without a clean shutdown (power, network, crash).
	Presence string
}

// TopicsFor builds the topics for a prefix: "gate" gives gate/control, gate/status,
// gate/presence; "gate/test" gives gate/test/control etc.
func TopicsFor(prefix string) Topics {
	return Topics{
		Control:  prefix + "/control",
		Status:   prefix + "/status",
		Presence: prefix + "/presence",
	}
}

func topicsFor(prefix string) Topics { return TopicsFor(prefix) }

// Version is stamped at build time: -ldflags "-X github.com/joeyede/gate-remote/mqtt.Version=..."
var Version = "dev"

type GateCommand struct {
	Action string `json:"action"` // full, pedestrian, right, left
}

type HeartbeatMessage struct {
	Heartbeat string `json:"hb"`
}

type PresenceMessage struct {
	State   string `json:"state"`             // "online" | "offline"
	Since   string `json:"since,omitempty"`   // RFC3339 UTC, when this state began (online only)
	Version string `json:"version,omitempty"` // gate-remote build (online only)
}

func presencePayload(state string, since time.Time) []byte {
	msg := PresenceMessage{State: state}
	if state == "online" {
		msg.Since = since.UTC().Format(time.RFC3339)
		msg.Version = Version
	}
	b, _ := json.Marshal(msg) // cannot fail: plain strings
	return b
}

// gateActions is the subset of the GPIO controllers (real or mock) used to act on commands.
type gateActions interface {
	PressFullOpen() error
	PressPedestrian() error
	PressInnerRight() error
	PressInnerLeft() error
}

// publisher is satisfied by *autopaho.ConnectionManager and *paho.Client.
type publisher interface {
	Publish(context.Context, *paho.Publish) (*paho.PublishResponse, error)
}

// connection is what a (re)connect needs; satisfied by *autopaho.ConnectionManager.
type connection interface {
	publisher
	Subscribe(context.Context, *paho.Subscribe) (*paho.Suback, error)
	// Despite the name this is the only autopaho v0.22 API that drops the current network
	// connection while keeping the manager running: it closes the socket, autopaho sees a
	// connection error and reconnects after its backoff (the broker publishes the Will).
	TerminateConnectionForTest()
}

// managedClient is what the heartbeat loop and Close need; satisfied by
// *autopaho.ConnectionManager.
type managedClient interface {
	publisher
	Disconnect(context.Context) error
}

// Broker is one MQTT broker to connect to. Name labels its log lines.
type Broker struct {
	Name     string
	URL      string
	Username string
	Password string
}

type MQTTHandler struct {
	client     managedClient
	label      string // "[name] " prefix for this broker's log lines; "" in tests
	username   string
	password   string
	controller gateActions
	topics     Topics
	stopHB     chan struct{}
	hbDone     sync.WaitGroup // the heartbeat goroutine, waited for in Close
	closeOnce  sync.Once
	recent     *recentIDs

	// ready is true once the current connection's control subscription has been
	// acknowledged; online presence and heartbeats are only published while it is set,
	// so the apps never see "online" from a Pi that cannot hear commands.
	ready atomic.Bool
	// onlineSince (unix nanoseconds) is when the current connection became ready.
	onlineSince atomic.Int64
}

func newMQTTHandler(prefix string, controller gateActions) *MQTTHandler {
	return &MQTTHandler{
		controller: controller,
		topics:     topicsFor(prefix),
		stopHB:     make(chan struct{}),
		recent:     newRecentIDs(dedupeMax, dedupeTTL),
	}
}

// NewHandler starts connecting to one broker and returns without waiting for the
// connection: autopaho keeps retrying in the background, and online presence is only
// published once connected and subscribed. Not waiting matters with two brokers, where
// one being down (e.g. a retired one) must not stop the other from serving commands.
func NewHandler(b Broker, clientID, prefix string, controller gateActions) (*MQTTHandler, error) {
	u, err := url.Parse(b.URL)
	if err != nil {
		return nil, fmt.Errorf("invalid broker URL: %w", err)
	}

	h := newMQTTHandler(prefix, controller)
	if b.Name != "" {
		h.label = "[" + b.Name + "] "
	}
	h.username, h.password = b.Username, b.Password
	cliCfg := newClientConfig(u, clientID, h)

	ctx := context.Background()
	client, err := autopaho.NewConnection(ctx, cliCfg)
	if err != nil {
		return nil, fmt.Errorf("failed to create MQTT connection: %w", err)
	}

	// Callbacks never read h.client (they get the connection or client as an argument),
	// so assigning it after NewConnection has started is race-free.
	h.client = client

	h.hbDone.Add(1)
	go func() {
		defer h.hbDone.Done()
		h.startHeartbeat(heartbeatInterval)
	}()

	return h, nil
}

// newClientConfig builds the autopaho configuration, including the retained offline Will.
func newClientConfig(u *url.URL, clientID string, h *MQTTHandler) autopaho.ClientConfig {
	return autopaho.ClientConfig{
		ServerUrls: []*url.URL{u},
		KeepAlive:  20,
		// Never resume a broker session. With a session, the broker queues QoS1 commands
		// while the Pi is offline and replays them on reconnect, pressing the gate minutes
		// late; it also redelivers an unacknowledged command after a mid-press drop. A
		// command that cannot be acted on now must be lost, not delayed.
		//   - Session Expiry 0: the session ends when the network connection closes.
		//   - Clean Start: autopaho only sets it on the first connection
		//     (CleanStartOnInitialConnection && firstConnection), so ConnectPacketBuilder
		//     forces it on every reconnect too.
		// Subscriptions are re-made in OnConnectionUp on every connection.
		CleanStartOnInitialConnection: true,
		SessionExpiryInterval:         0,
		ConnectPacketBuilder:          cleanStartAlways,
		TlsCfg: &tls.Config{
			MinVersion: tls.VersionTLS12,
		},
		ConnectUsername: h.username,
		ConnectPassword: []byte(h.password),
		// Published by the broker, retained, if the connection is lost without a clean
		// DISCONNECT. Zero delay: report offline as soon as the broker notices (~1.5x
		// KeepAlive). A reconnect publishes "online" again, overwriting it.
		WillMessage: &paho.WillMessage{
			Topic:   h.topics.Presence,
			QoS:     QosLevel,
			Retain:  true,
			Payload: presencePayload("offline", time.Time{}),
		},
		WillProperties: &paho.WillProperties{WillDelayInterval: new(uint32)},
		OnConnectionUp: func(cm *autopaho.ConnectionManager, _ *paho.Connack) {
			h.onConnectionUp(cm)
		},
		OnConnectError: func(err error) {
			log.Printf("%sConnection error: %v", h.label, err)
		},
		ClientConfig: paho.ClientConfig{
			ClientID: clientID,
			OnPublishReceived: []func(paho.PublishReceived) (bool, error){
				func(pr paho.PublishReceived) (bool, error) {
					if pr.Client == nil { // never expected; avoids a nil-pointer publisher
						log.Printf("%sDropping message on %s: no client to reply on", h.label, pr.Packet.Topic)
						return true, nil
					}
					// Reply on the client that received the message, not h.client.
					h.handlePublish(pr.Packet, pr.Client)
					return true, nil
				}},
			OnClientError: func(err error) {
				h.ready.Store(false)
				log.Printf("%sConnection lost: %v", h.label, err)
			},
			OnServerDisconnect: func(d *paho.Disconnect) {
				h.ready.Store(false)
				log.Printf("%sServer disconnected us (reason %d)", h.label, d.ReasonCode)
			},
		},
	}
}

// cleanStartAlways is the ConnectPacketBuilder: Clean Start on every connection and no
// session expiry, so no broker session is ever resumed (see newClientConfig).
func cleanStartAlways(cp *paho.Connect, _ *url.URL) (*paho.Connect, error) {
	cp.CleanStart = true
	if cp.Properties != nil {
		cp.Properties.SessionExpiryInterval = nil // absent means 0
	}
	return cp, nil
}

// onConnectionUp runs on every (re)connect. The session is always new, so subscribe;
// announce online only once the broker has acknowledged the subscription. If it fails,
// drop the connection so autopaho reconnects and tries again, rather than staying
// connected but deaf (and looking online).
func (h *MQTTHandler) onConnectionUp(c connection) {
	h.ready.Store(false)
	log.Printf("%sConnected to MQTT broker", h.label)

	ctx, cancel := context.WithTimeout(context.Background(), subscribeTimeout)
	sa, err := c.Subscribe(ctx, &paho.Subscribe{
		Subscriptions: []paho.SubscribeOptions{
			{Topic: h.topics.Control, QoS: QosLevel},
		},
	})
	cancel()
	if err == nil {
		err = subackError(sa)
	}
	if err != nil {
		log.Printf("%sFailed to subscribe to %s: %v; dropping the connection to retry", h.label, h.topics.Control, err)
		c.TerminateConnectionForTest()
		return
	}
	log.Printf("%sSubscribed to %s", h.label, h.topics.Control)

	since := time.Now()
	h.onlineSince.Store(since.UnixNano())
	h.ready.Store(true)
	if err := publishPresence(c, h.topics, "online", since); err == nil {
		log.Printf("%sPresence: online", h.label)
	}
	publishHeartbeat(c, h.topics) // don't make apps wait up to a minute for the first beat
}

// subackError checks the reason codes itself rather than relying on paho (which does
// return an error for codes >= 0x80) so an empty or partial SUBACK is also a failure.
func subackError(sa *paho.Suback) error {
	if sa == nil || len(sa.Reasons) == 0 {
		return fmt.Errorf("no SUBACK reason codes")
	}
	for _, code := range sa.Reasons {
		if code >= 0x80 {
			return fmt.Errorf("SUBACK reason code 0x%02x", code)
		}
	}
	return nil
}

// handlePublish filters out redeliveries before acting on a command. Sessions are never
// resumed, so these should not occur; they are a second line of defence against a
// physical gate press happening twice.
func (h *MQTTHandler) handlePublish(pkt *paho.Publish, pub publisher) {
	if pkt.Duplicate() {
		log.Printf("%sIgnoring redelivered (DUP) message on %s: %s", h.label, pkt.Topic, pkt.Payload)
		return
	}
	// Commands without correlation data (CLI, old clients) cannot be deduplicated and
	// are processed as before.
	if pkt.Properties != nil && len(pkt.Properties.CorrelationData) > 0 {
		key := pkt.Properties.ResponseTopic + "\x00" + string(pkt.Properties.CorrelationData)
		if h.recent.seen(key, time.Now()) {
			log.Printf("%sIgnoring repeated command (correlation %q) on %s: %s", h.label, pkt.Properties.CorrelationData, pkt.Topic, pkt.Payload)
			return
		}
	}
	if h.label != "" {
		log.Printf("%scommand received", h.label)
	}
	handleCommand(pkt, h.controller, pub)
}

// recentIDs remembers up to max keys for ttl, oldest first.
type recentIDs struct {
	mu    sync.Mutex
	max   int
	ttl   time.Duration
	order []recentID
}

type recentID struct {
	key string
	at  time.Time
}

func newRecentIDs(max int, ttl time.Duration) *recentIDs {
	return &recentIDs{max: max, ttl: ttl}
}

// seen reports whether key was recorded within ttl, and records it if not.
func (r *recentIDs) seen(key string, now time.Time) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	i := 0
	for i < len(r.order) && now.Sub(r.order[i].at) > r.ttl {
		i++
	}
	if i > 0 {
		r.order = append([]recentID(nil), r.order[i:]...)
	}
	for _, e := range r.order {
		if e.key == key {
			return true
		}
	}
	r.order = append(r.order, recentID{key, now})
	if len(r.order) > r.max {
		r.order = append([]recentID(nil), r.order[len(r.order)-r.max:]...)
	}
	return false
}

// handleCommand parses a gate/control message, runs the GPIO action and, when the sender
// supplied a response topic, publishes the acknowledgment with the same correlation data.
func handleCommand(pkt *paho.Publish, actions gateActions, pub publisher) {
	log.Printf("Received message on topic %s: %s", pkt.Topic, pkt.Payload)

	// Parse the incoming message
	var cmd GateCommand
	if err := json.Unmarshal(pkt.Payload, &cmd); err != nil {
		log.Printf("Error unmarshaling command: %v", err)
		return
	}

	// Execute command
	var err error
	switch cmd.Action {
	case "full":
		err = actions.PressFullOpen()
	case "pedestrian":
		err = actions.PressPedestrian()
	case "right":
		err = actions.PressInnerRight()
	case "left":
		err = actions.PressInnerLeft()
	default:
		log.Printf("Unknown action: %s", cmd.Action)
		return
	}
	if err != nil {
		log.Printf("GPIO action error for %s: %v", cmd.Action, err)
	}

	// Extract response topic and correlation data
	var responseTopic string
	var correlationData []byte
	if pkt.Properties != nil { // always set by paho; nil only in hand-built packets
		responseTopic = pkt.Properties.ResponseTopic
		correlationData = pkt.Properties.CorrelationData
	}

	if responseTopic != "" {
		// Prepare acknowledgment message
		ack := map[string]string{
			"status": "success",
			"action": cmd.Action,
		}
		if err != nil {
			ack["status"] = "failed"
			ack["error"] = err.Error()
		}
		ackPayload, err := json.Marshal(ack)
		if err != nil {
			log.Printf("Error marshaling acknowledgment: %v", err)
			return
		}

		// Publish acknowledgment
		if _, err := pub.Publish(context.Background(), &paho.Publish{
			QoS:     QosLevel,
			Topic:   responseTopic,
			Payload: ackPayload,
			Properties: &paho.PublishProperties{
				CorrelationData: correlationData,
			},
		}); err != nil {
			log.Printf("Error publishing acknowledgment: %v", err)
		}
	}
}

// startHeartbeat beats until Close.
func (h *MQTTHandler) startHeartbeat(interval time.Duration) {
	ticker := time.NewTicker(interval)
	defer ticker.Stop()

	for {
		select {
		case <-ticker.C:
			h.beat(h.client)
		case <-h.stopHB:
			return
		}
	}
}

// beat publishes the heartbeat and re-publishes the retained online presence. Presence
// is otherwise only published once per connection, so a stale retained "offline" (e.g. a
// Will the broker fired for a connection that has since been replaced) would stick until
// the next reconnect; refreshing it every beat heals that within a minute. Skipped while
// not subscribed, so a deaf Pi never claims to be online.
func (h *MQTTHandler) beat(p publisher) {
	if !h.ready.Load() {
		return
	}
	since := time.Unix(0, h.onlineSince.Load())
	_ = publishPresence(p, h.topics, "online", since) // errors logged inside
	publishHeartbeat(p, h.topics)
}

func publishHeartbeat(cm publisher, t Topics) {
	payload, _ := json.Marshal(HeartbeatMessage{
		Heartbeat: time.Now().UTC().Format(time.RFC3339),
	})
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if _, err := cm.Publish(ctx, &paho.Publish{
		QoS:     QosLevel,
		Topic:   t.Status,
		Payload: payload,
	}); err != nil {
		log.Printf("Error publishing heartbeat: %v", err)
	}
}

// publishPresence publishes the retained presence state; since is when it began (only
// sent for online). Errors are logged and returned.
func publishPresence(cm publisher, t Topics, state string, since time.Time) error {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if _, err := cm.Publish(ctx, &paho.Publish{
		QoS:     QosLevel,
		Topic:   t.Presence,
		Retain:  true,
		Payload: presencePayload(state, since),
	}); err != nil {
		log.Printf("Error publishing presence %q: %v", state, err)
		return err
	}
	return nil
}

// Close announces offline and disconnects. A clean DISCONNECT makes the broker discard
// the Will, so the offline state has to be published explicitly here. Safe to call twice.
func (h *MQTTHandler) Close() {
	h.closeOnce.Do(func() {
		close(h.stopHB)
		h.hbDone.Wait() // a beat in progress must not re-publish online after offline
		h.ready.Store(false)
		if err := publishPresence(h.client, h.topics, "offline", time.Time{}); err == nil {
			log.Printf("%sPresence: offline", h.label)
		}
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		if err := h.client.Disconnect(ctx); err != nil {
			log.Printf("%sDisconnect: %v", h.label, err)
		}
	})
}
