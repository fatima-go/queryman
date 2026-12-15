# Golang xml base DB Query Manager #

Package github.com/fatima-go/queryman implements a xml base RDBMS SQL query infrastructure for Go.
Queryman is an orm like mybatis(java) for golang.

> current : tested with mysql 5.x

below xml file is sample 

```
<?xml version="1.0" encoding="UTF-8" ?>
<query>
	<update id="DropCityTable">
		drop table if exists city
	</update>
	<update id="CreateCityTable">
		create table city (
			id  bigint NOT NULL AUTO_INCREMENT,
			name varchar(64) default null,
			age  int  default 0,
			is_man  bool default true,
			percentage float default 0.0,
			create_time datetime default CURRENT_TIMESTAMP,
			update_time datetime,
			primary key (id)
		)
	</update>
	<insert id="InsertCity">
		INSERT INTO CITY(NAME,AGE,IS_MAN,PERCENTAGE,CREATE_TIME,UPDATE_TIME) VALUES({Name},{Age},{IsMan},{Percentage},{CreateTime},{UpdateTime})
	</insert>
	<update id="UpdateCity">
		UPDATE CITY SET AGE=? WHERE IS_MAN=?
	</update>
	<update id="UpdateCityWithName">
		UPDATE CITY SET AGE={Age} WHERE NAME={Name}
	</update>
	<select id="SelectCityWithName">
		SELECT * FROM CITY WHERE NAME like {Name}
	</select>
	<select id="selectCdataSample">
		SELECT 1 FROM <![CDATA[dual]]>
    </select>
    <select id="selectDynamicQuery">
		SELECT 1 FROM city
		WHERE a={varA}
		<if key="VarB">
			AND b={varB}
		</if>
		<if key="VarK" exist="false">
			AND k={varK}
		</if>
		<if key="VarB">
			AND b={varB}
		</if>
		AND c={varC}
    </select>
</query>
```

tags : insert, update, delete, select

# Install #
```
go get github.com/fatima-go/queryman
```


## Running tests

```sh
go test -count=1 -v ./...                  # Run all tests and show skips
go test -short ./...                       # Skip MySQL without probing container tools
go test -count=1 -run '^TestInsertBareParams$' ./...
QUERYMAN_REQUIRE_MYSQL=true go test -count=1 ./...  # Require MySQL in CI
```

The first MySQL test starts one disposable MySQL 8.4 container for the test
process. Each CRUD test recreates its tables, so it can run on its own.
Use `-count=1` to bypass Go's test cache after changing your local environment.

The suite tries these runtimes in order, moving on if startup or the MySQL
readiness check fails.

1. Lima with `nerdctl` in the existing `LIMA_INSTANCE` (default `default`),
   then the existing default Colima profile with Docker or containerd.
2. Podman with a reachable engine.
3. Docker with a reachable engine.

The first run may pull `docker.io/library/mysql:8.4`. The database uses a
random password and a temporary loopback port. A separate helper owns the
container and removes it and its anonymous volumes when the test process exits,
including on a timeout, panic, SIGINT or SIGTERM. Cleanup may finish after the
test command returns. The image stays cached.

On macOS, Linux and supported BSDs, a lock in the user's cache directory
serializes MySQL test runs before VM detection. The helper can start an existing
stopped VM and stops it afterward, including after a failed start. It leaves
already running VMs alone. If the helper itself is killed, the next run on the
same engine removes containers labeled with the same local owner ID. A VM may
need manual shutdown in that case. On other platforms the suite uses running
engines only and cleans up its own container without sweeping previous runs.

If stopping a VM fails, the helper checks its status. It proceeds only if
the VM is confirmed stopped. If the cache lock is unavailable or no runtime
works, only MySQL tests are skipped. Set
`QUERYMAN_REQUIRE_MYSQL=true` to fail those tests instead. The `-short` flag
always skips them. Test failures after MySQL is ready and cleanup errors fail
the run. The old `-host`, `-db`, `-user`, `-password` flags and
`QUERYMAN_TEST_*` variables are no longer used to connect to external databases.

# Working with stmt id #

If you describe SQL in xml, you should define stmt id in xml too.
e.g) <select id='SelectDual'> ... </select>

queryman functions will use function name as stmt id basically.


