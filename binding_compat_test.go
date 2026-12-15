package queryman

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"errors"
	"log"
	"reflect"
	"strings"
	"testing"
)

func assertNoDBCalls(t *testing.T) {
	t.Helper()
	stub.mu.Lock()
	defer stub.mu.Unlock()
	if stub.prepareCalls != 0 || stub.execCalls != 0 || stub.queryCalls != 0 {
		t.Fatalf("unexpected database calls: prepare=%d exec=%d query=%d", stub.prepareCalls, stub.execCalls, stub.queryCalls)
	}
}

func assertBoundSQL(t *testing.T, query string, args ...driver.Value) {
	t.Helper()
	stub.mu.Lock()
	defer stub.mu.Unlock()
	if strings.Join(strings.Fields(stub.lastQuery), " ") != query || !reflect.DeepEqual(stub.lastArgs, args) {
		t.Fatalf("got %q %#v, want %q %#v", stub.lastQuery, stub.lastArgs, query, args)
	}
}

func TestRejectEmptyINBeforeDB(t *testing.T) {
	man := newScanManager(t, nil)
	type filter struct {
		IDs any `db:"ids"`
	}
	check := func(where string, args ...any) {
		t.Helper()
		rows := man.QueryWithStmtContext(t.Context(), "SELECT id FROM t WHERE "+where, args...)
		defer rows.Close()
		_, execErr := man.ExecuteWithStmt("UPDATE t SET f=1 WHERE "+where, args...)
		for _, err := range []error{rows.GetError(), execErr} {
			if err == nil || !strings.Contains(err.Error(), `IN parameter "ids" has no values`) {
				t.Fatalf("%s with %#v: %v", where, args, err)
			}
			if _, ok := AsQueryError(err); ok {
				t.Fatalf("binding error wrapped as QueryError: %v", err)
			}
		}
	}
	var nilPtr *[]int64
	var nilSlice []int64
	for _, value := range []any{nil, nilPtr, nilSlice, []int64{}, &nilSlice, [0]int{}} {
		check("id IN ({ids}) OR id=2", filter{value})
		check("id NOT IN ({ids})", map[string]any{"ids": value})
		check("f={f} AND id IN ({ids})", 1, value)
		if value != nilPtr {
			check("id IN ({ids})", value)
		}
	}
	check("id IN ({ids})")
	check("id IN ({ids}) OR id=2", filter{&nilPtr})
	_, err := man.ExecuteWithStmt("DELETE FROM t WHERE id IN ({ids})", nilPtr)
	if err != ErrNilPtr || man.QueryWithStmt("SELECT id FROM t WHERE id IN ({ids})", nilPtr).GetError() != ErrNilPtr {
		t.Fatalf("first typed nil must preserve ErrNilPtr, got %v", err)
	}
	assertNoDBCalls(t)
}

func TestINExpansionAndOrdinaryNull(t *testing.T) {
	man := newScanManager(t, nil)
	var output strings.Builder
	man.preference.DebugLogger = log.New(&output, "", 0)
	man.preference.Debug = true
	ids := []int64{1, 2, 3}
	const q = "SELECT id FROM t WHERE id IN ({ids}) AND {Status} IS NULL"
	for _, list := range []any{&ids, []any{1, 2, 3}} {
		for _, args := range [][]any{
			{list, nil}, {map[string]any{"ids": list, "Status": nil}},
			{struct {
				IDs    any `db:"ids"`
				Status any
			}{list, nil}},
		} {
			r := man.QueryWithStmt(q, args...)
			if err := r.GetError(); err != nil {
				t.Fatal(err)
			}
			r.Close()
			assertBoundSQL(t, "SELECT id FROM t WHERE id IN (?,?,?) AND ? IS NULL", int64(1), int64(2), int64(3), nil)
		}
	}
	if !strings.Contains(output.String(), "SELECT id FROM t WHERE id IN (?,?,?) AND ? IS NULL") {
		t.Fatalf("missing expanded query: %s", output.String())
	}
	output.Reset()
	if _, err := man.ExecuteWithStmt("UPDATE t SET f=1 WHERE id IN ({ids})", map[string]any{"ids": ids}); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(output.String(), "UPDATE t SET f=1 WHERE id IN (?,?,?)") {
		t.Fatalf("missing expanded update: %s", output.String())
	}
	for _, input := range []any{[]any{nil}, sql.NullInt64{}} {
		if _, err := man.ExecuteWithStmt("UPDATE t SET f=1 WHERE id IN ({ids})", input); err != nil {
			t.Fatal(err)
		}
		assertBoundSQL(t, "UPDATE t SET f=1 WHERE id IN (?)", nil)
	}
	if _, err := man.ExecuteWithStmt("UPDATE t SET f={F} WHERE id={Id}", 1, nil); err != nil {
		t.Fatal(err)
	}
	assertBoundSQL(t, "UPDATE t SET f=? WHERE id=?", int64(1), nil)
}

