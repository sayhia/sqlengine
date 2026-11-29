package sqlengine

import (
	"math/big"
	"strings"
	"sync"
)

// Port of sqlglot/typing/__init__.py (EXPRESSION_METADATA) plus the selection of the per-dialect
// metadata (Dialect.EXPRESSION_METADATA class attribute).

func typingIsASCIIDigits(s string) bool {
	if s == "" {
		return false
	}
	for i := 0; i < len(s); i++ {
		if s[i] < '0' || s[i] > '9' {
			return false
		}
	}
	return true
}

func typingAnnotateSignedIntegerLiteral(a *TypeAnnotator, expression *Expr) *Expr {
	operand := expression
	negated := false
	for operand.IsA(KNeg) {
		negated = !negated
		operand = operand.This().Unnest()
	}
	if operand.IsA(KLiteral) && !operand.IsString() {
		text := operand.ThisS()
		digits := text
		if strings.HasPrefix(text, "+") || strings.HasPrefix(text, "-") {
			digits = text[1:]
		}
		if typingIsASCIIDigits(digits) {
			if iv, ok := new(big.Int).SetString(text, 10); ok {
				if negated {
					iv.Neg(iv)
				}
				expression.Meta()["nonnull"] = true
				return a.setType(expression, a.dialect.IntegerTypeForBigInt(iv))
			}
		}
	}
	if expression.IsA(KLiteral) {
		return a.annotateLiteral(expression)
	}
	return a.annotateUnary(expression)
}

func typingAnnotateByNumericArg(a *TypeAnnotator, expression *Expr) *Expr {
	this := expression.This()
	if this.IsTypeOf(DT_UNKNOWN) || annIsTypeSet(this, DataType_NUMERIC_TYPES) {
		a.setType(expression, annT(this.Type()))
	} else {
		a.setType(expression, DT_INT)
	}
	return expression
}

func typingAnnotateIntAsDouble(a *TypeAnnotator, expression *Expr) *Expr {
	this := expression.This()
	if annIsTypeSet(this, DataType_INTEGER_TYPES) || annIsTypeSet(this, DataType_TEXT_TYPES) {
		a.setType(expression, DT_DOUBLE)
	} else {
		a.setType(expression, annT(this.Type()))
	}
	return expression
}

// ExprMetadata mirrors an entry of an EXPRESSION_METADATA dict: either an annotator callback
// ({"annotator": fn}) or a static return type ({"returns": DType | DataType}).
type ExprMetadata struct {
	Annotator func(a *TypeAnnotator, e *Expr)
	// Returns is a DType or a DataType *Expr (shared, like the Python object).
	Returns any
	// src is the Python source location ("typing/<module>.py:<line>") of the annotator, used
	// by parity tests.
	src string
}

// ExprMetadataType mirrors sqlglot.typing.ExprMetadataType: metadata keyed by exact expression class.
type ExprMetadataType map[Kind]*ExprMetadata

// copy mirrors dict.copy() / {**EXPRESSION_METADATA}.
func (m ExprMetadataType) copy() ExprMetadataType {
	out := make(ExprMetadataType, len(m))
	for k, v := range m {
		out[k] = v
	}
	return out
}

// annotators mirrors `**{expr_type: {"annotator": fn} for expr_type in kinds}`.
func (m ExprMetadataType) annotators(src string, fn func(a *TypeAnnotator, e *Expr), kinds ...Kind) {
	spec := &ExprMetadata{Annotator: fn, src: src}
	for _, k := range kinds {
		m[k] = spec
	}
}

// returns mirrors `**{expr_type: {"returns": r} for expr_type in kinds}`.
func (m ExprMetadataType) returns(r any, kinds ...Kind) {
	spec := &ExprMetadata{Returns: r}
	for _, k := range kinds {
		m[k] = spec
	}
}

// typingTIMESTAMP_EXPRESSIONS mirrors sqlglot.typing.TIMESTAMP_EXPRESSIONS.
var typingTIMESTAMP_EXPRESSIONS = []Kind{
	KCurrentTimestamp,
	KStrToTime,
	KTimeStrToTime,
	KTimestampAdd,
	KTimestampSub,
	KUnixToTime,
}

