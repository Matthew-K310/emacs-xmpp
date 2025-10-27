// Copyright 2019 The Mellium Contributors.
// Use of this source code is governed by the BSD 2-clause
// license that can be found in the LICENSE file.

// from https://codeberg.org/mellium/xmpp/src/branch/main/examples/echobot/main.go

package internal

import (
	"context"
	"crypto/tls"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"log"
	"os"
	"time"

	"github.com/joho/godotenv"
	"mellium.im/sasl"
	"mellium.im/xmlstream"
	"mellium.im/xmpp"
	"mellium.im/xmpp/dial"
	"mellium.im/xmpp/jid"
	"mellium.im/xmpp/stanza"
	"mellium.im/xmpp/stream"
)

// MessageBody is a message stanza that contains a body. It is normally used for
// chat messages.
type MessageBody struct {
	stanza.Message
	Body string `xml:"body"`
}

func Receive(
	ctx context.Context,
	xmlIn, xmlOut io.Writer,
	logger *log.Logger,
) error {
	if err := godotenv.Load(); err != nil {
		logger.Fatal("Error loading .env file")
	}

	addr := os.Getenv("ADDR")
	if addr == "" {
		return fmt.Errorf("environment variable ADDR not set")
	}

	pass := os.Getenv("PASS")
	if pass == "" {
		return fmt.Errorf("environment variable PASS not set")
	}

	j, err := jid.Parse(addr)
	if err != nil {
		return fmt.Errorf("error parsing address %q: %w", addr, err)
	}
	d := dial.Dialer{}

	server := j.Domainpart()
retry_dial:
	conn, err := d.DialServer(ctx, "tcp", j, server)
	if err != nil {
		return fmt.Errorf("error dialing session: %w", err)
	}

	s, err := xmpp.NewSession(
		ctx,
		j.Domain(),
		j,
		conn,
		0,
		xmpp.NewNegotiator(func(*xmpp.Session, *xmpp.StreamConfig) xmpp.StreamConfig {
			return xmpp.StreamConfig{
				Lang: "en",
				Features: []xmpp.StreamFeature{
					xmpp.BindResource(),
					xmpp.StartTLS(&tls.Config{
						ServerName: j.Domain().String(),
						MinVersion: tls.VersionTLS12,
					}),
					xmpp.SASL("", pass, sasl.ScramSha1Plus, sasl.ScramSha1, sasl.Plain),
				},
				TeeIn:  xmlIn,
				TeeOut: xmlOut,
			}
		}),
	)
	if err != nil {
		if errors.Is(err, stream.SeeOtherHost) {
			server = err.(stream.Error).Content

			logger.Printf("see-other-host: %s", server)
			s.Close()
			conn.Close()
			goto retry_dial
		}
		return fmt.Errorf("error establishing a session: %w", err)
	}
	defer func() {
		logger.Println("Closing conn…")
		if connerr := s.Conn().Close(); connerr != nil {
			logger.Printf("Error closing connection: %q", connerr)
		}
	}()

	go func() {
		select {
		case <-ctx.Done():
			logger.Println("Closing session…")
			if closeerr := s.Close(); closeerr != nil {
				logger.Printf("Error closing session: %q", closeerr)
			}
		}
	}()

	// Send initial presence to let the server know we want to receive messages.
	err = s.Send(ctx, stanza.Presence{Type: stanza.AvailablePresence}.Wrap(nil))
	if err != nil {
		return fmt.Errorf("Error sending initial presence: %w", err)
	}

	return s.Serve(
		xmpp.HandlerFunc(func(t xmlstream.TokenReadEncoder, start *xml.StartElement) error {
			d := xml.NewTokenDecoder(xmlstream.MultiReader(xmlstream.Token(*start), t))
			if _, tokenerr := d.Token(); tokenerr != nil {
				return tokenerr
			}

			// Ignore anything that's not a message. In a real system we'd want to at
			// least respond to IQs.
			if start.Name.Local != "message" {
				return nil
			}

			msg := MessageBody{}
			err = d.DecodeElement(&msg, start)
			if err != nil && err != io.EOF {
				logger.Printf("Error decoding message: %q", err)
				return nil
			}

			// raw response for debugging reception
			// raw, _ := xml.Marshal(msg)
			// log.Printf("DEBUG raw stanza: %s", raw)

			// fmt.Printf("\n%s %s > %s\n",
			fmt.Printf("%s %s > %s\n",
				// time.Now().Format("15:04:05"),
				time.Now().Format("15:04"),
				msg.From.Bare().Domain(),
				msg.Body,
			)

			return nil
		}),
	)
}
