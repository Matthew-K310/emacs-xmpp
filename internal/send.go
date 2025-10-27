// Copyright 2019 The Mellium Contributors.
// Use of this source code is governed by the BSD 2-clause
// license that can be found in the LICENSE file.

package internal

import (
	"bufio"
	"context"
	"crypto/tls"
	"encoding/xml"
	"flag"
	"fmt"
	"io"
	"log"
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

func Send() {
	logger := log.New(os.Stderr, "", log.LstdFlags)

	// --- Load environment ---
	if err := godotenv.Load(); err != nil {
		logger.Println("Warning: .env not found (continuing)")
	}

	addr := os.Getenv("ADDR")
	if addr == "" {
		logger.Fatal("XMPP_ADDR must be set in environment")
	}

	pass := os.Getenv("PASS")
	if pass == "" {
		logger.Fatal("XMPP_PASS must be set in environment")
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
	var rawMsg, thread, msgID, msgType, msgFrom string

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
			rawMsg = query.Get("body")
			subject = query.Get("subject")
			thread = query.Get("thread")
			msgID = query.Get("id")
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

	// --- Input message ---
	fmt.Print("input text: ")
	reader := bufio.NewReader(os.Stdin)
	line, err := reader.ReadString('\n')
	if err != nil && err != io.EOF {
		logger.Fatalf("error reading line: %v", err)
	}
	rawMsg = strings.TrimSpace(line)

	if rawMsg == "" {
		rawMsgBuf, err := io.ReadAll(os.Stdin)
		if err != nil {
			logger.Fatalf("error reading stdin: %v", err)
		}
		rawMsg = string(rawMsgBuf)
	}

	msg := strings.ToValidUTF8(rawMsg, "")
	fmt.Printf("read message: %q\n", msg)

	// --- Send message ---
	if rawXML {
		err = session.Send(ctx, xml.NewDecoder(strings.NewReader(msg)))
		if err != nil {
			logger.Fatalf("error sending raw XML: %v", err)
		}
	} else {
		typ := stanza.ChatMessage
		if msgType != "" {
			typ = stanza.MessageType(msgType)
		}
		err = session.Encode(ctx, messageBody{
			Message: stanza.Message{
				ID:   msgID,
				To:   parsedToAddr,
				From: parsedAddr,
				Type: typ,
			},
			Body:    msg,
			Subject: subject,
			Thread:  thread,
		})
		if err != nil {
			logger.Fatalf("error sending message: %v", err)
		}
	}

	// --- Interactive prompt loop ---
	reader = bufio.NewReader(os.Stdin)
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
		session.Encode(ctx, messageBody{
			Message: stanza.Message{
				To:   parsedToAddr,
				Type: stanza.ChatMessage,
			},
			Body: msg,
		})
	}
}

func PrintHelp(flags *flag.FlagSet) {
	fmt.Fprintf(flags.Output(), "Usage of %s:\n", os.Args[0])
	flags.PrintDefaults()
	fmt.Printf(`
The im command sends XMPP (Jabber) messages from the command line.
It can send instant messages to individuals and multi-user chats (MUCs),
similar to mail(1) for SMTP (email).

The message will be read from stdin, and all messages will be converted to valid
UTF-8. Invalid byte sequences will be removed.

Environment variables:
    XMPP_ADDR  XMPP account address (e.g. user@example.com)
    XMPP_PASS  Password or app token
`)
}