// typingBinarySubclasses mirrors subclasses(exp.__name__, exp.Binary).
var typingBinarySubclasses = []Kind{
	KAdd, KAdjacent, KAnd, KArrayContainedBy, KArrayContains, KArrayContainsAll, KArrayOverlaps,
	KArrayPosition, KBinary, KBitwiseAnd, KBitwiseLeftShift, KBitwiseOr, KBitwiseRightShift, KBitwiseXor,
	KCollate, KConnector, KCorr, KDPipe, KDistance, KDistanceNd, KDiv, KDot, KEQ, KEscape, KExtendsLeft,
	KExtendsRight, KGT, KGTE, KGlob, KILike, KIntDiv, KIs, KJSONArrayContains, KJSONBContains,
	KJSONBContainsAllTopKeys, KJSONBContainsAnyTopKeys, KJSONBContainsTopKey, KJSONBDeleteAtPath, KJSONBExtract,
	KJSONBExtractScalar, KJSONBPathExists, KJSONExtract, KJSONExtractScalar, KKwarg, KLT, KLTE, KLike,
	KMatch, KMod, KMul, KNEQ, KNestedJSONSelect, KNullSafeEQ, KNullSafeNEQ, KOperator, KOr, KOverlaps,
	KPow, KPropertyEQ, KRegexpFullMatch, KRegexpILike, KRegexpLike, KSimilarTo, KSub, KXor,
}

// typingUnarySubclasses mirrors subclasses(exp.__name__, (exp.Unary, exp.Alias, exp.IgnoreNulls, exp.RespectNulls, exp.FormatPhrase, exp.TeradataTitle)).
var typingUnarySubclasses = []Kind{
	KAlias, KBitwiseNot, KFormatPhrase, KIgnoreNulls, KNeg, KNot, KParen, KPivotAlias, KPos,
	KRespectNulls, KTeradataNamed, KTeradataTitle, KUnary,
}

