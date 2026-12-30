// Package mqtt is a small MQTT 3.1.1 client on the standard library: what it
// takes to publish to a broker and to hear one topic back. It follows the
// OASIS specification (mqtt-v3.1.1-os); the section numbers below are its.
//
// Its errors are fixed plain sentences. None holds an address, a user name, a
// password or any text from the network.
package mqtt

import (
	"bufio"
	"encoding/binary"
	"io"
)

// Control packet types (2.2.1).
const (
	typeConnect    = 1
	typeConnack    = 2
	typePublish    = 3
	typePuback     = 4
	typeSubscribe  = 8
	typeSuback     = 9
	typePingreq    = 12
	typePingresp   = 13
	typeDisconnect = 14
)

// maxRemaining is the largest remaining length four bytes can say (2.2.3).
const maxRemaining = 268_435_455

// appendLength writes the remaining length: seven bits a byte, least
// significant first, the top bit saying another byte follows (2.2.3).
func appendLength(b []byte, n int) []byte {
	for {
		d := byte(n % 128)
		n /= 128
		if n > 0 {
			d |= 0x80
		}
		b = append(b, d)
		if n == 0 {
			return b
		}
	}
}

func readLength(r io.ByteReader) (int, error) {
	n, scale := 0, 1
	for i := 0; i < 4; i++ {
		d, err := r.ReadByte()
		if err != nil {
			return 0, err
		}
		n += int(d&0x7f) * scale
		if d&0x80 == 0 {
			return n, nil
		}
		scale *= 128
	}
	return 0, ErrProtocol
}

// packet puts the fixed header in front of a body.
func packet(first byte, body []byte) []byte {
	out := make([]byte, 0, len(body)+5)
	out = append(out, first)
	out = appendLength(out, len(body))
	return append(out, body...)
}

// appendString writes two bytes of length and the bytes (1.5.3).
func appendString(b []byte, s string) []byte {
	b = binary.BigEndian.AppendUint16(b, uint16(len(s)))
	return append(b, s...)
}

// takeString reads what appendString wrote and returns the rest.
func takeString(b []byte) (string, []byte, bool) {
	if len(b) < 2 {
		return "", nil, false
	}
	n := int(binary.BigEndian.Uint16(b))
	if len(b) < 2+n {
		return "", nil, false
	}
	return string(b[2 : 2+n]), b[2+n:], true
}

// readPacket reads one packet whose body is no longer than most.
func readPacket(r *bufio.Reader, most int) (first byte, body []byte, err error) {
	if first, err = r.ReadByte(); err != nil {
		return 0, nil, err
	}
	n, err := readLength(r)
	if err != nil {
		return 0, nil, err
	}
	if n > most {
		return 0, nil, ErrProtocol
	}
	body = make([]byte, n)
	if _, err := io.ReadFull(r, body); err != nil {
		return 0, nil, err
	}
	return first, body, nil
}

// connectPacket is CONNECT (3.1). The session is always clean.
func connectPacket(o Options) ([]byte, error) {
	for _, s := range []string{o.ClientID, o.User, o.Password} {
		if len(s) > 65535 {
			return nil, ErrTooLarge
		}
	}
	if o.Password != "" && o.User == "" {
		return nil, ErrPasswordAlone // [MQTT-3.1.2-22]
	}
	flags := byte(0x02) // clean session
	if w := o.Will; w != nil {
		if len(w.Topic) > 65535 || len(w.Payload) > 65535 || w.QoS > 1 {
			return nil, ErrTooLarge
		}
		flags |= 0x04 | w.QoS<<3
		if w.Retain {
			flags |= 0x20
		}
	}
	if o.User != "" {
		flags |= 0x80
	}
	if o.Password != "" {
		flags |= 0x40
	}
	b := appendString(nil, "MQTT")
	b = append(b, 4, flags) // protocol level 4 is 3.1.1
	b = binary.BigEndian.AppendUint16(b, uint16(o.KeepAlive.Seconds()))
	// Payload order: client id, will topic, will message, user name, password
	// [MQTT-3.1.3-1].
	b = appendString(b, o.ClientID)
	if w := o.Will; w != nil {
		b = appendString(b, w.Topic)
		b = appendString(b, string(w.Payload))
	}
	if o.User != "" {
		b = appendString(b, o.User)
	}
	if o.Password != "" {
		b = appendString(b, o.Password)
	}
	return packet(typeConnect<<4, b), nil
}

// publishPacket is PUBLISH (3.3); id is used at QoS 1 only.
func publishPacket(m Message, id uint16) ([]byte, error) {
	if m.QoS > 1 || len(m.Topic) == 0 || len(m.Topic) > 65535 || len(m.Payload) > maxRemaining-len(m.Topic)-4 {
		return nil, ErrTooLarge
	}
	first := byte(typePublish<<4) | m.QoS<<1
	if m.Retain {
		first |= 1
	}
	b := make([]byte, 0, len(m.Topic)+len(m.Payload)+4)
	b = appendString(b, m.Topic)
	if m.QoS > 0 {
		b = binary.BigEndian.AppendUint16(b, id)
	}
	return packet(first, append(b, m.Payload...)), nil
}

// parsePublish reads a PUBLISH the broker sent.
func parsePublish(first byte, body []byte) (m Message, id uint16, err error) {
	m.QoS, m.Retain = first>>1&3, first&1 != 0
	if m.QoS > 1 { // only QoS 0 and 1 are ever asked for
		return m, 0, ErrProtocol
	}
	topic, rest, ok := takeString(body)
	if !ok {
		return m, 0, ErrProtocol
	}
	if m.QoS > 0 {
		if len(rest) < 2 {
			return m, 0, ErrProtocol
		}
		id, rest = binary.BigEndian.Uint16(rest), rest[2:]
	}
	m.Topic, m.Payload = topic, rest
	return m, id, nil
}

// subscribePacket is SUBSCRIBE (3.8); its fixed header flags are 0010.
func subscribePacket(filter string, qos byte, id uint16) []byte {
	b := binary.BigEndian.AppendUint16(nil, id)
	b = appendString(b, filter)
	return packet(typeSubscribe<<4|2, append(b, qos))
}