```
#!go

// ...

func selectDual() {
	// Query will use stmt id as 'selectDual' (function name)
	_, err := queryManager.Query()
	if err != nil {
		log.Error(err.Error())
		return
	}

	// You can specify stmt id with xxxWithStmt(stmtId string, ...)
	_, err := queryManager.QueryWithStmt("selectAnother")
	if err != nil {
		log.Error(err.Error())
		return
	}

```

> **`please note all stmt id will be compared internally CASE INSENSITIVE`**

# Example #

```
#!go

package main

const (
	sqlDropCityTable = "DropCityTable"
	sqlCreateCityTable = "CreateCityTable"
	sqlInsertCity = "InsertCity"
	sqlUpdateCityWithName = "UpdateCityWithName"
	sqlSelectCityWithName = "SelectCityWithName"
	sqlCountCity = "CountCity"
)

var queryManager *QueryMan

func main() {
	// prepare db source uri
	sourceName := "user:pwd@tcp(127.0.0.1:3306)/mydb?timeout=10s"

	// xml file dir
	xmlFileDir := "/my/somewhere"

	// create preference
	querymanPref := NewQuerymanPreference(xmlFileDir, sourceName)
	querymanPref.Fileset = "myquery*.xml"

	// create queryman
	man, err := NewQueryman(querymanPref)
	if err != nil {
		log.Printf("fail to open queryman : %s\n", err.Error())
		return
	}
	queryManager = man

	// do work
	executeWithStmtId()
	queryWithStmtId()
	executeWithFunctionName()
	queryWithFunctionName()
	executeWithParameters()
	insertWithSlice()
	insertWithStruct()
	insertWithMap()
	insertNestedSlice()
	transactionInsert()
	queryToStruct()
	queryWithMap()
	queryRowStruct()
	queryRow()
}

type City struct {
	Id		int
	Name	string
	Age		int
	IsMan	bool
	Percentage float32
	CreateTime time.Time
	UpdateTime time.Time
}

// execute with sql statement id
func executeWithStmtId() error {
	_, err := queryManager.ExecuteWithStmt(sqlDropCityTable)
	if err != nil {
		return fmt.Errorf("fail to execute(%s) : %s\n", sqlDropCityTable, err.Error())
	}

	_, err = queryManager.ExecuteWithStmt(sqlCreateCityTable)
	if err != nil {
		return fmt.Errorf("fail to execute(%s) : %s\n", sqlCreateCityTable, err.Error())
	}

	return nil
}

// query with sql statement id
func queryWithStmtId() {
	city := &City{}
	result := queryManager.QueryWithStmt(sqlSelectCityWithName, "some param")
	if result.GetError() != nil {
		log.Printf("%s", result.GetError())
		return
	}

	defer result.Close()

	if !result.Next() {
		log.Printf("errNoMoreData")
		return
	}

	// queryman Scan into struct
	err := result.Scan(city)
	if err != nil {
		log.Printf("fail to scan : %s", err.Error())
		return
	}
}

// query statement id will be function name
// queryman try to find 'executeWithFunctionName' in query xml
// e.g) <insert id='executeWithFunctionName'> ... </insert>
func executeWithFunctionName() error {
	_, err := queryManager.Execute()
	if err != nil {
		return fmt.Errorf("fail to execute : %s\n", err.Error())
	}

	return nil
}

// query statement id will be function name
// queryman try to find 'queryWithFunctionName' in query xml
// e.g) <select id='queryWithFunctionName'> ... </insert>
func queryWithFunctionName() {
	result := queryManager.Query("first param")
	if result.GetError() != nil {
		log.Printf("%s", result.GetError())
		return
	}

	defer result.Close()
}

// queryman try to find 'executeWithParameters' in query xml
// e.g) <insert id='executeWithParameters'> ... </insert>
func executeWithParameters() {
	// queryManager.execute will use stmt id 'executeWithParameters'
	result, err := queryManager.Execute("first param", 42, true, 40.0, time.Now(), nil)
	if err != nil {
		log.Printf(err.Error())
		return
	}

	id, err := result.LastInsertId()
	if err != nil {
		log.Printf(err.Error())
		return
	}

	if id != 1 {
		log.Printf("invalid last insert id : %d", id)
		return
	}
}

// stmt id : insertSlice
// using slice as parameter
func insertWithSlice() {
	args := make([]interface{}, 0)
	args = append(args, "sample city")
	args = append(args, 42)
	args = append(args, true)
	args = append(args, 40.0)
	args = append(args, time.Now())
	args = append(args, nil)
	_, err := queryManager.Execute(args)
	if err != nil {
		log.Printf(err.Error())
		return
	}
}

// stmt id : insertWithStruct
// using Struct as parameter
func insertWithStruct() {
	city := createCity()

	_, err := queryManager.Execute(city)
	if err != nil {
		log.Printf(err.Error())
		return
	}
}

func createCity() City {
	city := City{}
	city.Name = "jin.freestyle@gmail.com"
	city.Age = 142
	city.IsMan = true
	city.Percentage = 43.4
	city.CreateTime = time.Now()
	city.UpdateTime = time.Now()
	return city
}

// stmt id : insertWithMap
// using Map as parameter
func insertWithMap() {
	args := make(map[string]interface{})
	args["Name"] = "map name"
	args["Age"] = nil
	args["IsMan"] = true
	args["Percentage"] = 19.21
	args["CreateTime"] = time.Now()
	args["UpdateTime"] = time.Now()

	_, err := queryManager.Execute(args)
	if err != nil {
		log.Printf(err.Error())
		return
	}
}

// stmt id : insertNestedSlice
// using Nested Slice as parameter
func insertNestedSlice() {
	params := make([][]interface{}, 0)

	insertingCount := 5
	for i:=0; i<insertingCount; i++ {
		args := make([]interface{}, 0)
		args = append(args, "sample city")
		args = append(args, 42)
		args = append(args, true)
		args = append(args, 40.0)
		args = append(args, time.Now())
		args = append(args, nil)
		params = append(params, args)
	}

	// internally queryman calls 'pstmt.Execute()' 5 times
	result, err := queryManager.Execute(params)
	if err != nil {
		log.Printf(err.Error())
		return
	}

	affected, err := result.RowsAffected()
	if err != nil {
		log.Printf(err.Error())
		return
	}

	if int(affected) != insertingCount {
		log.Printf("invalid affected count : %d", insertingCount)
		return
	}

	if pstmtResult, ok := result.(ExecMultiResult); ok  {
		if len(pstmtResult.GetInsertIdList()) != insertingCount {
			log.Printf("inserted id count is not valid. %d", len(pstmtResult.GetInsertIdList()))
		}
	} else {
		log.Printf("result type is not ExecMultiResult")
	}
}

// in transaction, everything is same
func transactionInsert() {
	city := createCity()
	tx, err := queryManager.Begin()
	defer tx.Rollback()
	result, err := tx.ExecuteWithStmt(sqlInsertCity, city)
	if err != nil {
		log.Printf(err.Error())
		return
	}

	err = tx.Commit()
	if err != nil {
		log.Printf(err.Error())
		return
	}

	affected, err := result.RowsAffected()
	if err != nil {
		log.Printf(err.Error())
		return
	}

	id, err := result.LastInsertId()
	if err != nil {
		log.Printf(err.Error())
		return
	}

	if id != 1 || affected != 1 {
		log.Printf("invalid result : id=%d, affected=%d", id, affected)
		return
	}
}

// queryman scan row result to struct
func queryToStruct() {
	city := &City{}
	result := queryManager.QueryWithStmt(sqlSelectCityWithName, "first param")
	if result.GetError() != nil {
		log.Printf("%s", result.GetError())
		return
	}

	defer result.Close()

	if !result.Next() {
		log.Printf("errNoMoreData")
		return
	}

	err := result.Scan(city)
	if err != nil {
		log.Printf("fail to scan : %s", err.Error())
		return
	}
}


func queryRow() {
	// insert sample
	_, err := queryManager.ExecuteWithStmt(sqlInsertCity, "sample_city", 42, true, 40.0, time.Now(), time.Now())
	if err != nil {
		log.Printf(err.Error())
		return
	}

	count := 0
	err = queryManager.QueryRow(sqlCountCity).Scan(&count)
	if err != nil {
		log.Printf(err.Error())
		return
	}

	if count != 1 {
		log.Printf("invalid city count %d", count)
		return
	}
}

func queryRowStruct() {
	type NullableCity struct {
		Id      sql.NullInt64
		Name    sql.NullString
		Age     sql.NullInt64
		IsMan   sql.NullBool
		Percentage sql.NullFloat64
		CreateTime mysql.NullTime
		UpdateTime mysql.NullTime
	}

	city := NullableCity{}

	err := queryManager.QueryRowWithStmt(sqlSelectCityWithName, "unexported_field").Scan(&city)
	if err != nil {
		log.Printf(err.Error())
		return
	}

	if city.Age.Int64 != 42 {
		log.Printf("selecting mismatch")
	}
}

func queryWithMap() {
	m := make(map[string]string)
	m["Name"] = "map_name"
	result := queryManager.QueryWithStmt(sqlSelectCityWithName, m)
	if result.GetError() != nil {
		log.Printf(result.GetError().Error())
		return
	}

	defer result.Close()
	var id int
	var name string
	var age int
	var isMan bool
	var percentage float32
	var createTime time.Time
	var updateTime time.Time

	if !result.Next() {
		log.Printf("errNoMoreData")
		return
	}
	err := result.Scan(&id, &name, &age, &isMan, &percentage, &createTime, &updateTime)
	if err != nil {
		log.Printf(err.Error())
		return
	}
}

```

