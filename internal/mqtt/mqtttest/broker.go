// Package mqtttest is a small broker for tests: it takes connections, answers
// them as a broker would, keeps retained messages and records everything that
// was published.
package mqtttest

import (
	"bufio"
	"encoding/binary"
	"io"
	"net"
	"sync"
	"testing"
	"time"
)

// Msg is one publication as the broker got it.
type Msg struct {
	Topic   string
	Payload string
	QoS     byte
	Retain  bool
}

// Connect is what a client sent to sign in.
type Connect struct {
	ClientID, User, Password string
	WillTopic, WillPayload   string
	Flags                    byte
	KeepAlive                int
}

// Broker is the fake.
type Broker struct {
	ln net.Listener

	mu       sync.Mutex
	conns    map[net.Conn]*sync.Mutex
	subs     map[net.Conn]map[string]bool
	retained map[string]string
	log      []Msg
	connects []Connect
	// Code is the CONNACK return code; Mute stops every answer after it.
	code byte
	mute bool
}

// New starts a broker on a free port of this computer.
func New(t testing.TB) *Broker {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	b := &Broker{ln: ln, conns: map[net.Conn]*sync.Mutex{}, subs: map[net.Conn]map[string]bool{}, retained: map[string]string{}}
	go b.accept()
	t.Cleanup(func() { ln.Close(); b.Drop() })
	return b
}

// Addr is host:port; Port the port.
func (b *Broker) Addr() string { return b.ln.Addr().String() }
func (b *Broker) Port() int    { return b.ln.Addr().(*net.TCPAddr).Port }

// Refuse makes later connections get this CONNACK code.
func (b *Broker) Refuse(code byte) { b.mu.Lock(); defer b.mu.Unlock(); b.code = code }

// Mute stops the broker answering anything.
func (b *Broker) Mute() { b.mu.Lock(); defer b.mu.Unlock(); b.mute = true }

// Drop cuts every connection, as a broker that goes away does.
func (b *Broker) Drop() {
	b.mu.Lock()
	defer b.mu.Unlock()
	for c := range b.conns {
		c.Close()
	}
}

// Log is everything published so far.
func (b *Broker) Log() []Msg {
	b.mu.Lock()
	defer b.mu.Unlock()
	return append([]Msg(nil), b.log...)
}

// Connects are the sign-ins so far.
func (b *Broker) Connects() []Connect {
	b.mu.Lock()
	defer b.mu.Unlock()
	return append([]Connect(nil), b.connects...)
}

// Retained is what is kept on a topic.
func (b *Broker) Retained(topic string) (string, bool) {
	b.mu.Lock()
	defer b.mu.Unlock()
	p, ok := b.retained[topic]
	return p, ok
}

// Send publishes to whoever subscribed to exactly this topic.
func (b *Broker) Send(topic, payload string) {
	p := []byte{0, 0}
	binary.BigEndian.PutUint16(p, uint16(len(topic)))
	p = append(append(p, topic...), payload...)
	b.mu.Lock()
	defer b.mu.Unlock()
	for c, topics := range b.subs {
		if topics[topic] {
			write(c, b.conns[c], 0x30, p)
		}
	}
}

func write(c net.Conn, mu *sync.Mutex, first byte, body []byte) {
	out := []byte{first}
	n := len(body)
	for {
		d := byte(n % 128)
		n /= 128
		if n > 0 {
			d |= 0x80
		}
		out = append(out, d)
		if n == 0 {
			break
		}
	}
	mu.Lock()
	defer mu.Unlock()
	c.SetWriteDeadline(time.Now().Add(5 * time.Second))
	c.Write(append(out, body...))
}

func read(r *bufio.Reader) (byte, []byte, error) {
	first, err := r.ReadByte()
	if err != nil {
		return 0, nil, err
	}
	n, scale := 0, 1
	for {
		d, err := r.ReadByte()
		if err != nil {
			return 0, nil, err
		}
		n += int(d&0x7f) * scale
		scale *= 128
		if d&0x80 == 0 {
			break
		}
	}
	body := make([]byte, n)
	_, err = io.ReadFull(r, body)
	return first, body, err
}

func str(b []byte) (string, []byte) {
	n := int(binary.BigEndian.Uint16(b))
	return string(b[2 : 2+n]), b[2+n:]
}

func (b *Broker) accept() {
	for {
		c, err := b.ln.Accept()
		if err != nil {
			return
		}
		go b.serve(c)
	}
}

func (b *Broker) serve(c net.Conn) {
	wmu := &sync.Mutex{}
	var will *Msg
	defer func() {
		c.Close()
		b.mu.Lock()
		defer b.mu.Unlock()
		delete(b.conns, c)
		delete(b.subs, c)
		if will != nil {
			b.keep(*will)
		}
	}()
	r := bufio.NewReader(c)
	first, body, err := read(r)
	if err != nil || first != 0x10 {
		return
	}
	_, rest := str(body) // "MQTT"
	con := Connect{Flags: rest[1], KeepAlive: int(binary.BigEndian.Uint16(rest[2:]))}
	con.ClientID, rest = str(rest[4:])
	if con.Flags&0x04 != 0 {
		con.WillTopic, rest = str(rest)
		con.WillPayload, rest = str(rest)
	}
	if con.Flags&0x80 != 0 {
		con.User, rest = str(rest)
	}
	if con.Flags&0x40 != 0 {
		con.Password, _ = str(rest)
	}
	b.mu.Lock()
	b.connects = append(b.connects, con)
	code := b.code
	b.conns[c] = wmu
	b.mu.Unlock()
	write(c, wmu, 0x20, []byte{0, code})
	if code != 0 {
		return
	}
	if con.WillTopic != "" {
		will = &Msg{Topic: con.WillTopic, Payload: con.WillPayload, QoS: con.Flags >> 3 & 3, Retain: con.Flags&0x20 != 0}
	}
	for {
		first, body, err := read(r)
		if err != nil {
			return
		}
		b.mu.Lock()
		mute := b.mute
		b.mu.Unlock()
		if mute {
			continue
		}
		switch first >> 4 {
		case 3:
			topic, rest := str(body)
			m := Msg{Topic: topic, QoS: first >> 1 & 3, Retain: first&1 != 0}
			var id []byte
			if m.QoS > 0 {
				id, rest = rest[:2], rest[2:]
			}
			m.Payload = string(rest)
			b.mu.Lock()
			b.keep(m)
			b.mu.Unlock()
			if id != nil {
				write(c, wmu, 0x40, id)
			}
		case 8:
			filter, _ := str(body[2:])
			b.mu.Lock()
			if b.subs[c] == nil {
				b.subs[c] = map[string]bool{}
			}
			b.subs[c][filter] = true
			b.mu.Unlock()
			write(c, wmu, 0x90, []byte{body[0], body[1], 1})
		case 12:
			write(c, wmu, 0xd0, nil)
		case 14:
			will = nil
			return
		}
	}
}

// keep records a publication; the caller holds mu.
func (b *Broker) keep(m Msg) {
	b.log = append(b.log, m)
	if !m.Retain {
		return
	}
	if m.Payload == "" {
		delete(b.retained, m.Topic)
		return
	}
	b.retained[m.Topic] = m.Payload
}
