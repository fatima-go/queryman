# release #

## v1.2.0 ##
"invalid connection" 에러 세분화 (enhance-invalid-connection)

추가:
- `QueryError` 타입(StmtId/Op/Elapsed/Err, `Unwrap` 지원) — DB 왕복 에러에 쿼리
  컨텍스트 부여. 에러 메시지가 `[stmtId] op failed after elapsed: 원본` 형식으로 변경
- 분류 헬퍼 `IsConnError`/`IsTimeout`/`AsQueryError`
- 실행 API의 `*Context` 변형(`ExecuteContext`/`QueryContext`/`QueryRowContext` 및
  `*WithStmtContext`, `BeginTx`, `Bulk.ExecuteContext`) — 기존 메서드는 무변경
- `SetDriverLogger` (드라이버 errLog를 서비스 로거로 연결하는 관측성 보조)

수정:
- `QueryResult.Scan()`이 저장된 에러 대신 nil을 반환하던 버그 수정
- 동작하지 않던 `driver.ErrBadConn` 수동 재시도 블록 제거(non-idempotent 위험 제거)
- 다건 `Execute` 트랜잭션의 메모리 누수 수정: `Begin()`/`BeginTx()`가 `*sql.Tx`에 걸던
  `runtime.SetFinalizer` 제거. 단건 `Execute`/`Query`/`QueryRow`만 쓰는 트랜잭션은
  이 결함의 영향을 받지 않는다
  - 원인: `Tx.Prepare`로 만든 `*sql.Stmt`는 `tx.stmts`에 남고 그 `Stmt.cg`가 다시 `tx`를
    가리키는 참조 순환을 만든다. finalizer가 붙은 객체가 순환에 포함되면 Go GC는 그 순환을
    수거하지 않으므로, 트랜잭션 안에서 prepare 경로(슬라이스/구조체/맵 리스트 다건
    `Execute`)를 거친 Tx가 commit 후에도 건수에 비례해 영구 잔존했다
  - 이 finalizer는 안전망 역할도 하지 못했다. commit/rollback이 누락된 Tx는
    `database/sql` 내부 goroutine이 계속 참조하므로 finalizer가 실행될 수 없고, commit된
    Tx에서는 `Rollback()`이 `ErrTxDone`만 반환한다
  - 회귀 테스트 추가(`TestCommittedTxWithPreparePathIsCollected`, `weak.Pointer` 기반)
  - 트랜잭션 종료(commit/rollback)는 지금처럼 호출자 책임이며 `Begin()` 직후
    `defer tx.Rollback()` 패턴을 권장한다
- slow query 감시 goroutine이 첫 레코드 하나만 처리하고 종료하던 버그 수정
  (`SlowQueryDuration`/`SlowQueryFunc` 설정 시). 종료 후에는 기록 채널(용량 65535)이
  차면 다음 쿼리 호출이 영구 블록될 수 있었다. 이제 close 레코드까지 계속 소비한다

호환성 주의:
- `GetError().Error()` **전체 문자열 `==` 비교**에 의존하던 코드는 메시지 형식 변경으로
  깨질 수 있다(`strings.Contains`는 영향 없음, 원본은 `Unwrap`/`errors.Is`로 접근 가능)
- `ErrNoRows`를 `sql.ErrNoRows` 별칭으로 변경(`errors.Is(err, sql.ErrNoRows)` 성립,
  기존 `err == queryman.ErrNoRows` 비교 보존, 변수 정체성은 변경됨)
- `SqlProxy` 인터페이스에 `*Context` 메서드 3개, `Bulk` 인터페이스에 `ExecuteContext`
  추가(내부 구현만 존재하므로 일반 사용에는 영향 없음)
- 의존성: go 1.24.0, github.com/go-sql-driver/mysql v1.10.0

## v1.1.2 ##
[DB 처리 파라미터의 포인터 출력](https://github.com/fatima-go/queryman/issues/6)

## v1.1.1 ##
- LICENSE.md 추가

## v1.1.0 ##
initial
