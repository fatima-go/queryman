/*
 * Copyright 2023 github.com/fatima-go
 *
 * Licensed under the Apache License, Version 2.0 (the "License");
 * you may not use this file except in compliance with the License.
 * You may obtain a copy of the License at
 *
 *     http://www.apache.org/licenses/LICENSE-2.0
 *
 * Unless required by applicable law or agreed to in writing, software
 * distributed under the License is distributed on an "AS IS" BASIS,
 * WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
 * See the License for the specific language governing permissions and
 * limitations under the License.
 *
 * @project fatima-core
 * @author jin
 * @date 23. 4. 14. 오후 6:09
 */

package queryman

import (
	"bytes"
	"database/sql"
	"database/sql/driver"
	"fmt"
	"reflect"
	"time"
)

// The first argument determines whether to bind a record, a list or positional
// values. Preserve the public sentinel for a typed nil pointer.
func firstArgument(stmt QueryStatement, args []interface{}) (reflect.Kind, interface{}, error) {
	if len(args) == 0 || args[0] == nil {
		if stmt.firstArgsIsArray() {
			return reflect.Invalid, nil, stmt.bindErrorf("IN parameter %q has no values", stmt.columnMention[0].Name())
		}
		return reflect.Invalid, nil, stmt.bindErrorf("missing or nil first argument")
	}
	value := reflect.Indirect(reflect.ValueOf(args[0]))
	if !value.IsValid() {
		return reflect.Invalid, nil, ErrNilPtr
	}
	return value.Kind(), value.Interface(), nil
}

func execute(sqlProxy SqlProxy, stmt QueryStatement, v ...interface{}) (result sql.Result, err error) {
	defer func() {
		if r := recover(); r != nil {
			result = nil
			err = fmt.Errorf("fail to execute : %s", r)
		}
	}()

	execStmt, err := refineConditional(stmt, v...)
	if err != nil {
		return nil, err
	}

	if len(v) == 0 && !execStmt.hasArrayBind() {
		if sqlProxy.debugEnabled() {
			sqlProxy.debugPrint("%s", execStmt.Debug())
		}
		start := time.Now()
		res, execErr := sqlProxy.exec(execStmt.Query)
		return res, wrapQueryError(stmt.Id, "exec", start, execErr)
	}

	kind, val, err := firstArgument(execStmt, v)
	if err != nil {
		return nil, err
	}
	switch kind {
	case reflect.Interface:
		return nil, ErrInterfaceIsNotSupported
	case reflect.Ptr:
		return nil, ErrPtrIsNotSupported
	case reflect.Slice, reflect.Array:
		if !execStmt.hasArrayBind() {
			return execList(sqlProxy, val, execStmt)
		}
	case reflect.Struct:
		if _, is := val.(driver.Valuer); !is {
			return execWithObject(sqlProxy, execStmt, val)
		}
	case reflect.Map:
		return execMap(sqlProxy, val, execStmt)
	}

	return execWithList(sqlProxy, execStmt, v)
}

func execList(sqlProxy SqlProxy, val interface{}, stmt QueryStatement) (sql.Result, error) {
	if slice, ok := val.([]interface{}); ok {
		return execWithList(sqlProxy, stmt, slice)
	}
	passing := flattenToList(val)
	return execWithList(sqlProxy, stmt, passing)
}

func execMap(sqlProxy SqlProxy, val interface{}, stmt QueryStatement) (sql.Result, error) {
	if m, ok := val.(map[string]interface{}); ok {
		return execWithMap(sqlProxy, stmt, m)
	}
	passing := flattenToMap(val)
	return execWithMap(sqlProxy, stmt, passing)
}

func execWithObject(sqlProxy SqlProxy, stmt QueryStatement, parameter interface{}) (sql.Result, error) {
	param, err := bindStruct(stmt, parameter)
	if err != nil {
		return nil, err
	}
	return execBound(sqlProxy, stmt, param)
}

func execWithMap(sqlProxy SqlProxy, stmt QueryStatement, m map[string]interface{}) (sql.Result, error) {
	param, err := bindMap(stmt, m)
	if err != nil {
		return nil, err
	}
	return execBound(sqlProxy, stmt, param)
}