func TestINKeywordAndExpansionBoundaries(t *testing.T) {
	for _, prefix := range []string{"id IN (", "id not in (\r\n", "lower(x)in("} {
		if !isInClause(prefix) {
			t.Errorf("missed %q", prefix)
		}
	}
	for _, prefix := range []string{"SELECT MIN(", "SELECT SIN (", "prefix_in(", "id not in\t (\n", "id IN (\t", "id IN /* set */ (", "id IN ( /* ids */ ", "f1in(", "id I N (", "id IN (?, "} {
		if isInClause(prefix) {
			t.Errorf("false IN in %q", prefix)
		}
	}
	man := newScanManager(t, nil)
	for _, fn := range []string{"MIN", "SIN"} {
		rows := man.QueryWithStmt("SELECT "+fn+"({X}) FROM t", map[string]any{"X": nil})
		if rows.GetError() != nil {
			t.Fatal(rows.GetError())
		}
		rows.Close()
		assertBoundSQL(t, "SELECT "+fn+"(?) FROM t", nil)
	}
	const q = "UPDATE t SET f=1 WHERE id IN ({A}, {B}) AND x IN ({C})"
	m := map[string]any{"A": 1, "B": 2, "C": []int64{3, 4}}
	if _, err := man.ExecuteWithStmt(q, m); err != nil {
		t.Fatal(err)
	}
	assertBoundSQL(t, "UPDATE t SET f=1 WHERE id IN (?, ?) AND x IN (?,?)", int64(1), int64(2), int64(3), int64(4))
	m["A"] = []int{1, 2}
	if _, err := man.ExecuteWithStmt(q, m); err == nil || stub.execCount() != 1 {
		t.Fatalf("multiple expansions: %v", err)
	}
}

func TestConditionalPositionalINAndNil(t *testing.T) {
	man := newScanManager(t, nil)
	for _, spec := range []struct {
		id, sql string
		kind    declareElementType
	}{
		{"read", "SELECT id FROM t WHERE id IN ({Ids})", eleTypeSelect},
		{"write", "UPDATE t SET f=1 WHERE id IN ({Ids})", eleTypeUpdate},
	} {
		c := newIfClause("Optional", " AND f={Optional}", "")
		if err := man.registStatement(QueryStatement{Id: spec.id, Query: spec.sql + c.id, eleType: spec.kind, clause: []IfClause{c}}); err != nil {
			t.Fatal(err)
		}
	}
	_, execErr := man.ExecuteWithStmt("write", nil)
	for _, err := range []error{execErr, man.QueryRowWithStmt("read", nil).Scan(new(int))} {
		if err == nil || !strings.Contains(err.Error(), `IN parameter "Ids"`) {
			t.Fatalf("nil: %v", err)
		}
	}
	assertNoDBCalls(t)
	ids := []int64{2, 3}
	rows := man.QueryWithStmt("read", ids)
	defer rows.Close()
	if rows.GetError() != nil {
		t.Fatal(rows.GetError())
	}
	assertBoundSQL(t, "SELECT id FROM t WHERE id IN (?,?)", int64(2), int64(3))
	if _, err := man.ExecuteWithStmt("write", ids); err != nil {
		t.Fatal(err)
	}
	assertBoundSQL(t, "UPDATE t SET f=1 WHERE id IN (?,?)", int64(2), int64(3))
}

