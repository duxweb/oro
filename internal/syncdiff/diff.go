package syncdiff

import (
	"strconv"
	"strings"

	"github.com/duxweb/oro/internal/meta"
)

func Diff(current *meta.TableSpec, target meta.TableSpec) []meta.SchemaChange {
	return DiffWithSnapshot(current, target, nil)
}

func DiffWithSnapshot(current *meta.TableSpec, target meta.TableSpec, snapshot *meta.TableSpec) []meta.SchemaChange {
	if current == nil || len(current.Columns) == 0 {
		changes := []meta.SchemaChange{{
			Kind:  meta.SchemaCreateTable,
			Table: target,
		}}
		for _, index := range target.Indexes {
			changes = append(changes, meta.SchemaChange{
				Kind:  meta.SchemaCreateIndex,
				Table: meta.TableSpec{Name: target.Name},
				Index: index,
			})
		}
		return changes
	}

	renameChanges, renamedCurrent, renamedTarget, ambiguous := detectRenameChanges(current, target, snapshot)
	if ambiguous {
		return []meta.SchemaChange{{
			Kind:  meta.SchemaUnsafeChange,
			Table: meta.TableSpec{Name: target.Name},
		}}
	}

	currentColumns := map[string]meta.ColumnSpec{}
	for _, column := range current.Columns {
		currentColumns[column.ColumnName] = column
	}
	snapshotColumns := map[string]meta.ColumnSpec{}
	if snapshot != nil {
		for _, column := range snapshot.Columns {
			snapshotColumns[column.ColumnName] = column
		}
	}

	changes := make([]meta.SchemaChange, 0)
	changes = append(changes, renameChanges...)
	for _, column := range target.Columns {
		if renamedTarget[column.ColumnName] {
			continue
		}
		currentColumn, exists := currentColumns[column.ColumnName]
		if !exists {
			changes = append(changes, meta.SchemaChange{
				Kind:   meta.SchemaAddColumn,
				Table:  meta.TableSpec{Name: target.Name},
				Column: column,
			})
			continue
		}
		logicalCurrent := currentColumn
		if snapshotColumn, ok := snapshotColumns[column.ColumnName]; ok {
			logicalCurrent.Type = snapshotColumn.Type
			if snapshotColumn.SizeSet {
				logicalCurrent.Size, logicalCurrent.SizeSet = snapshotColumn.Size, true
			}
			if snapshotColumn.Precision > 0 {
				logicalCurrent.Precision = snapshotColumn.Precision
				logicalCurrent.Scale = snapshotColumn.Scale
			}
			if len(snapshotColumn.EnumValues) > 0 {
				logicalCurrent.EnumValues = append([]string(nil), snapshotColumn.EnumValues...)
			}
		}
		if unsafeColumnChange(logicalCurrent, column) {
			changes = append(changes, meta.SchemaChange{
				Kind:    meta.SchemaUnsafeChange,
				Table:   meta.TableSpec{Name: target.Name},
				Column:  column,
				Current: currentColumn,
			})
		}
	}
	targetColumns := map[string]bool{}
	for _, column := range target.Columns {
		targetColumns[column.ColumnName] = true
	}
	removedColumns := make([]meta.ColumnSpec, 0)
	droppedColumnSet := map[string]bool{}
	for _, column := range current.Columns {
		if renamedCurrent[column.ColumnName] {
			continue
		}
		if !targetColumns[column.ColumnName] {
			removedColumns = append(removedColumns, column)
			droppedColumnSet[column.ColumnName] = true
		}
	}
	if len(droppedColumnSet) > 0 {
		for _, index := range current.Indexes {
			if index.Name == "" {
				continue
			}
			for _, field := range index.Fields {
				if droppedColumnSet[field] {
					changes = append(changes, meta.SchemaChange{
						Kind:  meta.SchemaDropIndex,
						Table: meta.TableSpec{Name: target.Name},
						Index: index,
					})
					break
				}
			}
		}
		for _, column := range removedColumns {
			changes = append(changes, meta.SchemaChange{
				Kind:    meta.SchemaDropColumn,
				Table:   meta.TableSpec{Name: target.Name},
				Current: column,
			})
		}
	}
	currentIndexes := map[string]meta.IndexSpec{}
	for _, index := range current.Indexes {
		currentIndexes[index.Name] = index
	}
	for _, index := range target.Indexes {
		currentIndex, ok := currentIndexes[index.Name]
		if !ok {
			changes = append(changes, meta.SchemaChange{
				Kind:  meta.SchemaCreateIndex,
				Table: meta.TableSpec{Name: target.Name},
				Index: index,
			})
			continue
		}
		if !sameIndexSpec(currentIndex, index) {
			changes = append(changes, meta.SchemaChange{
				Kind:  meta.SchemaUnsafeChange,
				Table: meta.TableSpec{Name: target.Name},
				Index: index,
			})
		}
	}
	return changes
}

