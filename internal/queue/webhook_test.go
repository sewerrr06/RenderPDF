package queue

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"net/http"
	"net/netip"
	"strings"
	"testing"

	"github.com/redis/go-redis/v9"
)

func TestValidateWebhook(t *testing.T) {
	for _, raw := range []string{
		"", "https://example.com/hooks",
		"https://8.8.8.8:443/", "https://[2606:4700:4700::1111]/",
	} {
		if err := ValidateWebhook(raw); err != nil {
			t.Errorf("%q: %v", raw, err)
		}
	}
	for _, raw := range []string{
		"http://example.org:80/events", "file:///etc/passwd", "//example.com", "http://example.com:8080",
		"http://example.com:443/", "https://user@example.com/", "https://example.com/#fragment",
		"http://localhost", "http://LOCALHOST.", "http://service.internal",
		"http://localhost.localdomain", "http://169.254.169.254/",
		"http://127.0.0.1", "http://127.0.0.1.", "http://127.1", "http://2130706433/",
		"http://10.1.2.3/", "http://192.168.0.1/", "http://172.16.0.1/",
		"http://100.100.100.200/", "http://198.18.0.1/", "http://[::1]/",
		"http://[::ffff:127.0.0.1]/", "http://[fe80::1%25en0]/",
		"http://[fd00::1]/", "http://[64:ff9b::a9fe:a9fe]/",
	} {
		if err := ValidateWebhook(raw); err == nil {
			t.Errorf("accepted unsafe webhook %q", raw)
		}
	}
}

func TestResolvePublicIPs(t *testing.T) {
	public := netip.MustParseAddr("8.8.8.8")
	private := netip.MustParseAddr("192.168.0.1")
	lookup := func(ctx context.Context, network, host string) ([]netip.Addr, error) {
		if network != "ip" || host != "example.com." {
			t.Fatalf("unexpected lookup %q %q", network, host)
		}
		return []netip.Addr{public}, nil
	}
	got, err := resolvePublicIPs(context.Background(), "example.com", lookup)
	if err != nil || len(got) != 1 || got[0] != public {
		t.Fatalf("resolve public: %v %v", got, err)
	}
	for _, answers := range [][]netip.Addr{{private}, {public, private}, {}} {
		_, err := resolvePublicIPs(context.Background(), "example.com",
			func(context.Context, string, string) ([]netip.Addr, error) {
				return answers, nil
			})
		if err == nil {
			t.Errorf("accepted unsafe DNS answer: %v", answers)
		}
	}
	if _, err := resolvePublicIPs(context.Background(), "169.254.169.254", lookup); err == nil {
		t.Fatal("metadata IP was accepted")
	}
}

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(req *http.Request) (*http.Response, error) {
	return f(req)
}

func TestWebhookSignatureAndRedirect(t *testing.T) {
	client := redis.NewClient(&redis.Options{})
	defer client.Close()
	q := New(client, "test-secret", "test-secret")
	if err := q.httpClient.CheckRedirect(nil, nil); !errors.Is(err, http.ErrUseLastResponse) {
		t.Fatal("webhook redirects must be disabled")
	}

	q.httpClient.Transport = roundTripFunc(func(req *http.Request) (*http.Response, error) {
		payload, err := io.ReadAll(req.Body)
		if err != nil {
			return nil, err
		}
		const expected = `{"job_id":"abc","status":"completed","url":"https://files.example.org/pdf"}`
		if string(payload) != expected || req.Method != http.MethodPost || req.Header.Get("Content-Type") != "application/json" {
			t.Fatalf("unexpected callback request %s %s", req.Method, payload)
		}
		mac := hmac.New(sha256.New, []byte("test-secret"))
		mac.Write(payload)
		if sig := req.Header.Get("X-RenderPDF-Signature"); sig != "sha256="+hex.EncodeToString(mac.Sum(nil)) {
			t.Fatal("invalid webhook signature")
		}
		return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader("ok")), Header: http.Header{}}, nil
	})
	if err := q.sendWebhook(context.Background(), delivery{
		Webhook: "https://example.org/hook", JobID: "abc", Status: "completed", URL: "https://files.example.org/pdf",
	}); err != nil {
		t.Fatal(err)
	}
}

func TestWorkspaceSigningKeys(t *testing.T) {
	client := redis.NewClient(&redis.Options{})
	defer client.Close()
	q := New(client, "encryption", "signing").WithOwner("owner")
	if q.SigningKey("owner") != "signing" || q.SigningKey("one") == q.SigningKey("two") || q.SigningKey("one") == "signing" {
		t.Fatal("signing credentials are not isolated")
	}
}
