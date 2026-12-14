# release #

## v1.3.0 ##
[구조체 Scan 시 db 태그로 조회 컬럼과 필드 매핑 지원](https://github.com/fatima-go/queryman/issues/8)

- `NewQueryman` 호출 전에 `pref.UseDBTags = true`로 설정하면 단건 및 다건 조회에서
  `db:"member_no"`와 같은 태그로 결과 컬럼이나 SQL 별칭을 매핑한다.
- 명시적 태그는 기본 이름 변환보다 우선하며 대소문자를 구분하지 않는다.
  태그가 없거나 `db:""`이면 기존 필드명 변환을 사용한다.
- `db:"-"`로 지정한 필드는 매핑에서 제외한다. 조회 컬럼에 대응하는 필드가 없거나
  같은 컬럼을 여러 필드의 태그로 지정하면 오류를 반환한다.
- 태그에서 첫 쉼표 앞의 이름만 사용한다. 임베디드 구조체에 `db:"-"`를 지정하면
  승격된 필드도 제외한다. 이름 변경이나 제외로 매핑이 막히면 오류에 컬럼명과 이유를 표시한다.
- nil 임베디드 포인터를 통해 필드에 접근할 때 Scan 또는 Close가 멈추던 문제를 수정했다.
  태그 설정과 관계없이 포인터를 자동 할당하지 않고 오류를 반환한다.
- 기본값은 `false`로 기존 구조체의 `db` 태그를 무시한다. 위치 기반 Scan과 SQL
  파라미터 바인딩은 설정과 관계없이 기존 동작을 유지한다.

테스트 환경 변경
- MySQL 테스트는 Lima(Colima 포함), Podman, Docker 순으로 임시 컨테이너를 시도하고
  실행 후 삭제한다. 모두 사용할 수 없으면 MySQL 테스트만 건너뛴다.
- 기존 DB 접속 플래그와 `QUERYMAN_TEST_*` 환경변수는 사용하지 않는다.
  `go test -short ./...`로 컨테이너 없이 단위 테스트를 실행할 수 있다.
- CI에서 `QUERYMAN_REQUIRE_MYSQL=true`를 설정하면 MySQL을 준비할 수 없을 때
  테스트가 실패한다. `-short`가 우선한다.
- 별도 프로세스가 테스트 타임아웃과 종료 신호에 대응해 컨테이너를 정리한다.
  macOS, Linux 및 지원되는 BSD에서는 MySQL 테스트 실행을 직렬화하고 같은 사용자 캐시의
  소유자 라벨로 남은 컨테이너를 정리한다. 테스트가 시작한 VM만 종료한다.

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