func TestMissingParameterDiagnostics(t *testing.T) {
	man := newScanManager(t, nil)
	const q = "SELECT 'literal_marker' FROM t WHERE id IN ({Ids}) AND f={Status}"
	if err := man.registStatement(QueryStatement{Id: "findRows", Query: q, eleType: eleTypeSelect}); err != nil {
		t.Fatal(err)
	}
	type filter struct{ Ids []int }
	for _, name := range []string{q, "findRows"} {
		for _, v := range []any{
			filter{[]int{1}},
			map[string]any{"Ids": []int{1}, "wrong": "value_marker"},
			struct {
				Ids []int `json:"tag_marker"`
			}{[]int{1}},
		} {
			err := man.QueryWithStmt(name, v).GetError()
			if err == nil {
				t.Fatal("missing key accepted")
			}
			msg := err.Error()
			if !strings.Contains(msg, `"Status"`) || strings.Contains(msg, "marker") || strings.Contains(msg, "NORMAL") || strings.Contains(msg, "[findRows]") != (name == "findRows") {
				t.Fatalf("unexpected message %q", msg)
			}
			if _, ok := v.(filter); ok && !strings.Contains(msg, "filter") {
				t.Fatalf("missing type: %s", msg)
			}
		}
	}
	assertNoDBCalls(t)
}

func TestNamedRowPreflightAndBulkRollback(t *testing.T) {
	type Base struct {
		ID int `db:"member_no"`
	}
	type embedded struct{ *Base }
	type conflict struct {
		X int `db:"member_no"`
		Y int `db:"MEMBER_NO"`
	}
	type M = map[string]any
	const q = "INSERT INTO t(id) VALUES ({member_no})"
	for _, tc := range []struct {
		name string
		rows any
		want string
	}{
		{"nilFirst", []*Base{nil, {1}}, ""},
		{"nilLater", []*Base{{1}, {2}, nil}, ""},
		{"embedded", []embedded{{&Base{1}}, {nil}}, "nil pointer"},
		{"missing", []any{Base{1}, struct{ Other int }{2}}, "member_no"},
		{"duplicate", []any{Base{1}, conflict{}}, "duplicate"},
		{"mixed", []any{Base{1}, 123}, "expected struct"},
		{"map", []M{{"member_no": 1}, {"Other": "value_marker"}}, "member_no"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			man := newScanManager(t, nil)
			bulk, err := man.CreateBulkWithStmt(q)
			if err != nil {
				t.Fatal(err)
			}
			if err = bulk.AddBatch(Base{77}); err != nil {
				t.Fatal(err)
			}
			_, execErr := man.ExecuteWithStmtContext(t.Context(), q, tc.rows)
			for _, e := range []error{execErr, bulk.AddBatch(tc.rows)} {
				if tc.want == "" {
					if e != ErrNilPtr || !errors.Is(e, ErrNilPtr) {
						t.Fatalf("sentinel: %v", e)
					}
				} else if e == nil || !strings.Contains(e.Error(), "row 1") || !strings.Contains(e.Error(), tc.want) || strings.Contains(e.Error(), "value_marker") {
					t.Fatalf("unexpected error %v", e)
				}
			}
			assertNoDBCalls(t)
			if _, err = bulk.Execute(); err != nil {
				t.Fatal(err)
			}
			assertBoundSQL(t, "INSERT INTO t(id) VALUES (?)", int64(77))
		})
	}
}

func TestNamedRowsRepeatKeyAndCancellation(t *testing.T) {
	man := newScanManager(t, nil)
	const q = "UPDATE t SET a={Id} WHERE b={Id}"
	rows := []map[string]any{{"Id": 11}, {"Id": 22}}
	_, err := man.ExecuteWithStmtContext(expiredContext(), q, rows)
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatal(err)
	}
	assertNoDBCalls(t)
	if _, err = man.ExecuteWithStmt(q, rows); err != nil || stub.execCount() != 2 {
		t.Fatalf("repeat: %v", err)
	}
	assertBoundSQL(t, "UPDATE t SET a=? WHERE b=?", int64(22), int64(22))
	b, err := man.CreateBulkWithStmt("INSERT INTO t(a,b) VALUES ({Id},{Id})")
	if err != nil {
		t.Fatal(err)
	}
	if err = b.AddBatch(rows); err != nil {
		t.Fatal(err)
	}
	if _, err = b.Execute(); err != nil {
		t.Fatal(err)
	}
	assertBoundSQL(t, "INSERT INTO t(a,b) VALUES (?,?),(?,?)", int64(11), int64(11), int64(22), int64(22))
}