func detectRenameChanges(current *meta.TableSpec, target meta.TableSpec, snapshot *meta.TableSpec) ([]meta.SchemaChange, map[string]bool, map[string]bool, bool) {
	renamedCurrent := map[string]bool{}
	renamedTarget := map[string]bool{}
	if snapshot == nil || len(snapshot.Columns) == 0 {
		return nil, renamedCurrent, renamedTarget, false
	}

	currentByColumn := map[string]meta.ColumnSpec{}
	for _, column := range current.Columns {
		currentByColumn[column.ColumnName] = column
	}
	targetByField := map[string]meta.ColumnSpec{}
	targetByColumn := map[string]meta.ColumnSpec{}
	for _, column := range target.Columns {
		targetByField[column.FieldName] = column
		targetByColumn[column.ColumnName] = column
	}

	candidates := []meta.SchemaChange{}
	for _, oldColumn := range snapshot.Columns {
		if oldColumn.FieldName == "" {
			continue
		}
		currentColumn, currentExists := currentByColumn[oldColumn.ColumnName]
		targetColumn, targetFieldExists := targetByField[oldColumn.FieldName]
		if !currentExists || !targetFieldExists {
			continue
		}
		if _, targetColumnAlreadyExists := currentByColumn[targetColumn.ColumnName]; targetColumnAlreadyExists {
			continue
		}
		if oldColumn.ColumnName == targetColumn.ColumnName {
			continue
		}
		if !compatibleColumnType(currentColumn.Type, targetColumn.Type) {
			continue
		}
		candidates = append(candidates, meta.SchemaChange{
			Kind:    meta.SchemaRenameColumn,
			Table:   meta.TableSpec{Name: target.Name},
			Current: currentColumn,
			Column:  targetColumn,
		})
	}

	if len(candidates) > 1 {
		return nil, renamedCurrent, renamedTarget, true
	}
	if len(candidates) == 0 {
		return nil, renamedCurrent, renamedTarget, false
	}

	change := candidates[0]
	if _, ok := targetByColumn[change.Column.ColumnName]; !ok {
		return nil, renamedCurrent, renamedTarget, false
	}
	renamedCurrent[change.Current.ColumnName] = true
	renamedTarget[change.Column.ColumnName] = true
	return candidates, renamedCurrent, renamedTarget, false
}

func unsafeColumnChange(current meta.ColumnSpec, target meta.ColumnSpec) bool {
	if current.Primary != target.Primary {
		return true
	}
	if !target.Primary && current.Nullable && !target.Nullable {
		return true
	}
	if !compatibleColumnType(current.Type, target.Type) {
		return true
	}
	if current.SizeSet && target.SizeSet && target.Size < current.Size {
		return true
	}
	if current.Precision > 0 && target.Precision > 0 {
		if target.Precision < current.Precision || target.Scale < current.Scale || target.Precision-target.Scale < current.Precision-current.Scale {
			return true
		}
	}
	if enumValuesRemoved(current.EnumValues, target.EnumValues) {
		return true
	}
	if narrowerNumericType(current.Type, target.Type) {
		return true
	}
	return false
}

func enumValuesRemoved(current, target []string) bool {
	if len(current) == 0 || len(target) == 0 {
		return false
	}
	allowed := make(map[string]struct{}, len(target))
	for _, value := range target {
		allowed[value] = struct{}{}
	}
	for _, value := range current {
		if _, exists := allowed[value]; !exists {
			return true
		}
	}
	return false
}