## Bind and scan structs with `db` tags (v1.3.0)

Queryman automatically uses `db` tags as aliases for exported fields. The same
struct can provide SQL parameters and receive query results.

```go
type Member struct {
    ID    int64  `db:"member_no"`
    Name  string `db:"member_name,omitempty"`
    Email string
    Token string `db:"-"`
}

func saveAndLoad(man *queryman.QueryMan, m Member) (Member, error) {
    const insert = `INSERT INTO members (member_no, member_name, email)
                    VALUES ({member_no}, {Name}, {Email})`
    if _, err := man.ExecuteWithStmt(insert, &m); err != nil {
        return Member{}, err
    }

    const q = `SELECT member_no, member_name, email FROM members
               WHERE member_no = {ID}`
    var result Member
    err := man.QueryRowWithStmt(q, m).Scan(&result)
    return result, err
}
```

| Operation | How names match |
|---|---|
| Bind | Go field names are exact. `{Name}`, `{member_name}` and `{MEMBER_NAME}` all bind `Member.Name`. `{name}` does not. |
| Scan | Result column names and SQL aliases use the existing field name converter and also match tags. Both `name` and `member_name` can populate `Member.Name`. |
| Both | Tag names ignore case but retain underscores. Only the text before the first comma is used. `db:",omitempty"` keeps default mapping. Zero values are bound normally. |

