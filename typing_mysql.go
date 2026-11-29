package sqlengine

// Port of sqlglot/typing/mysql.py.

var typingMySQLCompressLongblobTypes = newDTypeSet(
	DT_TEXT,
	DT_MEDIUMTEXT,
	DT_LONGTEXT,
	DT_BLOB,
	DT_MEDIUMBLOB,
	DT_LONGBLOB,
	DT_JSON,
)

var typingMySQLCompressVarbinaryTypes = newDTypeSet(
	DT_CHAR,
	DT_VARCHAR,
	DT_BINARY,
	DT_VARBINARY,
	DT_TINYBLOB,
	DT_ENUM,
	DT_INT,
	DT_BIGINT,
	DT_DECIMAL,
	DT_DOUBLE,
	DT_DATE,
	DT_DATETIME,
)

func typingMySQLAnnotateReverse(a *TypeAnnotator, expression *Expr) *Expr {
	if expression.This().IsTypeOf(DT_BINARY, DT_VARBINARY, DT_UNKNOWN) {
		a.annotateByArgs(expression, "this")
	} else {
		a.setType(expression, DT_VARCHAR)
	}

	return expression
}

func typingMySQLAnnotateTruncate(a *TypeAnnotator, expression *Expr) *Expr {
	if annIsTypeSet(expression.This(), DataType_TEXT_TYPES) {
		return a.setType(expression, DT_DOUBLE)
	}

	return a.annotateByArgs(expression, "this")
}

func typingMySQLAnnotateRegexpReplace(a *TypeAnnotator, expression *Expr) *Expr {
	args := []*Expr{expression.This(), expression.Expression(), expression.ArgE("replacement")}
	hasBinary := false
	for _, arg := range args {
		if arg != nil {
			if arg.IsTypeOf(DT_UNKNOWN) {
				return a.setType(expression, DT_UNKNOWN)
			}
			hasBinary = hasBinary || annIsTypeSet(arg, DataType_BINARY_TYPES)
		}
	}
	if hasBinary {
		return a.setType(expression, DT_LONGBLOB)
	}
	return a.setType(expression, DT_LONGTEXT)
}

func typingMySQLAnnotateCompress(a *TypeAnnotator, expression *Expr) *Expr {
	this := expression.This()
	if annIsTypeSet(this, typingMySQLCompressVarbinaryTypes) {
		return a.setType(expression, DT_VARBINARY)
	}
	if annIsTypeSet(this, typingMySQLCompressLongblobTypes) {
		return a.setType(expression, DT_LONGBLOB)
	}
	if this.IsTypeOf(DT_TINYTEXT) {
		return a.setType(expression, DT_BLOB)
	}
	return a.setType(expression, DT_UNKNOWN)
}

func typingMySQLAnnotateBitFunc(a *TypeAnnotator, expression *Expr) *Expr {
	this := expression.This()
	if this.IsTypeOf(DT_UNKNOWN) {
		return a.setType(expression, DT_UNKNOWN)
	}
	if annIsTypeSet(this, DataType_BINARY_TYPES) {
		return a.setType(expression, DT_VARBINARY)
	}
	return a.setType(expression, DT_UBIGINT)
}

func typingMySQLMetadata() ExprMetadataType {
	m := typingMetadata("").copy()

	m.returns(
		DT_DOUBLE,
		KAtan2,
		KMatchAgainst,
		KStDistance,
	)
	m.returns(
		DT_DATETIME,
		KCurrentTimestamp,
		KConvertTimezone,
		KLocaltime,
		KLocaltimestamp,
		KUtcTimestamp,
	)
	m.returns(
		DT_DATE,
		KUtcDate,
	)
	m.returns(
		DT_VARCHAR,
		KElt,
		KHex,
		KNumberToStr, // format()
		KReplace,
		KStuff, // insert function
		KSubstringIndex,
		KRegexpSubstr,
		KCollation,
		KJSONType,
		KUuid,
	)
	m.returns(
		DT_INT,
		KMonth,
		KSecond,
		KWeek,
		KMinute,
	)
	m.returns(
		DT_BIGINT,
		KRegexpInstr,
		KGrouping,
	)
	m.returns(
		DT_TIME,
		KTimeFromParts,
		KUtcTime,
	)
	m.returns(
		DT_VARBINARY,
		KUnhex,
	)
	m.returns(
		DT_JSON,
		KJSONObjectAgg,
		KJSONObject,
		KJSONExtract,
		KJSONKeys,
		KJSONArrayAppend,
		KJSONArrayInsert,
		KJSONRemove,
		KJSONSet,
	)
	m.returns(
		DT_LONGTEXT,
		KCurrentRole,
	)
	m.annotators(
		"typing/mysql.py:185", func(a *TypeAnnotator, e *Expr) { a.annotateByArgs(e, "this") },
		KPad,
		KLeft,
		KRight,
		KLead,
		KLag,
	)
	m.annotators(
		"typing/mysql.py:83", func(a *TypeAnnotator, e *Expr) { typingMySQLAnnotateBitFunc(a, e) },
		KBitwiseAndAgg,
		KBitwiseXorAgg,
		KBitwiseOrAgg,
	)
	m.annotators("typing/mysql.py:39", func(a *TypeAnnotator, e *Expr) { typingMySQLAnnotateReverse(a, e) }, KReverse)
	m.annotators("typing/mysql.py:48", func(a *TypeAnnotator, e *Expr) { typingMySQLAnnotateTruncate(a, e) }, KTrunc)
	m.annotators("typing/mysql.py:55", func(a *TypeAnnotator, e *Expr) { typingMySQLAnnotateRegexpReplace(a, e) }, KRegexpReplace)
	m.annotators("typing/mysql.py:68", func(a *TypeAnnotator, e *Expr) { typingMySQLAnnotateCompress(a, e) }, KCompress)

	return m
}
