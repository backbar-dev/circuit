package gateway

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
)

// The features a sign-in service may declare (backbar.yaml version 1,
// A10.4 and A10.5). Network readers, cards and the directory are optional
// extensions; second-factor is required on a health-class server.
const (
	FeatureNetworkReaders = "network-readers"
	FeatureCards          = "cards"
	FeatureDirectory      = "directory"
	FeatureSecondFactor   = "second-factor"
)

// Features is a sign-in service's answer to GET /features, on the address
// where it answers /verify: {"backbar-sign-in": 1, "features": [...]}.
type Features struct {
	names map[string]bool
	// Unknown lists the names the service declared that this release of
	// Circuit does not know. They are kept for a report, never acted on.
	Unknown []string
}

// Has reports whether the service declared the feature.
func (f Features) Has(name string) bool { return f.names[name] }

// ErrFeaturesMalformed means the answer is not A10.4's form.
var ErrFeaturesMalformed = errors.New("gateway: the sign-in service's GET /features answer is not {\"backbar-sign-in\": 1, \"features\": [...]}")

// ParseFeatures reads the answer to GET /features. It refuses any version
// of the contract other than 1, a features list that is not a list of
// names, and a body over 64 KiB.
func ParseFeatures(r io.Reader) (Features, error) {
	b, err := io.ReadAll(io.LimitReader(r, 64<<10+1))
	if err != nil {
		return Features{}, err
	}
	if len(b) > 64<<10 {
		return Features{}, ErrFeaturesMalformed
	}
	var doc struct {
		Version  *int      `json:"backbar-sign-in"`
		Features *[]string `json:"features"`
	}
	d := json.NewDecoder(bytes.NewReader(b))
	if err := d.Decode(&doc); err != nil || d.More() || doc.Version == nil || *doc.Version != 1 || doc.Features == nil {
		return Features{}, ErrFeaturesMalformed
	}
	f := Features{names: map[string]bool{}}
	for _, n := range *doc.Features {
		switch n {
		case FeatureNetworkReaders, FeatureCards, FeatureDirectory, FeatureSecondFactor:
			f.names[n] = true
		default:
			f.Unknown = append(f.Unknown, n)
		}
	}
	return f, nil
}

// FetchFeatures asks the sign-in service at base, the address where it
// answers /verify, such as http://auth:8080, for its features.
func FetchFeatures(ctx context.Context, c *http.Client, base string) (Features, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, strings.TrimRight(base, "/")+"/features", nil)
	if err != nil {
		return Features{}, err
	}
	req.Header.Set("Accept", "application/json")
	resp, err := c.Do(req)
	if err != nil {
		return Features{}, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return Features{}, fmt.Errorf("gateway: GET /features answered %d", resp.StatusCode)
	}
	return ParseFeatures(resp.Body)
}