// typingBaseMetadata builds sqlglot.typing.EXPRESSION_METADATA.
func typingBaseMetadata() ExprMetadataType {
	m := ExprMetadataType{}

	m.annotators("typing/__init__.py:95", func(a *TypeAnnotator, e *Expr) { a.annotateBinary(e) }, typingBinarySubclasses...)
	m.annotators("typing/__init__.py:99", func(a *TypeAnnotator, e *Expr) { a.annotateUnary(e) }, typingUnarySubclasses...)
	m.returns(
		DT_BIGINT,
		KApproxDistinct,
		KArraySize,
		KCountIf,
		KDenseRank,
		KInt64,
		KNtile,
		KRank,
		KRowNumber,
		KUnixSeconds,
		KUnixMicros,
		KUnixMillis,
	)
	m.returns(
		DT_BINARY,
		KFromBase32,
		KFromBase64,
	)
	m.returns(
		DT_BOOLEAN,
		KAll,
		KAny,
		KBetween,
		KBoolean,
		KContains,
		KEndsWith,
		KExists,
		KIn,
		KIsArray,
		KIsInf,
		KIsNan,
		KLogicalAnd,
		KLogicalOr,
		KStartsWith,
	)
	m.returns(
		DT_DATE,
		KCurrentDate,
		KDate,
		KDateFromParts,
		KDateStrToDate,
		KDiToDate,
		KLastDay,
		KStrToDate,
		KTimeStrToDate,
		KTsOrDsToDate,
	)
	m.returns(
		DT_DATETIME,
		KCurrentDatetime,
		KDatetime,
		KDatetimeAdd,
		KDatetimeSub,
		KTsOrDsToDatetime,
	)
	m.returns(
		DT_DOUBLE,
		KAsin,
		KAsinh,
		KAcos,
		KCovarPop,
		KCovarSamp,
		KAcosh,
		KApproxQuantile,
		KAtan,
		KAtanh,
		KAvg,
		KCbrt,
		KCos,
		KCosh,
		KCot,
		KDegrees,
		KExp,
		KKurtosis,
		KLn,
		KLog,
		KPi,
		KPow,
		KPercentileCont,
		KQuantile,
		KRadians,
		KRound,
		KSafeDivide,
		KSin,
		KSinh,
		KSqrt,
		KStddev,
		KStddevPop,
		KStddevSamp,
		KRand,
		KTan,
		KTanh,
		KToDouble,
		KCumeDist,
		KPercentRank,
		KVariance,
		KVariancePop,
		KSkewness,
	)
	m.returns(
		DT_INT,
		KAscii,
		KBitLength,
		KDatetimeDiff,
		KDayOfMonth,
		KDayOfWeek,
		KDayOfYear,
		KGetbit,
		KHour,
		KTimestampDiff,
		KTimeDiff,
		KUnicode,
		KDateToDi,
		KLevenshtein,
		KLength,
		KSign,
		KStrPosition,
		KTsOrDiToDi,
		KQuarter,
		KUnixDate,
	)
	m.returns(
		DT_INTERVAL,
		KInterval,
		KJustifyDays,
		KJustifyHours,
		KJustifyInterval,
		KMakeInterval,
	)
	m.returns(
		DT_JSON,
		KParseJSON,
	)
	m.returns(
		DT_TIME,
		KCurrentTime,
		KLocaltime,
		KTime,
		KTimeAdd,
		KTimeSub,
	)
	m.returns(
		DT_TIMESTAMPLTZ,
		KTimestampLtzFromParts,
	)
	m.returns(
		DT_TIMESTAMPTZ,
		KCurrentTimestampLTZ,
		KTimestampTzFromParts,
	)
	m.returns(DT_TIMESTAMP, typingTIMESTAMP_EXPRESSIONS...)
	m.returns(
		DT_TINYINT,
		KDay,
		KDayOfWeekIso,
		KMonth,
		KWeek,
		KWeekOfYear,
		KYear,
		KYearOfWeek,
		KYearOfWeekIso,
	)
	m.returns(
		DT_VARCHAR,
		KArrayToString,
		KConcat,
		KConcatWs,
		KChr,
		KCurrentCatalog,
		KCurrentPath,
		KCurrentRole,
		KCurrentSchema,
		KCurrentVersion,
		KCurrentUser,
		KDayname,
		KDateToDateStr,
		KDPipe,
		KGroupConcat,
		KInitcap,
		KLower,
		KMD5,
		KMonthname,
		KRawString,
		KRepeat,
		KSHA,
		KSHA2,
		KSessionUser,
		KSpace,
		KString,
		KSubstring,
		KTimeToStr,
		KTimeToTimeStr,
		KTrim,
		KToBase32,
		KToBase64,
		KToChar,
		KTranslate,
		KTsOrDsToDateStr,
		KTypeof,
		KUnixToStr,
		KUnixToTimeStr,
		KUpper,
	)
	m.returns(DT_VARIANT, KToVariant)
	m.annotators(
		"typing/__init__.py:48", func(a *TypeAnnotator, e *Expr) { typingAnnotateByNumericArg(a, e) },
		KCeil,
		KFloor,
	)
	m.annotators(
		"typing/__init__.py:358", func(a *TypeAnnotator, e *Expr) { a.annotateByArgs(e, "this") },
		KAbs,
		KAnyValue,
		KArrayConcatAgg,
		KArrayReverse,
		KArraySlice,
		KFilter,
		KFirstValue,
		KHavingMax,
		KLastValue,
		KLimit,
		KNthValue,
		KOrder,
		KArraySort,
		KWindow,
	)
	m.annotators(
		"typing/__init__.py:377", func(a *TypeAnnotator, e *Expr) { a.annotateByArgs(e, "this", "expressions") },
		KArrayConcat,
		KCoalesce,
		KGreatest,
		KLeast,
	)
	m.annotators(
		"typing/__init__.py:387", func(a *TypeAnnotator, e *Expr) {
			a.annotateByArgsFull(e, false, e.Arg("count") != nil, "this", "expressions")
		},
		KMax,
		KMin,
	)
	m.annotators(
		"typing/__init__.py:394", func(a *TypeAnnotator, e *Expr) { a.annotateByArrayElement(e) },
		KArrayFirst,
		KArrayLast,
	)
	m.annotators("typing/__init__.py:400", func(a *TypeAnnotator, e *Expr) {
		a.setType(e, annT(a.schema.GetUDFType(e, nil, nil)))
	}, KAnonymous)
	m.annotators(
		"typing/__init__.py:402", func(a *TypeAnnotator, e *Expr) { a.annotateTimeunit(e) },
		KDateAdd,
		KDateSub,
		KDateTrunc,
	)
	m.annotators(
		"typing/__init__.py:410", func(a *TypeAnnotator, e *Expr) { a.setType(e, annT(e.ArgE("to"))) },
		KCast,
		KTeradataConversion,
		KTryCast,
	)
	m.annotators(
		"typing/__init__.py:418", func(a *TypeAnnotator, e *Expr) { a.annotateMap(e) },
		KMap,
		KVarMap,
	)
	m.annotators("typing/__init__.py:424", func(a *TypeAnnotator, e *Expr) {
		a.annotateByArgsFull(e, false, true, "expressions")
	}, KArray)
	m.annotators("typing/__init__.py:425", func(a *TypeAnnotator, e *Expr) {
		a.annotateByArgsFull(e, false, true, "this")
	}, KArrayAgg)
	m.annotators("typing/__init__.py:426", func(a *TypeAnnotator, e *Expr) { a.annotateBracket(e) }, KBracket)
	m.annotators("typing/__init__.py:428", func(a *TypeAnnotator, e *Expr) {
		var args []any
		for _, ifExpr := range e.ArgL("ifs") {
			args = append(args, annT(ifExpr.ArgE("true")))
		}
		args = append(args, "default")
		a.annotateByArgs(e, args...)
	}, KCase)
	m.annotators("typing/__init__.py:433", func(a *TypeAnnotator, e *Expr) {
		if e.ArgB("big_int") {
			a.setType(e, DT_BIGINT)
		} else {
			a.setType(e, DT_INT)
		}
	}, KCount)
	m.annotators("typing/__init__.py:438", func(a *TypeAnnotator, e *Expr) {
		if e.ArgB("big_int") {
			a.setType(e, DT_BIGINT)
		} else {
			a.setType(e, DT_INT)
		}
	}, KDateDiff)
	m.annotators("typing/__init__.py:442", func(a *TypeAnnotator, e *Expr) {}, KDataType)
	m.annotators("typing/__init__.py:443", func(a *TypeAnnotator, e *Expr) { a.annotateDiv(e, false) }, KDiv)
	m.annotators("typing/__init__.py:444", func(a *TypeAnnotator, e *Expr) { a.annotateByArgs(e, "expressions") }, KDistinct)
	m.annotators("typing/__init__.py:445", func(a *TypeAnnotator, e *Expr) { a.annotateDot(e) }, KDot)
	m.annotators("typing/__init__.py:446", func(a *TypeAnnotator, e *Expr) { a.annotateExplode(e) }, KExplode)
	m.annotators("typing/__init__.py:447", func(a *TypeAnnotator, e *Expr) { a.annotateExtract(e) }, KExtract)
	m.annotators("typing/__init__.py:449", func(a *TypeAnnotator, e *Expr) {
		if e.ArgB("is_character") {
			a.setType(e, DT_VARCHAR)
		} else if e.ArgB("is_integer") {
			a.setType(e, DT_BIGINT)
		} else {
			a.setType(e, DT_BINARY)
		}
	}, KHexString)
	m.annotators("typing/__init__.py:457", func(a *TypeAnnotator, e *Expr) {
		a.annotateByArgsFull(e, false, true, "start", "end", "step")
	}, KGenerateSeries)
	m.annotators("typing/__init__.py:460", func(a *TypeAnnotator, e *Expr) {
		a.setType(e, DataTypeBuild("ARRAY<DATE>", nil, false, true))
	}, KGenerateDateArray)
	m.annotators("typing/__init__.py:463", func(a *TypeAnnotator, e *Expr) {
		a.setType(e, DataTypeBuild("ARRAY<TIMESTAMP>", nil, false, true))
	}, KGenerateTimestampArray)
	m.annotators("typing/__init__.py:465", func(a *TypeAnnotator, e *Expr) { a.annotateByArgs(e, "true", "false") }, KIf)
	m.annotators("typing/__init__.py:466", func(a *TypeAnnotator, e *Expr) { a.annotateByArgs(e, "this", "default") }, KLag)
	m.annotators("typing/__init__.py:467", func(a *TypeAnnotator, e *Expr) { a.annotateByArgs(e, "this", "default") }, KLead)
	m.annotators("typing/__init__.py:468", func(a *TypeAnnotator, e *Expr) { a.annotateLiteral(e) }, KLiteral)
	m.returns(DT_NULL, KNull)
	m.annotators("typing/__init__.py:470", func(a *TypeAnnotator, e *Expr) { a.annotateByArgs(e, "this", "expression") }, KNullif)
	m.annotators("typing/__init__.py:471", func(a *TypeAnnotator, e *Expr) { a.annotateByArgs(e, "expression") }, KPropertyEQ)
	m.annotators("typing/__init__.py:472", func(a *TypeAnnotator, e *Expr) { a.annotateStruct(e) }, KStruct)
	m.annotators("typing/__init__.py:474", func(a *TypeAnnotator, e *Expr) {
		a.annotateByArgsFull(e, true, false, "this", "expressions")
	}, KSum)
	m.annotators("typing/__init__.py:477", func(a *TypeAnnotator, e *Expr) {
		if e.ArgB("with_tz") {
			a.setType(e, DT_TIMESTAMPTZ)
		} else {
			a.setType(e, DT_TIMESTAMP)
		}
	}, KTimestamp)
	m.annotators("typing/__init__.py:482", func(a *TypeAnnotator, e *Expr) { a.annotateToMap(e) }, KToMap)
	m.annotators("typing/__init__.py:483", func(a *TypeAnnotator, e *Expr) { a.annotateUnnest(e) }, KUnnest)
	m.annotators("typing/__init__.py:484", func(a *TypeAnnotator, e *Expr) { a.annotateWithinGroup(e) }, KWithinGroup)
	m.annotators("typing/__init__.py:485", func(a *TypeAnnotator, e *Expr) { a.annotateSubquery(e) }, KSubquery)

	return m
}