type bindValueFunc func() (driver.Value, error)

func (f bindValueFunc) Value() (driver.Value, error) { return f() }

func TestRowsBoundOnceBeforeDriverConversion(t *testing.T) {
	man := newScanManager(t, nil)
	type Base struct {
		ID bindValueFunc `db:"member_no"`
	}
	type row struct{ *Base }
	var calls int
	next := &row{&Base{func() (driver.Value, error) { calls++; return int64(2), nil }}}
	first := &row{&Base{func() (driver.Value, error) { calls++; next.Base = nil; return int64(1), nil }}}
	const q = "UPDATE t SET f=1 WHERE id={member_no}"
	if _, err := man.ExecuteWithStmt(q, []*row{first, next}); err != nil || calls != 2 || stub.execCount() != 2 {
		t.Fatalf("calls=%d exec=%d err=%v", calls, stub.execCount(), err)
	}
	assertBoundSQL(t, "UPDATE t SET f=1 WHERE id=?", int64(2))
}

func TestEmbeddedValuerKeepsScalarBehavior(t *testing.T) {
	man := newScanManager(t, &scanRows{[]string{"code_id"}, [][]driver.Value{{int64(4)}}})
	type row struct {
		sql.NullInt64
		Id int64 `db:"code_id"`
	}
	in := row{sql.NullInt64{Int64: 77, Valid: true}, 3}
	const q = "INSERT INTO t(id) VALUES ({code_id})"
	if _, err := man.ExecuteWithStmt(q, in); err != nil {
		t.Fatal(err)
	}
	assertBoundSQL(t, "INSERT INTO t(id) VALUES (?)", int64(77))
	var dst row
	if err := man.QueryRowWithStmt("members").Scan(&dst); err != nil || !dst.Valid || dst.Int64 != 4 || dst.Id != 0 {
		t.Fatalf("%+v, %v", dst, err)
	}
	// A named field keeps the containing struct on the record path.
	type record struct {
		Nullable sql.NullInt64
		Id       int64 `db:"code_id"`
	}
	b, err := man.CreateBulkWithStmt(q)
	if err != nil {
		t.Fatal(err)
	}
	// The scalar path does not enqueue a struct row. Only the named-field
	// record below should contribute a value to the generated INSERT.
	if err = b.AddBatch(in); err == nil {
		t.Fatal("scalar Valuer accepted as a row")
	}
	if err = b.AddBatch(record{in.NullInt64, in.Id}); err != nil {
		t.Fatal(err)
	}
	if _, err = b.Execute(); err != nil {
		t.Fatal(err)
	}
	assertBoundSQL(t, "INSERT INTO t(id) VALUES (?)", int64(3))
}

// A packed positional query may legitimately bind a typed nil scalar as
// NULL. A top-level nil pointer still refers to the parameter object itself.
func TestPackedQueryTypedNil(t *testing.T) {
	man := newScanManager(t, nil)
	var id *int64
	const q = "SELECT {id} IS NULL"
	rows := man.QueryWithStmt(q, []any{id})
	defer rows.Close()
	if err := rows.GetError(); err != nil {
		t.Fatal(err)
	}
	assertBoundSQL(t, "SELECT ? IS NULL", nil)
	if err := man.QueryWithStmt(q, id).GetError(); err != ErrNilPtr {
		t.Fatalf("top-level nil: %v", err)
	}
}

func TestRejectedINDoesNotRecordExecution(t *testing.T) {
	man := newScanManager(t, nil)
	man.execRecordChan = make(chan queryExecution, 2)
	defer func() { man.execRecordChan = nil }()
	const q = "UPDATE t SET f=1 WHERE id IN ({ids})"
	if _, err := man.ExecuteWithStmt(q, []int64{}); err == nil {
		t.Fatal("empty IN accepted")
	}
	if len(man.execRecordChan) != 0 {
		t.Error("rejected statement recorded as an execution")
	}
	assertNoDBCalls(t)
	if _, err := man.ExecuteWithStmt(q, []int64{1, 2}); err != nil {
		t.Fatal(err)
	}
	if len(man.execRecordChan) != 1 {
		t.Fatal("missing execution record")
	}
}

