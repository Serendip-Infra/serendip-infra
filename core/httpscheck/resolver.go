package httpscheck

import (
	"bufio"
	"bytes"
	"context"
	"crypto/rand"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"net"
	"net/netip"
	"os"
	"strings"
	"time"
)

// SystemResolver looks names up through this machine's resolver:
// addresses as Go does, and CAA records by asking its name servers
// directly, since Go has no CAA lookup. The name servers come from
// /etc/resolv.conf, so CAA records can't be looked up where there's none
// (ErrCAAUnsupported): serendipd runs on Linux.
type SystemResolver struct {
	// ResolvConf is the resolver's configuration; empty is
	// /etc/resolv.conf.
	ResolvConf string
	// Servers, when set, are asked instead (host:port).
	Servers []string
	// Timeout bounds each question to a server; zero is 3 s.
	Timeout time.Duration
}

// LookupNetIP is net.DefaultResolver's.
func (r SystemResolver) LookupNetIP(ctx context.Context, network, host string) ([]netip.Addr, error) {
	return net.DefaultResolver.LookupNetIP(ctx, network, host)
}

// LookupCAA asks each name server in turn for name's CAA records; the
// first that answers is believed.
func (r SystemResolver) LookupCAA(ctx context.Context, name string) ([]CAA, error) {
	servers := r.Servers
	if len(servers) == 0 {
		path := r.ResolvConf
		if path == "" {
			path = "/etc/resolv.conf"
		}
		var err error
		if servers, err = nameservers(path); err != nil {
			return nil, err
		}
	}
	timeout := r.Timeout
	if timeout == 0 {
		timeout = 3 * time.Second
	}
	var last error
	for _, s := range servers {
		qctx, cancel := context.WithTimeout(ctx, timeout)
		got, err := queryCAA(qctx, s, name)
		cancel()
		if err == nil {
			return got, nil
		}
		last = err
		if ctx.Err() != nil {
			break
		}
	}
	return nil, last
}

// nameservers are path's name servers, as host:port.
func nameservers(path string) ([]string, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("%w: %w", ErrCAAUnsupported, err)
	}
	var out []string
	sc := bufio.NewScanner(bytes.NewReader(raw))
	for sc.Scan() {
		f := strings.Fields(sc.Text())
		if len(f) < 2 || f[0] != "nameserver" {
			continue
		}
		if a, err := netip.ParseAddr(f[1]); err == nil {
			out = append(out, netip.AddrPortFrom(a, 53).String())
		}
	}
	if len(out) == 0 {
		return nil, fmt.Errorf("%w: %s names no name server", ErrCAAUnsupported, path)
	}
	return out, nil
}

// DNS wire format (RFC 1035), as little of it as a CAA question needs.
const (
	typeCAA      = 257
	typeOPT      = 41
	classIN      = 1
	ednsUDPSize  = 1232
	headerLen    = 12
	maxTCPAnswer = 64 << 10
)

// rcodes a name server answers with, by number, for messages.
var rcodes = map[int]string{1: "FORMERR", 2: "SERVFAIL", 4: "NOTIMP", 5: "REFUSED"}

// queryCAA asks server for name's CAA records: over UDP, then over TCP
// when the answer was cut short.
func queryCAA(ctx context.Context, server, name string) ([]CAA, error) {
	msg, id, err := caaQuestion(name)
	if err != nil {
		return nil, err
	}
	answer, err := exchange(ctx, "udp", server, msg)
	if err != nil {
		return nil, err
	}
	if len(answer) >= 4 && answer[2]&0x02 != 0 { // TC: truncated
		if answer, err = exchange(ctx, "tcp", server, msg); err != nil {
			return nil, err
		}
	}
	return parseCAAAnswer(answer, id)
}

// caaQuestion is a recursive question for name's CAA records, with EDNS0
// so a long answer fits a datagram.
func caaQuestion(name string) ([]byte, uint16, error) {
	var idb [2]byte
	if _, err := rand.Read(idb[:]); err != nil {
		return nil, 0, err
	}
	id := binary.BigEndian.Uint16(idb[:])
	msg := binary.BigEndian.AppendUint16(nil, id)
	msg = append(msg, 0x01, 0x00)               // RD
	msg = binary.BigEndian.AppendUint16(msg, 1) // QDCOUNT
	msg = binary.BigEndian.AppendUint16(msg, 0) // ANCOUNT
	msg = binary.BigEndian.AppendUint16(msg, 0) // NSCOUNT
	msg = binary.BigEndian.AppendUint16(msg, 1) // ARCOUNT: the OPT record
	name = strings.TrimSuffix(name, ".")
	if name == "" || len(name) > 253 {
		return nil, 0, fmt.Errorf("dns: %q isn't a name to ask for", name)
	}
	for _, l := range strings.Split(name, ".") {
		if l == "" || len(l) > 63 {
			return nil, 0, fmt.Errorf("dns: %q has an empty or overlong label", name)
		}
		msg = append(msg, byte(len(l)))
		msg = append(msg, l...)
	}
	msg = append(msg, 0)
	msg = binary.BigEndian.AppendUint16(msg, typeCAA)
	msg = binary.BigEndian.AppendUint16(msg, classIN)
	// OPT: the root name, its type, the UDP size as its class, no flags.
	msg = append(msg, 0)
	msg = binary.BigEndian.AppendUint16(msg, typeOPT)
	msg = binary.BigEndian.AppendUint16(msg, ednsUDPSize)
	msg = append(msg, 0, 0, 0, 0, 0, 0)
	return msg, id, nil
}

