package httpscheck

import (
	"encoding/binary"
	"errors"
	"io"
	"net"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"
)

// answerTo builds an answer to question q with rcode, flags (TC: 0x02)
// and the CAA records, after a CNAME from the asked name (as a recursive
// resolver answers a name that's an alias).
func answerTo(t *testing.T, q []byte, rcode byte, truncated bool, cname bool, records ...CAA) []byte {
	t.Helper()
	// The question ends after its name, type and class; the OPT record
	// follows.
	end, err := skipName(q, headerLen)
	if err != nil {
		t.Fatal(err)
	}
	question := q[headerLen : end+4]
	flags := byte(0x81) // QR, RD
	if truncated {
		flags |= 0x02
	}
	msg := []byte{q[0], q[1], flags, 0x80 | rcode}
	an := len(records)
	if cname {
		an++
	}
	msg = binary.BigEndian.AppendUint16(msg, 1)
	msg = binary.BigEndian.AppendUint16(msg, uint16(an))
	msg = binary.BigEndian.AppendUint16(msg, 0)
	msg = binary.BigEndian.AppendUint16(msg, 0)
	msg = append(msg, question...)
	rr := func(typ uint16, rdata []byte) {
		msg = append(msg, 0xc0, headerLen) // a pointer to the asked name
		msg = binary.BigEndian.AppendUint16(msg, typ)
		msg = binary.BigEndian.AppendUint16(msg, classIN)
		msg = append(msg, 0, 0, 1, 0x2c)
		msg = binary.BigEndian.AppendUint16(msg, uint16(len(rdata)))
		msg = append(msg, rdata...)
	}
	if cname {
		rr(5, []byte{3, 'c', 'd', 'n', 0})
	}
	for _, r := range records {
		flag := byte(0)
		if r.Critical {
			flag = 0x80
		}
		rr(typeCAA, append(append([]byte{flag, byte(len(r.Tag))}, r.Tag...), r.Value...))
	}
	return msg
}

// dnsServer answers each UDP question with udp(q), after a stray
// datagram with another ID when stray, and each TCP one with tcp(q); it's
// at addr. UDP and TCP share the port: Windows reserves some ranges for
// one protocol only, in blocks of 100, and hands ports out in order, so
// other ports are tried until both bind.
func dnsServer(t *testing.T, udp, tcp func(q []byte) []byte, stray bool) string {
	t.Helper()
	var pc net.PacketConn
	var ln net.Listener
	for range 300 {
		var err error
		if pc, err = net.ListenPacket("udp", "127.0.0.1:0"); err != nil {
			t.Fatal(err)
		}
		if tcp == nil {
			break
		}
		if ln, err = net.Listen("tcp", pc.LocalAddr().String()); err == nil {
			break
		}
		pc.Close()
		pc, ln = nil, nil
	}
	if pc == nil {
		t.Fatal("no port free for both UDP and TCP")
	}
	t.Cleanup(func() { pc.Close() })
	addr := pc.LocalAddr().String()
	go func() {
		buf := make([]byte, 2048)
		for {
			n, from, err := pc.ReadFrom(buf)
			if err != nil {
				return
			}
			a := udp(append([]byte(nil), buf[:n]...))
			if stray {
				other := append([]byte(nil), a...)
				other[0] ^= 0xff
				_, _ = pc.WriteTo(other, from)
			}
			_, _ = pc.WriteTo(a, from)
		}
	}()
	if tcp != nil {
		t.Cleanup(func() { ln.Close() })
		go func() {
			for {
				c, err := ln.Accept()
				if err != nil {
					return
				}
				var n [2]byte
				if _, err := io.ReadFull(c, n[:]); err == nil {
					q := make([]byte, binary.BigEndian.Uint16(n[:]))
					if _, err := io.ReadFull(c, q); err == nil {
						a := tcp(q)
						_, _ = c.Write(append(binary.BigEndian.AppendUint16(nil, uint16(len(a))), a...))
					}
				}
				c.Close()
			}
		}()
	}
	return addr
}

