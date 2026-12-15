package gateway_test

import (
	"encoding/json"
	"reflect"
	"testing"

	"github.com/backbar-dev/circuit/gateway"
	"github.com/backbar-dev/circuit/internal/signedid"
)

// The team and tenant claims of the releases before teams were removed are
// ignored like any other claim the verifier does not know: an assertion that
// carries them, well formed or not, verifies to the same Assertion as one
// without them, and a team header beside it changes nothing.
func TestRemovedTeamClaimsAreIgnored(t *testing.T) {
	k := signedid.Generate()
	v := verifier(t, gateway.AssertionEnforce, k)
	c := signedid.NewClaims("notes", "ann@example.org", "user", "person", now)
	want, err := v.Verify(request("ann@example.org", "user", k.Mint(c)))
	if err != nil {
		t.Fatal(err)
	}
	base, err := json.Marshal(c)
	if err != nil {
		t.Fatal(err)
	}
	for _, extra := range []string{
		`"team":"team-a"`, `"tenant":"team-a"`, `"team":"team-a","tenant":"team-b"`,
		`"team":null`, `"team":""`, `"team":"0100"`, `"team":42`, `"tenant":{"x":1}`,
	} {
		body := append(append(base[:len(base)-1:len(base)-1], ',', ' '), extra+"}"...)
		token := k.MintRaw(`{"alg":"EdDSA","typ":"JWT","kid":"`+k.KID+`"}`, body)
		for _, hdr := range []string{"", gateway.HeaderTenant, gateway.HeaderTeam} {
			r := request("ann@example.org", "user", token)
			if hdr != "" {
				r.Header.Set(hdr, "team-b")
			}
			got, err := v.Verify(r)
			if err != nil {
				t.Fatalf("%s with header %q: %v", extra, hdr, err)
			}
			if !reflect.DeepEqual(got, want) {
				t.Fatalf("%s with header %q: %+v, want %+v", extra, hdr, got, want)
			}
		}
	}
}
