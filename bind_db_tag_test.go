package queryman

import (
	"database/sql"
	"database/sql/driver"
	"reflect"
	"strings"
	"testing"
)

func TestBindStructAliases(t *testing.T) {
	type Metadata struct {
		Name string `db:"member_name,omitempty"`
	}
	type input struct {
		*Metadata
		ID       int64          `db:"member_no"`
		Age      int            `db:",omitempty"`
		Nullable sql.NullString `db:"optional"`
		Hidden   string         `db:"-"`
		private  int            `db:"secret"`
		A        int            `db:"dup"`
		B        int            `db:"DUP"`
		Other    int            `db:"AgeAlias"`
		AgeAlias int
	}
	in := input{Metadata: &Metadata{"Kim"}, ID: 7}
	stmt := func(keys ...string) QueryStatement {
		var s QueryStatement
		for _, key := range keys {
			s.columnMention = append(s.columnMention, NewColumnBind(key, 0))
		}
		return s
	}
	got, err := bindStruct(stmt("Member_No", "Name", "MEMBER_NAME", "ID", "Age", "optional"), &in)
	want := []interface{}{int64(7), "Kim", "Kim", int64(7), 0, sql.NullString{}}
	if err != nil || !reflect.DeepEqual(got, want) {
		t.Fatalf("got %#v, %v", got, err)
	}
	in.Metadata = nil
	if _, err := bindStruct(stmt("ID"), in); err != nil {
		t.Fatal(err)
	}
	for key, reason := range map[string]string{"name": "no matching", "id": "no matching", "secret": "no matching", "Hidden": "excluded", "AgeAlias": "ambiguous", "dup": "duplicate", "member_name": "nil pointer"} {
		_, err := bindStruct(stmt(key), in)
		if err == nil || !strings.Contains(err.Error(), reason) || !strings.Contains(err.Error(), key) {
			t.Errorf("%q: %v", key, err)
		}
	}
	type excluded struct {
		Metadata `db:"-"`
	}
	for _, key := range []string{"member_name", "Name"} {
		if _, err := bindStruct(stmt(key), excluded{}); err == nil {
			t.Errorf("bound excluded %q", key)
		}
	}
}

func TestScanAliasesAndOverwrite(t *testing.T) {
	type dest struct {
		Name string `db:"member_name"`
		Age  int    `db:"age"`
	}
	for _, col := range []string{"name", "MEMBER_NAME"} {
		man := newScanManager(t, &scanRows{[]string{col, "age"}, [][]driver.Value{{"Kim", int64(9)}}})
		var got dest
		if err := man.QueryRowWithStmt("members").Scan(&got); err != nil || got != (dest{"Kim", 9}) {
			t.Fatalf("%+v, %v", got, err)
		}
	}
	man := newScanManager(t, &scanRows{[]string{"name", "member_name"}, [][]driver.Value{{"Kim", "Lee"}}})
	var got dest
	err := man.QueryRowWithStmt("members").Scan(&got)
	if err == nil || !strings.Contains(err.Error(), "both map") || got.Name != "" {
		t.Fatalf("%+v, %v", got, err)
	}
}

func TestBindStructArray(t *testing.T) {
	man := newScanManager(t, nil)
	stmt, err := man.find("SELECT * FROM members WHERE id IN ({ids}) AND status={Status}")
	if err != nil {
		t.Fatal(err)
	}
	ids := []int64{1, 2, 3}
	for _, values := range []interface{}{ids, &ids, [3]int64{1, 2, 3}, []interface{}{int64(1), int64(2), int64(3)}} {
		in := struct {
			List   interface{} `db:"ids"`
			Status string
		}{values, "ok"}
		args, err := bindStruct(stmt, in)
		if err != nil {
			t.Fatal(err)
		}
		query, params, err := resolveColumnBindInList(stmt, args)
		if err != nil || query != "SELECT * FROM members WHERE id IN (?,?,?) AND status=?" || !reflect.DeepEqual(params, []interface{}{int64(1), int64(2), int64(3), "ok"}) {
			t.Fatalf("%s %#v %v", query, params, err)
		}
	}
}

func TestBindStructPublicPaths(t *testing.T) {
	man := newScanManager(t, nil)
	type input struct {
		ID   int64  `db:"member_no"`
		Name string `db:"member_name"`
	}
	in := input{7, "Kim"}
	const q = "INSERT INTO members (id,name) VALUES ({member_no},{member_name})"
	if _, err := man.ExecuteWithStmt(q, in); err != nil {
		t.Fatal(err)
	}
	if _, err := man.ExecuteWithStmtContext(t.Context(), "UPDATE members SET name={member_name} WHERE id={member_no}", []*input{&in, &in}); err != nil {
		t.Fatal(err)
	}
	if stub.execCount() != 3 {
		t.Fatalf("executions %d", stub.execCount())
	}
	bulk, err := man.CreateBulkWithStmt(q)
	if err != nil {
		t.Fatal(err)
	}
	if err := bulk.AddBatch(&in); err != nil {
		t.Fatal(err)
	}
	if err := bulk.AddBatch([]*input{&in, nil}); err == nil {
		t.Fatal("expected nil pointer error")
	}
	if err := bulk.AddBatch([]input{in}); err != nil {
		t.Fatal(err)
	}
	if got := bulk.(*querymanBulk).params; !reflect.DeepEqual(got, []interface{}{int64(7), "Kim", int64(7), "Kim"}) {
		t.Fatalf("bulk args %#v", got)
	}
	if _, err := bulk.Execute(); err != nil {
		t.Fatal(err)
	}
	for _, arg := range []interface{}{in, map[string]interface{}{"member_no": 7}} {
		rows := man.QueryWithStmt("SELECT name FROM members WHERE id={member_no}", arg)
		if err := rows.GetError(); err != nil {
			t.Fatal(err)
		}
		rows.Close()
	}
	if _, err := man.ExecuteWithStmt(q, struct{ ID int64 }{7}); err == nil || stub.execCount() != 4 {
		t.Fatalf("expected rejection before execution: %v", err)
	}
}

func TestStructConditionRemainsMapOnly(t *testing.T) {
	man := newScanManager(t, &scanRows{[]string{"id"}, [][]driver.Value{{int64(7)}}})
	clause := newIfClause("Name", " AND name={unused}", "")
	man.statementMap["FILTER"] = QueryStatement{Id: "filter", eleType: eleTypeSelect, Query: "SELECT id FROM members WHERE id={member_no}" + clause.id, clause: []IfClause{clause}}
	input := struct {
		ID   int `db:"member_no"`
		Name string
	}{7, "Kim"}
	var id int
	if err := man.QueryRowWithStmt("filter", input).Scan(&id); err != nil || id != 7 {
		t.Fatalf("%d %v", id, err)
	}
	stub.mu.Lock()
	defer stub.mu.Unlock()
	if stub.lastQuery != "SELECT id FROM members WHERE id=?" || !reflect.DeepEqual(stub.lastArgs, []driver.Value{int64(7)}) {
		t.Fatalf("unexpected statement %q with arguments %#v", stub.lastQuery, stub.lastArgs)
	}
}