func execBound(sqlProxy SqlProxy, stmt QueryStatement, param []interface{}) (sql.Result, error) {
	effectiveQuery, param, err := resolveColumnBindInList(stmt, param)
	if err != nil {
		return nil, err
	}
	if sqlProxy.debugEnabled() {
		stmt.Query = effectiveQuery
		sqlProxy.debugPrint("%s", stmt.Debug(param...))
	}

	start := time.Now()
	res, execErr := sqlProxy.exec(effectiveQuery, param...)
	return res, wrapQueryError(stmt.Id, "exec", start, execErr)
}

func execWithList(sqlProxy SqlProxy, stmt QueryStatement, args []interface{}) (sql.Result, error) {
	kind, val, err := firstArgument(stmt, args)
	if err != nil {
		return nil, err
	}

	if stmt.hasArrayBind() {
		stmt.Query, args, err = resolveColumnBindInList(stmt, args)
		if err != nil {
			return nil, err
		}
	} else {
		switch kind {
		case reflect.Slice:
			return execWithNestedList(sqlProxy, stmt, args)
		case reflect.Struct:
			if _, is := val.(driver.Valuer); !is {
				return execNamedRows(sqlProxy, stmt, args, bindStruct)
			}
		case reflect.Map:
			return execNamedRows(sqlProxy, stmt, args, bindMap)
		}
		if len(stmt.columnMention) > len(args) {
			return nil, stmt.bindErrorf("binding parameter count mismatch. defined=%d, args=%d", len(stmt.columnMention), len(args))
		}
	}

	if sqlProxy.debugEnabled() {
		sqlProxy.debugPrint("%s", stmt.Debug(args...))
	}

	start := time.Now()
	defer sqlProxy.recordExcution(stmt.Id, start)
	res, execErr := sqlProxy.exec(stmt.Query, args...)
	return res, wrapQueryError(stmt.Id, "exec", start, execErr)
}

func execWithNestedList(sqlProxy SqlProxy, stmt QueryStatement, args []interface{}) (sql.Result, error) {
	_, result, err := doExecWithNestedList(sqlProxy, stmt, args)
	return result, err
}

func doExecWithNestedList(sqlProxy SqlProxy, stmt QueryStatement, args []interface{}) (int, ExecMultiResult, error) {
	// all data in the list should be 'slice' or 'array'
	for i, v := range args {
		if reflect.TypeOf(v).Kind() != reflect.Slice && reflect.TypeOf(v).Kind() != reflect.Array {
			return 0, ExecMultiResult{}, fmt.Errorf("nested listing structure should have slice type data only. %d=%s", i, reflect.TypeOf(v).String())
		}
		if len(stmt.columnMention) > reflect.ValueOf(v).Len() {
			return 0, ExecMultiResult{}, fmt.Errorf("binding parameter count mismatch. defined=%d, args[%d]=%d", len(stmt.columnMention), i, reflect.ValueOf(v).Len())
		}
	}

	prepareStart := time.Now()
	pstmt, err := sqlProxy.prepare(stmt.Query)
	if err != nil {
		return 0, ExecMultiResult{}, wrapQueryError(stmt.Id, "prepare", prepareStart, err)
	}
	defer pstmt.Close()

	sqlProxy.debugPrint("[%s] %s", stmt.Id, stmt.Query)
	result := ExecMultiResult{}
	for i, v := range args {
		passing := flattenToList(v)

		if sqlProxy.debugEnabled() {
			var buffer bytes.Buffer
			buffer.WriteString(DebugPrintParams(stmt.Id, passing))
			sqlProxy.debugPrint("%s", buffer.String())
		}

		start := time.Now()
		res, err := pstmt.ExecContext(proxyContext(sqlProxy), passing...)
		if err != nil {
			return i, result, wrapQueryError(stmt.Id, "exec", start, err)
		}
		sqlProxy.recordExcution(stmt.Id, start)
		affectedCount, _ := res.RowsAffected()
		result.rowAffected += affectedCount

		if stmt.eleType == eleTypeInsert {
			id, err := res.LastInsertId()
			if err != nil {
				return i, result, fmt.Errorf("fail to get last inserted id : %s", err.Error())
			}
			(&result).addInsertId(id)
		}
	}

	return len(args), result, nil
}

