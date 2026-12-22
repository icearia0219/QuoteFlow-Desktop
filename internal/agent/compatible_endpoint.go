package agent

import (
	"context"
	"crypto/tls"
	"errors"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"regexp"
	"strings"
	"time"
)

var (
	errCompatibleURL  = errors.New("请填写可信服务的 HTTPS 公网地址，仅支持 443 端口，可含 /v1 前缀。请移除凭证、查询参数和 /chat/completions")
	errCompatiblePeer = errors.New("模型服务的连接地址未通过公网校验")
	compatibleDomain  = regexp.MustCompile("^(?:[a-z0-9](?:[a-z0-9-]{0,61}[a-z0-9])?\\.)+(?:[a-z]{2,63}|xn--[a-z0-9-]{1,58}[a-z0-9])$")
	compatiblePath    = regexp.MustCompile("^(?:/[A-Za-z0-9._~-]+)*$")
)

// Validate the configured URL without making a request. DNS is checked when
// each new connection is opened, never trusted from a prior settings check.
func compatibleEndpoint(raw string) (string, http.RoundTripper, error) {
	raw = strings.TrimSpace(raw)
	if len(raw) > 2048 || strings.ContainsAny(raw, "\\%?#") || strings.IndexFunc(raw, func(r rune) bool { return r > 126 }) >= 0 {
		return "", nil, errCompatibleURL
	}
	u, err := url.Parse(raw)
	if err != nil || u.Scheme != "https" || u.User != nil || u.Host == "" || u.Opaque != "" {
		return "", nil, errCompatibleURL
	}
	host := strings.ToLower(u.Hostname())
	authority := host
	if ip, e := netip.ParseAddr(host); e == nil {
		if !compatiblePublicIP(ip) || ip.Is4In6() {
			return "", nil, errCompatibleURL
		}
		if ip.Is6() {
			authority = "[" + host + "]"
		}
	} else {
		if len(host) > 253 || !compatibleDomain.MatchString(host) {
			return "", nil, errCompatibleURL
		}
		for _, suffix := range []string{".localhost", ".local", ".localdomain", ".internal", ".lan", ".home.arpa"} {
			if strings.HasSuffix(host, suffix) {
				return "", nil, errCompatibleURL
			}
		}
	}
	if actual := strings.ToLower(u.Host); actual != authority && actual != authority+":443" {
		return "", nil, errCompatibleURL
	}
	path := strings.TrimSuffix(u.Path, "/")
	if !compatiblePath.MatchString(path) || strings.Contains(path+"/", "/./") ||
		strings.Contains(path+"/", "/../") || strings.Contains(strings.ToLower(path)+"/", "/chat/completions/") {
		return "", nil, errCompatibleURL
	}
	base := "https://" + authority + path
	return base, compatibleRoute{base + "/chat/completions", compatiblePool}, nil
}

// One small immutable guard per configuration. The bounded connection pool
// is shared; the original hostname remains intact for SNI and certificate checks.
type compatibleRoute struct {
	target string
	pool   http.RoundTripper
}

func (r compatibleRoute) RoundTrip(req *http.Request) (*http.Response, error) {
	if req.Response != nil || req.Method != http.MethodPost || req.URL == nil ||
		req.URL.Opaque != "" || req.URL.String() != r.target || (req.Host != "" && req.Host != req.URL.Host) {
		if req.Body != nil {
			_ = req.Body.Close()
		}
		return nil, errCompatibleURL
	}
	return r.pool.RoundTrip(req)
}

var compatiblePool = &http.Transport{
	Proxy: nil, // Deliberately ignore environment proxy settings.
	DialContext: compatibleDialer{
		lookup:   net.DefaultResolver.LookupNetIP,
		networks: net.InterfaceAddrs,
		dial:     (&net.Dialer{Timeout: 4 * time.Second}).DialContext,
	}.connect,
	TLSClientConfig:       &tls.Config{MinVersion: tls.VersionTLS12},
	ForceAttemptHTTP2:     true,
	TLSHandshakeTimeout:   8 * time.Second,
	ResponseHeaderTimeout: 22 * time.Second,
	MaxIdleConns:          24,
	MaxIdleConnsPerHost:   4,
	IdleConnTimeout:       45 * time.Second,
}