Use a slice field for an existing `IN` placeholder. With the default MySQL
driver, this query expands to three placeholders.

```go
filter := struct {
    IDs []int64 `db:"member_ids"`
}{IDs: []int64{1, 2, 3}}

rows := man.QueryWithStmt(
    "SELECT member_no, member_name FROM members WHERE member_no IN ({member_ids})",
    filter,
)
defer rows.Close()
if err := rows.GetError(); err != nil {
    return err
}
```

These rules apply to struct values and pointers in queries, writes, multi-row
Execute and Bulk INSERT, including transactions and Context methods. Dynamic
SQL `<if>` conditions still use map keys only. Structs bind the placeholders
that remain after removing the conditional blocks.

### Field selection and compatibility

- Review existing `db` tags on shared structs when upgrading from v1.2. They
  become active automatically. Use a named field such as `Email sql.NullString`
  for a nullable column. Embedding `sql.NullString` anonymously can make the
  entire struct implement `driver.Valuer`. Queryman then treats it as a scalar
  and skips struct mapping. Bulk `AddBatch` now returns an error for this
  scalar input. Use a named field in a record instead.
- `db:"-"` excludes a field in both directions, including its Go name. On an
  embedded struct it also excludes promoted fields. Another field can still
  explicitly declare that alias. A nil embedded pointer causes an error only
  when the operation needs a field reached through it.
- Each referenced name must resolve to one field. A tag and a Go name that
  point to different fields, or duplicate tags for a referenced name, cause
  an error. Unused collisions are ignored. A parameter may be repeated.
- Scan preserves v1.2 column order if **every** column targeting a field
  already maps to it through the default name conversion. For example,
  `SELECT a.id, b.id` still scans both values into `Id`. A plain field ignores
  SQL NULL, while a field implementing `sql.Scanner` receives it. Use distinct
  SQL aliases to keep both values.
- When any column needs a tag to reach that same field, duplicate destinations
  fail. Both `SELECT name, member_name` and `SELECT member_name, member_name`
  fail for `Member` above. Scan checks column names before assigning values.
  A later value conversion error can still leave earlier fields populated.

### IN parameters and SQL NULL

