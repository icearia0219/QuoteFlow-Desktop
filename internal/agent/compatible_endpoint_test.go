package agent

import (
	"context"
	"crypto/tls"
	"errors"
	"net"
	"net/http"
	"net/netip"
	"strings"
	"testing"
)

func TestCompatibleEndpointURL(t *testing.T) {
	for raw, want := range map[string]string{
		" https://API.models.example:443/v1/ ":            "https://api.models.example/v1",
		"https://service.example/":                        "https://service.example",
		"https://api.example/compatible-mode/openai_v1.2": "https://api.example/compatible-mode/openai_v1.2",
		"https://1.1.1.1/v1":                              "https://1.1.1.1/v1",
		"https://[2606:4700:4700::1111]/v1":               "https://[2606:4700:4700::1111]/v1",
	} {
		base, tr, err := compatibleEndpoint(raw)
		if err != nil || base != want {
			t.Fatalf("URL %q returned %q, %v", raw, base, err)
		}
		route := tr.(compatibleRoute)
		if route.pool != compatiblePool || route.target != want+"/chat/completions" {
			t.Fatalf("invalid route for %s", raw)
		}
	}
	if compatiblePool.Proxy != nil || compatiblePool.DialContext == nil || compatiblePool.IdleConnTimeout <= 0 ||
		compatiblePool.TLSClientConfig.InsecureSkipVerify || compatiblePool.TLSClientConfig.MinVersion < tls.VersionTLS12 {
		t.Fatal("unexpected outbound transport settings")
	}
	for _, raw := range []string{
		"", "http://api.example/v1", "https:api.example/v1", "//api.example", "https://user:private-key@api.example",
		"https://api.example?key=private-key", "https://api.example?", "https://api.example#", "https://api.example/#secret",
		"https://api.example:", "https://api.example:0", "https://api.example:80", "https://api.example:0443", "https://api.example:65536",
		"https://api.example/v1/chat/completions", "https://api.example/CHAT/Completions/", "https://api.example/chat/completions/v1",
		"https://api.example/chat%2fcompletions", "https://api.example/../v1", "https://api.example/a//b", "https://api.example/./v1",
		"https://api.example\\path", "https://api.example/space here", "https://api.example/" + strings.Repeat("x", 2048),
		"https://api..example", "https://-api.example", "https://[api.example]", "https://api.example.", "https://internal", "https://K.example",
		"https://localhost", "https://api.LOCALHOST", "https://foo.local", "https://svc.internal", "https://admin.home.arpa",
		"https://127.1", "https://0x7f000001", "https://0177.0.0.1", "https://2130706433", "https://[fe80::1%25en0]",
	} {
		base, tr, err := compatibleEndpoint(raw)
		if err == nil || base != "" || tr != nil || strings.Contains(err.Error(), "private-key") {
			t.Errorf("invalid endpoint accepted or echoed: %q", raw)
		}
	}
}

func TestCompatibleEndpointBlockedRanges(t *testing.T) {
	for _, host := range []string{
		"0.1.2.3", "10.2.3.4", "100.64.0.1", "127.0.0.1", "168.63.129.16", "169.254.169.254", "172.31.0.1", "192.168.1.1",
		"192.0.0.17", "192.0.2.3", "192.88.99.7", "198.18.1.7", "198.51.100.1", "203.0.113.1", "224.0.0.1", "255.255.255.255",
		"::", "::1", "::ffff:10.1.1.1", "::ffff:127.0.0.1", "64:ff9b::a00:1", "64:ff9b:1::1", "2001::123", "2001:db8::1",
		"2002:7f00:1::1", "3fff::1", "fc00::5", "fe80::1", "ff02::1",
	} {
		ip := netip.MustParseAddr(host)
		if compatiblePublicIP(ip) {
			t.Errorf("non-public DNS result accepted %s", host)
		}
		if _, _, err := compatibleEndpoint("https://" + net.JoinHostPort(host, "443") + "/v1"); err == nil {
			t.Errorf("non-public literal accepted %s", host)
		}
	}
}

// No DNS packets or network connections are made by these tests.
type testCompatiblePeer struct {
	net.Conn
	remote *net.TCPAddr
	closed bool
}

func (c *testCompatiblePeer) RemoteAddr() net.Addr { return c.remote }
func (c *testCompatiblePeer) Close() error         { c.closed = true; return nil }

func testCompatibleNetworks() ([]net.Addr, error) {
	return []net.Addr{
		&net.IPNet{IP: net.ParseIP("2a03:bb99:11::2"), Mask: net.CIDRMask(64, 128)},
		&net.IPNet{IP: net.ParseIP("8.8.8.2"), Mask: net.CIDRMask(24, 32)},
	}, nil
}

