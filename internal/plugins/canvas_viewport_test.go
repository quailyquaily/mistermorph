package plugins

import (
	"strings"
	"testing"
)

func TestStripViewportFitCover(t *testing.T) {
	cases := []struct{ name, in, want string }{
		{"last", "width=device-width, initial-scale=1, viewport-fit=cover", "width=device-width, initial-scale=1"},
		{"first", "viewport-fit=cover, width=device-width", "width=device-width"},
		{"middle", "width=device-width, viewport-fit=cover, initial-scale=1", "width=device-width, initial-scale=1"},
		{"alone", "viewport-fit=cover", ""},
		{"case and spaces", "width=device-width,VIEWPORT-FIT = COVER", "width=device-width"},
		{"tabs and newlines", "width=device-width,\n\tViewport-Fit\t=\ncover ,initial-scale=1", "width=device-width,\n\tinitial-scale=1"},
		{"no commas", "width=device-width viewport-fit=cover initial-scale=1", "width=device-width initial-scale=1"},
		{"semicolons", "width=device-width; viewport-fit=cover; initial-scale=1", "width=device-width; initial-scale=1"},
		{"twice", "viewport-fit=cover, width=1, viewport-fit=cover", "width=1"},
		{"another fit", "width=device-width, viewport-fit=contain", "width=device-width, viewport-fit=contain"},
		{"another key", "width=device-width, my-viewport-fit=cover", "width=device-width, my-viewport-fit=cover"},
		{"another value", "viewport-fit=covers", "viewport-fit=covers"},
		{"no value before the comma", "viewport-fit, cover", "viewport-fit, cover"},
		{"none", "width=device-width, initial-scale=1", "width=device-width, initial-scale=1"},
		{"empty", "", ""},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := stripViewportFitCover(c.in); got != c.want {
				t.Fatalf("stripViewportFitCover(%q) = %q, want %q", c.in, got, c.want)
			}
			if again := stripViewportFitCover(c.want); again != c.want {
				t.Fatalf("stripped twice: %q, want %q", again, c.want)
			}
		})
	}
}

