package engine

import (
	"context"
	"encoding/json"
	"errors"
	"image/png"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func TestValidate(t *testing.T) {
	cases := []struct {
		name, kind, content string
		valid               bool
	}{
		{"typst", "typst", "#let d = json(sys.inputs.data)\n#d.name", true},
		{"html", "html", "<h1>{{.name}}</h1>", true},
		{"unknown", "other", "a document", false},
		{"empty", "typst", "   \n", false},
		{"module", "typst", "#import \"@preview/example:1.0.0\"", false},
		{"computed import", "typst", "#import (\"@preview/\" + \"test:1.0.0\")", false},
		{"eval", "typst", "#eval(sys.inputs.data)", false},
		{"plugin", "typst", "#plugin(\"a.wasm\")", false},
		{"bad HTML template", "html", "<p>{{.name</p>", false},
		{"metadata SSRF", "html", "<img src='http://169.254.169.254/latest/meta-data'>", false},
		{"localhost SSRF", "html", "<img src='http://127.0.0.1:9000/'>", false},
		{"IPv6 SSRF", "html", "<img src='http://[::1]/'>", false},
		{"private SSRF", "html", "<img src='http://10.0.0.1/'>", false},
		{"file URL", "html", "<img src='file:///etc/passwd'>", false},
		{"CSS fetch", "html", "<style>@import 'http://example.com/a.css';</style>", false},
		{"CSS URL", "html", "<div style='background: url(//127.0.0.1/a)'></div>", false},
		{"CSS escaped URL", "html", "<style>div { background: u\\72 l(http://localhost); }</style>", false},
		{"image set", "html", "<style>div { background: image-set('http://localhost/a.png' 1x) }</style>", false},
		{"meta redirect", "html", "<meta http-equiv='refresh' content='0;url=http://localhost'>", false},
		{"script", "html", "<script>fetch('http://localhost')</script>", false},
		{"inline event", "html", "<p onclick='alert(1)'>Hello</p>", false},
		{"iframe", "html", "<iframe src='http://localhost'></iframe>", false},
		{"srcset", "html", "<img srcset='http://localhost/a.png 1x'>", false},
		{"SVG", "html", "<svg><image href='http://localhost'></image></svg>", false},
		{"inline style", "html", "<style>@page { margin: 18mm } td { border: 1px solid #ccc }</style>", true},
	}
	for _, tt := range cases {
		t.Run(tt.name, func(t *testing.T) {
			if err := Validate(tt.kind, tt.content); (err == nil) != tt.valid {
				t.Fatalf("Validate() = %v, want valid=%v", err, tt.valid)
			}
		})
	}
}

func TestRenderRejectsLargeAndInvalidData(t *testing.T) {
	e := New("", 1)
	if _, err := e.Render(context.Background(), "typst", "hello", json.RawMessage(strings.Repeat(" ", MaxPayloadSize))); !errors.Is(err, ErrPayloadTooLarge) {
		t.Fatalf("expected payload size error, got %v", err)
	}
	if _, err := e.Render(context.Background(), "typst", "hello", json.RawMessage("not JSON")); err == nil {
		t.Fatal("invalid JSON accepted")
	}
}

func TestHTMLRendering(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || r.URL.Path != "/forms/chromium/convert/html" {
			t.Errorf("unexpected converter request: %s %s", r.Method, r.URL.Path)
		}
		if err := r.ParseMultipartForm(MaxPayloadSize); err != nil {
			t.Error(err)
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		f, header, err := r.FormFile("files")
		if err != nil {
			t.Error(err)
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		defer f.Close()
		if header.Filename != "index.html" {
			t.Errorf("unexpected upload filename %q", header.Filename)
		}
		content, err := io.ReadAll(f)
		if err != nil {
			t.Error(err)
		}
		want := "<h1>Ім’я &lt;script&gt;</h1><p>4.50</p><ul><li>Робота</li><li>Тест</li></ul>"
		if string(content) != want {
			t.Errorf("rendered HTML = %q, want %q", content, want)
		}
		_, _ = w.Write([]byte("%PDF-1.7\n"))
	}))
	defer server.Close()

	src := "<h1>{{.name}}</h1><p>{{printf \"%.2f\" .price}}</p><ul>{{range .items}}<li>{{.}}</li>{{end}}</ul>"
	data := json.RawMessage(`{"name":"Ім’я <script>","price":4.5,"items":["Робота","Тест"]}`)
	pdf, err := New(server.URL, 1).Render(context.Background(), "html", src, data)
	if err != nil || string(pdf) != "%PDF-1.7\n" {
		t.Fatalf("Render() = %q, %v", pdf, err)
	}
}

