package extras

import (
	"context"
	"errors"
	"net"
	"net/http"
	"net/url"
	"strings"
	"syscall"
	"time"
)

// ErrBadURL is returned for an address the block will not call.
var ErrBadURL = errors.New("the address must be an http or https URL, without user name or password")

// CheckURL validates an address the server will call (voice provider, webhook).
func CheckURL(raw string) (*url.URL, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" || len(raw) > 2048 || strings.ContainsAny(raw, " \t\r\n\x00") {
		return nil, ErrBadURL
	}
	u, err := url.Parse(raw)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" || u.User != nil || u.Hostname() == "" {
		return nil, ErrBadURL
	}
	if ip := net.ParseIP(u.Hostname()); ip != nil && blockedIP(ip) {
		return nil, errors.New("that address is not allowed (link-local or cloud metadata)")
	}
	return u, nil
}

// blockedIP: link-local (cloud metadata lives there), multicast and unspecified
// addresses are never called. Local and private ones are allowed on purpose:
// a voice server or an automation on this computer or network is common.
func blockedIP(ip net.IP) bool {
	return ip.IsLinkLocalUnicast() || ip.IsLinkLocalMulticast() || ip.IsInterfaceLocalMulticast() || ip.IsMulticast() || ip.IsUnspecified()
}

// privateIP: this computer and the local networks (loopback, private,
// carrier-grade NAT, unique-local), refused for what a phone sets up.
func privateIP(ip net.IP) bool {
	if ip.IsLoopback() || ip.IsPrivate() {
		return true
	}
	if v4 := ip.To4(); v4 != nil {
		return v4[0] == 0 || v4[0] == 100 && v4[1]&0xc0 == 64 || v4[0] == 192 && v4[1] == 0 && v4[2] == 0
	}
	return false
}

type remoteKey struct{}

// FromRemote marks a request that came through the tunnel (a paired phone):
// what it sets up, and what it calls, may not reach this computer or its network.
func FromRemote(ctx context.Context) context.Context {
	return context.WithValue(ctx, remoteKey{}, true)
}

func isRemote(ctx context.Context) bool { v, _ := ctx.Value(remoteKey{}).(bool); return v }

// ErrLocalURL is returned for an address on this computer or its network set from a phone.
var ErrLocalURL = errors.New("from a phone the address may not be on this computer or its local network")

// CheckPublicURL is CheckURL that also refuses this computer and the local
// networks, by address or by what the name resolves to now (the client
// checks again when it connects).
func CheckPublicURL(ctx context.Context, raw string) (*url.URL, error) {
	u, err := CheckURL(raw)
	if err != nil {
		return nil, err
	}
	host := strings.ToLower(strings.TrimSuffix(u.Hostname(), "."))
	if host == "localhost" || strings.HasSuffix(host, ".localhost") {
		return nil, ErrLocalURL
	}
	if ip := net.ParseIP(host); ip != nil {
		if privateIP(ip) {
			return nil, ErrLocalURL
		}
		return u, nil
	}
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	addrs, err := net.DefaultResolver.LookupIPAddr(ctx, host)
	if err != nil {
		return nil, errors.New("the address's name cannot be resolved")
	}
	for _, a := range addrs {
		if privateIP(a.IP) || blockedIP(a.IP) {
			return nil, ErrLocalURL
		}
	}
	return u, nil
}

// PublicClient is SafeClient that also refuses this computer and the local
// networks when it connects.
func PublicClient(timeout time.Duration) *http.Client {
	return client(timeout, func(ip net.IP) bool { return blockedIP(ip) || privateIP(ip) })
}

// SafeClient is an HTTP client that refuses blocked addresses also after DNS
// (a name that resolves to the metadata address) and never follows redirects.
func SafeClient(timeout time.Duration) *http.Client { return client(timeout, blockedIP) }

func client(timeout time.Duration, refused func(net.IP) bool) *http.Client {
	dialer := &net.Dialer{Timeout: 10 * time.Second, Control: func(network, address string, _ syscall.RawConn) error {
		host, _, err := net.SplitHostPort(address)
		if err != nil {
			return err
		}
		if ip := net.ParseIP(host); ip == nil || refused(ip) {
			return errors.New("address not allowed")
		}
		return nil
	}}
	tr := &http.Transport{
		Proxy:                 nil,
		DialContext:           func(ctx context.Context, n, a string) (net.Conn, error) { return dialer.DialContext(ctx, n, a) },
		TLSHandshakeTimeout:   10 * time.Second,
		ResponseHeaderTimeout: timeout,
		MaxIdleConns:          4,
		IdleConnTimeout:       30 * time.Second,
	}
	return &http.Client{Timeout: timeout, Transport: tr, CheckRedirect: func(*http.Request, []*http.Request) error {
		return http.ErrUseLastResponse
	}}
}
