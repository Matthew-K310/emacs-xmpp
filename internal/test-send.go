// package internal
package main

import (
	"bufio"
	"context"
	"crypto/tls"
	"encoding/xml"
	"flag"
	"fmt"
	"io"
	"log"
	"net"
	"os"
	"strings"

	"github.com/joho/godotenv"
	"mellium.im/sasl"
	"mellium.im/xmpp"
	"mellium.im/xmpp/dial"
	"mellium.im/xmpp/jid"
	"mellium.im/xmpp/muc"
	"mellium.im/xmpp/mux"
	"mellium.im/xmpp/stanza"
	"mellium.im/xmpp/uri"
	"mellium.im/xmpp/version"
)

// messageBody is a message stanza that contains a body.
type messageBody struct {
	stanza.Message
	Subject string `xml:"subject,omitempty"`
	Thread  string `xml:"thread,omitempty"`
	Body    string `xml:"body"`
}

func main() {
	logger := log.New(os.Stderr, "", log.LstdFlags)

	// --- Load environment ---
	if err := godotenv.Load(); err != nil {
		logger.Println("Warning: .env not found (continuing)")
	}

	addr := os.Getenv("ADDR")
	if addr == "" {
		logger.Fatal("ADDR must be set in environment")
	}
	pass := os.Getenv("PASS")
	if pass == "" {
		logger.Fatal("PASS must be set in environment")
	}

	// --- CLI flags ---
	var (
		help    bool
		rawXML  bool
		isURI   bool
		verbose bool
		verReq  bool
		logXML  bool
		subject string
	)

	flags := flag.NewFlagSet(os.Args[0], flag.ContinueOnError)
	flags.BoolVar(&help, "help", false, "Show this help message")
	flags.BoolVar(&help, "h", false, "")
	flags.BoolVar(&rawXML, "xml", false, "Treat input as raw XML to be sent on the stream")
	flags.BoolVar(&isURI, "uri", false, "Parse recipient as an XMPP URI instead of a JID")
	flags.BoolVar(&verbose, "v", false, "Show verbose logging")
	flags.BoolVar(&logXML, "vv", false, "Show verbose logging including XML")
	flags.BoolVar(
		&verReq,
		"ver",
		false,
		"Request remote software version instead of sending a message",
	)
	flags.StringVar(&subject, "subject", "", "Set the subject of the message")

	if err := flags.Parse(os.Args[1:]); err != nil {
		if err == flag.ErrHelp {
			PrintHelp(flags)
			return
		}
		logger.Fatalf("error parsing flags: %v", err)
	}

	if help {
		PrintHelp(flags)
		return
	}

	args := flags.Args()
	if len(args) < 1 {
		PrintHelp(flags)
		return
	}

	// --- Parse recipient or URI ---
	var parsedToAddr, parsedAuthAddr, parsedAddr jid.JID
	var thread, msgType, msgFrom string

	if isURI {
		parsedURI, err := uri.Parse(args[0])
		if err != nil {
			logger.Fatalf("error parsing %q as URI: %v", args[0], err)
		}
		parsedToAddr = parsedURI.ToAddr
		parsedAuthAddr = parsedURI.AuthAddr
		switch parsedURI.Action {
		case "", "message":
			query := parsedURI.URL.Query()
			subject = query.Get("subject")
			thread = query.Get("thread")
			msgType = query.Get("type")
			msgFrom = query.Get("from")
			if msgFrom != "" {
				parsedAddr, err = jid.Parse(msgFrom)
				if err != nil {
					logger.Fatalf("error parsing %q as JID: %v", msgFrom, err)
				}
			}
		default:
			logger.Fatalf("unsupported URI action %q", parsedURI.Action)
		}
	} else {
		var err error
		parsedToAddr, err = jid.Parse(args[0])
		if err != nil {
			logger.Fatalf("error parsing %q as JID: %v", args[0], err)
		}
		parsedAddr, err = jid.Parse(addr)
		if err != nil {
			logger.Fatalf("error parsing XMPP_ADDR: %v", err)
		}
		parsedAuthAddr = parsedAddr
	}

	// --- Connect to server ---
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	conn, err := dial.Client(ctx, "tcp", parsedAddr)
	if err != nil {
		logger.Fatalf("error dialing: %v", err)
	}
	defer conn.Close()

	negotiator := xmpp.NewNegotiator(func(*xmpp.Session, *xmpp.StreamConfig) xmpp.StreamConfig {
		return xmpp.StreamConfig{
			Features: []xmpp.StreamFeature{
				xmpp.BindResource(),
				xmpp.StartTLS(&tls.Config{
					ServerName: parsedAddr.Domain().String(),
					MinVersion: tls.VersionTLS12,
				}),
				xmpp.SASL(
					parsedAuthAddr.String(),
					pass,
					sasl.ScramSha256Plus,
					sasl.ScramSha1Plus,
					sasl.ScramSha256,
					sasl.ScramSha1,
					sasl.Plain,
				),
			},
		}
	})

	session, err := xmpp.NewSession(ctx, parsedAddr.Domain(), parsedAddr, conn, 0, negotiator)
	if err != nil {
		logger.Fatalf("error creating session: %v", err)
	}
	defer session.Close()

	// --- Handle responses ---
	mucClient := &muc.Client{}
	m := mux.New("jabber:client", muc.HandleClient(mucClient))
	go func() {
		if err := session.Serve(m); err != nil {
			logger.Printf("error handling session responses: %v", err)
		}
	}()

	// --- Version check ---
	if verReq {
		if parsedToAddr.Equal(jid.JID{}) {
			logger.Fatalf("version request requires a recipient JID")
		}
		verResp, err := version.Get(ctx, session, parsedToAddr)
		if err != nil {
			logger.Fatalf("error requesting version: %v", err)
		}
		fmt.Printf("Version response:\n\tName: %s\n\tVersion: %s\n\tOS: %s\n",
			verResp.Name, verResp.Version, verResp.OS)
		return
	}

	// --- Start socket listener ---
	socketPath := "/tmp/xmpp_send.sock"
	_ = os.Remove(socketPath)
	listener, err := net.Listen("unix", socketPath)
	if err != nil {
		logger.Fatalf("failed to listen on socket: %v", err)
	}
	defer listener.Close()
	logger.Printf("Listening for socket input on %s", socketPath)

	go func() {
		for {
			conn, err := listener.Accept()
			if err != nil {
				logger.Println("accept error:", err)
				continue
			}
			go handleSocketConn(ctx, conn, session, parsedAddr, parsedToAddr, logger)
		}
	}()

	// --- Interactive stdin loop ---
	reader := bufio.NewReader(os.Stdin)
	for {
		fmt.Print("> ")
		text, err := reader.ReadString('\n')
		if err != nil {
			if err == io.EOF {
				break
			}
			logger.Println("read error:", err)
			continue
		}
		msg := strings.TrimSpace(text)
		if msg == "" {
			continue
		}
		sendMessage(
			ctx,
			session,
			parsedAddr,
			parsedToAddr,
			msg,
			subject,
			thread,
			msgType,
			rawXML,
			logger,
		)
	}
}

