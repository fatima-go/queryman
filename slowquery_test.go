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
	"testing"
	"time"
)

// TestSlowQueryWatcherHandlesEveryRecord slow query 감시 goroutine이 첫 레코드 이후에도
// 계속 소비하며 임계치를 넘는 실행마다 SlowQueryFunc를 호출하는지 검증한다.
// 과거에는 레코드 하나만 처리하고 종료하여 두 번째부터는 통보가 끊기고, 채널이 차면
// recordExcution 호출자가 영구 블록되는 버그가 있었다.
func TestSlowQueryWatcherHandlesEveryRecord(t *testing.T) {
	notified := make(chan string, 8)
	man := &QueryMan{
		preference: QuerymanPreference{
			SlowQueryDuration: time.Millisecond,
			SlowQueryFunc: func(stmtId string, start time.Time, elapsed time.Duration) {
				notified <- stmtId
			},
		},
		execRecordChan: make(chan queryExecution, 8),
	}
	go man.watchSlowQuery()

	slowStart := time.Now().Add(-time.Second)
	for _, id := range []string{"first", "second", "third"} {
		man.recordExcution(id, slowStart)
	}
	man.recordExcution("fast", time.Now()) // 임계치 미만: 통보 대상이 아니다

	for _, want := range []string{"first", "second", "third"} {
		select {
		case got := <-notified:
			if got != want {
				t.Fatalf("slow query notification order: want %q, got %q", want, got)
			}
		case <-time.After(2 * time.Second):
			t.Fatalf("slow query %q was not notified (watcher stopped early?)", want)
		}
	}

	// close 레코드 이후의 기록은 더 이상 통보되지 않아야 한다 (감시 goroutine 종료)
	man.execRecordChan <- queryExecution{close: true}
	man.execRecordChan <- newQueryExecution("after-close", slowStart)
	select {
	case got := <-notified:
		t.Fatalf("watcher must stop after close record, but notified %q", got)
	case <-time.After(100 * time.Millisecond):
	}
}
