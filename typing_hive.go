package sqlengine

// Port of sqlglot/typing/hive.py.

func typingHiveAnnotateFloorCeil(a *TypeAnnotator, expression *Expr) *Expr {
	this := expression.This()
	if expression.Arg("decimals") != nil || this.IsTypeOf(DT_DECIMAL, DT_UNKNOWN) || this.Unnest().IsNumber() {
		return a.setType(expression, DT_UNKNOWN)
	}
	return a.setType(expression, DT_BIGINT)
}

func typingHiveMetadata() ExprMetadataType {
	m := typingMetadata("").copy()

	m.annotators("typing/hive.py:12", func(a *TypeAnnotator, e *Expr) { typingHiveAnnotateFloorCeil(a, e) }, KCeil, KFloor)
	m.returns(
		DT_BINARY,
		KEncode,
		KUnhex,
	)
	m.returns(
		DT_DOUBLE,
		KCorr,
		KMonthsBetween,
		KSign,
	)
	m.returns(
		DT_VARCHAR,
		KAddMonths,
		KCurrentDatabase,
		KHex,
		KJSONExtractScalar,
		KJSONFormat,
		KNextDay,
		KRegexpExtract,
		KRegexpReplace,
		KReplace,
		KSoundex,
		KSplitPart,
	)
	m.returns(
		DT_BIGINT,
		KFactorial,
		KIntDiv,
		KStrToUnix,
	)
	m.returns(
		DT_INT,
		KArraySize,
		KDenseRank,
		KMonth,
		KNtile,
		KRank,
		KRowNumber,
		KSecond,
		KMinute,
	)
	m.annotators(
		"typing/hive.py:79", func(a *TypeAnnotator, e *Expr) { a.annotateByArgs(e, "this") },
		KArrayDistinct,
		KArrayExcept,
		KFirst,
		KLast,
		KNegative,
		KReverse,
	)
	m.annotators("typing/hive.py:89", func(a *TypeAnnotator, e *Expr) { a.annotateByArgs(e, "expressions") }, KArrayIntersect)
	m.annotators("typing/hive.py:90", func(a *TypeAnnotator, e *Expr) { a.annotateByArgs(e, "quantile") }, KApproxQuantile)
	m.annotators("typing/hive.py:92", func(a *TypeAnnotator, e *Expr) {
		a.annotateByArgsFull(e, true, false, "this", "expressions")
	}, KCoalesce)
	m.returns(DT_BIGINT, KGrouping)
	m.annotators("typing/hive.py:95", func(a *TypeAnnotator, e *Expr) {
		a.annotateByArgsFull(e, true, false, "true", "false")
	}, KIf)
	m.returns(DT_DOUBLE, KPercentileDisc)
	m.annotators("typing/hive.py:97", func(a *TypeAnnotator, e *Expr) { a.annotateByArgs(e, "quantile") }, KQuantile)
	m.returns(DataTypeBuild("ARRAY<STRING>", nil, false, true), KRegexpSplit)
	m.returns(DataTypeBuild("MAP<STRING, STRING>", nil, false, true), KStrToMap)
	m.annotators("typing/hive.py:100", func(a *TypeAnnotator, e *Expr) { a.annotateByArgs(e, "this") }, KWithinGroup)

	return m
}