func TestDynamicResourcesRejectedBeforeProxy(t *testing.T) {
	var called atomic.Bool
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		called.Store(true)
		w.WriteHeader(http.StatusOK)
	}))
	defer server.Close()
	src := "<img src='{{.source}}'>"
	_, err := New(server.URL, 1).Render(context.Background(), "html", src, json.RawMessage(`{"source":"http://169.254.169.254/" }`))
	if err == nil || called.Load() {
		t.Fatalf("unsafe HTML was forwarded: called=%v, err=%v", called.Load(), err)
	}
}

func TestHTMLTemplateBudget(t *testing.T) {
	items := strings.Repeat("0,", 500) + "0"
	data := json.RawMessage(`{"items":[` + items + `]}`)
	_, err := executeHTML(context.Background(), "{{range .items}}{{range $.items}}{{end}}{{end}}", data)
	if !errors.Is(err, errTemplateBudget) {
		t.Fatalf("expected operation budget error, got %v", err)
	}
}

func TestHTMLTemplateOutputLimit(t *testing.T) {
	data := json.RawMessage(`{"s":"` + strings.Repeat("a", 1024*1024) + `"}`)
	_, err := executeHTML(context.Background(), strings.Repeat("{{.s}}", 6), data)
	if !errors.Is(err, ErrOutputTooLarge) {
		t.Fatalf("expected output limit error, got %v", err)
	}
}

func TestRendererDoesNotFollowRedirects(t *testing.T) {
	var called atomic.Bool
	target := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		called.Store(true)
		w.Write([]byte("%PDF-1.7"))
	}))
	defer target.Close()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, target.URL, http.StatusTemporaryRedirect)
	}))
	defer server.Close()
	if _, err := New(server.URL, 1).Render(context.Background(), "html", "<p>OK</p>", nil); err == nil || called.Load() {
		t.Fatal("renderer followed redirect")
	}
}

func TestRendererCancellation(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	_, err := New("", 1).Render(ctx, "typst", "hello", nil)
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("expected canceled, got %v", err)
	}
}

func TestRendererQueueDeadline(t *testing.T) {
	e := New("", 1)
	e.slots <- struct{}{}
	defer func() { <-e.slots }()
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Millisecond)
	defer cancel()
	if _, err := e.Render(ctx, "typst", "hello", nil); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("expected deadline while queued, got %v", err)
	}
}

func TestWriteQR(t *testing.T) {
	dir := t.TempDir()
	if err := writeQR(dir, json.RawMessage(`{"qr_text":"https://example.com/pay/42"}`)); err != nil {
		t.Fatal(err)
	}
	file, err := os.Open(filepath.Join(dir, "qr.png"))
	if err != nil {
		t.Fatal(err)
	}
	defer file.Close()
	img, err := png.Decode(file)
	if err != nil || img.Bounds().Dx() != 256 || img.Bounds().Dy() != 256 {
		t.Fatalf("invalid QR image: %v", err)
	}
	if err := writeQR(dir, json.RawMessage(`{"qr_text":42}`)); err == nil {
		t.Fatal("non-string QR accepted")
	}
}

func requireTypst(t *testing.T) {
	t.Helper()
	if _, err := exec.LookPath("typst"); err != nil {
		t.Skip("Typst compiler is not installed")
	}
	if runtime.GOOS == "linux" {
		if _, err := exec.LookPath("typst-sandbox"); err != nil {
			t.Skip("Typst sandbox is not installed")
		}
	}
}

func TestTypstRenderAndFilesystemIsolation(t *testing.T) {
	requireTypst(t)
	e := New("", 1)
	pdf, err := e.Render(context.Background(), "typst", "#let d = json(sys.inputs.data)\n#d.name", json.RawMessage(`{"name":"Слава Україні"}`))
	if err != nil || len(pdf) < 500 {
		t.Fatalf("could not render Typst: %v (%d bytes)", err, len(pdf))
	}
	if _, err := e.Render(context.Background(), "typst", `#read("../../etc/passwd")`, nil); err == nil {
		t.Fatal("Typst read outside project root")
	}
	if _, err := e.Render(context.Background(), "typst", `#panic("customer-secret")`, nil); err == nil || strings.Contains(err.Error(), "customer-secret") {
		t.Fatal("Typst leaked diagnostics")
	}
}
