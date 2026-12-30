package mqtt

import (
	"bufio"
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/binary"
	"errors"
	"io"
	"net"
	"sync"
	"syscall"
	"time"
)

// Error is one of this package's plain sentences.
type Error string

func (e Error) Error() string { return string(e) }

// What can go wrong. The first five after ErrNoAnswer are the broker's CONNACK
// return codes 1 to 5 (3.2.2.3).
const (
	ErrNoAnswer      = Error("nothing answers at that address")
	ErrVersion       = Error("the broker does not speak MQTT 3.1.1")
	ErrClientID      = Error("the broker refused this box's name")
	ErrUnavailable   = Error("the broker says it is not available")
	ErrBadLogin      = Error("the broker refused the user name or password")
	ErrNotAllowed    = Error("the broker refused the sign-in: check the user name and password")
	ErrNoName        = Error("there is no computer of that name")
	ErrRefused       = Error("nothing is listening at that address and port")
	ErrCertificate   = Error("the broker's certificate is not trusted, or is for another name")
	ErrNoTLS         = Error("the broker does not answer with TLS on that port")
	ErrNotMQTT       = Error("what answers at that address is not an MQTT broker")
	ErrProtocol      = Error("the broker sent something LiferCam does not understand")
	ErrLost          = Error("the connection to the broker was lost")
	ErrSilent        = Error("the broker stopped answering")
	ErrSubscribe     = Error("the broker does not let this user listen to Home Assistant's messages")
	ErrTooLarge      = Error("a message is too large to send")
	ErrPasswordAlone = Error("a password needs a user name")
	ErrClosed        = Error("the connection is closed")
)

// Message is one publication.
type Message struct {
	Topic   string
	Payload []byte
	QoS     byte // 0 or 1
	Retain  bool
}

// Options say how to connect.
type Options struct {
	Address  string // host:port
	TLS      bool   // with the system's roots
	ClientID string
	User     string
	Password string
	// Will is published by the broker if this client goes without saying so.
	Will *Message
	// KeepAlive is the longest the broker waits for a packet (default 30 s).
	KeepAlive time.Duration
	// Timeout bounds connecting, each write and the wait for an answer
	// (default 10 s).
	Timeout time.Duration

	roots *x509.CertPool // tests
}

// maxIncoming is the largest packet taken from the broker: LiferCam listens to
// one short message.
const maxIncoming = 1 << 20

// Client is one connection. It is safe to use from several goroutines.
type Client struct {
	conn    net.Conn
	timeout time.Duration

	wmu sync.Mutex // one packet is written at a time

	mu     sync.Mutex
	nextID uint16
	acks   map[uint16]chan byte
	err    error

	msgs      chan Message
	done      chan struct{}
	closeOnce sync.Once
}

// Dial connects and waits for the broker to accept (CONNACK).
func Dial(ctx context.Context, o Options) (*Client, error) {
	if o.KeepAlive <= 0 {
		o.KeepAlive = 30 * time.Second
	}
	if o.Timeout <= 0 {
		o.Timeout = 10 * time.Second
	}
	hello, err := connectPacket(o)
	if err != nil {
		return nil, err
	}
	ctx, cancel := context.WithTimeout(ctx, o.Timeout)
	defer cancel()
	var d net.Dialer
	conn, err := d.DialContext(ctx, "tcp", o.Address)
	if err != nil {
		return nil, dialError(err)
	}
	// From here the whole exchange is bounded by the deadline, and cancelling
	// ends it at once.
	stop := context.AfterFunc(ctx, func() { conn.SetDeadline(time.Unix(1, 0)) })
	defer stop()
	if o.TLS {
		host, _, err := net.SplitHostPort(o.Address)
		if err != nil {
			conn.Close()
			return nil, ErrNoAnswer
		}
		t := tls.Client(conn, &tls.Config{ServerName: host, RootCAs: o.roots, MinVersion: tls.VersionTLS12})
		if err := t.HandshakeContext(ctx); err != nil {
			conn.Close()
			var cert *tls.CertificateVerificationError
			if errors.As(err, &cert) {
				return nil, ErrCertificate
			}
			return nil, ErrNoTLS
		}
		conn = t
	}
	deadline, _ := ctx.Deadline()
	conn.SetDeadline(deadline)
	if _, err := conn.Write(hello); err != nil {
		conn.Close()
		return nil, ErrLost
	}
	r := bufio.NewReader(conn)
	first, body, err := readPacket(r, maxIncoming)
	if err != nil {
		conn.Close()
		var ne net.Error
		if errors.As(err, &ne) && ne.Timeout() {
			return nil, ErrSilent
		}
		return nil, ErrNotMQTT
	}
	if first != typeConnack<<4 || len(body) != 2 {
		conn.Close()
		return nil, ErrNotMQTT
	}
	if code := body[1]; code != 0 {
		conn.Close()
		if int(code) <= 5 {
			return nil, [...]Error{ErrVersion, ErrClientID, ErrUnavailable, ErrBadLogin, ErrNotAllowed}[code-1]
		}
		return nil, ErrProtocol
	}
	if !stop() { // cancelled while connecting
		conn.Close()
		return nil, ErrNoAnswer
	}
	conn.SetDeadline(time.Time{})
	c := &Client{conn: conn, timeout: o.Timeout, acks: map[uint16]chan byte{},
		msgs: make(chan Message, 64), done: make(chan struct{})}
	go c.read(r, o.KeepAlive)
	go c.ping(o.KeepAlive)
	return c, nil
}

func dialError(err error) Error {
	var dns *net.DNSError
	switch {
	case errors.As(err, &dns):
		return ErrNoName
	case errors.Is(err, syscall.ECONNREFUSED):
		return ErrRefused
	}
	return ErrNoAnswer
}