type rowBinder func(QueryStatement, interface{}) ([]interface{}, error)

func bindRow(stmt QueryStatement, row interface{}, i int, bind rowBinder) ([]interface{}, error) {
	args, err := bind(stmt, row)
	if err != nil && err != ErrNilPtr && err != ErrInvalidMapType {
		return nil, fmt.Errorf("row %d: %w", i, err)
	}
	return args, err
}

// Resolve every row once before Prepare. Driver conversions and SQL errors
// still occur during execution and require a transaction for atomicity.
func execNamedRows(sqlProxy SqlProxy, stmt QueryStatement, rows []interface{}, bind rowBinder) (sql.Result, error) {
	ctx := proxyContext(sqlProxy)
	result := ExecMultiResult{}
	start := time.Now()
	if err := ctx.Err(); err != nil {
		return result, wrapQueryError(stmt.Id, "bind", start, err)
	}
	params := make([][]interface{}, len(rows))
	for i, row := range rows {
		if err := ctx.Err(); err != nil {
			return result, wrapQueryError(stmt.Id, "bind", start, err)
		}
		args, err := bindRow(stmt, row, i, bind)
		if err != nil {
			return result, err
		}
		params[i] = args
	}

	prepareStart := time.Now()
	pstmt, err := sqlProxy.prepare(stmt.Query)
	if err != nil {
		return result, wrapQueryError(stmt.Id, "prepare", prepareStart, err)
	}
	defer pstmt.Close()

	sqlProxy.debugPrint("[%s] %s", stmt.Id, stmt.Query)
	for _, args := range params {
		if sqlProxy.debugEnabled() {
			sqlProxy.debugPrint("%s", DebugPrintParams(stmt.Id, args))
		}

		start := time.Now()
		res, err := pstmt.ExecContext(ctx, args...)
		if err != nil {
			return result, wrapQueryError(stmt.Id, "exec", start, err)
		}
		sqlProxy.recordExcution(stmt.Id, start)
		affectedCount, _ := res.RowsAffected()
		result.rowAffected += affectedCount
		if stmt.eleType == eleTypeInsert {
			id, err := res.LastInsertId()
			if err != nil {
				return result, fmt.Errorf("fail to get last inserted id : %s", err.Error())
			}
			result.addInsertId(id)
		}
	}
	return result, nil
}

func flattenToList(v interface{}) []interface{} {
	s := reflect.ValueOf(v)
	passing := make([]interface{}, s.Len())
	for i := 0; i < s.Len(); i++ {
		passing[i] = s.Index(i).Interface()
	}
	return passing
}

func flattenToMap(v interface{}) map[string]interface{} {
	s := reflect.ValueOf(v)
	passing := make(map[string]interface{})
	for _, k := range s.MapKeys() {
		if k.Kind() != reflect.String {
			panic(ErrInvalidMapKeyType.Error())
		}
		v := s.MapIndex(k)
		passing[k.String()] = v.Interface()
	}
	return passing
}

func bindingTypeName(t reflect.Type) string {
	if t.Name() == "" {
		// The default formatting of anonymous types includes all struct tags.
		return "anonymous struct"
	}
	return t.String()
}

// Resolve only referenced parameters in SQL order. Repeated names are legal.
func bindStruct(stmt QueryStatement, parameter interface{}) ([]interface{}, error) {
	value := reflect.Indirect(reflect.ValueOf(parameter))
	if !value.IsValid() {
		return nil, ErrNilPtr
	}
	if value.Kind() != reflect.Struct {
		return nil, stmt.bindErrorf("expected struct parameter, got %T", parameter)
	}
	fields := fieldsFor(value.Type())
	args := make([]interface{}, len(stmt.columnMention))
	for i, bind := range stmt.columnMention {
		key := bind.Name()
		field, err := fields.resolve("parameter", key, key)
		if err != nil {
			return nil, stmt.bindErrorf("%s: %w", bindingTypeName(value.Type()), err)
		}
		v, err := value.FieldByIndexErr(field.index)
		if err != nil {
			return nil, stmt.bindErrorf("%s: cannot bind parameter %q: %w", bindingTypeName(value.Type()), key, err)
		}
		args[i] = v.Interface()
	}
	return args, nil
}