// typingModules maps a sqlglot.typing module name to its EXPRESSION_METADATA builder. Builders of
// derived modules start from their parent module's table (e.g. typing.spark from typing.spark2).
// It is populated in init() to avoid an initialization cycle (builders call typingMetadata).
var typingModules map[string]func() ExprMetadataType

func init() {
	typingModules = map[string]func() ExprMetadataType{
		"":           typingBaseMetadata,
		"bigquery":   typingBigQueryMetadata,
		"clickhouse": typingClickHouseMetadata,
		"databricks": typingDatabricksMetadata,
		"duckdb":     typingDuckDBMetadata,
		"hive":       typingHiveMetadata,
		"mysql":      typingMySQLMetadata,
		"postgres":   typingPostgresMetadata,
		"presto":     typingPrestoMetadata,
		"redshift":   typingRedshiftMetadata,
		"snowflake":  typingSnowflakeMetadata,
		"spark":      typingSparkMetadata,
		"spark2":     typingSpark2Metadata,
		"sqlite":     typingSQLiteMetadata,
		"tsql":       typingTSQLMetadata,
	}
}

var (
	typingCacheMu sync.Mutex
	typingCache   = map[string]ExprMetadataType{}
	typingOnce    = map[string]*sync.Once{}
)

// typingMetadata returns the (cached) EXPRESSION_METADATA of a sqlglot.typing module. Tables are
// built lazily because some entries are DataTypes parsed at module import time.
func typingMetadata(module string) ExprMetadataType {
	typingCacheMu.Lock()
	once, ok := typingOnce[module]
	if !ok {
		once = &sync.Once{}
		typingOnce[module] = once
	}
	typingCacheMu.Unlock()

	once.Do(func() {
		m := typingModules[module]()
		typingCacheMu.Lock()
		typingCache[module] = m
		typingCacheMu.Unlock()
	})

	typingCacheMu.Lock()
	defer typingCacheMu.Unlock()
	return typingCache[module]
}

// expressionMetadataFor mirrors the Dialect.EXPRESSION_METADATA class attribute: the closest
// dialect class in the inheritance chain that defines it (every dialect with a sqlglot.typing
// module does), falling back to the base sqlglot.typing.EXPRESSION_METADATA.
func expressionMetadataFor(d *Dialect) ExprMetadataType {
	if d == nil {
		return typingMetadata("")
	}
	for _, name := range append([]string{d.Name}, d.parents...) {
		if name == "" {
			continue
		}
		if _, ok := typingModules[name]; ok {
			return typingMetadata(name)
		}
	}
	return typingMetadata("")
}
