/*
 * Copyright (c) 2026 DREAMUS COMPANY.
 * All right reserved.
 * This software is the confidential and proprietary information of DREAMUS COMPANY.
 * You shall not disclose such Confidential Information and
 * shall use it only in accordance with the terms of the license agreement
 * you entered into with DREAMUS COMPANY.
 */

package queryman

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"errors"
	"testing"
	"time"

	"github.com/go-sql-driver/mysql"
)

func openIntegrationMan(t *testing.T, dsn string, stmts map[string]QueryStatement) *QueryMan {
	t.Helper()
	db, err := sql.Open("mysql", dsn)
	if err != nil {
		t.Fatal(err)
	}
	if err := db.Ping(); err != nil {
		db.Close()
		t.Fatal(err)
	}
	return &QueryMan{db: db, statementMap: stmts}
}

// TestIntegrationReadTimeoutWrapsInvalidConn DSN readTimeout 초과 시 ErrInvalidConn이
// QueryError로 래핑되고 elapsed가 readTimeout 이상임을 검증한다.
func TestIntegrationReadTimeoutWrapsInvalidConn(t *testing.T) {
	dsn := integrationDSN(t, "readTimeout=1s&timeout=5s")
	man := openIntegrationMan(t, dsn, map[string]QueryStatement{
		"SLEEP2": {Id: "sleep2", Query: "select sleep(2)", eleType: eleTypeSelect},
	})
	defer man.db.Close()

	var v int
	err := man.QueryRowWithStmt("sleep2").Scan(&v)
	if err == nil {
		t.Fatal("expected readTimeout error")
	}
	if !errors.Is(err, mysql.ErrInvalidConn) {
		t.Errorf("expected ErrInvalidConn in chain, got: %v", err)
	}
	if !IsConnError(err) {
		t.Errorf("IsConnError must be true, err: %v", err)
	}
	qe, ok := AsQueryError(err)
	if !ok {
		t.Fatalf("expected QueryError, got: %v", err)
	}
	if qe.Elapsed < time.Second {
		t.Errorf("elapsed must be >= readTimeout(1s), got: %v", qe.Elapsed)
	}
}

// TestIntegrationContextTimeoutIsDeadlineExceeded context deadline을 readTimeout보다
// 짧게 두면 context.DeadlineExceeded로 확정 구분됨을 검증한다.
func TestIntegrationContextTimeoutIsDeadlineExceeded(t *testing.T) {
	dsn := integrationDSN(t, "readTimeout=10s&timeout=5s")
	man := openIntegrationMan(t, dsn, map[string]QueryStatement{
		"SLEEP2": {Id: "sleep2", Query: "select sleep(2)", eleType: eleTypeSelect},
	})
	defer man.db.Close()

	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()

	var v int
	err := man.QueryRowWithStmtContext(ctx, "sleep2").Scan(&v)
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("expected context.DeadlineExceeded, got: %v", err)
	}
	if !IsTimeout(err) {
		t.Errorf("IsTimeout must be true, err: %v", err)
	}
}

// TestIntegrationRowsStreamingTimeout 다중행 스트리밍 중 readTimeout이 rows 단계에서
// 발생해 QueryError로 래핑됨을 검증한다. 행 사이 지연을 위해 큰 결과셋을 사용한다.
func TestIntegrationRowsStreamingTimeout(t *testing.T) {
	dsn := integrationDSN(t, "readTimeout=1s&timeout=5s")
	man := openIntegrationMan(t, dsn, map[string]QueryStatement{
		// 첫 행은 즉시, 이후 SLEEP으로 스트리밍 중 지연을 유발
		"STREAM": {Id: "stream", Query: "select 1 as n union all select sleep(2)", eleType: eleTypeSelect},
	})
	defer man.db.Close()

	result := man.QueryWithStmt("stream")
	if result.GetError() != nil {
		// 첫 응답 단계에서 났다면 그것도 래핑되어 있어야 한다
		if _, ok := AsQueryError(result.GetError()); !ok {
			t.Fatalf("query-stage error must be wrapped: %v", result.GetError())
		}
		return
	}
	defer result.Close()

	var streamErr error
	for result.Next() {
		var n int
		if err := result.Scan(&n); err != nil {
			streamErr = err
			break
		}
	}
	if streamErr == nil {
		t.Skip("streaming timeout not reproduced in this environment")
	}
	if _, ok := AsQueryError(streamErr); !ok {
		t.Errorf("rows-stage error must be wrapped as QueryError, got: %v", streamErr)
	}
}

