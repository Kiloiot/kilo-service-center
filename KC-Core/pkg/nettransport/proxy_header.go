package nettransport

import (
	"bufio"
	"bytes"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"net"
	"strconv"
	"strings"
	"time"
)

// PROXY protocol framing (haproxy.org/download/2.9/doc/proxy-protocol.txt).
const (
	proxyV1Prefix    = "PROXY "
	proxyV1MaxLen    = 107
	proxyV2HeaderLen = 16
	// The address block plus the TLVs load balancers append (cloud endpoint ids, TLS details).
	proxyV2MaxBodyLen = 1024
	proxyV2Version    = 0x20
	proxyV2CmdLocal   = 0x00
	proxyV2CmdProxy   = 0x01
	proxyV2FamTCP4    = 0x11
	proxyV2FamTCP6    = 0x21
	proxyV2AddrLen4   = 12
	proxyV2AddrLen6   = 36
)

const (
	proxyV1Unknown = "UNKNOWN"
	proxyV1TCP4    = "TCP4"
	proxyV1TCP6    = "TCP6"
)

const (
	proxyReasonV1Prefix        = "v1 prefix"
	proxyReasonV1LineTooLong   = "v1 line too long"
	proxyReasonV1Fields        = "v1 fields"
	proxyReasonV1SourceAddress = "v1 source address"
	proxyReasonV1SourcePort    = "v1 source port"
	proxyReasonV2Signature     = "v2 signature"
	proxyReasonV2VersionLength = "v2 version or length"
	proxyReasonV2Command       = "v2 command"
)

var proxyV2Signature = []byte{0x0D, 0x0A, 0x0D, 0x0A, 0x00, 0x0D, 0x0A, 0x51, 0x55, 0x49, 0x54, 0x0A}

// Errors of a missing or malformed PROXY header.
var (
	ErrProxyHeaderMalformed = errors.New("malformed PROXY protocol header")
	ErrProxyHeaderMissing   = errors.New("trusted proxy sent no PROXY protocol header")
	errFmtProxyHeader       = "%w: %s"
)

// ProxyProtocol lets a listener read the client address a load balancer
// puts before the TLS bytes of a connection it forwards.
type ProxyProtocol struct {
	// TrustedProxies are the peers whose connections must open with a header:
	// a peer that may name its client may not also be one.
	TrustedProxies []*net.IPNet
}

func (p ProxyProtocol) trusts(addr net.Addr) bool {
	tcp, ok := addr.(*net.TCPAddr)
	if !ok {
		return false
	}
	for _, network := range p.TrustedProxies {
		if network.Contains(tcp.IP) {
			return true
		}
	}
	return false
}

// proxiedConn is a connection whose reads continue after its PROXY header
// and whose remote address is the client the header named.
type proxiedConn struct {
	net.Conn
	reader *bufio.Reader
	remote net.Addr
}

func (c *proxiedConn) Read(p []byte) (int, error) { return c.reader.Read(p) }

func (c *proxiedConn) RemoteAddr() net.Addr { return c.remote }

// acceptProxied reads the PROXY header a trusted peer opens raw with, within
// deadline, and returns the connection to run TLS over and the client it
// serves. A connection from an untrusted peer is its own client.
func (p ProxyProtocol) acceptProxied(raw net.Conn, deadline time.Time) (net.Conn, net.Addr, error) {
	if !p.trusts(raw.RemoteAddr()) {
		return raw, raw.RemoteAddr(), nil
	}
	if err := raw.SetReadDeadline(deadline); err != nil {
		return nil, nil, err
	}
	reader := bufio.NewReaderSize(raw, proxyV2HeaderLen+proxyV2MaxBodyLen)
	client, err := readProxyHeader(reader)
	if err != nil {
		return nil, nil, err
	}
	if err := raw.SetReadDeadline(time.Time{}); err != nil {
		return nil, nil, err
	}
	if client == nil {
		client = raw.RemoteAddr()
	}
	return &proxiedConn{Conn: raw, reader: reader, remote: client}, client, nil
}

