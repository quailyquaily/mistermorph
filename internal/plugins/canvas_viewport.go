package plugins

import (
	"strings"

	"golang.org/x/net/html"
)

// A plugin's page is shown inside a container that already keeps clear of the status bar, the
// cutout and the home indicator. Android still hands the window's insets to a web view that is
// nowhere near them, and a page that asks for `viewport-fit=cover` then reads them in
// `env(safe-area-inset-*)`: the room is taken a second time, inside the page. So the page is given
// without that directive; the Console takes it out again (lib/pluginCanvas.ts), there also from a
// viewport meta the page's script makes.

// withoutViewportFitCover takes `viewport-fit=cover` out of the content of every
// <meta name=viewport> in page. Only the bytes of such a content value change: the page is not
// rendered again, and what merely looks like a tag (in a comment, a script, a style, a textarea,
// a title) is text to the tokenizer and stays.
func withoutViewportFitCover(page string) string {
	z := html.NewTokenizer(strings.NewReader(page))
	var out strings.Builder
	kept, offset := 0, 0
	for {
		kind := z.Next()
		raw := z.Raw()
		start := offset
		offset += len(raw)
		if kind == html.ErrorToken {
			break
		}
		if kind != html.StartTagToken && kind != html.SelfClosingTagToken {
			continue
		}
		// The tokens' raw bytes, added up, are where the tag is in page. Were they ever not, the
		// page stays as it is rather than be cut at a wrong place.
		if offset > len(page) || page[start:offset] != string(raw) {
			return page
		}
		token := z.Token()
		if token.Data != "meta" {
			continue
		}
		// A repeated attribute counts once, the first time, as in a browser.
		name, content, hasName, hasContent := "", "", false, false
		for _, attr := range token.Attr {
			switch {
			case attr.Key == "name" && !hasName:
				name, hasName = attr.Val, true
			case attr.Key == "content" && !hasContent:
				content, hasContent = attr.Val, true
			}
		}
		if !hasContent || !strings.EqualFold(name, "viewport") {
			continue
		}
		stripped := stripViewportFitCover(content)
		if stripped == content {
			continue
		}
		tag := page[start:offset]
		from, to, quoted, ok := tagContentValue(tag)
		if !ok {
			continue
		}
		value := tag[from:to]
		if quoted {
			value = tag[from+1 : to-1]
		}
		var next string
		switch plain := stripViewportFitCover(value); {
		case value != content:
			// Written with character references or bare carriage returns: the value the
			// tokenizer read is what is stripped, and it is written whole again.
			next = `"` + html.EscapeString(stripped) + `"`
		case quoted:
			next = tag[from:from+1] + plain + tag[to-1:to]
		case plain == "":
			// `content=` with nothing after it would take the next attribute as its value.
			next = `""`
		default:
			next = plain
		}
		out.WriteString(page[kept : start+from])
		out.WriteString(next)
		kept = start + to
	}
	if kept == 0 {
		return page
	}
	out.WriteString(page[kept:])
	return out.String()
}

func isTagSpace(c byte) bool {
	return c == ' ' || c == '\t' || c == '\n' || c == '\f' || c == '\r'
}

// tagContentValue finds the value of the first `content` attribute in a start tag's text, read as
// an HTML parser reads attributes: tag[from:to] is the value, with its quotes when quoted.
func tagContentValue(tag string) (from, to int, quoted, ok bool) {
	n := len(tag)
	i := 1
	for i < n && !isTagSpace(tag[i]) && tag[i] != '/' && tag[i] != '>' {
		i++
	}
	for {
		for i < n && (isTagSpace(tag[i]) || tag[i] == '/') {
			i++
		}
		if i >= n || tag[i] == '>' {
			return 0, 0, false, false
		}
		nameFrom := i
		// An equals sign where a name starts is part of the name.
		i++
		for i < n && !isTagSpace(tag[i]) && tag[i] != '/' && tag[i] != '>' && tag[i] != '=' {
			i++
		}
		name := tag[nameFrom:i]
		for i < n && isTagSpace(tag[i]) {
			i++
		}
		if i >= n || tag[i] != '=' {
			if strings.EqualFold(name, "content") {
				return 0, 0, false, false
			}
			continue
		}
		i++
		for i < n && isTagSpace(tag[i]) {
			i++
		}
		if i >= n {
			return 0, 0, false, false
		}
		from = i
		if q := tag[i]; q == '"' || q == '\'' {
			end := strings.IndexByte(tag[i+1:], q)
			if end < 0 {
				return 0, 0, false, false
			}
			i += end + 2
			quoted = true
		} else {
			for i < n && !isTagSpace(tag[i]) && tag[i] != '>' {
				i++
			}
			quoted = false
		}
		if strings.EqualFold(name, "content") {
			return from, i, quoted, true
		}
	}
}

func isViewportSeparator(c byte) bool {
	return c == ' ' || c == '\t' || c == '\n' || c == '\r' || c == '=' || c == ',' || c == ';'
}

// stripViewportFitCover takes every `viewport-fit=cover` pair out of a viewport meta's content and
// leaves the rest of the text as written. The pairs are read as Chromium reads them (Blink's
// HTMLMetaElement::ParseContentAttribute): keys and values are runs between separators (white
// space, `=`, `,`), in any case, and a value is what follows the key's `=`. `;` separates too, as
// in WebKit. The separators after a pair taken out go with it; taken from the end, the ones
// before it. lib/pluginCanvas.ts reads a content the same way, twice.
func stripViewportFitCover(content string) string {
	n := len(content)
	var out strings.Builder
	kept, i := 0, 0
	cut := false
	for i < n {
		for i < n && isViewportSeparator(content[i]) {
			i++
		}
		keyFrom := i
		for i < n && !isViewportSeparator(content[i]) {
			i++
		}
		key := content[keyFrom:i]
		// To the key's `=`, never past a comma.
		for i < n && content[i] != '=' && content[i] != ',' {
			i++
		}
		for i < n && isViewportSeparator(content[i]) && content[i] != ',' {
			i++
		}
		valueFrom := i
		for i < n && !isViewportSeparator(content[i]) {
			i++
		}
		if !strings.EqualFold(key, "viewport-fit") || !strings.EqualFold(content[valueFrom:i], "cover") {
			continue
		}
		out.WriteString(content[kept:keyFrom])
		for i < n && isViewportSeparator(content[i]) && content[i] != '=' {
			i++
		}
		kept = i
		cut = true
	}
	if !cut {
		return content
	}
	if kept == n {
		return strings.TrimRight(out.String(), " \t\n\r,;")
	}
	out.WriteString(content[kept:])
	return out.String()
}
