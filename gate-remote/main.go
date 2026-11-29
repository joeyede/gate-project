package main

import (
	"context"
	"log"
	"os"
	"os/signal"
	"syscall"

	"github.com/joeyede/gate-remote/gpio"
	"github.com/joeyede/gate-remote/mqtt"
)

func main() {
	// Check required secret is set

	// Get MQTT broker URL from env or use default HiveMQ public broker
	brokerURL := os.Getenv("MQTT_BROKER_URL")
	if brokerURL == "" {
		log.Fatal("GMQTT_BROKER_URL environment variable must be set")
	}

	controller, err := gpio.NewController()
	if err != nil {
		log.Fatal("Failed to initialize GPIO:", err)
	}
	defer controller.Cleanup()

	handler, err := mqtt.NewHandler(brokerURL, "gate-remote", controller)
	if err != nil {
		log.Fatal("Failed to initialize MQTT:", err)
	}
	defer handler.Close()

	log.Printf("Connected to MQTT broker at %s (version %s)", brokerURL, mqtt.Version)
	log.Printf("Listening for commands on topic: %s", mqtt.TopicGateControl)

	// Run until systemd (SIGTERM) or Ctrl-C (SIGINT) stops us, then return so the
	// deferred Close() publishes "offline" before disconnecting. A bare select{} never
	// returned, so deferred cleanup never ran.
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()
	<-ctx.Done()
	log.Println("Shutting down")
}