Use a non-empty slice, array, or pointer to one for `IN ({Ids})` and
`NOT IN ({Ids})`. Struct fields, map values and positional arguments use the
same expansion. Only one placeholder per statement can expand to multiple
values. A scalar still binds as one value. In `IN ({A}, {B})` the first
placeholder can expand and the second is an ordinary parameter.

As in v1.2, only spaces and line breaks (CR/LF) may separate `IN`, the
opening parenthesis and the first placeholder for expansion. Tabs or block
comments in either gap keep the placeholder scalar. For example, a map
value `[]byte("12")` binds as one value in `IN (/*id*/{Id})` but expands
to 49 and 50 in `IN ({Id})`. Use a string or integer for a single ID.
Debug logs show the SQL after expansion.

For an expandable placeholder, a nil or empty list returns an error before
the query runs, even when another condition could match rows.
A non-empty list may contain an explicit NULL.
A nil pointer passed as the top-level parameter returns `queryman.ErrNilPtr`.
To bind SQL NULL for an ordinary parameter, set a map key or struct field
explicitly. Earlier versions could substitute NULL for a missing map key or struct field when the
statement also contained an IN placeholder. Missing names now return errors.

```go
const q = "SELECT id FROM tasks WHERE id IN ({Ids}) AND status <=> {Status}"
rows := man.QueryWithStmt(q, map[string]any{"Ids": []int64{1, 2}, "Status": nil})
defer rows.Close()
if err := rows.GetError(); err != nil {
    return err
}
```

### Multi-row writes

Pass a single slice of records, such as `[]Member` or `[]map[string]any`.
Use one filter struct for an IN list. IN expansion is limited to single
queries and writes. Bulk INSERT requires static SQL.

Execute binds all struct or map rows once before preparing the statement.
A missing field, ambiguous name or nil record pointer prevents the whole
call from writing any rows. The bound arguments use memory proportional to
the number of rows and parameters. A failed Bulk `AddBatch` with struct or map
rows leaves previously added batches intact. The nil pointer sentinel remains
directly comparable with `queryman.ErrNilPtr`.

For positional Bulk rows, use a nested list such as
`bulk.AddBatch([][]any{{1, "one"}, {2, "two"}})`. Check the returned error.
Flat inputs such as `bulk.AddBatch(1, "one")` or `bulk.AddBatch([]any{1, "one"})`
previously succeeded without adding a row and now return an error.
Executing a parameterized Bulk INSERT with no rows also returns an error.
An INSERT with no placeholders can still execute without a batch.

If the context is canceled while binding multiple named rows, `QueryError.Op`
is `"bind"`. Use `errors.Is` to check for cancellation or deadline expiry.
Driver value conversion and SQL execution can still fail after earlier rows
have been written. Use a transaction when all rows must succeed together.

```go
func insertMembers(ctx context.Context, man *queryman.QueryMan, members []Member) error {
    if len(members) == 0 {
        return nil
    }
    tx, err := man.BeginTx(ctx)
    if err != nil {
        return err
    }
    defer tx.Rollback()
    const q = "INSERT INTO members (member_no, member_name) VALUES ({member_no}, {Name})"
    if _, err = tx.ExecuteWithStmtContext(ctx, q, members); err != nil {
        return err
    }
    return tx.Commit()
}
```

# Dynamic SQL #

queryman supports '<if>' tag for dynamic sql.
'if' tag has 'exist' attribute present bool. 
> **`if 'exist' arrtibute omitted, default value is TRUE`**
> if you want to use dynamic sql, 
> **`you have to pass parameters as MAP`**


```
<?xml version="1.0" encoding="UTF-8" ?>
<query>
	<select id="loadAllTokens">
        SELECT token
        FROM member
        WHERE token IS NOT NULL
        <if key="OSType">
            AND os_type={OSType}
        </if>
        <if key="OSType" exist="false">
            AND os_type IS NOT NULL
        </if>
    </select>
</query>
```

```
#!go

// ...

func loadAllTokens(item PushItem) {
	// ...

	m := make(map[string]interface{})
	if item.SendTargetOsType != OsTypeAll {
		m["OSType"] = item.SendTargetOsType
	}

    // manipulated query will be 'SELECT token FROM member WHERE token IS NOT NULL AND os_type='some value'
	result := database.Query(m)

	...
}
```

# Queryman Preference Properties #

You can set logging preference. below is preference properties

