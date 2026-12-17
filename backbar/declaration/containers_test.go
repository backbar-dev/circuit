package declaration

import (
	"strings"
	"testing"
)

func TestDistinctVolumeNames(t *testing.T) {
	for _, tt := range []struct {
		first, second, kind string
		collision           bool
	}{
		{"/var/My-files", "/var/my_files", "data", true},
		{"/app/.tmp", "/app/tmp", "cache", true},
		{"/...", "/root", "cache", true},
		{"/app/.tmp", "/app/tmp", "temp", false},
		{"/tmp", "/tmp2", "data", false},
	} {
		errs := checkStorage("storage", []map[string]any{
			{"path": tt.first, "kind": "data"},
			{"path": tt.second, "kind": tt.kind},
		})
		if (len(errs) > 0) != tt.collision || len(errs) > 0 && !strings.Contains(errs[0], "volumes of the same name") {
			t.Errorf("%+v: %v", tt, errs)
		}
	}
}

func TestTiersNameOnlyDeclaredServices(t *testing.T) {
	d := readExample(t, "valid/container-settings.backbar.yaml")
	x := readExample(t, "valid/container-settings.backbar-decisions.yaml")
	for _, name := range []string{"cache", "worker", "absent"} {
		decisions := strings.Replace(x, "cache: data", name+": data", 1)
		r := Check([]byte(d), []byte(decisions))
		if name == "absent" {
			if r.Verdict() != Refused || len(r.Problems) != 1 || r.Problems[0].Stage != StagePair || !strings.Contains(r.Problems[0].Message, "service absent") {
				t.Errorf("tier for missing service: %+v", r.Problems)
			}
		} else if r.Verdict() == Refused {
			t.Errorf("%s: %+v", name, r.Problems)
		}
	}
}
