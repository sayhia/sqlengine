package sqlengine

// Port of sqlglot/typing/redshift.py.

import "fmt"

func typingRedshiftAnnotateAtTimeZone(a *TypeAnnotator, expression *Expr) *Expr {
	this := expression.This()
	if this.IsTypeOf(DT_DATE, DT_TIMESTAMP, DT_TIMESTAMPNTZ) {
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

func typingRedshiftAnnotateExtract(a *TypeAnnotator, expression *Expr) *Expr {
	source := expression.Expression()
	if expression.Arg("date_part") != nil || source.IsTypeOf(DT_TIMESTAMPTZ) {
		return a.setType(expression, DT_DOUBLE)
	}
	if annIsTypeSet(source, DataType_TEMPORAL_TYPES) || source.IsTypeOf(DT_INTERVAL) {
		return a.setType(expression, DT_INT)
	}
	return a.setType(expression, DT_UNKNOWN)
}

func typingRedshiftAnnotateSha2(a *TypeAnnotator, expression *Expr) *Expr {
	size := int64(128)
	length := expression.ArgE("length")
	if length != nil && length.IsInt() {
		n := chunkDToPyNumber(length)
		if n.i != nil && n.i.IsInt64() {
			bits := n.i.Int64()
			switch bits {
			case 0:
				size = 256 / 4
			case 224, 256, 384, 512:
				size = bits / 4
			default:
				size = 1
			}
		}
	}
	return a.setType(expression, DataTypeBuild(fmt.Sprintf("VARCHAR(%d)", size), nil, false, true))
}

func typingRedshiftMetadata() ExprMetadataType {
	m := typingMetadata("postgres").copy()

	m.annotators("typing/redshift.py:12", func(a *TypeAnnotator, e *Expr) { typingRedshiftAnnotateAtTimeZone(a, e) }, KAtTimeZone)
	m.annotators("typing/redshift.py:23", func(a *TypeAnnotator, e *Expr) { typingRedshiftAnnotateExtract(a, e) }, KExtract)
	m.annotators("typing/redshift.py:32", func(a *TypeAnnotator, e *Expr) { typingRedshiftAnnotateSha2(a, e) }, KSHA2)
	// Redshift's TO_TIMESTAMP returns TIMESTAMPTZ, not TIMESTAMP
	// https://docs.aws.amazon.com/redshift/latest/dg/r_TO_TIMESTAMP.html
	m.returns(DT_TIMESTAMPTZ, KStrToTime)
	// Redshift's RANK returns INTEGER; DENSE_RANK/NTILE/ROW_NUMBER return BIGINT (base default).
	// https://docs.aws.amazon.com/redshift/latest/dg/r_WF_RANK.html
	m.returns(DT_INT, KRank)
	// Postgres NTILE is INT, but Redshift's is BIGINT — restore the base default.
	// https://docs.aws.amazon.com/redshift/latest/dg/r_WF_NTILE.html
	m.returns(DT_BIGINT, KNtile)
	m.returns(DT_BIGINT, KFromBase)
	m.returns(DT_VARCHAR, KLowerHex)

	return m
}
