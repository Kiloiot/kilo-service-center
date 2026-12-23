package nettransport

import (
	"bufio"
	"bytes"
	"encoding/binary"
	"net"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const tlsRecordStart = "\x16\x03\x01"

const (
	sitePortA     = 1
	sitePortB     = 2
	sitePortOther = 1
	sitePortV4    = 9
)

func proxyV2(cmd, family byte, body []byte) []byte {
	h := append([]byte{}, proxyV2Signature...)
	h = append(h, proxyV2Version|cmd, family, 0, 0)
	binary.BigEndian.PutUint16(h[14:16], uint16(len(body)))
	return append(h, body...)
}

func TestReadProxyHeader(t *testing.T) {
	v4Body := []byte{203, 0, 113, 7, 10, 0, 0, 1, 0x30, 0x39, 0x13, 0x88}
	v6Body := make([]byte, proxyV2AddrLen6)
	copy(v6Body, net.ParseIP("2001:db8::7").To16())
	binary.BigEndian.PutUint16(v6Body[32:34], 4242)
	cases := []struct {
		name     string
		in       []byte
		wantAddr string
		wantErr  error
	}{
		{name: "v1 tcp4", in: []byte("PROXY TCP4 203.0.113.7 10.0.0.1 12345 5000\r\n"), wantAddr: "203.0.113.7:12345"},
		{name: "v1 tcp6", in: []byte("PROXY TCP6 2001:db8::7 2001:db8::1 4242 5000\r\n"), wantAddr: "[2001:db8::7]:4242"},
		{name: "v1 unknown", in: []byte("PROXY UNKNOWN\r\n")},
		{name: "v1 family mismatch", in: []byte("PROXY TCP4 2001:db8::7 10.0.0.1 1 5000\r\n"), wantErr: ErrProxyHeaderMalformed},
		{name: "v1 bad port", in: []byte("PROXY TCP4 203.0.113.7 10.0.0.1 99999 5000\r\n"), wantErr: ErrProxyHeaderMalformed},
		{name: "v1 too long", in: []byte("PROXY TCP4 " + strings.Repeat("1", proxyV1MaxLen) + "\r\n"), wantErr: ErrProxyHeaderMalformed},
		{name: "v2 tcp4", in: proxyV2(proxyV2CmdProxy, proxyV2FamTCP4, v4Body), wantAddr: "203.0.113.7:12345"},
		{name: "v2 tcp6", in: proxyV2(proxyV2CmdProxy, proxyV2FamTCP6, v6Body), wantAddr: "[2001:db8::7]:4242"},
		{name: "v2 tcp4 with a cloud endpoint TLV", in: proxyV2(proxyV2CmdProxy, proxyV2FamTCP4, append(append([]byte{}, v4Body...), 0xEA, 0x00, 0x05, 0x01, 'v', 'p', 'c', 'e')), wantAddr: "203.0.113.7:12345"},
		{name: "v2 local", in: proxyV2(proxyV2CmdLocal, 0, nil)},
		{name: "v2 short body for family", in: proxyV2(proxyV2CmdProxy, proxyV2FamTCP4, v4Body[:4])},
		{name: "v2 unknown command", in: proxyV2(0x02, proxyV2FamTCP4, v4Body), wantErr: ErrProxyHeaderMalformed},
		{name: "v2 oversized length", in: proxyV2(proxyV2CmdProxy, proxyV2FamTCP4, make([]byte, proxyV2MaxBodyLen+1)), wantErr: ErrProxyHeaderMalformed},
		{name: "no header, TLS first", in: nil, wantErr: ErrProxyHeaderMissing},
		{name: "no header, garbage first", in: []byte("GET / HTTP/1.1\r\n"), wantErr: ErrProxyHeaderMissing},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			r := bufio.NewReaderSize(bytes.NewReader(append(tc.in, tlsRecordStart...)), proxyV2HeaderLen+proxyV2MaxBodyLen)
			addr, err := readProxyHeader(r)
			if tc.wantErr != nil {
				require.ErrorIs(t, err, tc.wantErr)
				return
			}
			require.NoError(t, err)
			if tc.wantAddr == "" {
				assert.Nil(t, addr)
			} else {
				require.NotNil(t, addr)
				assert.Equal(t, tc.wantAddr, addr.String())
			}
			rest, _ := r.Peek(len(tlsRecordStart))
			assert.Equal(t, tlsRecordStart, string(rest), "the header is consumed, the TLS bytes stay")
		})
	}
}

func TestSourceOfCountsAnIPv6SiteByItsPrefix(t *testing.T) {
	a := &net.TCPAddr{IP: net.ParseIP("2001:db8:1:2::7"), Port: sitePortA}
	b := &net.TCPAddr{IP: net.ParseIP("2001:db8:1:2:ffff::9"), Port: sitePortB}
	other := &net.TCPAddr{IP: net.ParseIP("2001:db8:1:3::7"), Port: sitePortOther}
	assert.Equal(t, sourceOf(a), sourceOf(b))
	assert.NotEqual(t, sourceOf(a), sourceOf(other))
	assert.Equal(t, "203.0.113.7", sourceOf(&net.TCPAddr{IP: net.ParseIP("203.0.113.7"), Port: sitePortV4}))
}

func TestProxyProtocolTrustsOnlyItsNetworks(t *testing.T) {
	_, lb, err := net.ParseCIDR("10.128.160.0/19")
	require.NoError(t, err)
	p := ProxyProtocol{TrustedProxies: []*net.IPNet{lb}}
	assert.True(t, p.trusts(&net.TCPAddr{IP: net.ParseIP("10.128.173.223")}))
	assert.False(t, p.trusts(&net.TCPAddr{IP: net.ParseIP("203.0.113.7")}))
	assert.False(t, ProxyProtocol{}.trusts(&net.TCPAddr{IP: net.ParseIP("10.128.173.223")}))
}