func TestLegacyINSeparators(t *testing.T) {
	man := newScanManager(t, nil)
	type row struct{ Status, A, B int }
	for _, clause := range []string{"IN (\n\t{A}, {B})", "IN\t({A}, {B})", "IN (/*ids*/{A}, {B})", "IN /*ids*/ ({A}, {B})"} {
		q := "UPDATE t SET f={Status} WHERE id " + clause
		for _, args := range []any{[]row{{1, 12, 49}, {2, 49, 50}}, []map[string]any{{"Status": 1, "A": 12, "B": 49}}, []any{1, 12, 49}} {
			if _, err := man.ExecuteWithStmt(q, args); err != nil {
				t.Fatalf("%s %T: %v", clause, args, err)
			}
		}
		r := man.QueryWithStmt("SELECT id FROM t WHERE id "+clause, []any{12, 49})
		r.Close()
		if err := r.GetError(); err != nil {
			t.Fatal(err)
		}
	}
	if stub.execCount() != 16 {
		t.Fatalf("got %d writes", stub.execCount())
	}
}

func TestINBytesRemainScalarOnlyForLegacySeparators(t *testing.T) {
	man := newScanManager(t, nil)
	id := []byte("12")
	for _, tc := range []struct {
		clause, expected string
		args             []driver.Value
	}{
		{"IN (\t{Id})", "IN ( ?)", []driver.Value{id}},
		{"IN (/*id*/{Id})", "IN (/*id*/?)", []driver.Value{id}},
		{"IN ({Id})", "IN (?,?)", []driver.Value{int64(49), int64(50)}},
	} {
		const prefix = "UPDATE t SET f=1 WHERE id "
		if _, err := man.ExecuteWithStmt(prefix+tc.clause, map[string]any{"Id": id}); err != nil {
			t.Fatal(err)
		}
		assertBoundSQL(t, prefix+tc.expected, tc.args...)
	}
}

func TestBulkRejectsDroppedArguments(t *testing.T) {
	man := newScanManager(t, nil)
	b, err := man.CreateBulkWithStmt("INSERT INTO t(id,f) VALUES ({Id},{F})")
	if err != nil {
		t.Fatal(err)
	}
	if _, err = b.Execute(); err == nil {
		t.Fatal("empty parameterized bulk accepted")
	}
	assertNoDBCalls(t)
	if err = b.AddBatch(map[string]any{"Id": 1, "F": 2}); err != nil {
		t.Fatal(err)
	}
	for _, args := range [][]any{{3, 4}, {[]any{3, 4}}, {[]int{3, 4}}} {
		if err = b.AddBatch(args...); err == nil {
			t.Fatalf("dropped %#v", args)
		}
	}
	if err = b.AddBatch([][]int{{5, 6}}); err != nil {
		t.Fatal(err)
	}
	if _, err = b.ExecuteContext(t.Context()); err != nil {
		t.Fatal(err)
	}
	assertBoundSQL(t, "INSERT INTO t(id,f) VALUES (?,?),(?,?)", int64(1), int64(2), int64(5), int64(6))
	static, err := man.CreateBulkWithStmt("INSERT INTO t(id) VALUES (7)")
	if err != nil {
		t.Fatal(err)
	}
	if _, err = static.Execute(); err != nil {
		t.Fatal(err)
	}
	assertBoundSQL(t, "INSERT INTO t(id) VALUES (7)")
}

func TestNamedRowsCanceledBeforePrepare(t *testing.T) {
	man := newScanManager(t, nil)
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	calls := 0
	_, err := execNamedRows(newContextBoundProxy(man, ctx), QueryStatement{Id: "insert"}, []any{1, 2}, func(_ QueryStatement, row any) ([]any, error) {
		calls++
		cancel()
		return []any{row}, nil
	})
	if calls != 1 {
		t.Fatalf("bound %d rows after cancellation during first row", calls)
	}
	if qe, ok := AsQueryError(err); !ok || qe.Op != "bind" || !errors.Is(err, context.Canceled) {
		t.Fatalf("unexpected cancellation: %v", err)
	}
	assertNoDBCalls(t)
}
