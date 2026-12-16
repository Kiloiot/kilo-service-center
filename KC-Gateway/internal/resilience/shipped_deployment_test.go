package resilience

import (
	"net"
	"os"
	"regexp"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"gopkg.in/yaml.v3"

	pb "github.com/Kiloiot/kilo-service-center/KC-Core/api/gen/kilocenter/v1"
)

// shippedComposeFiles are the Docker Compose stacks that put the bundled
// nginx (kc-web) in front of the gateway, relative to this package.
var shippedComposeFiles = []string{
	"../../../docker-compose.yml",
	"../../../docker-compose.prod.yml",
}

const (
	shippedNginxConf         = "../../../deployments/docker/nginx/nginx.conf"
	composeWebService        = "kc-web"
	composeGatewayService    = "kc-gateway"
	envTrustedProxies        = "KILOCENTER_GATEWAY_RATE_LIMIT_TRUSTED_PROXIES"
	nginxForwardedForAppends = "proxy_set_header X-Forwarded-For    $proxy_add_x_forwarded_for;"
	firstBrowser             = "198.51.100.1"
	secondBrowser            = "198.51.100.2"
)

// composeDefault replaces ${VAR:-default} with its default, as Compose does
// when the variable is unset.
var composeDefault = regexp.MustCompile(`\$\{[A-Z0-9_]+:-([^}]*)\}`)

type composeFile struct {
	Services map[string]struct {
		Environment map[string]string `yaml:"environment"`
		Networks    yaml.Node         `yaml:"networks"`
	} `yaml:"services"`
	Networks map[string]struct {
		Ipam struct {
			Config []struct {
				Subnet  string `yaml:"subnet"`
				IPRange string `yaml:"ip_range"`
			} `yaml:"config"`
		} `yaml:"ipam"`
	} `yaml:"networks"`
}

type composeNetworkAttachment struct {
	IPv4Address string `yaml:"ipv4_address"`
}

// shippedStack is what one compose file declares about the browser path.
type shippedStack struct {
	webAddress     net.IP
	subnet         *net.IPNet
	dynamicRange   *net.IPNet
	trustedProxies []string
}

func loadShippedStack(t *testing.T, path string) shippedStack {
	t.Helper()
	raw, err := os.ReadFile(path)
	require.NoError(t, err)
	var compose composeFile
	require.NoError(t, yaml.Unmarshal([]byte(composeDefault.ReplaceAllString(string(raw), "$1")), &compose))

	web, ok := compose.Services[composeWebService]
	require.True(t, ok, "%s has no %s service", path, composeWebService)
	attachments := map[string]composeNetworkAttachment{}
	require.NoError(t, web.Networks.Decode(&attachments), "%s: %s must attach to its network with a fixed address", path, composeWebService)
	require.Len(t, attachments, 1)

	var stack shippedStack
	for network, attachment := range attachments {
		stack.webAddress = net.ParseIP(attachment.IPv4Address)
		require.NotNil(t, stack.webAddress, "%s: %s has no ipv4_address on %s", path, composeWebService, network)
		ipam := compose.Networks[network].Ipam.Config
		require.Len(t, ipam, 1, "%s: network %s must pin its subnet", path, network)
		_, stack.subnet, err = net.ParseCIDR(ipam[0].Subnet)
		require.NoError(t, err)
		_, stack.dynamicRange, err = net.ParseCIDR(ipam[0].IPRange)
		require.NoError(t, err)
	}
	gateway, ok := compose.Services[composeGatewayService]
	require.True(t, ok)
	for _, cidr := range strings.Split(gateway.Environment[envTrustedProxies], forwardedForSeparator) {
		if cidr = strings.TrimSpace(cidr); cidr != "" {
			stack.trustedProxies = append(stack.trustedProxies, cidr)
		}
	}
	return stack
}

// TestShippedCompose_TrustsOnlyTheBundledNginx proves every compose stack
// pins the nginx address inside its network, keeps it out of the range other
// containers draw from, and trusts exactly that address.
func TestShippedCompose_TrustsOnlyTheBundledNginx(t *testing.T) {
	for _, path := range shippedComposeFiles {
		t.Run(path, func(t *testing.T) {
			stack := loadShippedStack(t, path)

			require.Len(t, stack.trustedProxies, 1, "%s must trust the bundled nginx and nothing else", envTrustedProxies)
			trustedIP, trusted, err := net.ParseCIDR(stack.trustedProxies[0])
			require.NoError(t, err)
			ones, bits := trusted.Mask.Size()
			assert.Equal(t, bits, ones, "the trusted entry must be a single address, not the network")
			assert.True(t, trustedIP.Equal(stack.webAddress), "trusted %s, nginx runs at %s", trustedIP, stack.webAddress)
			assert.True(t, stack.subnet.Contains(stack.webAddress))
			assert.True(t, stack.subnet.Contains(stack.dynamicRange.IP))
			assert.False(t, stack.dynamicRange.Contains(stack.webAddress), "another container could be handed the nginx address")
		})
	}
}

// TestShippedCompose_BrowsersBehindNginxKeepSeparateBudgets runs the shipped
// trust setting through the limiter: two browsers behind nginx are two
// clients, and the Docker host's bridge address cannot claim another client.
func TestShippedCompose_BrowsersBehindNginxKeepSeparateBudgets(t *testing.T) {
	for _, path := range shippedComposeFiles {
		t.Run(path, func(t *testing.T) {
			stack := loadShippedStack(t, path)
			rl := newLimiter(t, slowConfig(testSingleBurst), stack.trustedProxies...)
			nginx := newPeerContext(stack.webAddress.String())

			err := exhaust(withForwardedFor(nginx, firstBrowser), t, rl, pb.IdentityService_Login_FullMethodName, testSingleBurst)
			require.Equal(t, codes.ResourceExhausted, status.Code(err))
			assert.NoError(t, call(withForwardedFor(nginx, secondBrowser), rl, pb.IdentityService_Login_FullMethodName))

			bridge := newPeerContext(firstAddressOf(stack.subnet).String())
			require.NoError(t, call(withForwardedFor(bridge, firstBrowser), rl, pb.IdentityService_Login_FullMethodName))
			err = call(withForwardedFor(bridge, secondBrowser), rl, pb.IdentityService_Login_FullMethodName)
			assert.Equal(t, codes.ResourceExhausted, status.Code(err), "a header from an untrusted peer must not buy a fresh budget")
		})
	}
}

func TestShippedNginx_AppendsTheBrowserToForwardedFor(t *testing.T) {
	raw, err := os.ReadFile(shippedNginxConf)
	require.NoError(t, err)

	assert.Contains(t, string(raw), nginxForwardedForAppends)
}

// firstAddressOf is the subnet's gateway address, which Docker gives the host bridge.
func firstAddressOf(subnet *net.IPNet) net.IP {
	ip := subnet.IP.To4()
	first := make(net.IP, len(ip))
	copy(first, ip)
	first[len(first)-1]++
	return first
}
