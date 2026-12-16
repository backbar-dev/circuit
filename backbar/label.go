package backbar

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
)

// LabelName is the image label that carries the app's backbar.yaml (A1).
// At each deploy, Machine compares it with the copy's file and refuses an
// image whose label differs.
const LabelName = "run.backbar.declaration"

// MaxLabelBytes caps the label, as Machine's label check caps what it
// reads.
const MaxLabelBytes = 64 << 10

// PredicateType names the attestation Circuit's app CI signs for an image:
// the digest of its LabelName label, made only after the app's checks pass
// in Circuit's reusable workflow. An image that carries it is a verified app
// (A1).
const PredicateType = "https://backbar.run/attestation/declaration/v1"

// Label returns the label's value: the file's contents as one line of JSON,
// with keys sorted, nothing filled in and no HTML escaping. Two files that
// say the same thing give the same label whatever their layout or comments,
// so a reader compares the label with the copy's file by parsing both.
func (f *File) Label() ([]byte, error) {
	var b bytes.Buffer
	enc := json.NewEncoder(&b)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(f.doc); err != nil {
		return nil, err
	}
	out := bytes.TrimRight(b.Bytes(), "\n")
	if len(out) > MaxLabelBytes {
		return nil, fmt.Errorf("%s: the declaration is %d bytes as a label, more than the %d a server reads", FileName, len(out), MaxLabelBytes)
	}
	return out, nil
}

// Predicate is the attestation's predicate.
type Predicate struct {
	// Label is LabelName.
	Label string `json:"label"`
	// LabelSHA256 is the sha256 of the label's value, in hex.
	LabelSHA256 string `json:"label_sha256"`
	// Schema names the backbar.yaml schema the file passed.
	Schema PredicateSchema `json:"schema"`
	// Circuit is the version of Circuit's tools that checked the app, such
	// as v0.35.0.
	Circuit string `json:"circuit"`
	// Checks names the checks that passed before the attestation was made.
	Checks []string `json:"checks"`
}

// PredicateSchema names the schema by its source, commit and digest.
type PredicateSchema struct {
	Source string `json:"source"`
	Commit string `json:"commit"`
	SHA256 string `json:"sha256"`
}

// AttestedChecks are the jobs of app-ci.yml that must pass before its
// publish job attests an image. Records are checked by the app's tests
// against its access matrix (testkit), and through the real sign-in service
// by kitgate.
var AttestedChecks = []string{
	"go test -tags kittest (the access matrix, through testkit)",
	"kitlint all",
	"circuit routes -check",
	"kitgate (the access rules through the proxy and the sign-in service)",
}

// NewPredicate builds the predicate for a label, checked by Circuit's tools
// at version circuit.
func NewPredicate(label []byte, circuit string) Predicate {
	sum := sha256.Sum256(label)
	return Predicate{
		Label:       LabelName,
		LabelSHA256: hex.EncodeToString(sum[:]),
		Schema:      PredicateSchema{Source: SchemaSource, Commit: SchemaCommit, SHA256: SchemaSHA256},
		Circuit:     circuit,
		Checks:      append([]string(nil), AttestedChecks...),
	}
}
