package main

import (
	"context"
	"flag"
	"log"
	"os"
	"os/signal"
	"runtime"
	"syscall"

	"github.com/joeyede/gate-remote/gpio"
	"github.com/joeyede/gate-remote/mqtt"
)

func main() {
	prefix := flag.String("prefix", mqtt.DefaultPrefix, "MQTT topic prefix (use gate/test for the apps' DRY RUN mode)")
	mock := flag.Bool("mock-gpio", false, "log button presses instead of driving GPIO (emulator mode)")
	clientID := flag.String("client-id", "", `MQTT client ID (default "gate-remote" for prefix "gate", otherwise "gate-remote-test")`)
	flag.Parse()

	if *clientID == "" {
		*clientID = defaultClientID(*prefix)
	}
	// Validate before any hardware or network activity.
	if err := validateConfig(*prefix, *clientID, *mock); err != nil {
		log.Fatal(err)
	}

	brokerURL := os.Getenv("MQTT_BROKER_URL")
	if brokerURL == "" {
		log.Fatal("MQTT_BROKER_URL environment variable must be set")
	}

	var controller interface {
		PressFullOpen() error
		PressPedestrian() error
		PressInnerRight() error
		PressInnerLeft() error
		Cleanup() error
	}
	if *mock {
		controller = gpio.NewMockController()
	} else {
		if runtime.GOOS != "linux" {
			log.Fatalf("real GPIO is only supported on linux (running on %s); use -mock-gpio", runtime.GOOS)
		}
		c, err := gpio.NewController()
		if err != nil {
			log.Fatal("Failed to initialize GPIO:", err)
		}
		controller = c
	}
	defer controller.Cleanup()

	mode := "real GPIO"
	if *mock {
		mode = "MOCK GPIO"
	}
	log.Printf("Starting gate-remote %s: prefix=%q client-id=%q mode=%s", mqtt.Version, *prefix, *clientID, mode)

	handler, err := mqtt.NewHandler(brokerURL, *clientID, *prefix, controller)
	if err != nil {
		log.Fatal("Failed to initialize MQTT:", err)
	}
	defer handler.Close()

	log.Printf("Connected to MQTT broker at %s (version %s)", brokerURL, mqtt.Version)
	log.Printf("Listening for commands on topic: %s", mqtt.TopicsFor(*prefix).Control)

	// Run until systemd (SIGTERM) or Ctrl-C (SIGINT) stops us, then return so the
	// deferred Close() publishes "offline" before disconnecting. A bare select{} never
	// returned, so deferred cleanup never ran.
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()
	<-ctx.Done()
	log.Println("Shutting down")
}
