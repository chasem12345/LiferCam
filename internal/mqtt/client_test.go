package mqtt_test

import (
	"context"
	"crypto/tls"
	"net"
	"strings"
	"testing"
	"time"

	"lifercam/internal/mqtt"
	"lifercam/internal/mqtt/mqtttest"
)

var ctx = context.Background()

func dial(t *testing.T, o mqtt.Options) *mqtt.Client {
	t.Helper()
	c, err := mqtt.Dial(ctx, o)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(c.Close)
	return c
}

func eventually(t *testing.T, what string, ok func() bool) {
	t.Helper()
	for end := time.Now().Add(5 * time.Second); !ok(); time.Sleep(5 * time.Millisecond) {
		if time.Now().After(end) {
			t.Fatalf("never happened: %s", what)
		}
	}
}

func TestPublishingAndListeningThroughABroker(t *testing.T) {
	b := mqtttest.New(t)
	c := dial(t, mqtt.Options{Address: b.Addr(), ClientID: "box", User: "u", Password: "pw",
		Will: &mqtt.Message{Topic: "box/status", Payload: []byte("offline"), QoS: 1, Retain: true}})
	got := b.Connects()[0]
	if got.ClientID != "box" || got.User != "u" || got.Password != "pw" || got.WillTopic != "box/status" || got.KeepAlive != 30 {
		t.Errorf("signed in as %+v", got)
	}
	big := strings.Repeat("x", 600_000)
	for i, m := range []mqtt.Message{
		{Topic: "a", Payload: []byte("zero")},
		{Topic: "b", Payload: []byte("one"), QoS: 1, Retain: true},
		{Topic: "c", Payload: []byte(big), QoS: 1, Retain: true},
	} {
		if err := c.Publish(ctx, m); err != nil {
			t.Fatalf("publish %d: %v", i, err)
		}
	}
	eventually(t, "three messages", func() bool { return len(b.Log()) == 3 })
	if kept, _ := b.Retained("c"); kept != big {
		t.Errorf("the large message arrived as %d bytes", len(kept))
	}
	if l := b.Log(); l[0].QoS != 0 || l[0].Retain || l[1].QoS != 1 || !l[1].Retain {
		t.Errorf("%+v", l[:2])
	}
	if err := c.Subscribe(ctx, "homeassistant/status", 1); err != nil {
		t.Fatal(err)
	}
	b.Send("homeassistant/status", "online")
	select {
	case m := <-c.Messages():
		if m.Topic != "homeassistant/status" || string(m.Payload) != "online" {
			t.Errorf("got %+v", m)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("nothing came back")
	}
	c.Disconnect()
	eventually(t, "gone", func() bool { return c.Err() != nil })
	time.Sleep(50 * time.Millisecond)
	if _, ok := b.Retained("box/status"); ok {
		t.Error("the will was published after a goodbye")
	}
}

func TestADroppedConnectionPublishesTheWill(t *testing.T) {
	b := mqtttest.New(t)
	c := dial(t, mqtt.Options{Address: b.Addr(), ClientID: "box",
		Will: &mqtt.Message{Topic: "box/status", Payload: []byte("offline"), Retain: true}})
	c.Close()
	eventually(t, "the will", func() bool { p, _ := b.Retained("box/status"); return p == "offline" })
}

func TestARefusalIsSaidInPlainWords(t *testing.T) {
	b := mqtttest.New(t)
	for code, want := range map[byte]mqtt.Error{1: mqtt.ErrVersion, 2: mqtt.ErrClientID, 3: mqtt.ErrUnavailable,
		4: mqtt.ErrBadLogin, 5: mqtt.ErrNotAllowed, 9: mqtt.ErrProtocol} {
		b.Refuse(code)
		_, err := mqtt.Dial(ctx, mqtt.Options{Address: b.Addr(), ClientID: "x", User: "u", Password: "hunter2secret"})
		if err != want {
			t.Errorf("code %d: %v", code, err)
		}
	}
}

func TestNoErrorHoldsAnAddressOrAPassword(t *testing.T) {
	closed, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	free := closed.Addr().String()
	closed.Close()
	// Something that is not a broker.
	web, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer web.Close()
	go func() {
		for {
			c, err := web.Accept()
			if err != nil {
				return
			}
			c.Read(make([]byte, 100))
			c.Write([]byte("HTTP/1.1 400 Bad Request\r\n\r\n"))
			c.Close()
		}
	}()
	for name, o := range map[string]mqtt.Options{
		"refused":   {Address: free},
		"no name":   {Address: "no-such-computer.invalid:1883"},
		"not mqtt":  {Address: web.Addr().String()},
		"not tls":   {Address: web.Addr().String(), TLS: true},
		"a timeout": {Address: "192.0.2.1:1883", Timeout: 200 * time.Millisecond},
	} {
		o.ClientID, o.User, o.Password = "x", "bob", "hunter2secret"
		_, err := mqtt.Dial(ctx, o)
		if _, plain := err.(mqtt.Error); !plain {
			t.Errorf("%s: %T %v", name, err, err)
			continue
		}
		for _, secret := range []string{"hunter2secret", "127.0.0.1", "192.0.2.1", "no-such-computer", "bob"} {
			if strings.Contains(err.Error(), secret) {
				t.Errorf("%s: the error says %q", name, secret)
			}
		}
		t.Logf("%s: %v", name, err)
	}
}

func TestABrokerWithAnUnknownCertificateIsRefused(t *testing.T) {
	cert := selfSigned(t)
	ln, err := tls.Listen("tcp", "127.0.0.1:0", &tls.Config{Certificates: []tls.Certificate{cert}})
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			c.(*tls.Conn).Handshake()
			c.Close()
		}
	}()
	if _, err := mqtt.Dial(ctx, mqtt.Options{Address: ln.Addr().String(), TLS: true, ClientID: "x"}); err != mqtt.ErrCertificate {
		t.Errorf("%v", err)
	}
}