func bindMap(stmt QueryStatement, parameter interface{}) ([]interface{}, error) {
	m, ok := parameter.(map[string]interface{})
	if !ok {
		return nil, ErrInvalidMapType
	}
	args := make([]interface{}, len(stmt.columnMention))
	for i, bind := range stmt.columnMention {
		value, ok := m[bind.Name()]
		if !ok {
			return nil, stmt.bindErrorf("parameter %q not found in map", bind.Name())
		}
		args[i] = value
	}
	return args, nil
}

func queryMultiRow(sqlProxy SqlProxy, stmt QueryStatement, v ...interface{}) (queryedRow *QueryResult) {
	defer func() {
		if r := recover(); r != nil {
			queryedRow = newQueryResultError(fmt.Errorf("fail to queryMultiRow : %s", r))
		}
	}()

	execStmt, err := refineConditional(stmt, v...)
	if err != nil {
		return newQueryResultError(err)
	}

	if len(v) == 0 && !execStmt.hasArrayBind() {
		if sqlProxy.debugEnabled() {
			sqlProxy.debugPrint("%s", execStmt.Debug())
		}
		start := time.Now()
		rows, err := sqlProxy.query(execStmt.Query)
		if err != nil {
			return newQueryResultError(wrapQueryError(stmt.Id, "query", start, err))
		}
		return newQueryResult(nil, rows, stmt.Id, start)
	}

	kind, val, err := firstArgument(execStmt, v)
	if err != nil {
		return newQueryResultError(err)
	}
	switch kind {
	case reflect.Interface:
		return newQueryResultError(ErrInterfaceIsNotSupported)
	case reflect.Ptr:
		return newQueryResultError(ErrPtrIsNotSupported)
	case reflect.Slice, reflect.Array:
		if !execStmt.firstArgsIsArray() {
			return queryList(sqlProxy, val, execStmt)
		}
	case reflect.Struct:
		if _, is := val.(driver.Valuer); !is {
			return queryWithObject(sqlProxy, execStmt, val)
		}
	case reflect.Map:
		return queryMap(sqlProxy, val, execStmt)
	}

	return queryWithList(sqlProxy, execStmt, v)
}

func refineConditional(stmt QueryStatement, v ...interface{}) (QueryStatement, error) {
	if !stmt.HasCondition() {
		return stmt, nil
	}

	if len(v) == 0 || v[0] == nil {
		return stmt.RefineStatement(nil)
	}

	kind, val, err := firstArgument(stmt, v)
	if err != nil {
		return stmt, err
	}
	switch kind {
	case reflect.Map:
		if m, ok := val.(map[string]interface{}); ok {
			return stmt.RefineStatement(m)
		}
		passing := flattenToMap(val)
		return stmt.RefineStatement(passing)
	default:
		return stmt.RefineStatement(nil)
	}
}

func queryList(sqlProxy SqlProxy, val interface{}, stmt QueryStatement) *QueryResult {
	if slice, ok := val.([]interface{}); ok {
		return queryWithList(sqlProxy, stmt, slice)
	}
	passing := flattenToList(val)
	return queryWithList(sqlProxy, stmt, passing)
}

func queryWithList(sqlProxy SqlProxy, stmt QueryStatement, args []interface{}) *QueryResult {
	if len(args) == 0 || args[0] == nil {
		return newQueryResultError(stmt.bindErrorf("missing or nil first argument"))
	}
	// Inspect the type only. A typed nil inside a positional list is SQL NULL.
	first := reflect.TypeOf(args[0])
	if first.Kind() == reflect.Ptr {
		first = first.Elem()
	}
	switch first.Kind() {
	case reflect.Slice, reflect.Struct, reflect.Map:
		if !stmt.firstArgsIsArray() {
			return newQueryResultError(stmt.bindErrorf("unacceptable parameter type in list. kind=%s", first.Kind()))
		}
	}
	if len(stmt.columnMention) > len(args) {
		return newQueryResultError(stmt.bindErrorf("binding parameter count mismatch. defined=%d, args=%d", len(stmt.columnMention), len(args)))
	}
	return queryBound(sqlProxy, stmt, args)
}