name     | type   | default | remark
---------:| :----- | :----- | :-----
Fileset  |  string | "*.xml" | file set
DriverName | string | "mysql" | database driver name
ConnMaxLifetime | time.Duration | 60s | max connection life time while idling
MaxIdleConns | int | 1 | max idle db connections
MaxOpenConns | int | 10 | max open db connections
Debug | bool | false | debugging mode
DebugLogger | queryman.Logger | queryman.defaultLogger | debug logger
SlowQueryDuration | time.Duration | 0 | slow query checking time duration
SlowQueryFunc | func | nil | slow query notification func

# Queryman Preference Sample #


```
#!go

// ...

func SlowQuerySampleFunc() {
	path := filepath.Dir(xmlFile)
	pref := NewQuerymanPreference(path, sourceName)
	pref.ConnMaxLifetime = time.Duration(time.Second * 10)
	pref.Fileset = "query*.xml"
	pref.SlowQueryMillis = time.Second * 10
	pref.SlowQueryFunc = loggingSlowQuery

	man, err := NewQueryman(pref)
	if err != nil {
		t.Errorf("fail to create queryman : %s\n", err.Error())
		return
	}

	...
}

func loggingSlowQuery(stmtId string, start time.Time, elapsed time.Duration)	{
	fmt.Printf("slowQuery : id=%s, start=%v, elased=%d milliseconds\n", stmtId, start, elapsed  / 1000000)
}

func DebugSampleFunc() {
	path := filepath.Dir(xmlFile)
	pref := NewQuerymanPreference(path, sourceName)
	pref.ConnMaxLifetime = time.Duration(time.Second * 10)
	pref.Fileset = "query*.xml"
	pref.Debug = true
	pref.DebugLogger = myCustomLogger{}

	man, err := NewQueryman(pref)
	if err != nil {
		t.Errorf("fail to create queryman : %s\n", err.Error())
		return
	}

	...
}

type myCustomLogger struct{}

func (myCustomLogger) Printf(format string, a ...interface{}) {
	fmt.Printf(format, a...)
}


```




# Error handling and timeouts

queryman wraps every error that originates from a DB round-trip in a
`*QueryError` that carries the statement id, operation and elapsed time:

```
[selectTrackMeta] query failed after 30.001s: invalid connection
```

The original driver error is preserved through `Unwrap()`, so `errors.Is` /
`errors.As` keep working:

```go
result := man.QueryRowWithStmt("selectTrackMeta", id)
if err := result.Scan(&meta); err != nil {
    if qe, ok := queryman.AsQueryError(err); ok {
        log.Errorf("stmt=%s op=%s elapsed=%s: %v", qe.StmtId, qe.Op, qe.Elapsed, qe.Err)
    }
    if queryman.IsConnError(err) { /* 연결 계열 장애 */ }
    if queryman.IsTimeout(err)   { /* 확정적 timeout */ }
}
```

## Classification matrix

| situation | `IsConnError` | `IsTimeout` |
|---|---|---|
| DSN `readTimeout`/`writeTimeout` exceeded | true | **false** |
| connection refused / unreachable | true | false |
| DSN `timeout` (dial) exceeded | true | true |
| `context` deadline exceeded | false | true |
| server killed / network reset | true | false |

`IsTimeout` is intentionally **false** for DSN `readTimeout`: the driver discards
the underlying cause and returns only `invalid connection`. Use the elapsed time
in `QueryError` (≈ the configured `readTimeout`) as a strong hint, or use the
context API below for a definitive answer.

## Context API for definitive timeouts

Every execution API has a `*Context` variant (existing methods are unchanged and
delegate to `context.Background()`):

```go
ctx, cancel := context.WithTimeout(ctx, 25*time.Second) // < DSN readTimeout
defer cancel()
result := man.QueryRowWithStmtContext(ctx, "selectTrackMeta", id)
// errors.Is(err, context.DeadlineExceeded) == true, IsTimeout(err) == true
```

Note: a `context` timeout still closes the connection (MySQL aborts an in-flight
query by dropping the connection), so connection-pool churn is the same as the
DSN `readTimeout` path. The benefit of the context API is **error
classification**, not connection preservation.

## Observability: driver logger

The driver logs the real cause it discards (`read tcp ...: i/o timeout`) to its
internal logger only. Connect it to your service logger to see it in the same
stream:

```go
queryman.SetDriverLogger(myMysqlLogger) // delegates to mysql.SetLogger
```

This is a global (per-driver) setting and correlates with a specific query only
by time proximity, so treat it as an auxiliary observability aid.