func TestLookupCAA(t *testing.T) {
	le := []CAA{{Tag: "issue", Value: "letsencrypt.org"}, {Critical: true, Tag: "iodef", Value: "mailto:ops@example.com"}}
	tests := []struct {
		name    string
		udp     func(t *testing.T, q []byte) []byte
		tcp     func(t *testing.T, q []byte) []byte
		stray   bool
		want    []CAA
		wantErr string
	}{
		{name: "records", udp: func(t *testing.T, q []byte) []byte { return answerTo(t, q, 0, false, false, le...) }, want: le},
		{name: "through a CNAME", udp: func(t *testing.T, q []byte) []byte { return answerTo(t, q, 0, false, true, le[0]) }, want: le[:1]},
		{name: "none", udp: func(t *testing.T, q []byte) []byte { return answerTo(t, q, 0, false, false) }},
		{name: "no such name", udp: func(t *testing.T, q []byte) []byte { return answerTo(t, q, 3, false, false) }},
		{name: "SERVFAIL", udp: func(t *testing.T, q []byte) []byte { return answerTo(t, q, 2, false, false) }, wantErr: "answered SERVFAIL"},
		{name: "truncated, then over TCP", udp: func(t *testing.T, q []byte) []byte { return answerTo(t, q, 0, true, false) },
			tcp: func(t *testing.T, q []byte) []byte { return answerTo(t, q, 0, false, false, le...) }, want: le},
		{name: "only another question's answer", udp: func(t *testing.T, q []byte) []byte {
			a := answerTo(t, q, 0, false, false, le...)
			a[0] ^= 0xff
			return a
		}, wantErr: "timeout"},
		{name: "a stray answer, then this one", udp: func(t *testing.T, q []byte) []byte { return answerTo(t, q, 0, false, false, le...) }, stray: true, want: le},
		{name: "cut short", udp: func(t *testing.T, q []byte) []byte { a := answerTo(t, q, 0, false, false, le...); return a[:len(a)-5] }, wantErr: "malformed"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var tcp func([]byte) []byte
			if tt.tcp != nil {
				tcp = func(q []byte) []byte { return tt.tcp(t, q) }
			}
			addr := dnsServer(t, func(q []byte) []byte { return tt.udp(t, q) }, tcp, tt.stray)
			got, err := SystemResolver{Servers: []string{addr}, Timeout: 500 * time.Millisecond}.LookupCAA(t.Context(), "lab.example.com")
			if tt.wantErr != "" {
				if err == nil || !strings.Contains(err.Error(), tt.wantErr) {
					t.Fatalf("err = %v, want %q", err, tt.wantErr)
				}
				return
			}
			if err != nil || !reflect.DeepEqual(got, tt.want) {
				t.Fatalf("got %+v, %v; want %+v", got, err, tt.want)
			}
		})
	}
}

// The question asks for CAA records, recursively, with EDNS0.
func TestCAAQuestion(t *testing.T) {
	q, id, err := caaQuestion("lab.example.com.")
	if err != nil {
		t.Fatal(err)
	}
	if binary.BigEndian.Uint16(q) != id || q[2] != 0x01 || binary.BigEndian.Uint16(q[4:]) != 1 || binary.BigEndian.Uint16(q[10:]) != 1 {
		t.Fatalf("header % x", q[:headerLen])
	}
	name := "\x03lab\x07example\x03com\x00"
	if string(q[headerLen:headerLen+len(name)]) != name || binary.BigEndian.Uint16(q[headerLen+len(name):]) != typeCAA {
		t.Fatalf("question % x", q[headerLen:])
	}
	for _, bad := range []string{"", strings.Repeat("a", 64) + ".example.com", "a..b"} {
		if _, _, err := caaQuestion(bad); err == nil {
			t.Errorf("caaQuestion(%q) took it", bad)
		}
	}
}

// Without a resolver configuration, CAA records can't be looked up: the
// check says so rather than guessing.
func TestNameservers(t *testing.T) {
	dir := t.TempDir()
	_, err := SystemResolver{ResolvConf: filepath.Join(dir, "none")}.LookupCAA(t.Context(), "example.com")
	if !errors.Is(err, ErrCAAUnsupported) {
		t.Errorf("no file = %v, want ErrCAAUnsupported", err)
	}
	conf := filepath.Join(dir, "resolv.conf")
	if err := os.WriteFile(conf, []byte("# stub\nsearch lan\nnameserver 127.0.0.53\nnameserver fe80::1%eth0\nnameserver bogus\noptions edns0\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	got, err := nameservers(conf)
	if err != nil || strings.Join(got, " ") != "127.0.0.53:53 [fe80::1%eth0]:53" {
		t.Errorf("nameservers = %v, %v", got, err)
	}
	empty := filepath.Join(dir, "empty.conf")
	if err := os.WriteFile(empty, []byte("search lan\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := nameservers(empty); !errors.Is(err, ErrCAAUnsupported) {
		t.Errorf("no name server = %v, want ErrCAAUnsupported", err)
	}
}
