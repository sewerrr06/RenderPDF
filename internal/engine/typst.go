package engine

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"

	qrcode "github.com/skip2/go-qrcode"
)

// The server accepts self-contained documents. Prevent loading modules or
// invoking dynamically evaluated code and WASM plugins. The isolated root and
// network sandbox also apply to every compilation.
var forbiddenTypst = regexp.MustCompile(`(^|[^\pL\pN_-])(import|include|eval|plugin)([^\pL\pN_-]|$)`)

func validateTypst(content string) error {
	if forbiddenTypst.MatchString(content) {
		return errors.New("Typst templates must be self-contained; modules, dynamic evaluation and plugins are disabled")
	}
	return nil
}

func renderTypst(ctx context.Context, content string, data json.RawMessage) ([]byte, error) {
	dir, err := os.MkdirTemp("", "renderpdf-")
	if err != nil {
		return nil, errors.New("could not create render directory")
	}
	defer os.RemoveAll(dir)

	for name, contents := range map[string][]byte{
		"document.typ": []byte(content),
		"data.json":    data,
	} {
		if err := os.WriteFile(filepath.Join(dir, name), contents, 0600); err != nil {
			return nil, errors.New("could not prepare Typst inputs")
		}
	}
	if err := writeQR(dir, data); err != nil {
		return nil, err
	}

	binary, err := exec.LookPath("typst")
	if err != nil {
		return nil, errors.New("Typst executable is unavailable")
	}
	args := []string{
		"compile", "--root", dir, "--input", "data=data.json",
		"--package-path", filepath.Join(dir, "packages"),
		"--package-cache-path", filepath.Join(dir, "packages-cache"),
		"--diagnostic-format", "short", "--jobs", "1",
		"document.typ", "document.pdf",
	}
	cmd, err := sandboxCommand(ctx, binary, args)
	if err != nil {
		return nil, err
	}
	cmd.Dir = dir
	// Do not give the renderer service credentials or a shared HOME.
	cmd.Env = []string{
		"HOME=" + dir,
		"XDG_CACHE_HOME=" + dir,
		"XDG_DATA_HOME=" + dir,
		"PATH=/usr/local/bin:/usr/bin:/bin",
		"LANG=C.UTF-8",
	}
	// Compiler diagnostics can include customer data, so they must not be
	// surfaced to shared logs or persisted as job failure messages.
	cmd.Stderr = io.Discard
	cmd.Stdout = io.Discard
	if err := cmd.Run(); err != nil {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		return nil, errors.New("Typst compilation failed")
	}
	file, err := os.Open(filepath.Join(dir, "document.pdf"))
	if err != nil {
		return nil, errors.New("could not read Typst output")
	}
	defer file.Close()
	pdf, err := io.ReadAll(io.LimitReader(file, MaxPDFSize+1))
	if err != nil {
		return nil, errors.New("could not read Typst output")
	}
	return checkPDF(pdf)
}

func sandboxCommand(ctx context.Context, binary string, args []string) (*exec.Cmd, error) {
	switch runtime.GOOS {
	case "linux":
		sandbox, err := exec.LookPath("typst-sandbox")
		if err != nil {
			return nil, errors.New("required Typst sandbox is unavailable")
		}
		return exec.CommandContext(ctx, sandbox, append([]string{binary}, args...)...), nil
	case "darwin":
		const profile = "(version 1)(allow default)(deny network*)"
		return exec.CommandContext(ctx, "/usr/bin/sandbox-exec", append([]string{"-p", profile, binary}, args...)...), nil
	default:
		return nil, errors.New("no supported Typst sandbox on this operating system")
	}
}

// The optional top-level qr_text field produces the local qr.png asset.
func writeQR(dir string, data json.RawMessage) error {
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(data, &fields); err != nil {
		// Arrays and other valid JSON values do not define a QR asset.
		return nil
	}
	raw, ok := fields["qr_text"]
	if !ok {
		return nil
	}
	var value string
	if err := json.Unmarshal(raw, &value); err != nil || bytes.Equal(bytes.TrimSpace(raw), []byte("null")) {
		return errors.New("qr_text must be a string")
	}
	if value == "" {
		return nil
	}
	if len(value) > 2048 {
		return errors.New("qr_text exceeds 2048 bytes")
	}
	png, err := qrcode.Encode(value, qrcode.Medium, 256)
	if err != nil {
		return errors.New("could not encode QR asset")
	}
	if err := os.WriteFile(filepath.Join(dir, "qr.png"), png, 0600); err != nil {
		return errors.New("could not write QR asset")
	}
	return nil
}
