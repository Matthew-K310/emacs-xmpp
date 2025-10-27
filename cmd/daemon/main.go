package main

import (
	"context"
	"flag"
	"io"
	"log"
	"os"
	"os/signal"

	"github.com/Matthew-K310/emacs-xmpp/internal"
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
	if addr == "" {
		logger.Fatalf("Address not specified: use -addr flag or set $%s", envAddr)
	}

	pass := *passFlag
	if pass == "" {
		pass = os.Getenv(envPass)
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

	// Call the send function
	// if err := send(ctx); err != nil {
	// 	logger.Fatal(err)
	// }

	// Call the receive function
	if err := internal.Receive(ctx, xmlIn, xmlOut, logger); err != nil {
		logger.Fatal(err)
	}

	// Handle Ctrl+C
	c := make(chan os.Signal, 1)
	signal.Notify(c, os.Interrupt)
	go func() {
		<-c
		cancel()
	}()
}