func queryWithObject(sqlProxy SqlProxy, stmt QueryStatement, parameter interface{}) *QueryResult {
	param, err := bindStruct(stmt, parameter)
	if err != nil {
		return newQueryResultError(err)
	}
	return queryBound(sqlProxy, stmt, param)
}

// Structs, maps and positional arguments share the same IN expansion.
// Only one placeholder can grow beyond a single value.
func resolveColumnBindInList(stmt QueryStatement, args []interface{}) (string, []interface{}, error) {
	if !stmt.hasArrayBind() {
		return stmt.Query, args, nil
	}
	if len(stmt.columnMention) > len(args) {
		return stmt.Query, nil, stmt.bindErrorf("binding parameter count mismatch. defined=%d, args=%d", len(stmt.columnMention), len(args))
	}

	params := make([]interface{}, 0, len(stmt.columnMention))
	query := stmt.Query
	expanded := false
	for i, bind := range stmt.columnMention {
		if bind.bindType != columnBindTypeArray {
			params = append(params, args[i])
			continue
		}
		values := flattenArray(args[i])
		if len(values) == 0 {
			return stmt.Query, nil, stmt.bindErrorf("IN parameter %q has no values", bind.Name())
		}
		if len(values) > 1 {
			if expanded {
				return stmt.Query, nil, stmt.bindErrorf("this version only support 1 IN array binding")
			}
			query = queryNormalizer.resolveHolding(reformHoldQuery(stmt.HoldedQuery, bind, len(values)))
			expanded = true
		}
		params = append(params, values...)
	}
	return query, params, nil
}

func reformHoldQuery(holdQuery string, columnBind ColumnBind, cnt int) string {
	prefix := holdQuery[:columnBind.holdPos-1]
	suffix := holdQuery[columnBind.holdPos:]
	complete := prefix + reformArrayHold(cnt) + suffix

	return complete
}

func reformArrayHold(cnt int) string {
	if cnt == 0 {
		return ""
	} else if cnt == 1 {
		return string(holdByte)
	}

	var buf bytes.Buffer
	for i := 0; i < cnt; i++ {
		if i > 0 {
			buf.WriteByte(',')
		}
		buf.WriteByte(holdByte)
	}
	return buf.String()
}

func flattenArray(v interface{}) []interface{} {
	value := reflect.Indirect(reflect.ValueOf(v))
	switch value.Kind() {
	case reflect.Invalid:
		return nil
	case reflect.Ptr, reflect.Interface:
		if value.IsNil() {
			return nil
		}
	case reflect.Slice, reflect.Array:
		if items, ok := value.Interface().([]interface{}); ok {
			return items
		}
		return flattenToList(value.Interface())
	}
	return []interface{}{v}
}

func queryWithMap(sqlProxy SqlProxy, stmt QueryStatement, m map[string]interface{}) *QueryResult {
	param, err := bindMap(stmt, m)
	if err != nil {
		return newQueryResultError(err)
	}
	return queryBound(sqlProxy, stmt, param)
}

func queryBound(sqlProxy SqlProxy, stmt QueryStatement, param []interface{}) *QueryResult {
	effectiveQuery, param, err := resolveColumnBindInList(stmt, param)
	if err != nil {
		return newQueryResultError(err)
	}
	start := time.Now()
	defer func() {
		sqlProxy.recordExcution(stmt.Id, start)
	}()

	// 쿼리가 timeout 등으로 블록되어도 어떤 쿼리가 나갔는지 즉시 로깅하도록 실행 전에 출력한다
	if sqlProxy.debugEnabled() {
		stmt.Query = effectiveQuery
		sqlProxy.debugPrint("%s", stmt.Debug(param...))
	}
	rows, err := sqlProxy.query(effectiveQuery, param...)
	if err != nil {
		return newQueryResultError(wrapQueryError(stmt.Id, "query", start, err))
	}
	return newQueryResult(nil, rows, stmt.Id, start)
}

func queryMap(sqlProxy SqlProxy, val interface{}, stmt QueryStatement) *QueryResult {
	if m, ok := val.(map[string]interface{}); ok {
		return queryWithMap(sqlProxy, stmt, m)
	}
	passing := flattenToMap(val)
	return queryWithMap(sqlProxy, stmt, passing)
}
