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
	"database/sql"
	"runtime"
	"testing"
	"time"
	"weak"
)

// TestCommittedTxWithPreparePathIsCollected 트랜잭션 안에서 prepare 경로(다건 Execute)를
// 거친 *sql.Tx가 commit 후 GC에 수거되는지 검증한다.
//
// 과거 Begin()/BeginTx()는 *sql.Tx에 runtime.SetFinalizer를 걸었다. Tx.Prepare로 만든
// *sql.Stmt는 tx.stmts.v에 남고 그 Stmt.cg가 다시 tx를 가리키는 참조 순환을 만드는데,
// finalizer가 붙은 객체가 순환에 포함되면 Go GC는 그 순환을 수거하지 않는다. 그 결과
// 다건 Execute를 수행한 트랜잭션이 건수에 비례해 영구 잔존하는 메모리 누수가 있었다.
func TestCommittedTxWithPreparePathIsCollected(t *testing.T) {
	stub.reset()
	man := newStubManWithStmt(t, QueryStatement{Id: "updateTrack", Query: "update track set a=?, b=?", eleType: eleTypeUpdate})

	const n = 200
	refs := make([]weak.Pointer[sql.Tx], 0, n)
	for i := 0; i < n; i++ {
		tx, err := man.Begin()
		if err != nil {
			t.Fatalf("begin failed: %v", err)
		}
		refs = append(refs, weak.Make(tx.tx))

		// nested list → doExecWithNestedList → tx.Prepare 경로
		if _, err := tx.ExecuteWithStmt("updateTrack", []interface{}{[]interface{}{1, 2}, []interface{}{3, 4}}); err != nil {
			t.Fatalf("execute failed: %v", err)
		}
		if err := tx.Commit(); err != nil {
			t.Fatalf("commit failed: %v", err)
		}
	}

	// finalizer 큐 처리 여지를 주기 위해 GC를 여러 차례 수행한다
	for i := 0; i < 5; i++ {
		runtime.GC()
		time.Sleep(5 * time.Millisecond)
	}

	alive := 0
	for _, r := range refs {
		if r.Value() != nil {
			alive++
		}
	}
	if alive != 0 {
		t.Fatalf("%d of %d committed transactions survived GC (reference cycle pinned by finalizer?)", alive, n)
	}
}
