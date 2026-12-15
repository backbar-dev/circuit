package backbar

import (
	"strings"
	"testing"
)

func TestLabelIgnoresLayoutAndComments(t *testing.T) {
	a, err := Parse([]byte(base + "# the routes\nroutes:\n  - { path: /, methods: [GET], who: user }\n"))
	if err != nil {
		t.Fatal(err)
	}
	b, err := Parse([]byte("routes:\n- path: /\n  who: user\n  methods:\n  - GET\n" + base))
	if err != nil {
		t.Fatal(err)
	}
	la, _ := a.Label()
	lb, _ := b.Label()
	if string(la) != string(lb) {
		t.Fatalf("%s\n%s", la, lb)
	}
	if strings.Contains(string(la), "readers") {
		t.Fatalf("the label filled in a default: %s", la)
	}
	if NewPredicate(la, "v1.0.0").LabelSHA256 == NewPredicate(append(la, ' '), "v1.0.0").LabelSHA256 {
		t.Fatal("the digest ignores a byte of the label")
	}
}

func TestLabelKeepsMarkup(t *testing.T) {
	f, err := parse(t, "routes:\n  - { path: /, methods: [GET], who: user }\nemail: { purpose: \"<b> & co\" }\n")
	if err != nil {
		t.Fatal(err)
	}
	l, _ := f.Label()
	if !strings.Contains(string(l), `"<b> & co"`) {
		t.Fatalf("label %s", l)
	}
}