// TestIntegrationScanDBTags verifies driver-provided aliases inside a transaction.
func TestIntegrationScanDBTags(t *testing.T) {
	pref := NewQuerymanPreference(t.TempDir(), integrationDSN(t, "timeout=5s"))
	man, err := NewQueryman(pref)
	if err != nil {
		t.Fatal(err)
	}
	defer man.Close()
	tx, err := man.Begin()
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback()

	var member struct {
		ID   int64 `db:"member_no"`
		Name string
	}
	err = tx.QueryRowWithStmtContext(t.Context(), "SELECT ? AS member_no, 'Kim' AS name", 7).Scan(&member)
	if err != nil || member.ID != 7 || member.Name != "Kim" {
		t.Fatalf("transaction scan: %+v, %v", member, err)
	}
}

func TestIntegrationDBTagRoundTrip(t *testing.T) {
	man := newMySQLManager(t)
	ctx := t.Context()
	tx, err := man.BeginTx(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback()
	if _, err = tx.ExecuteWithStmt("CREATE TEMPORARY TABLE tag_members (member_no BIGINT PRIMARY KEY, member_name VARCHAR(50))"); err != nil {
		t.Fatal(err)
	}
	type member struct {
		ID   int64  `db:"member_no"`
		Name string `db:"member_name,omitempty"`
	}
	const insert = "INSERT INTO tag_members (member_no,member_name) VALUES ({member_no},{Name})"
	first := member{1, "one"}
	if _, err = tx.ExecuteWithStmtContext(ctx, insert, &first); err != nil {
		t.Fatal(err)
	}
	if _, err = tx.ExecuteWithStmt(insert, []member{{2, "two"}, {3, "three"}}); err != nil {
		t.Fatal(err)
	}
	bulk, err := tx.CreateBulkWithStmt(insert)
	if err != nil {
		t.Fatal(err)
	}
	if err = bulk.AddBatch(member{4, "four"}); err != nil {
		t.Fatal(err)
	}
	if err = bulk.AddBatch([]*member{{5, "five"}, {6, "six"}}); err != nil {
		t.Fatal(err)
	}
	if _, err = bulk.ExecuteContext(ctx); err != nil {
		t.Fatal(err)
	}
	first.Name = "updated"
	if _, err = tx.ExecuteWithStmt("UPDATE tag_members SET member_name={MEMBER_NAME} WHERE member_no={ID}", first); err != nil {
		t.Fatal(err)
	}
	var got member
	err = tx.QueryRowWithStmtContext(ctx, "SELECT member_no, member_name FROM tag_members WHERE member_no={member_no}", first).Scan(&got)
	if err != nil || got != first {
		t.Fatalf("got %+v, %v", got, err)
	}
	filter := struct {
		IDs  []int64 `db:"member_ids"`
		Skip string  `db:"skip_name"`
	}{[]int64{2, 3, 4, 5, 6}, "three"}
	rows := tx.QueryWithStmtContext(ctx, "SELECT member_no, member_name AS name FROM tag_members WHERE member_no IN ({MEMBER_IDS}) AND member_name <> {skip_name} ORDER BY member_no", &filter)
	defer rows.Close()
	if err = rows.GetError(); err != nil {
		t.Fatal(err)
	}
	for _, want := range []member{{2, "two"}, {4, "four"}, {5, "five"}, {6, "six"}} {
		if !rows.Next() {
			t.Fatalf("missing %+v", want)
		}
		if err = rows.Scan(&got); err != nil || got != want {
			t.Fatalf("got %+v, %v; want %+v", got, err, want)
		}
	}
	if rows.Next() {
		t.Fatal("unexpected extra row")
	}
	res, err := tx.ExecuteWithStmtContext(ctx, "DELETE FROM tag_members WHERE member_no IN ({member_ids})", filter)
	if err != nil {
		t.Fatal(err)
	}
	if n, err := res.RowsAffected(); err != nil || n != 5 {
		t.Fatalf("deleted %d, %v", n, err)
	}
}

// Check the committed state as well as returned errors. This table lives only
// in the disposable test database, so different connections can see the rows.
func TestIntegrationBindingGuards(t *testing.T) {
	man := newMySQLManager(t)
	mustExec := func(q string, args ...any) {
		t.Helper()
		if _, err := man.ExecuteWithStmt(q, args...); err != nil {
			t.Fatal(err)
		}
	}
	count := func(where string, want int) {
		t.Helper()
		var got int
		if err := man.QueryRowWithStmt("SELECT COUNT(*) FROM binding_guard WHERE " + where).Scan(&got); err != nil || got != want {
			t.Fatalf("%s: got %d, want %d, err=%v", where, got, want, err)
		}
	}
	mustExec("CREATE TABLE binding_guard (id BIGINT PRIMARY KEY, flag INT DEFAULT 0) ENGINE=InnoDB")
	t.Cleanup(func() { mustExec("DROP TABLE binding_guard") })
	mustExec("INSERT INTO binding_guard(id) VALUES (1),(2),(3)")
	const join = "SELECT a.id, b.id FROM binding_guard a JOIN binding_guard b ON b.id=2 WHERE a.id=1"
	var dest struct{ Id int64 }
	if err := man.QueryRowWithStmt(join).Scan(&dest); err != nil || dest.Id != 2 {
		t.Fatalf("duplicate JOIN: %+v %v", dest, err)
	}

	const update = "UPDATE binding_guard SET flag=1 WHERE id IN ({Ids}) OR id=2"
	for _, arg := range []any{struct{ Ids *[]int64 }{}, map[string]any{"Ids": nil}, []int64{}, struct {
		IDs []int64 `db:"ids"`
	}{}} {
		if _, err := man.ExecuteWithStmtContext(t.Context(), update, arg); err == nil {
			t.Fatalf("empty IN accepted for %T", arg)
		}
	}
	count("flag=1", 0)
	const filter = "UPDATE binding_guard SET flag=1 WHERE id IN ({Ids}) AND {Status} IS NULL"
	ids := []int64{1, 2}
	for _, arg := range []any{struct{ Ids []int64 }{ids}, map[string]any{"Ids": ids}} {
		if _, err := man.ExecuteWithStmt(filter, arg); err == nil {
			t.Fatalf("missing Status accepted for %T", arg)
		}
	}
	count("flag=1", 0)
	mustExec(filter, map[string]any{"Ids": &ids, "Status": nil})
	count("flag=1", 2)

	type Base struct{ Id int64 }
	type embedded struct{ *Base }
	const insert = "INSERT INTO binding_guard(id) VALUES ({Id})"
	for _, rows := range []any{
		[]*Base{{4}, {5}, nil},
		[]embedded{{&Base{4}}, {}},
		[]any{Base{4}, struct{ Other int }{5}},
		[]map[string]any{{"Id": 4}, {"Other": 5}},
	} {
		if _, err := man.ExecuteWithStmt(insert, rows); err == nil {
			t.Fatalf("invalid rows accepted for %T", rows)
		}
		count("id>3", 0)
	}

	b, err := man.CreateBulkWithStmt(insert)
	if err != nil {
		t.Fatal(err)
	}
	if err = b.AddBatch(Base{6}); err != nil {
		t.Fatal(err)
	}
	if err = b.AddBatch([]map[string]any{{"Id": 4}, {"wrong": 5}}); err == nil {
		t.Fatal("invalid map accepted")
	}
	if err = b.AddBatch([]*Base{{7}, nil}); err != ErrNilPtr {
		t.Fatalf("bad nil error: %v", err)
	}
	if _, err = b.ExecuteContext(t.Context()); err != nil {
		t.Fatal(err)
	}
	count("id>3", 1)
	count("id=6", 1)

	// Value conversion still runs in database/sql. The transaction owns rollback.
	tx, err := man.BeginTx(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback()
	conversion := errors.New("conversion failed")
	values := []struct{ Id bindValueFunc }{
		{func() (driver.Value, error) { return int64(8), nil }},
		{func() (driver.Value, error) { return nil, conversion }},
	}
	if _, err = tx.ExecuteWithStmtContext(t.Context(), insert, values); !errors.Is(err, conversion) {
		t.Fatalf("unexpected conversion error: %v", err)
	}
	var n int
	if err = tx.QueryRowWithStmt("SELECT COUNT(*) FROM binding_guard WHERE id=8").Scan(&n); err != nil || n != 1 {
		t.Fatalf("before rollback n=%d err=%v", n, err)
	}
	if err = tx.Rollback(); err != nil {
		t.Fatal(err)
	}
	count("id=8", 0)
}

func TestIntegrationLegacyINTargets(t *testing.T) {
	tx, err := newMySQLManager(t).BeginTx(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback()
	exec := func(q string, args ...any) {
		t.Helper()
		if _, err := tx.ExecuteWithStmtContext(t.Context(), q, args...); err != nil {
			t.Fatal(err)
		}
	}
	exec("CREATE TEMPORARY TABLE legacy_in (id INT PRIMARY KEY, f INT DEFAULT 0)")
	exec("INSERT INTO legacy_in(id) VALUES (12),(49),(50)")
	// ASCII '1' and '2' are 49 and 50. Expanding the bytes silently updates both.
	exec("UPDATE legacy_in SET f=1 WHERE id IN (\t{A})", map[string]any{"A": []byte("12")})
	var ids string
	if err := tx.QueryRowWithStmt("SELECT GROUP_CONCAT(id ORDER BY id) FROM legacy_in WHERE f=1").Scan(&ids); err != nil || ids != "12" {
		t.Fatalf("updated ids %q: %v", ids, err)
	}
	type row struct{ F, A, B int }
	exec("UPDATE legacy_in SET f={F} WHERE id IN (\n\t{A}, {B})", []row{{2, 49, 49}, {2, 50, 50}})
	var count int
	if err := tx.QueryRowWithStmt("SELECT COUNT(*) FROM legacy_in WHERE f=2 AND id IN (/*ids*/{A},{B})", []any{49, 50}).Scan(&count); err != nil || count != 2 {
		t.Fatalf("matched %d: %v", count, err)
	}
}
