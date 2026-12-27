package mqtt

import (
	"context"
	"fmt"
	"io"
	"net"
	"testing"
	"time"
)

func TestSubscribePublishAndUnsubscribeMQTTV5Packets(t *testing.T) {
	client, broker := net.Pipe()
	s := &Session{conn: client, v5: true}
	defer s.Close()
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()

	done := make(chan error, 1)
	go func() {
		for _, want := range []byte{8, 3, 10} {
			header, body, err := readFrame(broker)
			if err != nil {
				done <- err
				return
			}
			switch want {
			case 8:
				if header != 0x82 || len(body) != 7 || body[2] != 0 || body[5] != 'a' || body[6] != 5 {
					done <- fmt.Errorf("subscribe packet header=%x body=%v", header, body)
					return
				}
				_, err = broker.Write([]byte{0x90, 0x03, body[0], body[1], 0})
			case 3:
				if header != 0x33 || len(body) != 9 || string(body[2:5]) != "out" || body[5] == 0 && body[6] == 0 || body[7] != 0 || body[8] != 'x' {
					done <- fmt.Errorf("publish packet header=%x body=%v", header, body)
					return
				}
				_, err = broker.Write([]byte{0x40, 0x02, body[5], body[6]})
			case 10:
				if header != 0xA2 || len(body) < 6 || string(body[len(body)-1:]) != "a" {
					done <- fmt.Errorf("unsubscribe packet header=%x body=%v", header, body)
					return
				}
				_, err = broker.Write([]byte{0xB0, 0x02, body[0], body[1]})
			}
			if err != nil {
				done <- err
				return
			}
		}
		done <- nil
	}()

	if err := s.SubscribeWithOptions(ctx, "a", SubscribeOptions{QoS: QoSAtLeastOnce, NoLocal: true}); err != nil {
		t.Fatal(err)
	}
	if err := s.PublishQoS(ctx, "out", []byte("x"), QoSAtLeastOnce, true); err != nil {
		t.Logf("broker diagnostic: %v", <-done)
		t.Fatal(err)
	}
	if err := s.Unsubscribe(ctx, "a"); err != nil {
		t.Fatal(err)
	}
	if err := <-done; err != nil {
		t.Fatal(err)
	}
}

func TestReceiveMessageAcknowledgesQoS1AndParsesV5Properties(t *testing.T) {
	client, broker := net.Pipe()
	s := &Session{conn: client, v5: true}
	defer s.Close()
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()

	done := make(chan error, 1)
	go func() {
		// topic "in", packet identifier 7, empty v5 properties, payload "ok"
		_, err := broker.Write([]byte{0x33, 0x09, 0x00, 0x02, 'i', 'n', 0x00, 0x07, 0, 'o', 'k'})
		if err != nil {
			done <- err
			return
		}
		header, body, err := readFrame(broker)
		if err == nil && (header != 0x40 || len(body) != 2 || body[0] != 0 || body[1] != 7) {
			err = ErrProtocol
		}
		done <- err
	}()

	message, err := s.ReceiveMessage(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if message.Topic != "in" || string(message.Payload) != "ok" || message.QoS != QoSAtLeastOnce || !message.Retain || message.Dup {
		t.Fatalf("unexpected message %#v", message)
	}
	if err := <-done; err != nil {
		t.Fatal(err)
	}
}

func TestMQTTTopicValidation(t *testing.T) {
	if validTopicName("a/+") || validTopicName("a/#") || validTopicName(string([]byte{0xff})) {
		t.Fatal("wildcard and invalid UTF-8 topic names must be rejected")
	}
	for _, filter := range []string{"a/+", "a/#", "+", "#"} {
		if !validTopicFilter(filter) {
			t.Fatalf("valid filter rejected: %q", filter)
		}
	}
	for _, filter := range []string{"a/#/b", "a+b", "a/+b", ""} {
		if validTopicFilter(filter) {
			t.Fatalf("invalid filter accepted: %q", filter)
		}
	}
	if _, _, err := readFrame(errorReader{}); err == nil {
		t.Fatal("short packet must fail")
	}
}

type errorReader struct{}

func (errorReader) Read([]byte) (int, error) { return 0, io.ErrUnexpectedEOF }
