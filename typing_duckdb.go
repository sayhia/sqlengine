package sqlengine

// Port of sqlglot/typing/duckdb.py.

var typingDuckDBDatetimeWithoutTZ = newDTypeSet(
	DT_DATE,
	DT_TIMESTAMP,
	DT_TIMESTAMPNTZ,
	DT_TIMESTAMP_S,
	DT_TIMESTAMP_MS,
	DT_TIMESTAMP_NS,
)

func typingDuckDBAnnotateAtTimeZone(a *TypeAnnotator, expression *Expr) *Expr {
	this := expression.This()
	if annIsTypeSet(this, typingDuckDBDatetimeWithoutTZ) {
		return a.setType(expression, DT_TIMESTAMPTZ)
	}
	if this.IsTypeOf(DT_TIMESTAMPTZ) {
		return a.setType(expression, DT_TIMESTAMP)
	}
	if this.IsTypeOf(DT_TIMETZ) {
		return a.setType(expression, DT_TIMETZ)
	}
	return a.setType(expression, DT_UNKNOWN)
}

func typingDuckDBAnnotateDateTrunc(a *TypeAnnotator, expression *Expr) *Expr {
	if expression.This().IsTypeOf(DT_DATE, DT_TIMESTAMP_S, DT_TIMESTAMP_MS, DT_TIMESTAMP_NS) {
		return a.setType(expression, DT_TIMESTAMP)
	}
	return a.setType(expression, annT(expression.This().Type()))
}

func typingDuckDBAnnotateFloorCeil(a *TypeAnnotator, expression *Expr) *Expr {
	if expression.This().IsTypeOf(DT_DECIMAL) {
		return a.setType(expression, DT_UNKNOWN)
	}
	return typingAnnotateIntAsDouble(a, expression)
}

func typingDuckDBAnnotateAddSub(a *TypeAnnotator, expression *Expr) *Expr {
	a.annotateBinary(expression)
	left, right := expression.Left(), expression.Right()
	if expression.IsA(KAdd) && left.IsTypeOf(DT_INTERVAL) {
		left, right = right, left
	}
	if right.IsTypeOf(DT_INTERVAL) {
		if annIsTypeSet(left, typingDuckDBDatetimeWithoutTZ) {
			a.setType(expression, DT_TIMESTAMP)
		} else if left.IsTypeOf(DT_TIME, DT_TIMETZ, DT_TIMESTAMPTZ) {
			a.setType(expression, annT(left.Type()))
		}
	}
	return expression
}

func typingDuckDBMetadata() ExprMetadataType {
	m := typingMetadata("").copy()

	m.returns(
		DT_BIGINT,
		KBitLength,
		KDateDiff,
		KDay,
		KDayOfMonth,
		KDayOfWeek,
		KDayOfWeekIso,
		KDayOfYear,
		KExtract,
		KHour,
		KLength,
		KMinute,
		KMonth,
		KQuarter,
		KSecond,
		KWeek,
		KYear,
	)
	m.returns(
		DT_INT128,
		KCountIf,
		KFactorial,
	)
	m.returns(
		DT_DOUBLE,
		KAtan2,
		KJarowinklerSimilarity,
		KTimeToUnix,
	)
	m.returns(
		DT_VARCHAR,
		KFormat,
		KReverse,
		KDecode,
	)
	m.returns(
		DT_VARBINARY,
		KEncode,
		KUnhex,
	)
	m.annotators("typing/duckdb.py:53", func(a *TypeAnnotator, e *Expr) { typingDuckDBAnnotateFloorCeil(a, e) }, KCeil, KFloor)
	m.annotators(
		"typing/duckdb.py:136", func(a *TypeAnnotator, e *Expr) { a.annotateByArgs(e, "this") },
		KBitwiseAndAgg,
		KBitwiseOrAgg,
		KBitwiseXorAgg,
		KPercentileDisc,
		KMode,
	)
	m.annotators("typing/duckdb.py:59", func(a *TypeAnnotator, e *Expr) { typingDuckDBAnnotateAddSub(a, e) }, KAdd, KSub)
	m.annotators("typing/__init__.py:16", func(a *TypeAnnotator, e *Expr) { typingAnnotateSignedIntegerLiteral(a, e) }, KLiteral, KNeg)
	m.annotators("typing/duckdb.py:26", func(a *TypeAnnotator, e *Expr) { typingDuckDBAnnotateAtTimeZone(a, e) }, KAtTimeZone)
	m.annotators("typing/duckdb.py:150", func(a *TypeAnnotator, e *Expr) { a.annotateByArgs(e, "expression") }, KDateBin)
	m.annotators("typing/duckdb.py:39", func(a *TypeAnnotator, e *Expr) { typingDuckDBAnnotateDateTrunc(a, e) }, KDateTrunc, KTimestampTrunc)
	m.returns(DT_TIMESTAMP, KLocaltimestamp)
	m.returns(DT_INTERVAL, KToDays)
	m.returns(DT_TIME, KTimeFromParts)
	m.returns(DT_TIMESTAMP, KTimestampFromParts)

	return m
}
