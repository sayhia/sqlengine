package sqlengine

// Port of sqlglot/typing/presto.py.

func typingPrestoMetadata() ExprMetadataType {
	m := typingMetadata("").copy()

	m.returns(
		DT_BIGINT,
		KBitwiseAnd,
		KBitwiseNot,
		KBitwiseOr,
		KBitwiseXor,
		KLength,
		KLevenshtein,
		KStrPosition,
		KWidthBucket,
	)
	m.annotators(
		"typing/presto.py:22", func(a *TypeAnnotator, e *Expr) { a.annotateByArgs(e, "this") },
		KRound,
		KSign,
	)
	m.annotators("typing/presto.py:28", func(a *TypeAnnotator, e *Expr) { a.annotateDiv(e, true) }, KDiv)
	m.annotators("typing/presto.py:29", func(a *TypeAnnotator, e *Expr) { a.annotateByArgs(e, "this", "expression") }, KMod)
	m.annotators("typing/presto.py:31", func(a *TypeAnnotator, e *Expr) {
		if e.This() != nil {
			a.annotateByArgs(e, "this")
		} else {
			a.setType(e, DT_DOUBLE)
		}
	}, KRand)
	m.returns(DT_VARBINARY, KMD5Digest)

	return m
}
