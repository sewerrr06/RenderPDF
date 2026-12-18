package starters

import (
	"bytes"
	"context"
	"encoding/json"
	"os/exec"
	"regexp"
	"runtime"
	"strings"
	"testing"

	"renderpdf/internal/engine"
)

func TestAll(t *testing.T) {
	templates := All()
	if len(templates) != 5 {
		t.Fatalf("want five starter templates, got %d", len(templates))
	}
	seen := make(map[string]bool)
	for _, template := range templates {
		if seen[template.Slug] || template.Slug == "" || template.Name == "" {
			t.Fatalf("invalid starter ID: %q", template.Slug)
		}
		seen[template.Slug] = true
		if template.Engine != "typst" || !json.Valid(template.SampleData) {
			t.Fatalf("invalid engine or sample data for %s", template.Slug)
		}
		if err := engine.Validate(template.Engine, template.Content); err != nil {
			t.Fatalf("%s: %v", template.Slug, err)
		}
	}
	templates[0].SampleData[0] = '!'
	if !json.Valid(All()[0].SampleData) {
		t.Fatal("starter catalog shared mutable sample data")
	}
}

func TestStarterPDFs(t *testing.T) {
	if _, err := exec.LookPath("typst"); err != nil {
		t.Skip("Typst is not installed")
	}
	if runtime.GOOS == "linux" {
		if _, err := exec.LookPath("typst-sandbox"); err != nil {
			t.Skip("Typst sandbox is not installed")
		}
	}
	renderer := engine.New("", 1)
	pdfinfo, _ := exec.LookPath("pdfinfo")
	pdftotext, _ := exec.LookPath("pdftotext")
	wantText := map[string][]string{
		"invoice":           {"ТОВ «Обрій Діджитал»", "24800.00 UAH", "QR для оплати"},
		"act-of-completion": {"АКТ ВИКОНАНИХ РОБІТ", "42 000,00 UAH"},
		"certificate":       {"СЕРТИФІКАТ", "Софія Мельник"},
		"analytical-report": {"Звіт про операційну ефективність", "12 480"},
		"shipping-label":    {"Оксана Іваненко", "Обережно. Зберігати в сухому місці."},
	}
	onePage := regexp.MustCompile(`(?m)^Pages:\s+1\s*$`)
	for _, template := range All() {
		t.Run(template.Slug, func(t *testing.T) {
			pdf, err := renderer.Render(context.Background(), template.Engine, template.Content, template.SampleData)
			if err != nil {
				t.Fatal(err)
			}
			if len(pdf) < 1000 || !bytes.HasPrefix(pdf, []byte("%PDF-")) {
				t.Fatalf("invalid PDF (%d bytes)", len(pdf))
			}
			// If Poppler is available, guard the rendered sample layout and
			// verify that Cyrillic and computed financial values survive PDF export.
			if pdfinfo != "" {
				cmd := exec.Command(pdfinfo, "-")
				cmd.Stdin = bytes.NewReader(pdf)
				info, err := cmd.Output()
				if err != nil || !onePage.Match(info) {
					t.Fatalf("expected a one-page sample PDF: %s (%v)", info, err)
				}
			}
			if pdftotext != "" {
				cmd := exec.Command(pdftotext, "-", "-")
				cmd.Stdin = bytes.NewReader(pdf)
				extracted, err := cmd.Output()
				if err != nil {
					t.Fatal(err)
				}
				for _, phrase := range wantText[template.Slug] {
					if !strings.Contains(string(extracted), phrase) {
						t.Errorf("PDF does not contain %q", phrase)
					}
				}
			}
		})
	}
}
