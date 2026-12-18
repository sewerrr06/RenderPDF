package queue

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"strings"
	"time"
)

var deniedIPv4 = []netip.Prefix{
	netip.MustParsePrefix("0.0.0.0/8"),
	netip.MustParsePrefix("10.0.0.0/8"),
	netip.MustParsePrefix("100.64.0.0/10"),
	netip.MustParsePrefix("127.0.0.0/8"),
	netip.MustParsePrefix("169.254.0.0/16"),
	netip.MustParsePrefix("172.16.0.0/12"),
	netip.MustParsePrefix("192.0.0.0/24"),
	netip.MustParsePrefix("192.0.2.0/24"),
	netip.MustParsePrefix("192.88.99.0/24"),
	netip.MustParsePrefix("192.168.0.0/16"),
	netip.MustParsePrefix("198.18.0.0/15"),
	netip.MustParsePrefix("198.51.100.0/24"),
	netip.MustParsePrefix("203.0.113.0/24"),
	netip.MustParsePrefix("224.0.0.0/4"),
	netip.MustParsePrefix("240.0.0.0/4"),
}

var globalIPv6 = netip.MustParsePrefix("2000::/3")

var deniedIPv6 = []netip.Prefix{
	netip.MustParsePrefix("2001::/23"),
	netip.MustParsePrefix("2001:db8::/32"),
	netip.MustParsePrefix("2002::/16"),
	netip.MustParsePrefix("3fff::/20"),
}

func publicIP(ip netip.Addr) bool {
	if !ip.IsValid() || ip.Zone() != "" {
		return false
	}
	ip = ip.Unmap()
	if !ip.IsGlobalUnicast() || ip.IsPrivate() {
		return false
	}
	blocked := deniedIPv4
	if !ip.Is4() {
		if !globalIPv6.Contains(ip) {
			return false
		}
		blocked = deniedIPv6
	}
	for _, prefix := range blocked {
		if prefix.Contains(ip) {
			return false
		}
	}
	return true
}

func publicHostname(host string) bool {
	host = strings.ToLower(strings.TrimSuffix(host, "."))
	if len(host) > 253 || !strings.Contains(host, ".") {
		return false
	}
	for _, suffix := range []string{".localhost", ".local", ".localdomain", ".internal", ".home.arpa", ".test", ".invalid", ".example", ".onion"} {
		if strings.HasSuffix(host, suffix) {
			return false
		}
	}
	labels := strings.Split(host, ".")
	// Numeric TLDs are invalid DNS hostnames and can disguise IPv4 literals.
	if strings.Trim(labels[len(labels)-1], "0123456789") == "" {
		return false
	}
	for _, label := range labels {
		if len(label) == 0 || len(label) > 63 || label[0] == '-' || label[len(label)-1] == '-' {
			return false
		}
		for _, ch := range label {
			if (ch < 'a' || ch > 'z') && (ch < '0' || ch > '9') && ch != '-' {
				return false
			}
		}
	}
	return true
}

// ValidateWebhook validates the URL without making a DNS request. The actual
// dial resolves, validates, and pins each address to protect against rebinding.
func ValidateWebhook(raw string) error {
	if raw == "" {
		return nil
	}
	u, err := url.Parse(raw)
	if err != nil || u.Host == "" || u.User != nil || u.Fragment != "" || u.Opaque != "" {
		return errors.New("invalid webhook URL")
	}
	if u.Scheme != "https" {
		return errors.New("webhook URL must use HTTPS")
	}
	port := u.Port()
	if strings.HasSuffix(u.Host, ":") ||
		(port != "" && port != "443") {
		return errors.New("webhook URL must use the default HTTPS port")
	}
	host := u.Hostname()
	if ip, err := netip.ParseAddr(host); err == nil {
		if !publicIP(ip) {
			return errors.New("webhook IP must be publicly routable")
		}
	} else if !publicHostname(host) {
		return errors.New("invalid webhook hostname")
	}
	return nil
}