// exchange sends msg to server over network and reads one answer.
func exchange(ctx context.Context, network, server string, msg []byte) ([]byte, error) {
	var d net.Dialer
	conn, err := d.DialContext(ctx, network, server)
	if err != nil {
		return nil, err
	}
	defer conn.Close()
	if dl, ok := ctx.Deadline(); ok {
		_ = conn.SetDeadline(dl)
	}
	if network == "tcp" {
		framed := binary.BigEndian.AppendUint16(nil, uint16(len(msg)))
		if _, err := conn.Write(append(framed, msg...)); err != nil {
			return nil, err
		}
		var n [2]byte
		if _, err := io.ReadFull(conn, n[:]); err != nil {
			return nil, err
		}
		out := make([]byte, min(int(binary.BigEndian.Uint16(n[:])), maxTCPAnswer))
		_, err := io.ReadFull(conn, out)
		return out, err
	}
	if _, err := conn.Write(msg); err != nil {
		return nil, err
	}
	// A stray datagram (an earlier question's late answer) is skipped:
	// the answer is the one with this question's ID, until the deadline.
	buf := make([]byte, ednsUDPSize*4)
	for {
		n, err := conn.Read(buf)
		if err != nil {
			return nil, err
		}
		if n >= 2 && buf[0] == msg[0] && buf[1] == msg[1] {
			return buf[:n], nil
		}
	}
}

var errBadAnswer = errors.New("dns: a malformed answer")

// parseCAAAnswer reads the CAA records in an answer to question id. A name
// that doesn't exist has none; any other refusal is an error.
func parseCAAAnswer(msg []byte, id uint16) ([]CAA, error) {
	if len(msg) < headerLen || binary.BigEndian.Uint16(msg) != id || msg[2]&0x80 == 0 {
		return nil, errBadAnswer
	}
	switch rcode := int(msg[3] & 0x0f); rcode {
	case 0:
	case 3: // NXDOMAIN
		return nil, nil
	default:
		name := rcodes[rcode]
		if name == "" {
			name = fmt.Sprintf("rcode %d", rcode)
		}
		return nil, fmt.Errorf("the name server answered %s", name)
	}
	qd, an := int(binary.BigEndian.Uint16(msg[4:])), int(binary.BigEndian.Uint16(msg[6:]))
	off := headerLen
	var err error
	for range qd {
		if off, err = skipName(msg, off); err != nil {
			return nil, err
		}
		off += 4
	}
	var out []CAA
	for range an {
		if off, err = skipName(msg, off); err != nil {
			return nil, err
		}
		if off+10 > len(msg) {
			return nil, errBadAnswer
		}
		typ := binary.BigEndian.Uint16(msg[off:])
		rdlen := int(binary.BigEndian.Uint16(msg[off+8:]))
		off += 10
		if off+rdlen > len(msg) {
			return nil, errBadAnswer
		}
		rd := msg[off : off+rdlen]
		off += rdlen
		if typ != typeCAA {
			continue // a CNAME on the way
		}
		if len(rd) < 2 || 2+int(rd[1]) > len(rd) {
			return nil, errBadAnswer
		}
		tagLen := int(rd[1])
		out = append(out, CAA{Critical: rd[0]&0x80 != 0, Tag: string(rd[2 : 2+tagLen]), Value: string(rd[2+tagLen:])})
	}
	return out, nil
}

// skipName is the offset after the name at off, which may end in a
// pointer.
func skipName(msg []byte, off int) (int, error) {
	for {
		if off >= len(msg) {
			return 0, errBadAnswer
		}
		l := int(msg[off])
		switch {
		case l == 0:
			return off + 1, nil
		case l&0xc0 == 0xc0:
			if off+2 > len(msg) {
				return 0, errBadAnswer
			}
			return off + 2, nil
		case l&0xc0 != 0:
			return 0, errBadAnswer
		default:
			off += 1 + l
		}
	}
}
