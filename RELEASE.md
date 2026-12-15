# release #

## v1.3.0 ##
[구조체 Scan 시 db 태그로 조회 컬럼과 필드 매핑 지원](https://github.com/fatima-go/queryman/issues/8)

[구조체의 db 태그로 SQL 파라미터 바인딩 지원](https://github.com/fatima-go/queryman/issues/9)

### 구조체 매핑

- 별도 설정 없이 구조체의 `db` 태그를 입력과 조회 결과에 모두 사용한다.
  `Name string` 필드에 `db:"member_name"`을 지정하면 `{Name}`과 `{member_name}`으로
  바인딩할 수 있고, `name`과 `member_name` 중 어느 컬럼으로도 조회할 수 있다.
- 바인딩 시 Go 필드명은 대소문자를 구분하고 Scan은 기존 필드명 변환을 유지한다.
  태그명은 양쪽 모두 대소문자를 구분하지 않으며 첫 쉼표 뒤 옵션은 무시한다.
- SELECT 조건, INSERT, UPDATE, DELETE, 다건 Execute, Bulk INSERT, 트랜잭션 및
  Context API에서 지원한다. 임베디드 구조체의 승격 필드도 바인딩할 수 있다.
  nil 임베디드 포인터를 거쳐야 하는 필드만 오류를 반환한다. 이 경우 Scan 또는
  Close가 멈추던 문제를 수정했다.

### v1.2에서 업그레이드할 때

- 다른 라이브러리와 공유하는 구조체의 기존 `db` 태그도 자동으로 적용된다.
  `db:"-"`는 Go 필드명으로도 접근할 수 없으며 임베디드 구조체에 지정하면 승격
  필드까지 제외한다. 익명 임베딩으로 구조체 자체가 `driver.Valuer`를 구현하면
  기존처럼 단일 값으로 처리한다. Bulk AddBatch는 이런 단일 값을 거절하므로
  행 구조체에는 `Email sql.NullString`처럼 이름 있는 필드를 사용한다.
- 참조한 이름이 서로 다른 필드를 가리키면 오류를 반환한다. 같은 입력을 여러 번
  바인딩할 수 있다. `SELECT a.id, b.id`처럼 기존 변환만으로 같은 필드에 매핑되던
  컬럼은 이전 순서로 Scan한다. 태그가 있어야 같은 필드에 도달하는 컬럼이 섞이면
  오류를 반환한다. 예를 들어 위 Name 필드에 `name, member_name`을 함께 조회할 수 없다.
- 매핑할 필드가 없는 컬럼은 값을 기록하기 전에 검출한다. 값 변환 단계에서
  실패하면 앞 컬럼이 이미 반영됐을 수 있다.
- **태그 없는 구조체와 map도 확인해야 한다.** IN을 포함한 SQL에서 일반 필드나
  키를 생략하면 이제 바인딩 오류가 발생한다. SQL NULL이 필요하면
  `map[string]any{"Ids": []int64{1, 2}, "Status": nil}`처럼 값을 명시한다.
- Bulk에서 행을 추가하지 않고 성공하던 `AddBatch(1, "one")`과
  `AddBatch([]any{1, "one"})`은 이제 오류를 반환한다. 위치 인자로 행을 추가하려면
  `AddBatch([][]any{{1, "one"}})`을 사용한다. 파라미터가 있는 Bulk INSERT는
  추가한 행이 없으면 DB 호출 전에 오류를 반환한다.

### 배열과 다건 실행

- `IN ({member_ids})`와 `NOT IN ({member_ids})`에 태그를 사용할 수 있다.
  구조체·map·위치 인자에서 nil 또는 길이 0인 목록은 DB 실행 전에 거절한다.
  일반 파라미터와 비어 있지 않은 목록의 명시적 NULL은 허용한다. 한 SQL에서
  여러 값으로 확장할 수 있는 자리표시자는 한 곳이다.
- `[]interface{}`의 자리표시자 수와 슬라이스 포인터 처리 오류를 수정했다.
  MIN·SIN 함수 인자는 배열로 인식하지 않는다. Debug 로그에 확장된 SQL을 출력한다.
- v1.2와 같이 `IN`, 여는 괄호, 첫 자리표시자 사이에 스페이스와 개행(CR/LF)만
  있어야 배열을 확장한다. 탭이나 블록 주석이 있으면 일반 파라미터로 처리한다.
  예를 들어 map의 `[]byte("12")`는 `IN (/*id*/{Id})`에서 하나의 값으로 전달되고
  `IN ({Id})`에서는 49와 50으로 확장된다.
- 동적 SQL의 `<if>`는 기존처럼 map 키만 평가한다. 구조체 조회와 위치 인자 배열은
  조건 처리 후의 SQL로 바인딩한다. 조건부 SQL의 첫 인자가 nil일 때 발생하던
  panic과 Debug 모드에서 일반 nil 값 출력 중 실행이 실패하던 문제를 수정했다.
- 다건 Execute는 구조체·map 목록의 전체 인자를 미리 바인딩한다. 필드·키 누락이나
  nil 행 등 바인딩 오류가 있으면 한 행도 실행하지 않는다. 행 수와 인자 수에 비례해
  메모리를 사용한다. 드라이버 값 변환과 SQL 실행 중 오류에는 부분 반영이 가능하므로
  전체 롤백이 필요하면 명시적 트랜잭션을 사용한다. 다건 구조체·map 바인딩 중
  컨텍스트 취소는 `QueryError.Op`에 `bind`로 표시한다.
- 구조체·map 목록의 Bulk AddBatch가 실패하면 해당 호출 직전 배치를 유지한다.
  목록의 nil 구조체 포인터는 기존처럼 `err == queryman.ErrNilPtr`로 확인할 수 있다.
  바인딩 오류에 등록된 SQL ID, 타입, 파라미터명 등 해당 문맥을 표시하고
  다건 map의 키 누락 오류에서 map 값 전체를 출력하던 문제를 수정했다.

### 테스트 환경 변경

- MySQL 테스트는 Lima(Colima 포함), Podman, Docker 순으로 임시 컨테이너를 시도하고
  실행 후 삭제한다. 모두 사용할 수 없거나 사용자 캐시의 락을 확보할 수 없으면
  MySQL 테스트만 건너뛴다. VM 종료 명령이 실패하면 정지 상태를 다시 확인한다.
  정지를 확인할 수 없거나 컨테이너 정리에 실패하면 전체 테스트가 실패한다.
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
