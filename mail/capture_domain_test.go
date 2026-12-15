package mail

import "testing"

func TestCaptureDomainsAreAcceptedExactly(t *testing.T) {
	for _, d := range []string{"example.com", "example.net", "example.org", "mail.test", "demo.example.invalid", "x.example", "a.localhost", "app.invalid"} {
		if err := checkDomain(d); err != nil {
			t.Errorf("%q refused: %v", d, err)
		}
	}
	for _, d := range []string{
		"mail.example.com", "mail.example.net", "mail.example.org", "a.b.example.com",
		"notexample.com", "myexample.org", "example.com.evil.org", "example.co", "example.comm",
		"example-com", "xexample.net", "EXAMPLE.COM", "example.com.", ".example.com", "com", "example.org.au",
	} {
		if err := checkDomain(d); err == nil {
			t.Errorf("%q accepted", d)
		}
	}
}

func TestCaptureSettingsAcceptExampleDomain(t *testing.T) {
	if err := (Capture{Addr: "capture:2525", Domain: "example.org"}).checkSettings(); err != nil {
		t.Fatal(err)
	}
	if err := (Capture{Addr: "capture:2525", Domain: "mail.example.org"}).checkSettings(); err == nil {
		t.Fatal("a subdomain of example.org was accepted")
	}
}
