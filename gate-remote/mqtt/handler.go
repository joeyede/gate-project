package mqtt

import (
	"context"
	"crypto/tls"
	"encoding/json"
	"fmt"
	"log"
	"net/url"
	"os"
	"time"

	"github.com/eclipse/paho.golang/autopaho"
	"github.com/eclipse/paho.golang/paho"
)

const (
	QosLevel          = 1
	MQTTSessionExpiry = 60 // Session expiry in seconds
	// DefaultPrefix is the production topic prefix.
	DefaultPrefix = "gate"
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

// publisher is satisfied by *autopaho.ConnectionManager.
type publisher interface {
	Publish(context.Context, *paho.Publish) (*paho.PublishResponse, error)
}

type MQTTHandler struct {
	client     *autopaho.ConnectionManager
	controller gateActions
	topics     Topics
	stopHB     chan struct{}
}

var connectionLogged bool // Tracks if the connection message has already been logged

func NewHandler(broker, clientID, prefix string, controller gateActions) (*MQTTHandler, error) {
	u, err := url.Parse(broker)
	if err != nil {
		return nil, fmt.Errorf("invalid broker URL: %w", err)
	}

	h := &MQTTHandler{
		controller: controller,
		topics:     topicsFor(prefix),
		stopHB:     make(chan struct{}),
	}

	cliCfg := newClientConfig(u, clientID, h)

	ctx := context.Background()
	client, err := autopaho.NewConnection(ctx, cliCfg)
	if err != nil {
		return nil, fmt.Errorf("failed to create MQTT connection: %w", err)
	}

	h.client = client

	if err := client.AwaitConnection(ctx); err != nil {
		return nil, fmt.Errorf("failed to connect to MQTT broker: %w", err)
	}

	go h.startHeartbeat(ctx)

	return h, nil
}

// newClientConfig builds the autopaho configuration, including the retained offline Will.
func newClientConfig(u *url.URL, clientID string, h *MQTTHandler) autopaho.ClientConfig {
	return autopaho.ClientConfig{
		ServerUrls:            []*url.URL{u},
		KeepAlive:             20,
		SessionExpiryInterval: MQTTSessionExpiry,
		TlsCfg: &tls.Config{
			MinVersion: tls.VersionTLS12,
		},
		ConnectUsername: os.Getenv("MQTT_USERNAME"),
		ConnectPassword: []byte(os.Getenv("MQTT_PASSWORD")),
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
		OnConnectionUp: func(cm *autopaho.ConnectionManager, connAck *paho.Connack) {
			if !connectionLogged {
				log.Println("Connected to MQTT broker")
				connectionLogged = true
			}
			if _, err := cm.Subscribe(context.Background(), &paho.Subscribe{
				Subscriptions: []paho.SubscribeOptions{
					{Topic: h.topics.Control, QoS: QosLevel},
				},
			}); err != nil {
				log.Printf("Failed to subscribe: %v", err)
			}
			// Runs on every (re)connect. Uses cm rather than h.client, which is not yet
			// assigned during the first connection.
			publishPresence(cm, h.topics, "online")
			publishHeartbeat(cm, h.topics) // don't make apps wait up to a minute for the first beat
		},
		OnConnectError: func(err error) {
			log.Printf("Connection error: %v", err)
		},
		ClientConfig: paho.ClientConfig{
			ClientID: clientID,
			OnPublishReceived: []func(paho.PublishReceived) (bool, error){
				func(pr paho.PublishReceived) (bool, error) {
					handleCommand(pr.Packet, h.controller, h.client)
					return true, nil
				}},
		},
	}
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
	responseTopic := pkt.Properties.ResponseTopic
	correlationData := pkt.Properties.CorrelationData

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

func (h *MQTTHandler) startHeartbeat(ctx context.Context) {
	ticker := time.NewTicker(1 * time.Minute)
	defer ticker.Stop()

	for {
		select {
		case <-ticker.C:
			publishHeartbeat(h.client, h.topics)
		case <-h.stopHB:
			return
		}
	}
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

func publishPresence(cm publisher, t Topics, state string) {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if _, err := cm.Publish(ctx, &paho.Publish{
		QoS:     QosLevel,
		Topic:   t.Presence,
		Retain:  true,
		Payload: presencePayload(state, time.Now()),
	}); err != nil {
		log.Printf("Error publishing presence %q: %v", state, err)
		return
	}
	log.Printf("Presence: %s", state)
}

// Close announces offline and disconnects. A clean DISCONNECT makes the broker discard
// the Will, so the offline state has to be published explicitly here.
func (h *MQTTHandler) Close() {
	close(h.stopHB)
	publishPresence(h.client, h.topics, "offline")
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	h.client.Disconnect(ctx)
}