func TestABrokerThatStopsAnsweringIsGivenUp(t *testing.T) {
	b := mqtttest.New(t)
	c := dial(t, mqtt.Options{Address: b.Addr(), ClientID: "box", KeepAlive: 200 * time.Millisecond, Timeout: time.Second})
	time.Sleep(700 * time.Millisecond)
	if c.Err() != nil {
		t.Fatalf("pings did not hold it up: %v", c.Err())
	}
	b.Mute()
	select {
	case <-c.Done():
		if c.Err() != mqtt.ErrSilent {
			t.Errorf("%v", c.Err())
		}
	case <-time.After(5 * time.Second):
		t.Fatal("still waiting")
	}
}

func TestPublishingToAMuteBrokerEndsInTime(t *testing.T) {
	b := mqtttest.New(t)
	c := dial(t, mqtt.Options{Address: b.Addr(), ClientID: "box", Timeout: 300 * time.Millisecond})
	b.Mute()
	start := time.Now()
	if err := c.Publish(ctx, mqtt.Message{Topic: "a", QoS: 1}); err != mqtt.ErrSilent {
		t.Errorf("%v", err)
	}
	if time.Since(start) > 3*time.Second {
		t.Error("it waited too long")
	}
}

func TestTheKeeperConnectsAgain(t *testing.T) {
	b := mqtttest.New(t)
	b.Refuse(3)
	run, stop := context.WithCancel(ctx)
	sessions := make(chan struct{}, 8)
	failed := make(chan error, 8)
	done := make(chan struct{})
	go func() {
		defer close(done)
		mqtt.Keeper{Options: mqtt.Options{Address: b.Addr(), ClientID: "box"},
			Session: func(ctx context.Context, c *mqtt.Client) {
				sessions <- struct{}{}
				select {
				case <-ctx.Done():
				case <-c.Done():
				}
			},
			Failed:     func(err error) { failed <- err },
			BackoffMin: 10 * time.Millisecond, BackoffMax: 20 * time.Millisecond}.Run(run)
	}()
	if err := <-failed; err != mqtt.ErrUnavailable {
		t.Errorf("%v", err)
	}
	b.Refuse(0)
	<-sessions
	b.Drop()
	<-sessions
	stop()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("the keeper did not end")
	}
}