type lookupIPs func(context.Context, string, string) ([]netip.Addr, error)

// Resolve DNS only once per connection and reject mixed public/private results.
// A fully qualified lookup avoids DNS search-suffix expansion.
func resolvePublicIPs(ctx context.Context, host string, lookup lookupIPs) ([]netip.Addr, error) {
	if ip, err := netip.ParseAddr(host); err == nil {
		if !publicIP(ip) {
			return nil, errors.New("blocked webhook IP")
		}
		return []netip.Addr{ip.Unmap()}, nil
	}
	if !publicHostname(host) {
		return nil, errors.New("blocked webhook hostname")
	}
	ips, err := lookup(ctx, "ip", strings.TrimSuffix(host, ".")+".")
	if err != nil || len(ips) == 0 {
		return nil, errors.New("webhook DNS resolution failed")
	}
	for _, ip := range ips {
		if !publicIP(ip) {
			return nil, errors.New("webhook DNS resolved to a blocked IP")
		}
	}
	return ips, nil
}

func webhookClient() *http.Client {
	dialer := &net.Dialer{Timeout: 4 * time.Second, KeepAlive: 30 * time.Second}
	transport := &http.Transport{
		DialContext: func(ctx context.Context, network, addr string) (net.Conn, error) {
			host, port, err := net.SplitHostPort(addr)
			if err != nil || port != "443" {
				return nil, errors.New("invalid webhook destination")
			}
			ips, err := resolvePublicIPs(ctx, host, net.DefaultResolver.LookupNetIP)
			if err != nil {
				return nil, err
			}
			for _, ip := range ips {
				conn, err := dialer.DialContext(ctx, network, net.JoinHostPort(ip.Unmap().String(), port))
				if err == nil {
					return conn, nil
				}
				if ctx.Err() != nil {
					return nil, ctx.Err()
				}
			}
			return nil, errors.New("webhook connection failed")
		},
		TLSHandshakeTimeout:    4 * time.Second,
		ResponseHeaderTimeout:  5 * time.Second,
		IdleConnTimeout:        30 * time.Second,
		MaxIdleConns:           32,
		MaxIdleConnsPerHost:    2,
		MaxResponseHeaderBytes: 16 * 1024,
	}
	return &http.Client{
		Transport: transport,
		Timeout:   10 * time.Second,
		CheckRedirect: func(_ *http.Request, _ []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}
}

// SigningKey derives a distinct callback credential for each provisioned tenant.
func (q *Queue) SigningKey(workspace string) string {
	if workspace == "" || workspace == q.owner {
		return string(q.secret)
	}
	mac := hmac.New(sha256.New, q.secret)
	mac.Write([]byte("renderpdf tenant:" + workspace))
	return hex.EncodeToString(mac.Sum(nil))
}
func (q *Queue) WithOwner(id string) *Queue { q.owner = id; return q }

func (q *Queue) sendWebhook(ctx context.Context, delivery delivery) error {
	if err := ValidateWebhook(delivery.Webhook); err != nil {
		return err
	}
	// Use a stable body without internal destination or rendering inputs.
	body, err := json.Marshal(struct {
		JobID  string `json:"job_id"`
		Status string `json:"status"`
		URL    string `json:"url,omitempty"`
	}{delivery.JobID, delivery.Status, delivery.URL})
	if err != nil {
		return err
	}
	mac := hmac.New(sha256.New, []byte(q.SigningKey(delivery.Workspace)))
	_, _ = mac.Write(body)
	signature := "sha256=" + hex.EncodeToString(mac.Sum(nil))

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, delivery.Webhook, bytes.NewReader(body))
	if err != nil {
		return errors.New("create webhook request failed")
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-RenderPDF-Signature", signature)
	resp, err := q.httpClient.Do(req)
	if err != nil {
		return errors.New("webhook request failed")
	}
	defer resp.Body.Close()
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4096))
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return fmt.Errorf("webhook responded with status %d", resp.StatusCode)
	}
	return nil
}
