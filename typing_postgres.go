package sqlengine

// Port of sqlglot/typing/postgres.py.

func typingPostgresAnnotateExtract(a *TypeAnnotator, expression *Expr) *Expr {
	// PostgreSQL 14 changed EXTRACT's return type from double precision to numeric.
	if expression.Arg("date_part") != nil || (a.dialect.Version[0] < 14 && a.dialect.Name == "postgres") {
		return a.setType(expression, DT_DOUBLE)
	}
	return a.setType(expression, DT_DECIMAL)
}

func typingPostgresAnnotateMathFunction(a *TypeAnnotator, expression *Expr) *Expr {
	if expression.This().IsTypeOf(DT_FLOAT) {
		return a.setType(expression, DT_DOUBLE)
	}
	return typingAnnotateIntAsDouble(a, expression)
}

func typingPostgresAnnotateAddSub(a *TypeAnnotator, expression *Expr) *Expr {
	a.annotateBinary(expression)
	left, right := expression.Left(), expression.Right()

	if expression.IsA(KAdd) && left.IsTypeOf(DT_INTERVAL) {
		left, right = right, left
	}
	if right.IsTypeOf(DT_INTERVAL) {
		if left.IsTypeOf(DT_DATE) {
			a.setType(expression, DT_TIMESTAMP)
		} else if annIsTypeSet(left, DataType_TEMPORAL_TYPES) {
			a.setType(expression, annT(left.Type()))
		}
	}
	return expression
}

func typingPostgresMetadata() ExprMetadataType {
	m := typingMetadata("").copy()

	m.annotators("typing/postgres.py:49", func(a *TypeAnnotator, e *Expr) { a.annotateDiv(e, true) }, KDiv)
	m.annotators("typing/__init__.py:16", func(a *TypeAnnotator, e *Expr) { typingAnnotateSignedIntegerLiteral(a, e) }, KLiteral, KNeg)
	// https://www.postgresql.org/docs/current/functions-window.html
	// NTILE returns integer; other ranking functions return bigint (base default).
	m.returns(DT_INT, KNtile, KWidthBucket)
	m.returns(
		DT_TEXT,
		KEncode,
		KLeft,
		KRight,
		KOverlay,
		KReverse,
		KPad,
		KFormat,
		KHex,
		KSplitPart,
		KNormalize,
		KRegexpReplace,
		KReplace,
	)
	m.returns(
		DT_VARBINARY,
		KConvertToCharset,
		KDecode,
	)
	m.returns(DT_TIME, KTimeFromParts)
	m.returns(DT_TIMESTAMP, KTimestampFromParts, KLocaltimestamp)
	m.annotators("typing/postgres.py:25", func(a *TypeAnnotator, e *Expr) { typingPostgresAnnotateMathFunction(a, e) }, KCeil, KFloor, KSign)
	m.annotators(
		"typing/postgres.py:105", func(a *TypeAnnotator, e *Expr) { a.annotateByArgs(e, "this") },
		KBitwiseAndAgg,
		KBitwiseOrAgg,
		KBitwiseXorAgg,
	)
	m.annotators("typing/postgres.py:16", func(a *TypeAnnotator, e *Expr) { typingPostgresAnnotateExtract(a, e) }, KExtract)
	m.returns(DT_DECIMAL, KToNumber)
	m.annotators("typing/postgres.py:31", func(a *TypeAnnotator, e *Expr) { typingPostgresAnnotateAddSub(a, e) }, KAdd, KSub)

	return m
}
