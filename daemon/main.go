package main

import (
	"context"
	"flag"
	"io"
	"log"
	"os"
	"os/signal"

	"github.com/joho/godotenv"
)

const (
	envAddr = "ADDR"
	envPass = "PASS"
)

type logWriter struct {
	logger *log.Logger
}

func (w logWriter) Write(p []byte) (int, error) {
	w.logger.Printf("%s", p)
	return len(p), nil
}

func main() {
	// Setup logging
	logger := log.New(os.Stderr, "", log.LstdFlags)
	debug := log.New(io.Discard, "DEBUG ", log.LstdFlags)

	// Load .env (optional)
	if err := godotenv.Load(); err != nil {
		logger.Println("No .env file found, continuing")
	}

	// Define flags for address and password
	addrFlag := flag.String("addr", "", "XMPP address (JID)")
	passFlag := flag.String("pass", "", "XMPP password")
	verbose := flag.Bool("v", false, "Enable verbose logging")
	logXML := flag.Bool("vv", false, "Enable verbose logging + XML")
	flag.Parse()

	// Fallback to environment if flags not set
	addr := *addrFlag
	if addr == "" {
		addr = os.Getenv(envAddr)
	}

	pass := *passFlag
	if pass == "" {
		pass = os.Getenv(envPass)
	}

	// Check required credentials
	if addr == "" {
		logger.Fatalf("Address not specified: use -addr flag or set $%s", envAddr)
	}
	if pass == "" {
		logger.Fatalf("Password not specified: use -pass flag or set $%s", envPass)
	}

	// Setup debug logging
	if *verbose || *logXML {
		debug.SetOutput(os.Stderr)
	}

	var xmlIn, xmlOut io.Writer
	if *logXML {
		xmlIn = logWriter{log.New(os.Stdout, "IN ", log.LstdFlags)}
		xmlOut = logWriter{log.New(os.Stdout, "OUT ", log.LstdFlags)}
	}

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	// Handle Ctrl+C
	c := make(chan os.Signal, 1)
	signal.Notify(c, os.Interrupt)
	go func() {
		<-c
		cancel()
	}()

	// Call your receive function with resolved credentials
	if err := receive(ctx, xmlIn, xmlOut, logger, debug); err != nil {
		logger.Fatal(err)
	}
}
