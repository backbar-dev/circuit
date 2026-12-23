package main

import (
	"strings"
	"testing"
)

const releaseData = `package store

import (
    "os"
    "slices"
    "testing"
)

func TestReleaseData(t *testing.T) {
    path:=os.Getenv("KITCOMPAT_DB")
    if path=="" {t.Skip("kitcompat supplies the database")}
    db,err:=Open(t.Context(),path)
    if err!=nil { t.Fatal(err) }
    defer db.Close()
    got,err:=List(t.Context(),db)
    if err!=nil { t.Fatal(err) }
    want:=[]string{"1:new","2:new","3:new"}
    step:=int(os.Getenv("KITCOMPAT_STEP")[0]-'0')
    if !slices.Equal(got,want[:step]) {t.Fatalf("unexpected records %v",got)}
    if step<3 {
        if err:=Add(t.Context(),db,want[step][:1],"new");err!=nil { t.Fatal(err) }
    }
}
`

func TestPopulatedRollback(t *testing.T) {
	a := newApp(t)
	base := a.release1("internal/store")
	a.write("deploy/data.json", "{}")
	const path = "internal/store/release_data_test.go"
	// Admit the first fixture, compiling it against each checkout separately.
	a.write(path, releaseData)
	wantPass(t, mustCheck(t, a.dir, base, defaultMigrations), true)
	base = a.commit("first populated compatibility test")
	// With no SQL changes the candidate understands both encodings, but the
	// old reader sees the encoded status after rollback.
	changed := strings.Replace(storeV1, `, name, note)`, `, name, "v2:"+note)`, 1)
	changed = strings.Replace(changed, "SELECT name, note FROM items", "SELECT name, replace(note, 'v2:', '') FROM items", 1)
	a.write("internal/store/store.go", changed)
	r := mustCheck(t, a.dir, base, defaultMigrations)
	if len(r.Problems) != 1 || !strings.Contains(r.Problems[0], "previous release rollback") || !strings.Contains(r.Problems[0], "2:v2:new") {
		t.Fatalf("expected the old reader to detect the changed status, got %+v", r)
	}
	a.remove(path)
	a.remove("deploy/data.json")
	wantProblem(t, mustCheck(t, a.dir, base, defaultMigrations))
	a.write(path, strings.Replace(releaseData, "func TestReleaseData(t *testing.T) {", "func TestReleaseData(t *testing.T) { t.Skip()", 1))
	wantProblem(t, mustCheck(t, a.dir, base, defaultMigrations))
}

// The store can create its schema directly in Go with no SQL folder.
func TestPopulatedStoreWithoutMigrationFiles(t *testing.T) {
	a := newApp(t)
	create := `package store
import (
    "context"
    "database/sql"
    "github.com/backbar-dev/circuit/sqlitex"
)

func Open(ctx context.Context, path string) (*sql.DB,error){
    db,err:=sqlitex.Open(path)
    if err!=nil {return nil,err}
    _,err=db.ExecContext(ctx, "CREATE TABLE IF NOT EXISTS items(id INTEGER PRIMARY KEY, name TEXT, note TEXT)")
    return db,err
}
` + strings.TrimPrefix(storeV1, storeHeader)
	a.write("internal/store/store.go", create)
	base := a.commit("store without migration files")
	// Adopt the release scenario after the store is already in use.
	a.write("internal/store/release_data_test.go", releaseData)
	a.write("internal/store/store.go", strings.Replace(create, `, name, note)`, `, name, "wrong:"+note)`, 1))
	r := mustCheck(t, a.dir, base, defaultMigrations)
	if !r.Checked || len(r.Problems) != 1 || !strings.Contains(r.Problems[0], "previous release rollback") {
		t.Fatalf("unchecked rollback: %+v", r)
	}
}
