package queryman

import (
	"database/sql"
	"database/sql/driver"
	"io"
	"strings"
	"testing"
	"time"
)

type scanRows struct {
	columns []string
	data    [][]driver.Value
}

func (r *scanRows) Columns() []string { return r.columns }
func (r *scanRows) Close() error      { return nil }
func (r *scanRows) Next(dest []driver.Value) error {
	if len(r.data) == 0 {
		return io.EOF
	}
	copy(dest, r.data[0])
	r.data = r.data[1:]
	return nil
}

func newScanManager(t *testing.T, useTags bool, rows *scanRows) *QueryMan {
	t.Helper()
	stub.reset()
	t.Cleanup(stub.reset)
	stub.rows = rows
	pref := NewQuerymanPreference(t.TempDir(), "")
	pref.DriverName = "queryman-stub"
	if useTags {
		pref.UseDBTags = true
	}
	man, err := NewQueryman(pref)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { man.Close() })
	man.statementMap["MEMBERS"] = QueryStatement{Id: "members", Query: "SELECT id AS member_no, name, email FROM members", eleType: eleTypeSelect}
	return man
}

func TestScanDBTags(t *testing.T) {
	type member struct {
		ID       int64 `db:"member_no"`
		MemberNo int64
		Name     string `db:""`
		Email    sql.NullString
	}
	for _, single := range []bool{true, false} {
		name := "Query"
		if single {
			name = "QueryRow"
		}
		t.Run(name, func(t *testing.T) {
			man := newScanManager(t, true, &scanRows{
				columns: []string{"MEMBER_NO", "name", "email"},
				data:    [][]driver.Value{{int64(7), "Kim", "kim@example.com"}, {int64(8), "Lee", nil}},
			})
			var got member
			want := member{ID: 7, Name: "Kim", Email: sql.NullString{String: "kim@example.com", Valid: true}}
			if single {
				if err := man.QueryRowWithStmt("members").Scan(&got); err != nil || got != want {
					t.Fatalf("got %+v, %v, want %+v", got, err, want)
				}
				return
			}
			rows := man.QueryWithStmt("members")
			defer rows.Close()
			for _, expected := range []member{want, {ID: 8, Name: "Lee"}} {
				if !rows.Next() {
					t.Fatalf("missing row: %v", rows.GetError())
				}
				if err := rows.Scan(&got); err != nil || got != expected {
					t.Fatalf("got %+v, %v, want %+v", got, err, expected)
				}
			}
		})
	}
}

func TestScanDBTagsErrors(t *testing.T) {
	type member struct {
		Token string `db:"-"`
		Name  string `db:"alias"`
		A     int    `db:"duplicate"`
		B     int    `db:"DUPLICATE"`
	}
	for _, column := range []string{"token", "name", "unknown", "duplicate"} {
		for _, method := range []string{"Query", "QueryRow"} {
			t.Run(method+"/"+column, func(t *testing.T) {
				man := newScanManager(t, true, &scanRows{[]string{column}, [][]driver.Value{{int64(5)}}})
				got := member{Token: "keep"}
				var err error
				if method == "QueryRow" {
					err = man.QueryRowWithStmt("members").Scan(&got)
				} else {
					rows := man.QueryWithStmt("members")
					defer rows.Close()
					if !rows.Next() {
						t.Fatal("missing row")
					}
					err = rows.Scan(&got)
				}
				msg := map[string]string{
					"token":     `column "token" cannot map to field Token excluded by db:"-"`,
					"name":      `column "name" cannot map to field Name tagged as "alias"`,
					"unknown":   `column "unknown" has no matching struct field`,
					"duplicate": "duplicate db tag",
				}[column]
				if err == nil || !strings.Contains(err.Error(), msg) || got != (member{Token: "keep"}) {
					t.Fatalf("got %+v, err %v", got, err)
				}
				if _, ok := AsQueryError(err); !ok {
					t.Fatalf("expected QueryError, got %v", err)
				}
			})
		}
	}
}

func TestScanDBTagsCompatibility(t *testing.T) {
	data := func() *scanRows { return &scanRows{[]string{"member_no", "name"}, [][]driver.Value{{int64(7), "Kim"}}} }
	man := newScanManager(t, false, data())
	var got struct {
		ID       int64 `db:"member_no"`
		MemberNo int64
		Name     string `db:"-"`
	}
	if err := man.QueryRowWithStmt("members").Scan(&got); err != nil || got.ID != 0 || got.MemberNo != 7 || got.Name != "Kim" {
		t.Fatalf("default scan: %+v, %v", got, err)
	}
	enabled := newScanManager(t, true, data())
	var id int64
	var name string
	if err := enabled.QueryRowWithStmt("members").Scan(&id, &name); err != nil || id != 7 || name != "Kim" {
		t.Fatalf("positional scan: %d %s, %v", id, name, err)
	}
}

func TestScanEmbeddedTagsInTransaction(t *testing.T) {
	type Base struct {
		Name string `db:"member_name,omitempty"`
		Age  int    `db:",omitempty"`
	}
	var dst struct{ *Base }
	dst.Base = &Base{}
	man := newScanManager(t, true, &scanRows{[]string{"member_name", "age"}, [][]driver.Value{{"Kim", int64(37)}}})
	tx, err := man.Begin()
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback()
	err = tx.QueryRowWithStmtContext(t.Context(), "members").Scan(&dst)
	if err != nil || dst.Name != "Kim" || dst.Age != 37 {
		t.Fatalf("got %+v, %v", dst.Base, err)
	}
}

func TestScanExcludedEmbeddedFields(t *testing.T) {
	type Base struct {
		Name string `db:"member_name"`
		Age  int
	}
	type Nested struct {
		Base `db:"-"`
	}
	for _, col := range []string{"member_name", "name", "age"} {
		t.Run(col, func(t *testing.T) {
			var dst struct{ Nested }
			man := newScanManager(t, true, &scanRows{[]string{col}, [][]driver.Value{{int64(5)}}})
			err := man.QueryRowWithStmt("members").Scan(&dst)
			if err == nil || !strings.Contains(err.Error(), col) || dst.Base != (Base{}) {
				t.Fatalf("got %+v, %v", dst, err)
			}
		})
	}
}

func TestScanNilEmbeddedPointer(t *testing.T) {
	type Base struct {
		Name string `db:"member_name"`
	}
	for _, col := range []string{"name", "member_name"} {
		for _, method := range []string{"Query", "QueryRow"} {
			t.Run(method+"/"+col, func(t *testing.T) {
				man := newScanManager(t, col == "member_name", &scanRows{[]string{col}, [][]driver.Value{{"Kim"}}})
				var dst struct{ *Base }
				done := make(chan error, 1)
				go func() {
					if method == "QueryRow" {
						done <- man.QueryRowWithStmt("members").Scan(&dst)
						return
					}
					rows := man.QueryWithStmt("members")
					if !rows.Next() {
						done <- rows.GetError()
						return
					}
					err := rows.Scan(&dst)
					rows.Close()
					done <- err
				}()
				select {
				case err := <-done:
					if err == nil || !strings.Contains(err.Error(), "nil pointer") || dst.Base != nil {
						t.Fatalf("got %+v, %v", dst, err)
					}
				case <-time.After(2 * time.Second):
					t.Fatal("Scan or Close blocked")
				}
			})
		}
	}
}
