// Package engine renders untrusted document templates with bounded resource use.
package engine

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"time"
	"unicode/utf8"
)

const (
	MaxPayloadSize = 5 * 1024 * 1024
	MaxPDFSize     = 25 * 1024 * 1024
	typstTimeout   = 5 * time.Second
	htmlTimeout    = 15 * time.Second
)

var (
	ErrPayloadTooLarge = errors.New("render input exceeds 5 MiB")
	ErrOutputTooLarge  = errors.New("render output exceeds the size limit")
)

// Engine bounds concurrent renderer processes and HTTP operations.
type Engine struct {
	gotenbergURL string
	slots        chan struct{}
	client       *http.Client
}

func New(gotenbergURL string, concurrency int) *Engine {
	if concurrency < 1 {
		concurrency = 1
	}
	transport := http.DefaultTransport.(*http.Transport).Clone()
	transport.Proxy = nil
	return &Engine{
		gotenbergURL: gotenbergURL,
		slots:        make(chan struct{}, concurrency),
		client: &http.Client{
			Transport: transport,
			CheckRedirect: func(_ *http.Request, _ []*http.Request) error {
				return http.ErrUseLastResponse
			},
		},
	}
}

// Validate checks template size, mode and security restrictions before storage.
func Validate(kind, content string) error {
	if len(content) > MaxPayloadSize {
		return ErrPayloadTooLarge
	}
	if len(bytes.TrimSpace([]byte(content))) == 0 || !utf8.ValidString(content) {
		return errors.New("template must contain valid UTF-8 text")
	}
	switch kind {
	case "typst":
		return validateTypst(content)
	case "html":
		if _, err := parseHTML(content, nil); err != nil {
			return err
		}
		return inspectHTML(content, true)
	default:
		return fmt.Errorf("unsupported rendering engine %q", kind)
	}
}

// Render returns a PDF. JSON data and source are kept only for this request.
func (e *Engine) Render(ctx context.Context, kind, content string, data json.RawMessage) ([]byte, error) {
	if len(content)+len(data) > MaxPayloadSize {
		return nil, ErrPayloadTooLarge
	}
	if err := Validate(kind, content); err != nil {
		return nil, err
	}
	if len(data) == 0 {
		data = json.RawMessage("{}")
	}
	if !utf8.Valid(data) || !json.Valid(data) {
		return nil, errors.New("render data must be valid JSON")
	}
	timeout := typstTimeout
	if kind == "html" {
		timeout = htmlTimeout
	}
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	select {
	case e.slots <- struct{}{}:
		defer func() { <-e.slots }()
	case <-ctx.Done():
		return nil, ctx.Err()
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if kind == "typst" {
		return renderTypst(ctx, content, data)
	}
	return e.renderHTML(ctx, content, data)
}

func checkPDF(pdf []byte) ([]byte, error) {
	if len(pdf) > MaxPDFSize {
		return nil, ErrOutputTooLarge
	}
	if !bytes.HasPrefix(pdf, []byte("%PDF-")) {
		return nil, errors.New("renderer did not return a PDF")
	}
	return pdf, nil
}
