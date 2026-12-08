package oro

import "time"

func (spec *QuerySpec) appendWhere(boolOp string, field any, args ...any) {
	conditions, err := appendWhereCondition(clipSlice(spec.Where), boolOp, field, args...)
	if err != nil {
		spec.SelectErr = err
		return
	}
	spec.Where = conditions
}

func (spec *QuerySpec) appendWhereGroup(boolOp string, fn func(w *WhereBuilder)) {
	condition := buildWhereGroup(boolOp, fn)
	if condition.Op == "empty_group" {
		return
	}
	spec.Where = append(clipSlice(spec.Where), condition)
}

func (spec *QuerySpec) appendWhereCondition(cond Condition) {
	spec.Where = append(clipSlice(spec.Where), withBool("and", cond))
}

func (spec *QuerySpec) appendSelect(items ...any) {
	exprs, err := selectExprs(items)
	if err != nil {
		spec.SelectErr = err
		return
	}
	spec.Select = append(clipSlice(spec.Select), exprs...)
}

func (spec *QuerySpec) appendWith(relation any, callbacks ...func(*RelationQuery)) {
	with, err := buildWithSpec(relation, callbacks)
	if err != nil {
		spec.SelectErr = err
		return
	}
	spec.With = append(clipSlice(spec.With), with)
}

func (spec *QuerySpec) setCache(ttl time.Duration) {
	spec.Cache.Enabled = true
	spec.Cache.TTL = int64(ttl)
	if ttl <= 0 {
		spec.SelectErr = &Error{Op: "cache", Kind: ErrInvalidArgument}
	}
}

func (spec *QuerySpec) appendCacheTags(tags ...string) {
	spec.Cache.Tags = append(clipSlice(spec.Cache.Tags), tags...)
}

func (spec *QuerySpec) appendJoin(kind JoinType, source any, fn func(j *Join)) {
	spec.Joins = append(clipSlice(spec.Joins), buildJoin(kind, source, fn))
}

func (spec *QuerySpec) appendJoinRaw(sql string, args ...any) {
	spec.Joins = append(clipSlice(spec.Joins), JoinAST{
		Raw: &RawSpec{SQL: sql, Args: args},
	})
}

func (spec *QuerySpec) appendOrder(desc bool, fields ...string) {
	spec.Order = append(clipSlice(spec.Order), orderExprs(desc, fields)...)
}

func (spec *QuerySpec) appendOrderRaw(sql string, args ...any) {
	spec.Order = append(clipSlice(spec.Order), OrderExpr{Expr: sql, Raw: true, Args: args})
}

func (spec *QuerySpec) appendGroup(fields ...string) {
	spec.Group = append(clipSlice(spec.Group), fields...)
}

func (spec *QuerySpec) appendHaving(field string, args ...any) {
	conditions, err := buildConditions(field, args...)
	if err != nil {
		spec.SelectErr = err
		return
	}
	spec.Having = append(clipSlice(spec.Having), conditionsWithBool("and", conditions)...)
}

func (spec *QuerySpec) appendHavingCondition(cond Condition) {
	spec.Having = append(clipSlice(spec.Having), withBool("and", cond))
}

func (spec *QuerySpec) setLock(mode LockMode, options []LockOption) {
	spec.Lock = applyLockOptions(mode, options)
}
