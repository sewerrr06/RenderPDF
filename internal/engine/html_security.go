package engine

import (
	"errors"
	"io"
	"regexp"
	"strings"

	"golang.org/x/net/html"
)

// HTML conversion is deliberately offline. All browser-resource URLs and
// active/foreign markup are prohibited before forwarding to Gotenberg. The
// service must additionally disable JavaScript and deny outbound networking.
var allowedTags = map[string]bool{
	"html": true, "head": true, "title": true, "meta": true, "style": true,
	"body": true, "main": true, "header": true, "footer": true, "section": true,
	"article": true, "aside": true, "nav": true, "div": true, "span": true,
	"p": true, "h1": true, "h2": true, "h3": true, "h4": true, "h5": true, "h6": true,
	"hr": true, "br": true, "a": true, "img": true,
	"strong": true, "b": true, "em": true, "i": true, "u": true, "s": true,
	"small": true, "sub": true, "sup": true, "mark": true, "abbr": true,
	"code": true, "pre": true, "blockquote": true, "cite": true, "address": true,
	"ul": true, "ol": true, "li": true, "dl": true, "dt": true, "dd": true,
	"table": true, "thead": true, "tbody": true, "tfoot": true, "tr": true,
	"th": true, "td": true, "caption": true, "colgroup": true, "col": true,
	"figure": true, "figcaption": true, "wbr": true,
}
var allowedAttributes = map[string]bool{
	"id": true, "class": true, "lang": true, "dir": true, "title": true, "role": true,
	"width": true, "height": true, "align": true, "valign": true, "bgcolor": true,
	"border": true, "cellpadding": true, "cellspacing": true, "colspan": true,
	"rowspan": true, "scope": true, "span": true, "start": true, "type": true,
	"value": true, "reversed": true, "alt": true, "name": true, "content": true,
	"charset": true,
}
var cssComment = regexp.MustCompile(`(?s)/\*.*?\*/`)
var cssResource = regexp.MustCompile(`(?i)(@\s*import\b|\b(url|src|image|(?:-webkit-)?image-set)\s*\()`)
var embeddedImage = regexp.MustCompile(`(?i)^data:image/(png|jpeg|gif|webp);base64,[a-z0-9+/=\s]+$`)

func inspectHTML(source string, unrendered bool) error {
	tokenizer := html.NewTokenizer(strings.NewReader(source))
	tokenizer.SetMaxBuf(MaxPayloadSize)
	inStyle := false
	for {
		kind := tokenizer.Next()
		switch kind {
		case html.ErrorToken:
			if errors.Is(tokenizer.Err(), io.EOF) {
				return nil
			}
			return errors.New("invalid HTML document")
		case html.StartTagToken, html.SelfClosingTagToken:
			token := tokenizer.Token()
			if !allowedTags[token.Data] {
				return errors.New("HTML contains an unsupported or unsafe element")
			}
			if token.Data == "style" {
				inStyle = true
			}
			for _, attr := range token.Attr {
				if err := inspectAttribute(token.Data, attr, unrendered); err != nil {
					return err
				}
			}
		case html.EndTagToken:
			name, _ := tokenizer.TagName()
			if string(name) == "style" {
				inStyle = false
			}
		case html.TextToken:
			if inStyle {
				if err := inspectCSS(string(tokenizer.Text())); err != nil {
					return err
				}
			}
		}
	}
}

func inspectAttribute(tag string, attr html.Attribute, unrendered bool) error {
	name, value := attr.Key, strings.TrimSpace(attr.Val)
	dynamic := unrendered && strings.Contains(value, "{{")
	switch {
	case name == "style":
		return inspectCSS(value)
	case tag == "img" && name == "src":
		if dynamic || embeddedImage.MatchString(value) {
			return nil
		}
		return errors.New("image sources must be embedded raster data URLs")
	case tag == "a" && name == "href":
		if dynamic || value == "" || strings.HasPrefix(value, "#") {
			return nil
		}
		return errors.New("HTML link targets must be local fragments")
	case allowedAttributes[name], strings.HasPrefix(name, "aria-"), strings.HasPrefix(name, "data-"):
		return nil
	case unrendered && (strings.Contains(name, "{{") || strings.Contains(name, "}}")):
		// Template-controlled attributes are examined again after execution.
		return nil
	default:
		return errors.New("HTML contains an unsupported or unsafe attribute")
	}
}

func inspectCSS(css string) error {
	// Reject escapes and URL-producing syntax, including comments that split
	// CSS keywords. Inline colors, layout, fonts, and print styles still work.
	cleaned := cssComment.ReplaceAllString(css, "")
	if strings.Contains(cleaned, "\\") || cssResource.MatchString(cleaned) {
		return errors.New("external resources and CSS escapes are disabled")
	}
	return nil
}