func TestCanvasDocumentViewport(t *testing.T) {
	policy := `<!doctype html><meta http-equiv="Content-Security-Policy" content="` + CanvasContentSecurityPolicy() + `">` + "\n"
	cases := []struct{ name, in, want string }{
		{
			"double quoted",
			`<!doctype html><meta name="viewport" content="width=device-width, initial-scale=1, viewport-fit=cover"><p>x</p>`,
			`<!doctype html><meta name="viewport" content="width=device-width, initial-scale=1"><p>x</p>`,
		},
		{
			"single quoted",
			`<meta name='viewport' content='viewport-fit=cover, width=device-width'>`,
			`<meta name='viewport' content='width=device-width'>`,
		},
		{
			"unquoted",
			`<meta name=viewport content=width=device-width,viewport-fit=cover>`,
			`<meta name=viewport content=width=device-width>`,
		},
		{
			"unquoted, nothing left, an attribute after it",
			`<meta content=viewport-fit=cover name=viewport>`,
			`<meta content="" name=viewport>`,
		},
		{
			"content before name, self-closing",
			`<META CONTENT="width=device-width, viewport-fit=cover" NAME="Viewport" />`,
			`<META CONTENT="width=device-width" NAME="Viewport" />`,
		},
		{
			"case and spaces",
			"<Meta\n  Name = \"VIEWPORT\"\n  Content = \"width=device-width,  VIEWPORT-FIT = COVER , initial-scale=1\">",
			"<Meta\n  Name = \"VIEWPORT\"\n  Content = \"width=device-width,  initial-scale=1\">",
		},
		{
			"several metas",
			`<meta charset="utf-8"><meta name="viewport" content="viewport-fit=cover"><meta name="theme-color" content="viewport-fit=cover"><meta name=viewport content="initial-scale=1,viewport-fit=cover">`,
			`<meta charset="utf-8"><meta name="viewport" content=""><meta name="theme-color" content="viewport-fit=cover"><meta name=viewport content="initial-scale=1">`,
		},
		{
			"a quote of the other kind and a > in an attribute before it",
			`<meta data-note='say "a>b"' name="viewport" content="width=device-width, viewport-fit=cover">`,
			`<meta data-note='say "a>b"' name="viewport" content="width=device-width">`,
		},
		{
			"the first of a repeated attribute counts",
			`<meta name="viewport" content="viewport-fit=cover, width=1" content="viewport-fit=cover"><meta name="x" name="viewport" content="viewport-fit=cover">`,
			`<meta name="viewport" content="width=1" content="viewport-fit=cover"><meta name="x" name="viewport" content="viewport-fit=cover">`,
		},
		{
			"character references",
			`<meta name="viewport" content="width=device-width, viewport-fit&#61;cover, a=&quot;b&quot;">`,
			`<meta name="viewport" content="width=device-width, a=&#34;b&#34;">`,
		},
		{
			"comment, script, style, textarea and title stay",
			`<!-- <meta name="viewport" content="viewport-fit=cover"> --><title><meta name="viewport" content="viewport-fit=cover"></title>` +
				`<script>var m = '<meta name="viewport" content="viewport-fit=cover">';</script>` +
				`<style>/* <meta name="viewport" content="viewport-fit=cover"> */ @viewport { viewport-fit: cover }</style>` +
				`<textarea><meta name="viewport" content="viewport-fit=cover"></textarea>` +
				`<meta name="viewport" content="width=device-width, viewport-fit=cover"><p>viewport-fit=cover</p>`,
			`<!-- <meta name="viewport" content="viewport-fit=cover"> --><title><meta name="viewport" content="viewport-fit=cover"></title>` +
				`<script>var m = '<meta name="viewport" content="viewport-fit=cover">';</script>` +
				`<style>/* <meta name="viewport" content="viewport-fit=cover"> */ @viewport { viewport-fit: cover }</style>` +
				`<textarea><meta name="viewport" content="viewport-fit=cover"></textarea>` +
				`<meta name="viewport" content="width=device-width"><p>viewport-fit=cover</p>`,
		},
		{
			"nothing to take out",
			"<!DOCTYPE html>\r\n<html><head><meta name=\"viewport\" content=\"width=device-width,  initial-scale=1 \"><meta name=viewport content=viewport-fit=contain>\r\n</head><body a='1' b=\"2\"><p>café &amp; <b>x</p><script>if (a < b) {}</script></body></html>\n",
			"<!DOCTYPE html>\r\n<html><head><meta name=\"viewport\" content=\"width=device-width,  initial-scale=1 \"><meta name=viewport content=viewport-fit=contain>\r\n</head><body a='1' b=\"2\"><p>café &amp; <b>x</p><script>if (a < b) {}</script></body></html>\n",
		},
		{
			"a comment that ends at once",
			`<!--> <meta name="viewport" content="viewport-fit=cover"> -->`,
			`<!--> <meta name="viewport" content=""> -->`,
		},
		{
			"a script that does not end",
			`<script>var m = '<meta name="viewport" content="viewport-fit=cover">';`,
			`<script>var m = '<meta name="viewport" content="viewport-fit=cover">';`,
		},
		{"a tag that does not end", `<p>x</p><meta name="viewport" content="viewport-fit=cover`, `<p>x</p><meta name="viewport" content="viewport-fit=cover`},
		{"empty", "", ""},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got := canvasDocument(c.in)
			if !strings.HasPrefix(got, policy) {
				t.Fatalf("the policy is not first: %q", got)
			}
			if got = strings.TrimPrefix(got, policy); got != c.want {
				t.Fatalf("canvasDocument:\n got %q\nwant %q", got, c.want)
			}
			if again := withoutViewportFitCover(c.want); again != c.want {
				t.Fatalf("stripped twice:\n got %q\nwant %q", again, c.want)
			}
		})
	}
}
