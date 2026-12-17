package declaration

import (
	"compress/gzip"
	"encoding/json"
	"os"
	"testing"
)

// TestDifferential runs the differential corpus, mutants of Machine's
// valid examples judged by Machine's own backbarlib.py at the vendored
// commit (scripts/differential, rebuilt by scripts/vendor-machine-spec.sh).
// Circuit must refuse every mutant Machine refuses, by Check and by
// CheckFile: a disagreement in Circuit's lenient direction fails the build.
// Circuit may refuse more than Machine, which the test only counts.
func TestDifferential(t *testing.T) {
	f, err := os.Open("testdata/differential.json.gz")
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	z, err := gzip.NewReader(f)
	if err != nil {
		t.Fatal(err)
	}
	var corpus struct {
		Commit string `json:"commit"`
		Cases  []struct {
			Decl  string  `json:"decl"`
			Dec   *string `json:"dec"`
			Check bool    `json:"check"`
			File  bool    `json:"file"`
		} `json:"cases"`
	}
	if err := json.NewDecoder(z).Decode(&corpus); err != nil {
		t.Fatal(err)
	}
	if corpus.Commit != VendoredSpec().Commit {
		t.Fatalf("the corpus was judged by Machine %s, and the vendored spec is %s; rebuild it with scripts/vendor-machine-spec.sh", corpus.Commit, VendoredSpec().Commit)
	}
	if len(corpus.Cases) < 1000 {
		t.Fatalf("the corpus holds %d cases", len(corpus.Cases))
	}
	stricter := 0
	for i, c := range corpus.Cases {
		var check Report
		if c.Dec != nil {
			check = Check([]byte(c.Decl), []byte(*c.Dec))
		} else {
			check = Check([]byte(c.Decl), nil)
		}
		file := CheckFile([]byte(c.Decl))
		for _, j := range []struct {
			name    string
			machine bool
			r       Report
		}{{"Check", c.Check, check}, {"CheckFile", c.File, file}} {
			refused := j.r.Verdict() == Refused
			switch {
			case j.machine && !refused:
				t.Errorf("case %d: Machine refuses it, and %s gives %s:\n--- backbar.yaml\n%s", i, j.name, j.r.Verdict(), clip(c.Decl, 4000))
			case !j.machine && refused:
				stricter++
			}
		}
	}
	t.Logf("%d cases from Machine %s; Circuit refuses %d judgements that Machine accepts", len(corpus.Cases), corpus.Commit[:7], stricter)
}