// read takes what the broker sends until the connection ends. It never waits
// on the caller, so an answer awaited by Publish is always read.
func (c *Client) read(r *bufio.Reader, keepAlive time.Duration) {
	for {
		// A PINGREQ goes out every half keep-alive, so a healthy broker is
		// never silent this long.
		c.conn.SetReadDeadline(time.Now().Add(keepAlive + keepAlive/2))
		first, body, err := readPacket(r, maxIncoming)
		if err != nil {
			var ne net.Error
			switch {
			case errors.As(err, &ne) && ne.Timeout():
				c.fail(ErrSilent)
			case errors.Is(err, ErrProtocol):
				c.fail(ErrProtocol)
			case errors.Is(err, io.EOF):
				c.fail(ErrLost)
			default:
				c.fail(ErrLost)
			}
			return
		}
		switch first >> 4 {
		case typePublish:
			m, id, err := parsePublish(first, body)
			if err != nil {
				c.fail(ErrProtocol)
				return
			}
			if m.QoS == 1 {
				c.write(packet(typePuback<<4, binary.BigEndian.AppendUint16(nil, id)))
			}
			select {
			case c.msgs <- m:
			default: // nobody is keeping up: the message is dropped
			}
		case typePuback:
			if len(body) != 2 {
				c.fail(ErrProtocol)
				return
			}
			c.answer(binary.BigEndian.Uint16(body), 0)
		case typeSuback:
			if len(body) != 3 {
				c.fail(ErrProtocol)
				return
			}
			c.answer(binary.BigEndian.Uint16(body), body[2])
		case typePingresp:
		default:
			c.fail(ErrProtocol)
			return
		}
	}
}

func (c *Client) ping(keepAlive time.Duration) {
	t := time.NewTicker(keepAlive / 2)
	defer t.Stop()
	for {
		select {
		case <-c.done:
			return
		case <-t.C:
			c.write([]byte{typePingreq << 4, 0})
		}
	}
}

func (c *Client) write(p []byte) error {
	c.wmu.Lock()
	defer c.wmu.Unlock()
	c.conn.SetWriteDeadline(time.Now().Add(c.timeout))
	if _, err := c.conn.Write(p); err != nil {
		c.fail(ErrLost)
		return c.Err()
	}
	return nil
}

// fail ends the connection, keeping the first reason.
func (c *Client) fail(why Error) {
	c.closeOnce.Do(func() {
		c.mu.Lock()
		c.err = why
		c.mu.Unlock()
		close(c.done)
		c.conn.Close()
	})
}

// await reserves a packet id and the channel its answer comes on.
func (c *Client) await() (uint16, chan byte) {
	c.mu.Lock()
	defer c.mu.Unlock()
	for {
		c.nextID++
		if _, used := c.acks[c.nextID]; c.nextID != 0 && !used { // [MQTT-2.3.1-1]
			ch := make(chan byte, 1)
			c.acks[c.nextID] = ch
			return c.nextID, ch
		}
	}
}

func (c *Client) answer(id uint16, code byte) {
	c.mu.Lock()
	ch := c.acks[id]
	delete(c.acks, id)
	c.mu.Unlock()
	if ch != nil {
		ch <- code
	}
}

func (c *Client) forget(id uint16) {
	c.mu.Lock()
	delete(c.acks, id)
	c.mu.Unlock()
}

// send writes a packet that the broker answers, and waits for the answer.
func (c *Client) send(ctx context.Context, p []byte, id uint16, ch chan byte) (byte, error) {
	defer c.forget(id)
	if err := c.write(p); err != nil {
		return 0, err
	}
	t := time.NewTimer(c.timeout)
	defer t.Stop()
	select {
	case code := <-ch:
		return code, nil
	case <-c.done:
		return 0, c.Err()
	case <-ctx.Done():
		return 0, ErrClosed
	case <-t.C:
		c.fail(ErrSilent)
		return 0, c.Err()
	}
}

// Publish sends a message. At QoS 1 it returns once the broker has it.
func (c *Client) Publish(ctx context.Context, m Message) error {
	select {
	case <-c.done:
		return c.Err()
	default:
	}
	if m.QoS == 0 {
		p, err := publishPacket(m, 0)
		if err != nil {
			return err
		}
		return c.write(p)
	}
	id, ch := c.await()
	p, err := publishPacket(m, id)
	if err != nil {
		c.forget(id)
		return err
	}
	_, err = c.send(ctx, p, id, ch)
	return err
}

// Subscribe asks for the messages of one topic filter, at QoS 0 or 1.
func (c *Client) Subscribe(ctx context.Context, filter string, qos byte) error {
	if qos > 1 || filter == "" || len(filter) > 65535 {
		return ErrTooLarge
	}
	id, ch := c.await()
	code, err := c.send(ctx, subscribePacket(filter, qos, id), id, ch)
	if err != nil {
		return err
	}
	if code == 0x80 {
		return ErrSubscribe
	}
	return nil
}

// Messages are the publications of the subscribed topics.
func (c *Client) Messages() <-chan Message { return c.msgs }

// Done is closed when the connection has ended.
func (c *Client) Done() <-chan struct{} { return c.done }

// Err says why the connection ended, nil while it is up.
func (c *Client) Err() error {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.err
}

// Disconnect says goodbye (3.14), which makes the broker forget the will, and
// closes.
func (c *Client) Disconnect() {
	select {
	case <-c.done:
		return
	default:
	}
	c.write([]byte{typeDisconnect << 4, 0})
	c.fail(ErrClosed)
}

// Close drops the connection without saying goodbye: the will is published.
func (c *Client) Close() { c.fail(ErrClosed) }
