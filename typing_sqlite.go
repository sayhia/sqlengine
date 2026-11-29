package sqlengine

// Port of sqlglot/typing/sqlite.py.

func typingSQLiteMetadata() ExprMetadataType {
	m := typingMetadata("").copy()

	m.returns(DT_BIGINT, KRand)

	return m
}
