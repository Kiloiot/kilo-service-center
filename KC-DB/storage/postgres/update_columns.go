package postgres

import (
	"fmt"
	"sort"
	"strings"

	"github.com/Kiloiot/kilo-service-center/KC-DB/storage"
)

// sqlSetUpdatedAtNow closes every field-map update's SET list.
const sqlSetUpdatedAtNow = "updated_at = NOW()"

// updatableColumns names the columns a table's field-map update may set; a
// map key is spliced into SQL as an identifier, so only listed names pass.
type updatableColumns map[string]bool

func newUpdatableColumns(columns ...string) updatableColumns {
	allowed := make(updatableColumns, len(columns))
	for _, column := range columns {
		allowed[column] = true
	}
	return allowed
}

// setClause renders the SET list of a field-map update whose placeholders
// continue after the statement's leading arguments: one assignment per key in
// column order, then updated_at = NOW(). A key outside the allow-list is
// refused with storage.ErrUnknownUpdateColumn before any SQL is built.
func (c updatableColumns) setClause(updates map[string]interface{}, leading ...interface{}) (string, []interface{}, error) {
	columns := make([]string, 0, len(updates))
	for column := range updates {
		if !c[column] {
			return "", nil, fmt.Errorf(errFmtUnknownUpdateColumn, storage.ErrUnknownUpdateColumn, column)
		}
		columns = append(columns, column)
	}
	sort.Strings(columns)

	b := &updateSetBuilder{args: append(make([]interface{}, 0, len(leading)+len(columns)), leading...)}
	for _, column := range columns {
		b.set(column, updates[column])
	}
	b.clauses = append(b.clauses, sqlSetUpdatedAtNow)
	return strings.Join(b.clauses, ", "), b.args, nil
}
