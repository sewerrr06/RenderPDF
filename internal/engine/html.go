package engine

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"html/template"
	"io"
	"mime/multipart"
	"net/http"
	"net/url"
	"strings"
	"text/template/parse"
)

const maxTemplateSteps = 200000

var errTemplateBudget = errors.New("HTML template execution exceeded the operation limit")

// parseHTML installs a lightweight execution checkpoint. Every executed
// template statement, conditional branch, and loop iteration consumes a step,
// including branches that produce no output.
func parseHTML(content string, tick func() (bool, error)) (*template.Template, error) {
	if tick == nil {
		tick = func() (bool, error) { return false, nil }
	}
	funcs := template.FuncMap{"renderpdfTick": tick}
	tmpl, err := template.New("document").Funcs(funcs).Option("missingkey=error").Parse(content)
	if err != nil {
		return nil, errors.New("invalid HTML template syntax")
	}
	marker, err := template.New("checkpoint").Funcs(funcs).Parse("{{ if renderpdfTick }}{{ end }}")
	if err != nil {
		return nil, errors.New("could not initialize HTML template")
	}
	node := marker.Tree.Root.Nodes[0]
	for _, part := range tmpl.Templates() {
		if part.Tree != nil {
			instrumentList(part.Tree.Root, node)
		}
	}
	return tmpl, nil
}

func instrumentList(list *parse.ListNode, checkpoint parse.Node) {
	if list == nil {
		return
	}
	if len(list.Nodes) == 0 {
		list.Nodes = []parse.Node{checkpoint.Copy()}
		return
	}
	nodes := make([]parse.Node, 0, 2*len(list.Nodes))
	for _, node := range list.Nodes {
		switch branch := node.(type) {
		case *parse.IfNode:
			instrumentList(branch.List, checkpoint)
			instrumentList(branch.ElseList, checkpoint)
		case *parse.RangeNode:
			instrumentList(branch.List, checkpoint)
			instrumentList(branch.ElseList, checkpoint)
		case *parse.WithNode:
			instrumentList(branch.List, checkpoint)
			instrumentList(branch.ElseList, checkpoint)
		}
		nodes = append(nodes, checkpoint.Copy(), node)
	}
	list.Nodes = nodes
}

type boundedBuffer struct {
	bytes.Buffer
	ctx context.Context
}

func (b *boundedBuffer) Write(p []byte) (int, error) {
	if err := b.ctx.Err(); err != nil {
		return 0, err
	}
	if len(p) > MaxPayloadSize-b.Len() {
		return 0, ErrOutputTooLarge
	}
	return b.Buffer.Write(p)
}

func (b *boundedBuffer) WriteString(s string) (int, error) {
	if err := b.ctx.Err(); err != nil {
		return 0, err
	}
	if len(s) > MaxPayloadSize-b.Len() {
		return 0, ErrOutputTooLarge
	}
	return b.Buffer.WriteString(s)
}

func executeHTML(ctx context.Context, content string, data json.RawMessage) ([]byte, error) {
	steps := 0
	tmpl, err := parseHTML(content, func() (bool, error) {
		if err := ctx.Err(); err != nil {
			return false, err
		}
		steps++
		if steps > maxTemplateSteps {
			return false, errTemplateBudget
		}
		return false, nil
	})
	if err != nil {
		return nil, err
	}
	var value any
	if err := json.Unmarshal(data, &value); err != nil {
		return nil, errors.New("could not decode HTML render data")
	}
	out := &boundedBuffer{ctx: ctx}
	if err := tmpl.Execute(out, value); err != nil {
		switch {
		case ctx.Err() != nil:
			return nil, ctx.Err()
		case errors.Is(err, ErrOutputTooLarge):
			return nil, ErrOutputTooLarge
		case errors.Is(err, errTemplateBudget):
			return nil, errTemplateBudget
		default:
			return nil, errors.New("HTML template execution failed")
		}
	}
	if err := inspectHTML(out.String(), false); err != nil {
		return nil, err
	}
	return out.Bytes(), nil
}

func (e *Engine) renderHTML(ctx context.Context, content string, data json.RawMessage) ([]byte, error) {
	endpoint, err := url.Parse(e.gotenbergURL)
	if err != nil || endpoint.Host == "" || endpoint.User != nil ||
		(endpoint.Scheme != "http" && endpoint.Scheme != "https") ||
		endpoint.RawQuery != "" || endpoint.Fragment != "" {
		return nil, errors.New("HTML rendering service is unavailable")
	}
	endpoint.Path = strings.TrimRight(endpoint.Path, "/") + "/forms/chromium/convert/html"
	html, err := executeHTML(ctx, content, data)
	if err != nil {
		return nil, err
	}
	var body bytes.Buffer
	writer := multipart.NewWriter(&body)
	part, err := writer.CreateFormFile("files", "index.html")
	if err != nil {
		return nil, errors.New("could not prepare HTML rendering request")
	}
	if _, err := part.Write(html); err != nil {
		return nil, errors.New("could not prepare HTML rendering request")
	}
	if err := writer.Close(); err != nil {
		return nil, errors.New("could not prepare HTML rendering request")
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint.String(), &body)
	if err != nil {
		return nil, errors.New("could not initialize HTML rendering request")
	}
	req.Header.Set("Content-Type", writer.FormDataContentType())
	resp, err := e.client.Do(req)
	if err != nil {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		return nil, errors.New("HTML rendering service request failed")
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("HTML rendering service returned status %d", resp.StatusCode)
	}
	pdf, err := io.ReadAll(io.LimitReader(resp.Body, MaxPDFSize+1))
	if err != nil {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		return nil, errors.New("could not read HTML renderer response")
	}
	return checkPDF(pdf)
}
