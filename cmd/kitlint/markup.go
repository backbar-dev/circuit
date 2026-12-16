package main

import (
	"fmt"
	"io"
	"regexp"
	"strconv"
	"strings"

	"golang.org/x/net/html"
	"golang.org/x/net/html/atom"
)

// The markup checks read each tag's attributes with an HTML tokenizer, which
// decodes entities as a browser does. They are a developer's aid and not
// exhaustive: the proxy's policy, which refuses inline script, is the
// enforcement (revision 12, A2.5).

// templateExts are the files read as markup.
var templateExts = []string{".html", ".htm", ".tmpl", ".gohtml", ".svg"}

func isTemplate(path string) bool {
	for _, e := range templateExts {
		if strings.HasSuffix(path, e) {
			return true
		}
	}
	return false
}

// reAction is a template action. Each is blanked to a space and underscores
// of the same length before tokenizing, so that an action inside an attribute value stays
// part of the value, while one between attributes becomes an attribute whose
// name is all underscores, which marks a tag the template writes
// conditionally.
var reAction = regexp.MustCompile(`(?s)\{\{.*?\}\}`)

func blankActions(s string) string {
	return reAction.ReplaceAllStringFunc(s, func(a string) string {
		// A leading space keeps an action written against a tag's name,
		// as in <script{{if .X}}, apart from the name.
		b := []byte(a)
		for i := range b {
			if b[i] != '\n' {
				b[i] = '_'
			}
		}
		b[0] = ' '
		return string(b)
	})
}

// reMarkup finds a Go string that holds markup: a closing tag, or a tag
// with an attribute. A message that names a tag, such as "<style> block",
// has neither.
var reMarkup = regexp.MustCompile(`</[a-zA-Z]|<[a-zA-Z][a-zA-Z0-9-]*[\s/][^>]*=`)

// lintGoMarkup applies the markup checks to a Go string literal that holds a
// tag, and reports each finding at the literal.
func lintGoMarkup(lit, pos string, inlineScripts bool) []finding {
	v, err := strconv.Unquote(lit)
	if err != nil || !reMarkup.MatchString(v) {
		return nil
	}
	var out []finding
	for _, f := range lintTemplate("", v, inlineScripts) {
		if f.rule == "escaping" {
			continue
		}
		out = append(out, finding{pos, f.rule, f.msg})
	}
	return out
}

// urlAttrs are the attributes whose value a browser may follow as a URL.
var urlAttrs = map[string]bool{"href": true, "src": true, "action": true, "formaction": true,
	"data": true, "xlink:href": true, "poster": true, "background": true}

// jsTypes are the script types a browser runs. Any other type, such as
// application/json, is a data block.
var jsTypes = map[string]bool{"": true, "module": true, "text/javascript": true, "application/javascript": true,
	"text/ecmascript": true, "application/ecmascript": true, "javascript": true}

// squeeze removes the ASCII whitespace and control characters a browser
// strips from a URL, and lowers the case.
func squeeze(v string) string {
	return strings.ToLower(strings.Map(func(r rune) rune {
		if r <= ' ' {
			return -1
		}
		return r
	}, v))
}

var reRefreshURL = regexp.MustCompile(`url=['"]?(.*)$`)

func lintTemplate(rel, s string, inlineScripts bool) []finding {
	var out []finding
	lineOf := func(i int) int { return strings.Count(s[:i], "\n") + 1 }
	at := func(i int, rule, msg string) {
		out = append(out, finding{fmt.Sprintf("%s:%d", rel, lineOf(i)), rule, msg})
	}
	for _, m := range reHTMLHelper.FindAllStringIndex(s, -1) {
		at(m[0], "escaping", "unescaped HTML; let html/template escape the value")
	}
	z := html.NewTokenizer(strings.NewReader(blankActions(s)))
	off := 0
	for {
		tt := z.Next()
		if tt == html.ErrorToken {
			if z.Err() != io.EOF {
				at(off, "csp", "markup the checker could not read")
			}
			return out
		}
		pos := off
		off += len(z.Raw())
		if tt != html.StartTagToken && tt != html.SelfClosingTagToken {
			continue
		}
		tok := z.Token()
		attrs := map[string]string{}
		conditional := false
		for _, a := range tok.Attr {
			name := strings.ToLower(a.Key)
			if a.Namespace != "" {
				name = a.Namespace + ":" + name
			}
			attrs[name] = a.Val
			switch {
			case strings.Trim(name, "_") == "":
				conditional = true
			case strings.HasPrefix(name, "on"):
				at(pos, "csp", "inline event handler; bind behaviour in app.js with Alpine.data")
			case name == "style":
				at(pos, "csp", "style attribute; use a class, or set a custom property from app.js")
			case name == "hx-on" || strings.HasPrefix(name, "hx-on:") || strings.HasPrefix(name, "hx-on-"):
				at(pos, "htmx", "hx-on runs inline script; use an Alpine component")
			case name == "x-html":
				at(pos, "alpine", "x-html inserts unescaped HTML; use x-text")
			case urlAttrs[name] && strings.HasPrefix(squeeze(a.Val), "javascript:"):
				at(pos, "csp", "javascript: URL")
			}
		}
		if tok.DataAtom == atom.Meta && strings.EqualFold(strings.TrimSpace(attrs["http-equiv"]), "refresh") {
			if m := reRefreshURL.FindStringSubmatch(squeeze(attrs["content"])); m != nil && strings.HasPrefix(m[1], "javascript:") {
				at(pos, "csp", "javascript: URL")
			}
		}
		switch tok.DataAtom {
		case atom.Style:
			at(pos, "csp", "<style> block; move the rules to app.css")
		case atom.Script, atom.Link, atom.Img, atom.Iframe:
			for _, k := range []string{"src", "href"} {
				v := squeeze(attrs[k])
				if strings.HasPrefix(v, "http://") || strings.HasPrefix(v, "https://") || strings.HasPrefix(v, "//") {
					at(pos, "csp", "a file from another site; vendor it under static/")
				}
			}
		}
		if tok.DataAtom == atom.Script && !inlineScripts {
			_, hasSrc := attrs["src"]
			typ := strings.ToLower(strings.TrimSpace(attrs["type"]))
			switch {
			case conditional:
				at(pos, "csp", "a <script> tag the template writes conditionally; write the src attribute unconditionally")
			case !hasSrc && jsTypes[typ]:
				at(pos, "csp", "inline <script>; serve the script as a file under static/, because the proxy keeps no nonce from the app's policy")
			}
		}
	}
}