// IsGlobalUnicast includes documentation, benchmarking and shared address
// space. Exclude special-purpose and transition ranges as well as private IPs.
// https://www.iana.org/assignments/iana-ipv4-special-registry/
// https://www.iana.org/assignments/iana-ipv6-special-registry/
var compatibleExcluded = []netip.Prefix{
	netip.MustParsePrefix("0.0.0.0/8"), netip.MustParsePrefix("100.64.0.0/10"),
	netip.MustParsePrefix("168.63.129.16/32"), // Azure platform virtual address.
	netip.MustParsePrefix("192.0.0.0/24"), netip.MustParsePrefix("192.0.2.0/24"),
	netip.MustParsePrefix("192.88.99.0/24"), netip.MustParsePrefix("198.18.0.0/15"),
	netip.MustParsePrefix("198.51.100.0/24"), netip.MustParsePrefix("203.0.113.0/24"),
	netip.MustParsePrefix("240.0.0.0/4"), netip.MustParsePrefix("2001::/23"),
	netip.MustParsePrefix("2001:db8::/32"), netip.MustParsePrefix("2002::/16"),
	netip.MustParsePrefix("3fff::/20"),
}
var compatibleIPv6 = netip.MustParsePrefix("2000::/3")

func compatiblePublicIP(ip netip.Addr) bool {
	if ip.Zone() != "" {
		return false
	}
	ip = ip.Unmap()
	if !ip.IsGlobalUnicast() || ip.IsPrivate() || (ip.Is6() && !compatibleIPv6.Contains(ip)) {
		return false
	}
	for _, prefix := range compatibleExcluded {
		if prefix.Contains(ip) {
			return false
		}
	}
	return true
}

type compatibleDialer struct {
	lookup   func(context.Context, string, string) ([]netip.Addr, error)
	networks func() ([]net.Addr, error)
	dial     func(context.Context, string, string) (net.Conn, error)
}

func (d compatibleDialer) connect(ctx context.Context, network, address string) (net.Conn, error) {
	host, port, err := net.SplitHostPort(address)
	if err != nil || network != "tcp" || port != "443" || host == "" {
		return nil, errCompatiblePeer
	}
	ctx, cancel := context.WithTimeout(ctx, 8*time.Second)
	defer cancel()
	ip, parseErr := netip.ParseAddr(host)
	ips := []netip.Addr{ip}
	if parseErr != nil {
		// A trailing dot prevents local resolver search domains from rewriting the name.
		ips, err = d.lookup(ctx, "ip", host+".")
		if err != nil || len(ips) == 0 {
			return nil, errCompatiblePeer
		}
	}
	// Even a globally routed IPv6 network can be directly attached to this
	// machine. Recheck interfaces on each new connection (Wi-Fi/VPN changes).
	networks, err := d.networks()
	if err != nil {
		return nil, errCompatiblePeer
	}
	// Reject mixed public/private answers before opening any socket.
	for _, addr := range ips {
		if !compatiblePublicIP(addr) {
			return nil, errCompatiblePeer
		}
		for _, local := range networks {
			if subnet, ok := local.(*net.IPNet); ok && subnet.Contains(net.IP(addr.Unmap().AsSlice())) {
				return nil, errCompatiblePeer
			}
		}
	}
	for _, addr := range ips {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		// Dial only the approved numeric address. No second hostname lookup.
		want := netip.AddrPortFrom(addr.Unmap(), 443)
		conn, err := d.dial(ctx, network, want.String())
		if err != nil {
			continue
		}
		peer, ok := conn.RemoteAddr().(*net.TCPAddr)
		if !ok || peer.AddrPort().Addr().Unmap() != want.Addr() || peer.Port != 443 {
			_ = conn.Close()
			return nil, errCompatiblePeer
		}
		return conn, nil
	}
	return nil, errCompatiblePeer
}