func TestCompatibleEndpointDNSAndPinnedDial(t *testing.T) {
	pub := netip.MustParseAddr("1.1.1.1")
	private := netip.MustParseAddr("::ffff:192.168.0.1")
	lookups, dials := 0, 0
	results := []netip.Addr{pub}
	d := compatibleDialer{
		networks: testCompatibleNetworks,
		lookup: func(ctx context.Context, network, host string) ([]netip.Addr, error) {
			lookups++
			if _, ok := ctx.Deadline(); !ok || network != "ip" || host != "api.example." {
				t.Fatal("lookup must use the absolute name with a deadline")
			}
			return results, nil
		},
		dial: func(ctx context.Context, network, address string) (net.Conn, error) {
			dials++
			if network != "tcp" || address != "1.1.1.1:443" {
				t.Fatalf("unexpected dial to %s", address)
			}
			return &testCompatiblePeer{remote: net.TCPAddrFromAddrPort(netip.MustParseAddrPort(address))}, nil
		},
	}
	c, err := d.connect(t.Context(), "tcp", "api.example:443")
	if err != nil || lookups != 1 || dials != 1 {
		t.Fatalf("expected one pinned connection: %v", err)
	}
	_ = c.Close()
	badAnswers := [][]netip.Addr{
		{private}, {pub, private}, {private, pub}, nil,
		{pub, netip.MustParseAddr("2a03:bb99:11::1")},
		{netip.MustParseAddr("8.8.8.2")}, {netip.MustParseAddr("8.8.8.8")},
	}
	for _, answer := range badAnswers {
		results = answer
		if _, err = d.connect(t.Context(), "tcp", "api.example:443"); err == nil {
			t.Fatal("accepted rebound, mixed or empty DNS answers")
		}
	}
	if lookups != len(badAnswers)+1 || dials != 1 {
		t.Fatalf("lookups %d, dials %d", lookups, dials)
	}
	for _, address := range []string{"10.0.0.1:443", "api.example:80", "[::1]:443"} {
		if _, err = d.connect(t.Context(), "tcp", address); err == nil {
			t.Fatalf("dialed %s", address)
		}
	}
	if lookups != len(badAnswers)+1 || dials != 1 {
		t.Fatal("invalid literal or port reached network")
	}
}

func TestCompatibleEndpointPeerMustMatch(t *testing.T) {
	for _, peer := range []string{"127.0.0.1:443", "1.1.1.1:443", "[2606:4700:4700::1111]:80"} {
		c := &testCompatiblePeer{remote: net.TCPAddrFromAddrPort(netip.MustParseAddrPort(peer))}
		d := compatibleDialer{networks: testCompatibleNetworks, dial: func(_ context.Context, _, address string) (net.Conn, error) {
			if address != "[2606:4700:4700::1111]:443" {
				t.Errorf("bad IPv6 address %s", address)
			}
			return c, nil
		}}
		if _, err := d.connect(t.Context(), "tcp", "[2606:4700:4700::1111]:443"); err == nil || !c.closed {
			t.Errorf("left mismatched peer %s open", peer)
		}
	}
}

func TestCompatibleEndpointResolutionFailureAndRetry(t *testing.T) {
	answers := []netip.Addr{netip.MustParseAddr("2606:4700:4700::1111"), netip.MustParseAddr("1.1.1.1")}
	lookupErr := errors.New("incomplete resolution")
	dials := 0
	d := compatibleDialer{
		networks: testCompatibleNetworks,
		lookup:   func(context.Context, string, string) ([]netip.Addr, error) { return answers, lookupErr },
		dial: func(_ context.Context, _, address string) (net.Conn, error) {
			dials++
			if dials == 1 {
				return nil, errors.New("no IPv6 route")
			}
			return &testCompatiblePeer{remote: net.TCPAddrFromAddrPort(netip.MustParseAddrPort(address))}, nil
		},
	}
	if _, err := d.connect(t.Context(), "tcp", "api.example:443"); err == nil || dials != 0 {
		t.Fatal("trusted incomplete DNS results")
	}
	lookupErr = nil
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := d.connect(ctx, "tcp", "api.example:443"); !errors.Is(err, context.Canceled) || dials != 0 {
		t.Fatal("dialed after cancellation")
	}
	conn, err := d.connect(t.Context(), "tcp", "api.example:443")
	if err != nil || dials != 2 || conn.RemoteAddr().String() != "1.1.1.1:443" {
		t.Fatalf("did not try the second validated address: %v", err)
	}
	_ = conn.Close()
}

type testCompatiblePool struct{ calls int }

func (p *testCompatiblePool) RoundTrip(req *http.Request) (*http.Response, error) {
	p.calls++
	if req.Body != nil {
		_ = req.Body.Close()
	}
	return &http.Response{Request: req, StatusCode: 307, Header: http.Header{"Location": {req.URL.String()}}, Body: http.NoBody}, nil
}

func TestCompatibleEndpointOnlyOriginalPOST(t *testing.T) {
	base, tr, err := compatibleEndpoint("https://api.example/v1")
	if err != nil {
		t.Fatal(err)
	}
	route := tr.(compatibleRoute)
	pool := new(testCompatiblePool)
	route.pool = pool
	for _, target := range []string{base, base + "/models", "https://second.example/v1/chat/completions", "http://api.example/v1/chat/completions"} {
		req, _ := http.NewRequest("POST", target, nil)
		if _, err := route.RoundTrip(req); err == nil {
			t.Errorf("allowed other target %s", target)
		}
	}
	req, _ := http.NewRequest("GET", route.target, nil)
	if _, err := route.RoundTrip(req); err == nil {
		t.Fatal("allowed GET")
	}
	req.Method, req.Host = "POST", "other.example"
	if _, err := route.RoundTrip(req); err == nil {
		t.Fatal("allowed overridden host")
	}
	if pool.calls != 0 {
		t.Fatal("rejected request reached transport")
	}
	// Even a same-origin redirect is stopped if a caller forgets CheckRedirect.
	client := &http.Client{Transport: route}
	_, err = client.Post(route.target, "application/json", strings.NewReader("{}"))
	if !errors.Is(err, errCompatibleURL) || pool.calls != 1 {
		t.Fatalf("unexpected redirect result %d %v", pool.calls, err)
	}
}
