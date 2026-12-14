package removed_test

import (
	"go/ast"
	"go/parser"
	"go/token"
	"path/filepath"
	"runtime"
	"testing"
)

// These are the public names of teams, of the team rename's aliases removed
// in v0.30.0, and of noticeboard events. Teams and events have been removed
// from Backbar, and no package may declare one of the names again.
// Checking the declarations also catches an unused name that consumer
// compilation would miss.
func TestRemovedNamesAreAbsent(t *testing.T) {
	_, file, _, _ := runtime.Caller(0)
	root := filepath.Join(filepath.Dir(file), "../..")
	removed := map[string][]string{
		"gateway": {"EnvSendsTenant", "ErrBadTenant", "ErrNoTenantKey", "TenantRe", "ValidTenant", "RequireTenancy", "TenancyRequired", "TenantKey", "Tenant",
			"EnvSendsTeam", "SendsTeams", "RequireTeams", "TeamsRequired", "TeamRe", "ValidTeam", "ErrBadTeam", "ErrTeamClaimsDiffer", "ErrNoTeamKey", "TeamKey", "Team"},
		"ownership": {"SettingTenant", "ErrNoTenant", "ErrNotTenanted", "Tenanted", "Tenant", "CreateForTenant", "CreateUnderForTenant",
			"SettingTeam", "ErrNoTeam", "ErrTeamsUndeclared", "ErrNotTeamScoped", "ErrNotTeamFiles", "ErrChildElsewhere", "ErrTeamContext", "NewWithStore",
			"TeamScoped", "Team", "ScopeIn", "GrantIn", "CreateForTeam", "CreateUnderForTeam", "Usage", "Expire", "OnExpire", "Clear", "EnqueueEachTeam"},
		"jobs": {"CancelTenant", "ExpireTenant", "Tenant", "CancelTeam", "ExpireTeam", "WatchCancel", "Team"},
		"mail": {"HeaderTenant", "HeaderTeam"},
		"manifest": {"Tenancy", "Tenanted", "Tenant", "Teams", "TeamScoped", "TeamFiles", "Team", "Baseline", "Scope", "ScopeOf", "AppScope", "StorageRows", "StorageFiles", "ScopeTeam", "ScopeApp",
			"Events", "Resources", "EventVocabulary", "KnownEvent", "CheckEvents", "MaxResources", "ResourceKey"},
		"router":  {"BindTeam", "BindField", "BindHeader", "TeamField", "TeamHeaders"},
		"seed":    {"Tenant", "Tenants", "Team", "Teams"},
		"serve":   {"Internal", "InternalAddr", "InternalListener", "EnvInternalAddr"},
		"testkit": {"Tenant", "TenantA", "TenantB", "TeamA", "TeamB", "Outsider", "TwoFiles", "TeamStore", "ObserveQueries", "QueryObservation", "QueryScopeReport", "QueryPlanResult"},
		"sqlitex": {"BindTestQueries"},
	}
	for pkg, names := range removed {
		paths, err := filepath.Glob(filepath.Join(root, pkg, "*.go"))
		if err != nil {
			t.Fatal(err)
		}
		for _, path := range paths {
			if matched, _ := filepath.Match("*_test.go", filepath.Base(path)); matched {
				continue
			}
			f, err := parser.ParseFile(token.NewFileSet(), path, nil, 0)
			if err != nil {
				t.Fatal(err)
			}
			check := func(name string) {
				for _, old := range names {
					if name == old {
						t.Errorf("%s still declares removed name %s", path, old)
					}
				}
			}
			for _, d := range f.Decls {
				switch d := d.(type) {
				case *ast.FuncDecl:
					check(d.Name.Name)
				case *ast.GenDecl:
					for _, spec := range d.Specs {
						switch spec := spec.(type) {
						case *ast.ValueSpec:
							for _, n := range spec.Names {
								check(n.Name)
							}
						case *ast.TypeSpec:
							check(spec.Name.Name)
							if st, ok := spec.Type.(*ast.StructType); ok && ast.IsExported(spec.Name.Name) {
								for _, field := range st.Fields.List {
									for _, n := range field.Names {
										check(n.Name)
									}
								}
							}
						}
					}
				}
			}
		}
	}
	for _, pkg := range []string{"tenancy", "teams", "teamstore", "events", "internal/teamfiles", "internal/querycapture"} {
		if files, _ := filepath.Glob(filepath.Join(root, pkg, "*.go")); len(files) != 0 {
			t.Fatalf("the removed package %s still exists", pkg)
		}
	}
}
