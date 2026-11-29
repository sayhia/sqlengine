package sqlengine

// Port of sqlglot/typing/spark.py.

func typingSparkMetadata() ExprMetadataType {
	m := typingMetadata("spark2").copy()

	m.returns(
		DT_BINARY,
		KBitmapConstructAgg,
		KToBinary,
	)
	m.returns(
		DT_DATE,
		KDateFromUnixDate,
		// 2-arg `date_add(startDate, numDays)` / `date_sub` are routed to
		// TsOrDsAdd by Hive/Spark parsers; both return DATE per the Spark
		// and Databricks contracts.
		KTsOrDsAdd,
	)
	m.returns(
		DT_DOUBLE,
		KSec,
	)
	m.returns(
		DT_VARCHAR,
		KCollation,
		KCurrentTimezone,
		KRandstr,
	)
	m.annotators(
		"typing/spark.py:41", func(a *TypeAnnotator, e *Expr) { a.annotateByArgs(e, "this") },
		KArrayCompact,
		KArrayInsert,
		KBitwiseAndAgg,
		KBitwiseOrAgg,
		KBitwiseXorAgg,
		KLeft,
		KOverlay,
	)
	m.returns(DT_BIGINT, KBitmapCount)
	m.returns(DT_TINYINT, KGrouping)
	m.returns(DT_TIMESTAMPNTZ, KLocaltimestamp)

	return m
}
