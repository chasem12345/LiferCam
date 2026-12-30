package mqtt

import (
	"bufio"
	"bytes"
	"errors"
	"testing"
)

func TestRemainingLengthAtTheBoundaries(t *testing.T) {
	// The values of table 2.4 of the specification.
	for _, c := range []struct {
		n    int
		want []byte
	}{
		{0, []byte{0}}, {64, []byte{0x40}}, {127, []byte{0x7f}}, {128, []byte{0x80, 1}}, {321, []byte{0xc1, 2}},
		{16383, []byte{0xff, 0x7f}}, {16384, []byte{0x80, 0x80, 1}},
		{2097151, []byte{0xff, 0xff, 0x7f}}, {2097152, []byte{0x80, 0x80, 0x80, 1}},
		{maxRemaining, []byte{0xff, 0xff, 0xff, 0x7f}},
	} {
		got := appendLength(nil, c.n)
		if !bytes.Equal(got, c.want) {
			t.Errorf("%d is written % x, want % x", c.n, got, c.want)
		}
		n, err := readLength(bytes.NewReader(got))
		if err != nil || n != c.n {
			t.Errorf("% x is read %d, %v", got, n, err)
		}
	}
	if _, err := readLength(bytes.NewReader([]byte{0xff, 0xff, 0xff, 0xff, 1})); !errors.Is(err, ErrProtocol) {
		t.Errorf("five bytes of length were taken: %v", err)
	}
}

func TestConnectPacketIsLaidOutAsTheSpecificationSays(t *testing.T) {
	got, err := connectPacket(Options{ClientID: "cam", User: "u", Password: "pw", KeepAlive: 30e9,
		Will: &Message{Topic: "a/b", Payload: []byte("off"), QoS: 1, Retain: true}})
	if err != nil {
		t.Fatal(err)
	}
	want := []byte{0x10, 32,
		0, 4, 'M', 'Q', 'T', 'T', 4,
		0b11101110, // user, password, will retain, will QoS 1, will, clean session
		0, 30,
		0, 3, 'c', 'a', 'm',
		0, 3, 'a', '/', 'b',
		0, 3, 'o', 'f', 'f',
		0, 1, 'u',
		0, 2, 'p', 'w'}
	if !bytes.Equal(got, want) {
		t.Errorf("% x\nwant\n% x", got, want)
	}
	plain, _ := connectPacket(Options{ClientID: "c"})
	if plain[9] != 0x02 {
		t.Errorf("flags with nothing but an id: %08b", plain[9])
	}
	if _, err := connectPacket(Options{ClientID: "c", Password: "pw"}); err != ErrPasswordAlone {
		t.Errorf("a password with no user: %v", err)
	}
}

func TestPublishAndSubscribePackets(t *testing.T) {
	p, err := publishPacket(Message{Topic: "a/b", Payload: []byte("hi"), QoS: 1, Retain: true}, 10)
	if err != nil || !bytes.Equal(p, []byte{0x33, 9, 0, 3, 'a', '/', 'b', 0, 10, 'h', 'i'}) {
		t.Errorf("% x %v", p, err)
	}
	p, _ = publishPacket(Message{Topic: "a/b", Payload: []byte("hi")}, 0)
	if !bytes.Equal(p, []byte{0x30, 7, 0, 3, 'a', '/', 'b', 'h', 'i'}) {
		t.Errorf("% x", p)
	}
	if got := subscribePacket("a/b", 1, 10); !bytes.Equal(got, []byte{0x82, 8, 0, 10, 0, 3, 'a', '/', 'b', 1}) {
		t.Errorf("% x", got)
	}
}

func TestPublishPacketsRoundTripAtEveryLengthOfLength(t *testing.T) {
	for _, size := range []int{0, 1, 127, 128, 16383, 16384, 600_000, 2097151, 2097152} {
		// size is the remaining length asked for: topic (2+1) and id (2) take 5.
		m := Message{Topic: "t", Payload: bytes.Repeat([]byte{7}, max(0, size-5)), QoS: 1}
		p, err := publishPacket(m, 3)
		if err != nil {
			t.Fatal(err)
		}
		first, body, err := readPacket(bufio.NewReader(bytes.NewReader(p)), maxRemaining)
		if err != nil {
			t.Fatalf("%d: %v", size, err)
		}
		if size >= 5 && len(body) != size {
			t.Errorf("remaining length %d, want %d", len(body), size)
		}
		got, id, err := parsePublish(first, body)
		if err != nil || id != 3 || got.Topic != "t" || !bytes.Equal(got.Payload, m.Payload) {
			t.Errorf("%d: came back wrong: %v", size, err)
		}
	}
}

func TestDamagedPacketsAreRefused(t *testing.T) {
	for _, b := range [][]byte{{}, {0}, {0, 5, 'a'}} {
		if _, _, err := parsePublish(0x30, b); err == nil {
			t.Errorf("% x was taken", b)
		}
	}
	if _, _, err := parsePublish(0x32, []byte{0, 1, 'a', 0}); err == nil {
		t.Error("half a packet id was taken")
	}
	if _, _, err := parsePublish(0x34, []byte{0, 1, 'a', 0, 1}); err == nil {
		t.Error("QoS 2 was taken")
	}
	if _, _, err := readPacket(bufio.NewReader(bytes.NewReader([]byte{0x30, 0x80, 0x80, 0x80, 1})), maxIncoming); err == nil {
		t.Error("a packet over the limit was taken")
	}
}