func narrowerNumericType(current, target string) bool {
	currentKind, targetKind := columnTypeKind(current), columnTypeKind(target)
	if currentKind != targetKind {
		return false
	}
	if currentKind == "integer" {
		currentBits, currentUnsigned := integerBits(current)
		targetBits, targetUnsigned := integerBits(target)
		if currentBits == 0 || targetBits == 0 {
			return false
		}
		if targetBits < currentBits || (currentUnsigned && !targetUnsigned && targetBits <= currentBits) {
			return true
		}
		return !currentUnsigned && targetUnsigned
	}
	if currentKind == "float" {
		currentBits := numericBits(current)
		targetBits := numericBits(target)
		return currentBits > 0 && targetBits > 0 && targetBits < currentBits
	}
	return false
}

func integerBits(typ string) (int, bool) {
	typ = strings.ToLower(strings.TrimSpace(typ))
	unsigned := strings.Contains(typ, "uint") || strings.Contains(typ, "unsigned")
	if typ == "integer" {
		return 0, unsigned
	}
	switch typ {
	case "int2":
		return 16, unsigned
	case "int4":
		return 32, unsigned
	case "int8":
		return 64, unsigned
	}
	for _, prefix := range []string{"uint", "int"} {
		if strings.HasPrefix(typ, prefix) {
			if bits, err := strconv.Atoi(strings.TrimPrefix(typ, prefix)); err == nil {
				return bits, unsigned
			}
		}
	}
	switch {
	case strings.Contains(typ, "tinyint"):
		return 8, unsigned
	case strings.Contains(typ, "smallint"):
		return 16, unsigned
	case strings.Contains(typ, "mediumint"):
		return 24, unsigned
	case strings.Contains(typ, "bigint") || strings.Contains(typ, "bigserial"):
		return 64, unsigned
	case strings.Contains(typ, "int") || strings.Contains(typ, "serial"):
		return 32, unsigned
	default:
		return 0, unsigned
	}
}

func numericBits(typ string) int {
	typ = strings.ToLower(strings.TrimSpace(typ))
	if strings.Contains(typ, "float32") || strings.Contains(typ, "real") {
		return 32
	}
	if strings.Contains(typ, "float64") || strings.Contains(typ, "double") || strings.Contains(typ, "float") {
		return 64
	}
	return 0
}

func compatibleColumnType(current string, target string) bool {
	currentKind := columnTypeKind(current)
	targetKind := columnTypeKind(target)
	if currentKind == "" || targetKind == "" {
		return current == target
	}
	return currentKind == targetKind
}

func columnTypeKind(typ string) string {
	typ = strings.ToLower(strings.TrimSpace(typ))
	if typ == "" {
		return ""
	}
	switch typ {
	case "bool", "boolean", "tinyint(1)":
		return "bool"
	case "point":
		return "point"
	case "json", "jsonb", "oro.jsonraw":
		return "json"
	case "string_array", "int_array":
		return "json"
	}
	if strings.Contains(typ, "time.time") || typ == "datetime" || strings.HasPrefix(typ, "timestamp") || typ == "date" || strings.HasPrefix(typ, "time ") {
		return "time"
	}
	if strings.Contains(typ, "json") {
		return "json"
	}
	if strings.Contains(typ, "decimal") || strings.Contains(typ, "numeric") {
		return "decimal"
	}
	if strings.Contains(typ, "blob") || strings.Contains(typ, "bytea") || strings.Contains(typ, "binary") {
		return "binary"
	}
	if strings.Contains(typ, "char") || strings.Contains(typ, "text") || strings.Contains(typ, "clob") || strings.Contains(typ, "enum") ||
		strings.Contains(typ, "email") || strings.Contains(typ, "url") || strings.Contains(typ, "uuid") ||
		strings.Contains(typ, "ip") || strings.Contains(typ, "mac") || strings.Contains(typ, "phone") ||
		strings.Contains(typ, "slug") || strings.Contains(typ, "color") {
		return "string"
	}
	if strings.Contains(typ, "uint") || strings.Contains(typ, "int") || strings.Contains(typ, "serial") {
		return "integer"
	}
	if strings.Contains(typ, "float") || strings.Contains(typ, "double") || strings.Contains(typ, "real") {
		return "float"
	}
	return typ
}

func sameIndexSpec(left meta.IndexSpec, right meta.IndexSpec) bool {
	if left.Name != right.Name || left.Unique != right.Unique || left.FullText != right.FullText || len(left.Fields) != len(right.Fields) {
		return false
	}
	for index := range left.Fields {
		if left.Fields[index] != right.Fields[index] {
			return false
		}
	}
	return true
}
