package sqlengine

// Port of sqlglot/typing/tsql.py.

func typingTSQLAnnotateMathFunction(a *TypeAnnotator, expression *Expr) *Expr {
	this := expression.This()
	if this.IsTypeOf(DT_UTINYINT, DT_SMALLINT) {
		return a.setType(expression, DT_INT)
	}
	if this.IsTypeOf(DT_BIT) || annIsTypeSet(this, DataType_FLOAT_TYPES) || annIsTypeSet(this, DataType_TEXT_TYPES) {
		return a.setType(expression, DT_DOUBLE)
	}
	if this.IsTypeOf(DT_SMALLMONEY) {
		return a.setType(expression, DT_MONEY)
	}
	if this.IsTypeOf(DT_DECIMAL) && !expression.IsA(KSign) {
		return a.setType(expression, DT_UNKNOWN)
	}
	return typingAnnotateByNumericArg(a, expression)
}

func typingTSQLMetadata() ExprMetadataType {
	m := typingMetadata("").copy()

	m.returns(
		DT_FLOAT,
		KAcos,
		KAsin,
		KAtan,
		KAtan2,
		KCos,
		KCot,
		KSin,
		KTan,
	)
	m.returns(
		DT_VARCHAR,
		KSoundex,
		KStuff,
	)
	m.annotators(
		"typing/tsql.py:48", func(a *TypeAnnotator, e *Expr) { a.annotateByArgs(e, "this") },
		KDegrees,
		KRadians,
	)
	m.annotators("typing/tsql.py:12", func(a *TypeAnnotator, e *Expr) { typingTSQLAnnotateMathFunction(a, e) }, KCeil, KFloor, KSign)
	m.returns(DT_NVARCHAR, KCurrentTimezone)
	m.returns(DT_DATETIME, KCurrentTimestamp)

	return m
}
