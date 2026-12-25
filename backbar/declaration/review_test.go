package declaration

import (
	"os"
	"slices"
	"strings"
	"testing"
)

// The cases of the review of Circuit #39 (9b8d47f): each was accepted, and
// Machine refuses it.

func readExample(t *testing.T, path string) string {
	t.Helper()
	b, err := os.ReadFile(examplesDir + "/" + path)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

// A key may carry no anchor, alias or tag, as no value may.
func TestKeysCarryNoAnchorOrTag(t *testing.T) {
	minimal := readExample(t, "valid/minimal.backbar.yaml")
	if !strings.Contains(minimal, "\ntitle: Notices\n") {
		t.Fatal("valid/minimal has changed; rewrite these cases")
	}
	if r := Check([]byte(minimal), nil); r.Verdict() != Accepted {
		t.Fatalf("valid/minimal is %s", r.Verdict())
	}
	for name, key := range map[string]string{
		"anchor key":        "&k title: Notices",
		"tag key":           "!!str title: Notices",
		"anchor+alias key":  "&k title: Notices\n*k : X",
		"local tag key":     "!x title: Notices",
		"quoted tagged key": "!!str 'title': Notices",
	} {
		b := []byte(strings.Replace(minimal, "title: Notices", key, 1))
		for _, r := range []Report{Check(b, nil), CheckFile(b)} {
			if r.Verdict() != Refused || r.Problems[0].Stage != StageRead {
				t.Errorf("%s: %s %v, want refused by the reader", name, r.Verdict(), r.Problems)
			}
		}
	}
}

// subdomain: auth belongs to the sign-in service, whatever the server
// holds, so it is refused offline.
func TestSubdomainAuthIsRefusedOffline(t *testing.T) {
	d := readExample(t, "valid/web-root.backbar.yaml")
	x := readExample(t, "valid/web-root.backbar-decisions.yaml")
	if r := Check([]byte(d), []byte(x)); r.Verdict() != Accepted {
		t.Fatalf("valid/web-root is %s", r.Verdict())
	}
	r := Check([]byte(d), []byte(x+"subdomain: auth\n"))
	if r.Verdict() != Refused || !strings.Contains(r.Problems[0].Message, "The subdomain auth belongs to the sign-in service") {
		t.Errorf("subdomain: auth: %s %v", r.Verdict(), r.Problems)
	}
	if r := Check([]byte(d), []byte(x+"subdomain: notes\n")); r.Verdict() != Accepted {
		t.Errorf("subdomain: notes: %s %v", r.Verdict(), r.Problems)
	}
}

// With the copy's name, CheckCopy checks it as Machine's check_server does,
// and a framable grant that names the copy itself.
func TestCopyNameOffline(t *testing.T) {
	d := readExample(t, "valid/web-root.backbar.yaml")
	x := readExample(t, "valid/web-root.backbar-decisions.yaml")
	doc, err := Read([]byte(d))
	if err != nil {
		t.Fatal(err)
	}
	for copy, want := range map[string]string{
		"auth--x":               "must be lower-case letters",
		"egress":                "belongs to the platform",
		"egress-x":              "belongs to the platform",
		"rota-init":             "belongs to the platform",
		"rota-uid-init":         "belongs to the platform",
		"init":                  "",
		"rota-uid":              "",
		"rota-init-x":           "",
		"egress2":               "",
		"deploy":                "",
		strings.Repeat("a", 63): "",
		strings.Repeat("a", 64): "must be lower-case letters",
		"notes":                 "",
		"caddy":                 "belongs to the platform",
		"auth-x":                "belongs to the platform",
		"a--b":                  "must be lower-case letters",
		"a-":                    "must be lower-case letters",
		"Notes":                 "must be lower-case letters",
		"auth":                  "belongs to the platform",
	} {
		r := CheckCopy([]byte(d), []byte(x), Options{Copy: copy})
		// An app and its installed copy share A2.6, even though the
		// copy name comes from the directory outside the document.
		doc["name"] = copy
		if valid := len(schemas.file.Validate(doc)) == 0; valid != (want == "") {
			t.Errorf("declaration name %q valid = %t, want %t", copy, valid, want == "")
		}
		got := ""
		for _, p := range r.Problems {
			got += p.Message + "\n"
		}
		if want == "" && got != "" || !strings.Contains(got, want) {
			t.Errorf("copy %s: %q, want %q", copy, got, want)
		}
	}
	fd := readExample(t, "valid/framing.backbar.yaml")
	fx := readExample(t, "valid/framing.backbar-decisions.yaml")
	copies := framers(CheckDecisions([]byte(fx)).Decisions)
	if len(copies) == 0 {
		t.Fatal("valid/framing grants no framable copies")
	}
	r := CheckCopy([]byte(fd), []byte(fx), Options{Copy: copies[0]})
	if r.Verdict() != Refused || !strings.Contains(r.Problems[0].Message, "the copy itself") {
		t.Errorf("a copy that frames itself: %s %v", r.Verdict(), r.Problems)
	}
}

// A copy always has a decisions file.
func TestCopyWithoutDecisionsIsRefused(t *testing.T) {
	d := []byte(readExample(t, "valid/minimal.backbar.yaml"))
	if r := Check(d, nil); r.Verdict() != Accepted {
		t.Fatalf("the declaration alone is %s", r.Verdict())
	}
	r := CheckCopy(d, nil, Options{Copy: "notices"})
	if r.Verdict() != Refused || !strings.Contains(r.Problems[len(r.Problems)-1].Message, "apps/notices has backbar.yaml and no backbar-decisions.yaml") {
		t.Errorf("a copy without a decisions file: %s %v", r.Verdict(), r.Problems)
	}
}

// The non-specific tag ! is no tag to Machine's reader, which accepts it on
// a key or a value, and to this one.
func TestNonSpecificTag(t *testing.T) {
	for s, refused := range map[string]bool{
		"! title: x\n": false,
		"a: ! x\n":     false,
		"a: ! [1]\n":   false,
		"! [a]: 1\n":   true, // a key that is not text
		"a: !!str x\n": true,
		"!!str a: 1\n": true,
		"&k a: 1\n":    true,
	} {
		if _, err := Read([]byte(s)); (err != nil) != refused {
			t.Errorf("%q: %v, want refused %v", s, err, refused)
		}
	}
}

func TestDeployAdvice(t *testing.T) {
	minimal := readExample(t, "valid/minimal.backbar.yaml")
	removed := Problem{StageSchema, "backbar.yaml: Remove deploy.migration from backbar.yaml and delete deploy if it is empty."}
	block := Problem{StageSchema, "backbar.yaml: Remove the deploy block from backbar.yaml. The server owner chooses deploy.strategy in backbar-decisions.yaml."}
	for _, tc := range []struct {
		fields string
		want   []Problem
	}{
		{"deploy: {migration: compatible}", []Problem{removed}},
		{"deploy: {migration: null, strategy: recreate}", []Problem{removed, block}},
		{"deploy: {strategy: recreate}", []Problem{block}},
		{"deploy: {}", []Problem{block}},
		{"deploy:", []Problem{block}},
		{"deploy: migration", []Problem{block}},
		{"datta: {}\ndeploy: {}", []Problem{{StageSchema, `backbar.yaml: $: unknown key "datta"`}, block}},
		{"datta: {}\ndeploy: {migration: none}", []Problem{removed, {StageSchema, `backbar.yaml: $: unknown key "datta"`}}},
	} {
		got := CheckFile([]byte(minimal + "\n" + tc.fields + "\n"))
		if !slices.Equal(got.Problems, tc.want) {
			t.Errorf("%s: got %v, want %v", tc.fields, got.Problems, tc.want)
		}
	}
}
