package main

import (
	"context"
	"flag"
	"log"
	"os"
	"os/signal"
	"runtime"
	"sync"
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

	brokers, err := brokersFromEnv(os.Getenv)
	if err != nil {
		log.Fatal(err)
	}

	var buttons gpio.Buttons
	if *mock {
		buttons = gpio.NewMockController()
	} else {
		if runtime.GOOS != "linux" {
			log.Fatalf("real GPIO is only supported on linux (running on %s); use -mock-gpio", runtime.GOOS)
		}
		c, err := gpio.NewController()
		if err != nil {
			log.Fatal("Failed to initialize GPIO:", err)
		}
		buttons = c
	}
	// One press at a time, even when commands arrive on two brokers at once.
	controller := gpio.Serialize(buttons)
	defer controller.Cleanup()

	mode := "real GPIO"
	if *mock {
		mode = "MOCK GPIO"
	}
	log.Printf("Starting gate-remote %s: prefix=%q client-id=%q mode=%s", mqtt.Version, *prefix, *clientID, mode)

	var handlers []*mqtt.MQTTHandler
	for _, b := range brokers {
		h, err := mqtt.NewHandler(b, *clientID, *prefix, controller)
		if err != nil {
			log.Fatalf("Failed to initialize MQTT for %s (%s): %v", b.Name, b.URL, err)
		}
		handlers = append(handlers, h)
		log.Printf("[%s] Connecting to MQTT broker at %s", b.Name, b.URL)
	}
	// Close all brokers in parallel on shutdown (each publishes offline, then disconnects),
	// so an unreachable one doesn't delay the others.
	defer func() {
		var wg sync.WaitGroup
		for _, h := range handlers {
			wg.Add(1)
			go func() { defer wg.Done(); h.Close() }()
		}
		wg.Wait()
	}()

	log.Printf("Listening for commands on topic: %s", mqtt.TopicsFor(*prefix).Control)

	// Run until systemd (SIGTERM) or Ctrl-C (SIGINT) stops us, then return so the
	// deferred Close() publishes "offline" before disconnecting. A bare select{} never
	// returned, so deferred cleanup never ran.
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()
	<-ctx.Done()
	log.Println("Shutting down")
}