// handleSocketConn handles incoming socket messages.
func handleSocketConn(
	ctx context.Context,
	conn net.Conn,
	session *xmpp.Session,
	from, to jid.JID,
	logger *log.Logger,
) {
	defer conn.Close()
	scanner := bufio.NewScanner(conn)
	for scanner.Scan() {
		msg := strings.TrimSpace(scanner.Text())
		if msg == "" {
			continue
		}
		logger.Printf("Socket received: %s", msg)
		sendMessage(ctx, session, from, to, msg, "", "", "", false, logger)
	}
	if err := scanner.Err(); err != nil {
		logger.Println("socket read error:", err)
	}
}

// sendMessage sends an XMPP message (handles XML or normal).
func sendMessage(ctx context.Context, session *xmpp.Session, from, to jid.JID,
	msg, subject, thread, msgType string, rawXML bool, logger *log.Logger,
) {
	if rawXML {
		err := session.Send(ctx, xml.NewDecoder(strings.NewReader(msg)))
		if err != nil {
			logger.Printf("error sending raw XML: %v", err)
		}
		return
	}

	typ := stanza.ChatMessage
	if msgType != "" {
		typ = stanza.MessageType(msgType)
	}

	err := session.Encode(ctx, messageBody{
		Message: stanza.Message{
			To:   to,
			From: from,
			Type: typ,
		},
		Body:    msg,
		Subject: subject,
		Thread:  thread,
	})
	if err != nil {
		logger.Printf("error sending message: %v", err)
	}
}

func PrintHelp(flags *flag.FlagSet) {
	fmt.Fprintf(flags.Output(), "Usage of %s:\n", os.Args[0])
	flags.PrintDefaults()
	fmt.Printf(`
The im command sends XMPP (Jabber) messages from the command line.
It can send instant messages to individuals and multi-user chats (MUCs),
similar to mail(1) for SMTP (email).

Messages can be sent by typing into stdin or by writing to the UNIX socket:
/tmp/xmpp_send.sock

Example:
    echo "hello" | socat - UNIX-CONNECT:/tmp/xmpp_send.sock

Environment variables:
    ADDR  XMPP account address (e.g. user@example.com)
    PASS  Password or app token
`)
}
