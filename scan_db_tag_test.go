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

func newScanManager(t *testing.T, rows *scanRows) *QueryMan {
	t.Helper()
	stub.reset()
	t.Cleanup(stub.reset)
	stub.rows = rows
	pref := NewQuerymanPreference(t.TempDir(), "")
	pref.DriverName = "queryman-stub"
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
		ID    int64  `db:"member_no"`
		Name  string `db:""`
		Email sql.NullString
	}
	for _, single := range []bool{true, false} {
		name := "Query"
		if single {
			name = "QueryRow"
		}
		t.Run(name, func(t *testing.T) {
			man := newScanManager(t, &scanRows{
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
		Other string `db:"name"`
		A     int    `db:"duplicate"`
		B     int    `db:"DUPLICATE"`
	}
	for _, column := range []string{"token", "name", "unknown", "duplicate"} {
		for _, method := range []string{"Query", "QueryRow"} {
			t.Run(method+"/"+column, func(t *testing.T) {
				man := newScanManager(t, &scanRows{[]string{column}, [][]driver.Value{{int64(5)}}})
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
					"name":      `ambiguous column "name"`,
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
	man := newScanManager(t, data())
	var got struct {
		MemberNo int64
		Name     string
	}
	if err := man.QueryRowWithStmt("members").Scan(&got); err != nil || got.MemberNo != 7 || got.Name != "Kim" {
		t.Fatalf("default scan: %+v, %v", got, err)
	}
	enabled := newScanManager(t, data())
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
	man := newScanManager(t, &scanRows{[]string{"member_name", "age"}, [][]driver.Value{{"Kim", int64(37)}}})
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
			man := newScanManager(t, &scanRows{[]string{col}, [][]driver.Value{{int64(5)}}})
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
				man := newScanManager(t, &scanRows{[]string{col}, [][]driver.Value{{"Kim"}}})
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

func TestScanLegacyDuplicateColumns(t *testing.T) {
	for _, method := range []string{"Query", "QueryRow"} {
		t.Run(method, func(t *testing.T) {
			scan := func(columns []string, values []driver.Value, dst any) error {
				man := newScanManager(t, &scanRows{columns, [][]driver.Value{values}})
				if method == "QueryRow" {
					return man.QueryRowWithStmt("members").Scan(dst)
				}
				rows := man.QueryWithStmt("members")
				defer rows.Close()
				if !rows.Next() {
					t.Fatalf("missing row: %v", rows.GetError())
				}
				return rows.Scan(dst)
			}
			for _, cols := range [][]string{{"id", "id"}, {"ID", "Id"}, {"id", "id_"}} {
				var row struct{ Id int64 }
				if err := scan(cols, []driver.Value{int64(7), int64(8)}, &row); err != nil || row.Id != 8 {
					t.Errorf("%v: %+v, %v", cols, row, err)
				}
			}

			// A plain field ignores NULL. A Scanner must see both values.
			cols, values := []string{"id", "id"}, []driver.Value{int64(7), nil}
			var plain struct{ Id int64 }
			if err := scan(cols, values, &plain); err != nil || plain.Id != 7 {
				t.Fatalf("plain: %+v, %v", plain, err)
			}
			var nullable struct{ Id sql.NullInt64 }
			nullable.Id = sql.NullInt64{Int64: 42, Valid: true}
			if err := scan(cols, values, &nullable); err != nil || nullable.Id.Valid {
				t.Fatalf("nullable: %+v, %v", nullable, err)
			}
			type member struct {
				Name string `db:"member_name"`
			}
			var dst member
			if err := scan([]string{"name", "NAME"}, []driver.Value{"a", "b"}, &dst); err != nil || dst.Name != "b" {
				t.Fatalf("legacy name: %+v, %v", dst, err)
			}
			for _, pair := range [][]string{{"name", "member_name"}, {"member_name", "name"}, {"member_name", "MEMBER_NAME"}} {
				err := scan(pair, []driver.Value{"c", "d"}, &dst)
				if err == nil || !strings.Contains(err.Error(), "both map") || dst.Name != "b" {
					t.Errorf("%v: %+v, %v", pair, dst, err)
				}
			}
			if err := scan([]string{"name", "unknown"}, []driver.Value{"c", "d"}, &dst); err == nil || dst.Name != "b" {
				t.Errorf("unknown column changed destination: %+v, %v", dst, err)
			}
		})
	}
}
