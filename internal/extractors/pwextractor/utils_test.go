package pwextractor

import (
	"fmt"
	"net/netip"
	"os"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

var testDomain = "dns.google"
var testResult = []string{
	"2001:4860:4860::8844", "2001:4860:4860::8888", "8.8.8.8", "8.8.4.4",
}

func TestGetIPs(t *testing.T) {
	tests := []struct {
		name              string
		input             string
		expectedIPStrings []string
		wantErr           bool
		needsDNS          bool
	}{
		{
			name:              "valid IPv4",
			input:             "192.0.2.1",
			expectedIPStrings: []string{"192.0.2.1"},
			wantErr:           false,
		},
		{
			name:              "valid IPv6",
			input:             "2001:db8::1",
			expectedIPStrings: []string{"2001:db8::1"},
			wantErr:           false,
		},
		{
			name:              "URL with IPv4 host",
			input:             "http://192.0.2.1",
			expectedIPStrings: []string{"192.0.2.1"},
			wantErr:           false,
		},
		{
			name:              "URL with IPv6 host",
			input:             "http://[2001:db8::1]",
			expectedIPStrings: []string{"2001:db8::1"},
			wantErr:           false,
		},
		{
			name:              "URL with hostname",
			input:             fmt.Sprintf("https://%s:8080", testDomain),
			expectedIPStrings: testResult,
			wantErr:           false,
			needsDNS:          true,
		},
		{
			name:              "hostname",
			input:             testDomain,
			expectedIPStrings: testResult,
			wantErr:           false,
			needsDNS:          true,
		},
		{
			name:    "invalid IP address",
			input:   "256.0.0.0",
			wantErr: true,
		},
		{
			name:    "empty input",
			input:   "",
			wantErr: true,
		},
		{
			name:    "invalid URL format",
			input:   "://invalid",
			wantErr: true,
		},
		{
			name:     "unresolvable hostname",
			input:    "nonexistent.invalid",
			wantErr:  true,
			needsDNS: true,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if tc.needsDNS && os.Getenv("RSSALCHEMY_DNS_TESTS") == "" {
				t.Skip("real DNS lookup; set RSSALCHEMY_DNS_TESTS=1 to run")
			}
			ips, err := getIPs(tc.input)

			if tc.wantErr {
				require.Error(t, err)
				assert.Nil(t, ips)
			} else {
				require.NoError(t, err)
				require.NotEmpty(t, ips, "result slice should not be empty when error is nil")

				if tc.expectedIPStrings != nil {
					ipStrings := make([]string, len(ips))
					for i, ip := range ips {
						ipStrings[i] = ip.String()
					}
					assert.ElementsMatch(t, tc.expectedIPStrings, ipStrings, "IPs do not match expected")
				}
			}
		})
	}
}

func Test_parseBaseDomain(t *testing.T) {
	tests := []struct {
		name           string
		urlStr         string
		expectedDomain string
		expectedScheme string
		expectErr      bool
	}{
		{
			name:           "valid https with subdomain",
			urlStr:         "https://kek.example.com/lol",
			expectedDomain: "example.com",
			expectedScheme: "https",
		},
		{
			name:           "valid http with www subdomain",
			urlStr:         "http://www.example.com/path",
			expectedDomain: "example.com",
			expectedScheme: "http",
		},
		{
			name:           "valid http with no subdomain",
			urlStr:         "http://example.com",
			expectedDomain: "example.com",
			expectedScheme: "http",
		},
		{
			name:           "url with port in host",
			urlStr:         "http://example.com:8080/path",
			expectedDomain: "example.com",
			expectedScheme: "http",
		},
		{
			name:           "url with ip address host",
			urlStr:         "http://192.168.1.1",
			expectedDomain: "192.168.1.1",
			expectedScheme: "http",
		},
		{
			name:           "url with uppercase http scheme",
			urlStr:         "HTTP://EXAMPLE.COM",
			expectedDomain: "example.com",
			expectedScheme: "http",
		},
		{
			name:      "invalid scheme (ftp)",
			urlStr:    "ftp://example.com",
			expectErr: true,
		},
		{
			name:      "no scheme",
			urlStr:    "example.com",
			expectErr: true,
		},
		{
			name:      "invalid url format",
			urlStr:    "http//example.com",
			expectErr: true,
		},
		{
			name:      "empty url string",
			urlStr:    "",
			expectErr: true,
		},
		{
			name:           "url with user info",
			urlStr:         "http://user:pass@example.com",
			expectedDomain: "example.com",
			expectedScheme: "http",
		},
		{
			name:           "url with multiple subdomains",
			urlStr:         "https://a.b.c.example.com",
			expectedDomain: "example.com",
			expectedScheme: "https",
		},
		{
			name:      "single-label host",
			urlStr:    "http://redis/",
			expectErr: true,
		},
		{
			name:      "localhost",
			urlStr:    "http://localhost/",
			expectErr: true,
		},
		{
			name:      "url with leading/trailing whitespace",
			urlStr:    " https://example.com ",
			expectErr: true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			domain, scheme, err := parseBaseDomain(tt.urlStr)

			if tt.expectErr {
				require.Error(t, err)
				assert.Empty(t, domain)
				assert.Empty(t, scheme)
			} else {
				require.NoError(t, err)
				assert.Equal(t, tt.expectedDomain, domain)
				assert.Equal(t, tt.expectedScheme, scheme)
			}
		})
	}
}

func Test_isDeniedAddr(t *testing.T) {
	denied := []string{
		"100.64.0.1", "198.18.0.1", "192.0.0.1", "0.1.2.3", "240.0.0.1",
		"64:ff9b::7f00:1", "::ffff:10.0.0.1", "fc00::1", "2002:7f00:1::", "2001::1",
		"127.0.0.1", "::1", "::", "10.1.2.3", "172.16.0.1", "192.168.1.1",
		"169.254.169.254", "fe80::1", "224.0.0.1", "ff02::1",
		// range edges
		"172.31.255.255", "100.127.255.255", "100.64.0.0", "198.19.255.255", "2002:ffff::1", "febf::1",
	}
	for _, s := range denied {
		t.Run("deny "+s, func(t *testing.T) {
			assert.True(t, isDeniedAddr(netip.MustParseAddr(s)))
		})
	}
	allowed := []string{
		"1.1.1.1", "2606:4700::1111", "::ffff:1.1.1.1",
		"100.63.255.255", "100.128.0.0", "172.32.0.1", "172.15.255.255", "198.20.0.1", "198.17.255.255",
		"2003::1", "2001:1::1", "fe00::1", "fec0::1",
	}
	for _, s := range allowed {
		t.Run("allow "+s, func(t *testing.T) {
			assert.False(t, isDeniedAddr(netip.MustParseAddr(s)))
		})
	}
	assert.True(t, isDeniedAddr(netip.Addr{}), "zero addr must be denied")
}

func TestAllowHost(t *testing.T) {
	e := &PwExtractor{}
	for _, u := range []string{"http://100.64.0.1/", "http://[64:ff9b::7f00:1]/", "http://[::ffff:10.0.0.1]/", "http://127.0.0.1:8080/"} {
		ok, err := e.allowHost(u)
		require.NoError(t, err, u)
		assert.False(t, ok, u)
	}
	ok, err := e.allowHost("https://1.1.1.1/")
	require.NoError(t, err)
	assert.True(t, ok)

	e.proxyIP = netip.MustParseAddr("1.1.1.1").AsSlice()
	ok, err = e.allowHost("https://1.1.1.1/")
	require.NoError(t, err)
	assert.False(t, ok, "proxy ip must be denied")
}