// readProxyHeader consumes a v1 or v2 PROXY header and returns the client it
// names; nil, nil when the header names no client (LOCAL, UNKNOWN).
func readProxyHeader(r *bufio.Reader) (net.Addr, error) {
	first, err := r.Peek(1)
	if err != nil {
		return nil, err
	}
	switch first[0] {
	case proxyV1Prefix[0]:
		return readProxyV1(r)
	case proxyV2Signature[0]:
		return readProxyV2(r)
	default:
		return nil, ErrProxyHeaderMissing
	}
}

func readProxyV1(r *bufio.Reader) (net.Addr, error) {
	prefix, err := r.Peek(len(proxyV1Prefix))
	if err != nil || string(prefix) != proxyV1Prefix {
		return nil, fmt.Errorf(errFmtProxyHeader, ErrProxyHeaderMalformed, proxyReasonV1Prefix)
	}
	line := make([]byte, 0, proxyV1MaxLen)
	for len(line) < proxyV1MaxLen {
		b, err := r.ReadByte()
		if err != nil {
			return nil, err
		}
		line = append(line, b)
		if bytes.HasSuffix(line, []byte("\r\n")) {
			return parseProxyV1(strings.TrimSuffix(string(line), "\r\n"))
		}
	}
	return nil, fmt.Errorf(errFmtProxyHeader, ErrProxyHeaderMalformed, proxyReasonV1LineTooLong)
}

func parseProxyV1(line string) (net.Addr, error) {
	fields := strings.Split(line, " ")
	if len(fields) >= 2 && fields[1] == proxyV1Unknown {
		return nil, nil
	}
	if len(fields) != 6 || (fields[1] != proxyV1TCP4 && fields[1] != proxyV1TCP6) {
		return nil, fmt.Errorf(errFmtProxyHeader, ErrProxyHeaderMalformed, proxyReasonV1Fields)
	}
	ip := net.ParseIP(fields[2])
	if ip == nil || (fields[1] == proxyV1TCP4) != (ip.To4() != nil) {
		return nil, fmt.Errorf(errFmtProxyHeader, ErrProxyHeaderMalformed, proxyReasonV1SourceAddress)
	}
	port, err := strconv.ParseUint(fields[4], 10, 16)
	if err != nil {
		return nil, fmt.Errorf(errFmtProxyHeader, ErrProxyHeaderMalformed, proxyReasonV1SourcePort)
	}
	return &net.TCPAddr{IP: ip, Port: int(port)}, nil
}

func readProxyV2(r *bufio.Reader) (net.Addr, error) {
	head, err := r.Peek(proxyV2HeaderLen)
	if err != nil || !bytes.Equal(head[:len(proxyV2Signature)], proxyV2Signature) {
		return nil, fmt.Errorf(errFmtProxyHeader, ErrProxyHeaderMalformed, proxyReasonV2Signature)
	}
	verCmd, family := head[12], head[13]
	length := int(binary.BigEndian.Uint16(head[14:16]))
	if verCmd&0xF0 != proxyV2Version || length > proxyV2MaxBodyLen {
		return nil, fmt.Errorf(errFmtProxyHeader, ErrProxyHeaderMalformed, proxyReasonV2VersionLength)
	}
	if _, err := r.Discard(proxyV2HeaderLen); err != nil {
		return nil, err
	}
	body := make([]byte, length)
	if _, err := io.ReadFull(r, body); err != nil {
		return nil, err
	}
	switch verCmd & 0x0F {
	case proxyV2CmdLocal:
		return nil, nil
	case proxyV2CmdProxy:
	default:
		return nil, fmt.Errorf(errFmtProxyHeader, ErrProxyHeaderMalformed, proxyReasonV2Command)
	}
	switch {
	case family == proxyV2FamTCP4 && length >= proxyV2AddrLen4:
		return &net.TCPAddr{IP: net.IP(body[0:4]), Port: int(binary.BigEndian.Uint16(body[8:10]))}, nil
	case family == proxyV2FamTCP6 && length >= proxyV2AddrLen6:
		return &net.TCPAddr{IP: net.IP(body[0:16]), Port: int(binary.BigEndian.Uint16(body[32:34]))}, nil
	default:
		return nil, nil
	}
}
