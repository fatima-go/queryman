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
	"fmt"
	"reflect"
	"strings"
	"sync"
	"time"
	"unicode"
)

const (
	delimStartCharacter = '{'
	delimStartString    = "{"
	delimStopString     = "}"
)

const (
	fieldNameConvertToUnderstore = iota
	fieldNameConvertToCamel
)

type fieldNameConvertMethod uint8

type FieldNameConvertStrategy interface {
	convertFieldName(name string) string
}

type UnderstoreConvertStrategy struct {
}

func (u UnderstoreConvertStrategy) convertFieldName(name string) string {
	// TODO
	return name
}

type CamelConvertStrategy struct {
}

func (u CamelConvertStrategy) convertFieldName(name string) string {
	var buffer bytes.Buffer
	needUpper := true
	for _, c := range name {
		if needUpper {
			buffer.WriteRune(unicode.ToUpper(c))
			needUpper = false
			continue
		}

		if c == '_' {
			needUpper = true
			continue
		}

		buffer.WriteRune(c)
	}

	return buffer.String()
}

/*
MySQL               PostgreSQL            Oracle
=====               ==========            ======
WHERE col = ?       WHERE col = $1        WHERE col = :col
VALUES(?, ?, ?)     VALUES($1, $2, $3)    VALUES(:val1, :val2, :val3)
*/

func newNormalizer(driverName string) QueryNormalizer {
	normalizer := &UserQueryNormalizer{}

	switch strings.ToLower(driverName) {
	case "postgresql":
		normalizer.strategy = &PostgreSQLPlaceholderStrategy{}
	case "oci8":
		normalizer.strategy = &OraclePlaceholderStrategy{}
	default:
		normalizer.strategy = &MysqlPlaceholderStrategy{}
	}

	return normalizer
}

type SqlVariablePlaceholderStrategy interface {
	getNextMark() string
	clone() SqlVariablePlaceholderStrategy
}

type MysqlPlaceholderStrategy struct {
}

func (m *MysqlPlaceholderStrategy) getNextMark() string {
	return "?"
}

func (m *MysqlPlaceholderStrategy) clone() SqlVariablePlaceholderStrategy {
	return &MysqlPlaceholderStrategy{}
}

type PostgreSQLPlaceholderStrategy struct {
	paramIndex int
}

func (p *PostgreSQLPlaceholderStrategy) getNextMark() string {
	val := fmt.Sprintf("$%d", p.paramIndex)
	p.paramIndex++
	return val
}

func (p *PostgreSQLPlaceholderStrategy) clone() SqlVariablePlaceholderStrategy {
	n := &PostgreSQLPlaceholderStrategy{}
	n.paramIndex = 0
	return n
}

type OraclePlaceholderStrategy struct {
	paramIndex int
}

func (o *OraclePlaceholderStrategy) getNextMark() string {
	val := fmt.Sprintf(":val%d", o.paramIndex)
	o.paramIndex++
	return val
}

func (p *OraclePlaceholderStrategy) clone() SqlVariablePlaceholderStrategy {
	n := &OraclePlaceholderStrategy{}
	n.paramIndex = 0
	return n
}

type UserQueryNormalizer struct {
	strategy SqlVariablePlaceholderStrategy
}

// var holdByte byte = '`'
var holdByte byte = 0x0

func (n *UserQueryNormalizer) normalize(stmt *QueryStatement) error {
	stmt.Query = strings.Trim(stmt.Query, " \r\n\t")
	stmt.columnMention = make([]ColumnBind, 0)
	if len(stmt.Query) < 3 {
		return fmt.Errorf("invalid query : %s", stmt.Query)
	}

	var hold bytes.Buffer

	queryLen := len(stmt.Query)
	for i := 0; i < queryLen; i++ {
		ch := stmt.Query[i]
		if ch != delimStartCharacter {
			hold.WriteByte(ch)
			continue
		}

		if i >= queryLen-2 {
			return fmt.Errorf("incompleted variable closer : %s", stmt.Query)
		}
		stopIndex := strings.Index(stmt.Query[i+1:], delimStopString)
		if stopIndex < 1 {
			return fmt.Errorf("incompleted variable closer : %s", stmt.Query)
		}

		v := stmt.Query[i+1 : i+1+stopIndex]
		if strings.Index(v, delimStartString) >= 0 {
			return fmt.Errorf("invalid variable declare format : %s", stmt.Query)
		}

		if isInClause(stmt.Query[:i]) {
			stmt.columnMention = append(stmt.columnMention, NewColumnBindArray(v, hold.Len()+1))
		} else {
			stmt.columnMention = append(stmt.columnMention, NewColumnBind(v, hold.Len()+1))
		}
		i = i + stopIndex + 1
		hold.WriteByte(holdByte)
	}

	stmt.HoldedQuery = hold.String()
	stmt.Query = n.resolveHolding(stmt.HoldedQuery)
	return nil
}

