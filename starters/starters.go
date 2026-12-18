// Package starters contains offline, localized, immediately renderable templates.
package starters

import (
	"embed"
	"encoding/json"
)

type Template struct {
	Slug       string
	Name       string
	Engine     string
	Content    string
	SampleData json.RawMessage
}

//go:embed templates/*.typ templates/*.json
var templates embed.FS

// All returns a fresh copy of the built-in starter catalog.
func All() []Template {
	catalog := []struct {
		slug string
		name string
	}{
		{"invoice", "B2B Invoice / Рахунок"},
		{"act-of-completion", "Act of Completion / Акт виконаних робіт"},
		{"certificate", "Certificate / Сертифікат"},
		{"analytical-report", "Analytical Report / Аналітичний звіт"},
		{"shipping-label", "Shipping Label / Етикетка відправлення"},
	}
	result := make([]Template, 0, len(catalog))
	for _, item := range catalog {
		content, err := templates.ReadFile("templates/" + item.slug + ".typ")
		if err != nil {
			panic(err) // Embedded catalog and filenames are build-time assets.
		}
		data, err := templates.ReadFile("templates/" + item.slug + ".json")
		if err != nil {
			panic(err)
		}
		result = append(result, Template{
			Slug: item.slug, Name: item.name, Engine: "typst",
			Content: string(content), SampleData: json.RawMessage(data),
		})
	}
	return result
}