func (n *UserQueryNormalizer) resolveHolding(query string) string {
	var buffer bytes.Buffer

	stgy := n.strategy.clone()
	queryLen := len(query)
	for i := 0; i < queryLen; i++ {
		ch := query[i]
		if ch != holdByte {
			buffer.WriteByte(ch)
			continue
		}

		buffer.WriteString(stgy.getNextMark())
	}

	return buffer.String()
}

func isInClause(sqlPrefix string) bool {
	s := strings.Replace(sqlPrefix, " ", "", -1)
	s = strings.Replace(s, "\n", "", -1)
	s = strings.Replace(s, "\r", "", -1)
	if len(s) < 3 {
		return false
	}
	if strings.ToUpper(s[len(s)-3:]) == "IN(" {
		return true
	}
	return false
}

type StructureScanner struct {
	scanIndex int
	fields    []scanField
	source    *reflect.Value
}

type scanField struct {
	name  string
	index []int
	tag   string
}

// dbTagConverter shares immutable field mappings across rows and transactions.
type dbTagConverter struct {
	FieldNameConvertStrategy
	cache sync.Map // reflect.Type -> *dbTagFields
}

type dbTagFields struct {
	byColumn map[string]scanField
	byName   map[string]scanField
}

// VisibleFields includes promoted fields even when their parent is excluded.
func scanTag(t reflect.Type, index []int) string {
	var tag string
	for _, i := range index {
		if t.Kind() == reflect.Pointer {
			t = t.Elem()
		}
		f := t.Field(i)
		tag, _, _ = strings.Cut(f.Tag.Get("db"), ",")
		if tag == "-" {
			break
		}
		t = f.Type
	}
	return tag
}

func (c *dbTagConverter) fields(t reflect.Type) *dbTagFields {
	if cached, ok := c.cache.Load(t); ok {
		return cached.(*dbTagFields)
	}
	fields := &dbTagFields{byColumn: make(map[string]scanField), byName: make(map[string]scanField)}
	for _, field := range reflect.VisibleFields(t) {
		if !field.IsExported() {
			continue
		}
		f := scanField{name: field.Name, index: field.Index, tag: scanTag(t, field.Index)}
		fields.byName[f.name] = f
		if f.tag == "" || f.tag == "-" {
			continue
		}
		column := strings.ToLower(f.tag)
		if _, exists := fields.byColumn[column]; exists {
			fields.byColumn[column] = scanField{} // ambiguous column
		} else {
			fields.byColumn[column] = f
		}
	}
	c.cache.Store(t, fields)
	return fields
}

func newStructureScanner(converter FieldNameConvertStrategy, columns []string, val *reflect.Value) (*StructureScanner, error) {
	var tags *dbTagFields
	if c, ok := converter.(*dbTagConverter); ok {
		tags = c.fields(val.Type())
	}
	ss := &StructureScanner{source: val, fields: make([]scanField, len(columns))}
	for i, column := range columns {
		key := strings.ToLower(column)
		if tags == nil {
			name := converter.convertFieldName(key)
			field, _ := val.Type().FieldByName(name)
			ss.fields[i] = scanField{name: name, index: field.Index}
			continue
		}
		if f, ok := tags.byColumn[key]; ok {
			if f.index == nil {
				return nil, fmt.Errorf("duplicate db tag for column %q", column)
			}
			ss.fields[i] = f
			continue
		}
		f, ok := tags.byName[converter.convertFieldName(key)]
		if !ok {
			return nil, fmt.Errorf("column %q has no matching struct field", column)
		}
		switch f.tag {
		case "-":
			return nil, fmt.Errorf("column %q cannot map to field %s excluded by db:%q", column, f.name, f.tag)
		case "":
			ss.fields[i] = f
		default:
			return nil, fmt.Errorf("column %q cannot map to field %s tagged as %q", column, f.name, f.tag)
		}
	}
	return ss, nil
}

func (ss *StructureScanner) cloneScannerList() []interface{} {
	scanners := make([]interface{}, len(ss.fields))
	for i := 0; i < len(ss.fields); i++ {
		scanners[i] = ss
	}
	return scanners
}

// Scan implements the Scanner interface.
func (ss *StructureScanner) Scan(value interface{}) error {
	field := ss.fields[ss.scanIndex]
	ss.scanIndex++

	// FieldByName panics when a promoted field crosses a nil embedded
	// pointer. Return an error inside Rows.Scan so it can release its lock.
	targetField, err := ss.source.FieldByIndexErr(field.index)
	if err != nil {
		return fmt.Errorf("cannot scan field %s: %w", field.name, err)
	}
	if field.index == nil || !targetField.CanSet() {
		return fmt.Errorf("field %s is not exist or settable", field.name)
	}

	dest := targetField.Addr().Interface()
	if scanner, ok := dest.(sql.Scanner); ok {
		return scanner.Scan(value)
	}

	switch value.(type) {
	case nil:
		return nil // do nothing...
	}

	return convertAssign(dest, value)
}

func currentTimeMillis() int {
	return int(time.Now().UnixNano() / 1000000)
}

func elapsedTimeMillis(startMillis int) int {
	return currentTimeMillis() - startMillis
}
