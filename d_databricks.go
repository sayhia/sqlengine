package sqlengine

// Port of sqlglot/parsers/databricks.py (DatabricksParser) and sqlglot/generators/databricks.py
// (DatabricksGenerator).

func init() { registerCustomizer("databricks", customizeDatabricks) }

func customizeDatabricks(d *Dialect) {
	customizeDatabricksParser(d)
	customizeDatabricksGenerator(d)
}

// ---------------------------------------------------------------------------------------------
// DatabricksParser
// ---------------------------------------------------------------------------------------------

func customizeDatabricksParser(d *Dialect) {
	P := d.P

	P.STATEMENT_PARSERS[TK_OPTIMIZE] = databricksParseOptimize

	F := P.FUNCTIONS
	F["IFF"] = fromArgList(KIf)
	F["GETDATE"] = fromArgList(KCurrentTimestamp)
	F["DATEDIFF"] = buildDateDelta(KDateDiff, nil, "DAY", false)
	F["DATE_DIFF"] = buildDateDelta(KDateDiff, nil, "DAY", false)
	F["NOW"] = fromArgList(KCurrentTimestamp)
	F["TO_DATE"] = buildFormattedTime(KTsOrDsToDate, "", nil)
	F["UNIFORM"] = func(args []*Expr, d *Dialect) *Expr {
		return New(KUniform, "this", seqGet(args, 0), "expression", seqGet(args, 1), "seed", seqGet(args, 2))
	}

	P.NO_PAREN_FUNCTION_PARSERS["CURDATE"] = func(p *Parser) *Expr {
		return p.expression(p.parseWrapped(func() *Expr { return New(KCurrentDate) }, true))
	}
	P.NO_PAREN_FUNCTION_PARSERS["CURRENT_PATH"] = func(p *Parser) *Expr {
		return p.expression(p.parseWrapped(func() *Expr { return New(KCurrentPath) }, true))
	}

	FP := P.FUNCTION_PARSERS
	FP["REGR_AVGX"] = func(p *Parser) *Expr { return p.parseDistinctArgFunction(KRegrAvgx, 1) }
	FP["REGR_AVGY"] = func(p *Parser) *Expr { return p.parseDistinctArgFunction(KRegrAvgy, 0) }
	FP["REGR_SXX"] = func(p *Parser) *Expr { return p.parseDistinctArgFunction(KRegrSxx, 1) }
	FP["REGR_SXY"] = func(p *Parser) *Expr { return p.parseDistinctArgFunction(KRegrSxy, 0) }
	FP["REGR_SYY"] = func(p *Parser) *Expr { return p.parseDistinctArgFunction(KRegrSyy, 1) }

	// COLUMN_OPERATORS = {**parser.Parser.COLUMN_OPERATORS, QDCOLON: ...}; SparkParser does not
	// change COLUMN_OPERATORS, so editing the inherited table is equivalent.
	P.COLUMN_OPERATORS[TK_QDCOLON] = func(p *Parser, this, to *Expr) *Expr {
		return p.buildCast(false, "this", this, "to", to)
	}

	P.h.parsePrimaryKeyPart = databricksParsePrimaryKeyPart
	P.h.parseClusterProperty = databricksParseClusterProperty
}

// databricksParseOptimize mirrors DatabricksParser._parse_optimize.
func databricksParseOptimize(p *Parser) *Expr {
	start := p.prev
	table := p.parseTablePartsFastOpts(true)
	if table != nil && len(table.Parts()) <= 3 {
		optimize := New(KOptimize, "this", p.validateExpression(table, nil))
		if p.matchExpr(TK_FULL, optimize) {
			optimize.Set("full", true)
		}
		optimize.Set("where", p.parseWhere(false))
		if p.matchTextSeq("ZORDER", "BY") {
			p.addComments(optimize)
			columns := p.parseWrappedCSV(func() *Expr {
				if name := p.parseTablePartsFastOpts(true); name != nil {
					return p.expressionC(chunkCTableToColumn(name, false), name.Comments())
				}
				p.raiseError("Expected a column name in ZORDER BY", nil)
				return nil
			}, TK_COMMA, false)
			optimize.Set("zorder", columns)
		}
		if !p.curr.ok() {
			return p.expression(optimize)
		}
	}

	command := p.parseAsCommand(start)
	command.Set("this", upperText(start))
	return p.expression(command)
}

// databricksParsePrimaryKeyPart mirrors DatabricksParser._parse_primary_key_part.
func databricksParsePrimaryKeyPart(p *Parser) *Expr {
	this := p.baseParsePrimaryKeyPart()
	if this != nil && p.matchTextSeq("TIMESERIES") {
		return p.expression(New(KTimeseriesKey, "this", this))
	}
	return this
}

// databricksParseClusterProperty mirrors DatabricksParser._parse_cluster_property.
func databricksParseClusterProperty(p *Parser) *Expr {
	if p.matchTexts("AUTO", "NONE") {
		return p.expression(New(KClusterProperty, "this", upperText(p.prev)))
	}
	return p.baseParseClusterProperty()
}

// ---------------------------------------------------------------------------------------------
// DatabricksGenerator
// ---------------------------------------------------------------------------------------------

func customizeDatabricksGenerator(d *Dialect) {
	T := d.G.TRANSFORMS

	T[KCurrentPath] = func(g *Generator, e *Expr) string { return "CURRENT_PATH" }
	T[KCurrentVersion] = func(g *Generator, e *Expr) string { return "CURRENT_VERSION()" }
	T[KDateAdd] = dateDeltaSQL("DATEADD", false)
	T[KDateDiff] = dateDeltaSQL("DATEDIFF", false)
	T[KDatetimeAdd] = func(g *Generator, e *Expr) string {
		return g.fn("TIMESTAMPADD", e.Arg("unit"), e.Arg("expression"), e.Arg("this"))
	}
	T[KDatetimeSub] = func(g *Generator, e *Expr) string {
		return g.fn(
			"TIMESTAMPADD",
			e.Arg("unit"),
			New(KMul, "this", e.Expression(), "expression", LiteralInt(-1)),
			e.Arg("this"),
		)
	}
	T[KDatetimeTrunc] = timestamptruncSQL("DATE_TRUNC", false)
	T[KSelect] = transformPreprocess([]func(*Expr) *Expr{
		transformEliminateDistinctOn,
		transformAnyToExists,
	}, nil)
	T[KJSONExtract] = func(g *Generator, e *Expr) string {
		return g.sqlKey(e, "this") + ":" + g.sqlKey(e, "expression")
	}
	T[KJSONPathRoot] = func(g *Generator, e *Expr) string {
		var grand *Expr
		if e.Parent() != nil {
			grand = e.Parent().Parent()
		}
		if grand.IsA(KJSONExtractScalar) {
			return "$"
		}
		return ""
	}
	T[KToChar] = func(g *Generator, e *Expr) string {
		if e.ArgB("is_numeric") {
			return g.castSQL(New(KCast, "this", e.This(), "to", New(KDataType, "this", "STRING")), "")
		}
		return g.functionFallbackSQL(e)
	}
	T[KCurrentCatalog] = func(g *Generator, e *Expr) string { return "CURRENT_CATALOG()" }
	delete(T, KRegexpLike)
	delete(T, KTryCast)
	delete(T, KUnnest)
	T[KRegrAvgx] = databricksRegrSQL
	T[KRegrSxx] = databricksRegrSQL
	T[KRegrSyy] = databricksRegrSQL

	d.G.methods[KUniform] = databricksUniformSQL

	h := &d.G.h
	h.unnestSQL = databricksUnnestSQL
	h.lateralSQL = databricksLateralSQL
	h.datatypeSQL = databricksDatatypeSQL
	h.createSQL = databricksCreateSQL
	h.columndefSQL = databricksColumndefSQL
	h.timeserieskeySQL = databricksTimeserieskeySQL
	h.jsonpathSQL = databricksJsonpathSQL
	h.clusterpropertySQL = databricksClusterpropertySQL
}

var databricksTimestampTypes = newDTypeSet(
	DT_DATETIME, DT_TIME, DT_TIMESTAMP, DT_TIMESTAMPNTZ, DT_TIMESTAMPLTZ, DT_TIMESTAMPTZ,
)

// databricksUnnestSQL mirrors DatabricksGenerator.unnest_sql.
func databricksUnnestSQL(g *Generator, e *Expr) string {
	alias := e.ArgE("alias")
	offset := e.ArgE("offset")
	exprs := e.Expressions()
	multiple := len(exprs) > 1
	var this *Expr
	if multiple {
		this = New(KArraysZip, "expressions", exprs)
	} else {
		this = seqGet(exprs, 0)
	}
	if this.IsA(KExplodingGenerateSeries) {
		this = New(KGenerateSeries, "start", this.Arg("start"), "end", this.Arg("end"), "step", this.Arg("step"))
	}

	var table *Expr
	if offset != nil {
		if !offset.IsA(KIdentifier) {
			offset = ToIdentifier("ordinality", nil)
		}
		position := ColumnExpr("pos", nil, nil, nil, nil, nil, true)
		if off, ok := e.Arg("offset_base").(int); !ok || off != 0 {
			position = dhBinop(KAdd, CastExpr(position, DT_BIGINT, true, nil), LiteralInt(1))
		}
		var firstCol *Expr
		if multiple {
			firstCol = ColumnExpr(New(KStar), "col", nil, nil, nil, nil, true)
		} else {
			firstCol = New(KStar, "except_", []*Expr{ColumnExpr("pos", nil, nil, nil, nil, nil, true)})
		}
		sel := tfmSelectFrom(
			tfmSelect([]any{firstCol, genEAlias(position, offset)}, false),
			New(KTable, "this", New(KPosexplode, "this", this)),
			false,
		)
		table = tfmSubquery(sel, nil, false)
		if alias != nil && len(alias.ArgL("columns")) > 0 {
			alias.Append("columns", offset)
		}
	} else {
		kind := KExplode
		if multiple {
			kind = KInline
		}
		table = New(KTable, "this", New(kind, "this", this))
	}

	if alias != nil {
		if len(alias.ArgL("columns")) > 0 && alias.This() == nil {
			alias.Set("this", ToIdentifier(g.nextName(), nil))
		}
		table.Set("alias", alias)
	}

	if e.Parent().IsA(KJoin) {
		table = New(KLateral, "this", table)
	}
	return g.sql(table)
}

// databricksLateralSQL mirrors DatabricksGenerator.lateral_sql.
func databricksLateralSQL(g *Generator, e *Expr) string {
	if e.This().IsA(KUnnest) {
		e.This().Set("alias", e.Arg("alias"))
		e.Set("alias", nil)
	}
	return g.baseLateralSQL(e)
}

// databricksDatatypeSQL mirrors DatabricksGenerator.datatype_sql.
func databricksDatatypeSQL(g *Generator, e *Expr) string {
	// Databricks only supports a timestamp precision of 6 (microseconds) or 7 to 9
	// (nanoseconds), so drop any other precision it would reject, e.g. TIMESTAMP(0)
	if dt, ok := e.Arg("this").(DType); ok && databricksTimestampTypes.Has(dt) && len(e.Expressions()) > 0 {
		param := e.Expressions()[0]
		if param.IsA(KDataTypeParam) {
			param = param.This()
		}
		if param != nil && param.IsInt() {
			if pyv, isInt := param.toPyNumber(); pyv != nil && isInt {
				iv, _ := pyv.Int(nil)
				n := iv.Int64()
				if n < 6 || n > 9 {
					e.Set("expressions", nil)
				}
			}
		}
	}
	return hiveDatatypeSQL(g, e)
}

// databricksCreateSQL mirrors DatabricksGenerator.create_sql.
func databricksCreateSQL(g *Generator, e *Expr) string {
	body := e.Expression()
	if body != nil && !body.IsA(KReturn) && e.KindText() == "FUNCTION" {
		isTable := false
		for p := range e.FindAll(KReturnsProperty) {
			if p.ArgB("is_table") {
				isTable = true
				break
			}
		}
		if isTable {
			e.Set("expression", New(KReturn, "this", body))
		}
	}
	return g.baseCreateSQL(e)
}

// databricksColumndefSQL mirrors DatabricksGenerator.columndef_sql.
func databricksColumndefSQL(g *Generator, e *Expr, sep string) string {
	constraint := e.Find(KGeneratedAsIdentityColumnConstraint)
	kind := e.ArgE("kind")
	if constraint != nil && kind.IsA(KDataType) {
		if dt, ok := kind.Arg("this").(DType); ok && DataType_INTEGER_TYPES.Has(dt) {
			// only BIGINT generated identity constraints are supported
			e.Set("kind", NewDataType(DT_BIGINT))
		}
	}

	return hiveColumndefSQL(g, e, sep)
}

// databricksTimeserieskeySQL mirrors DatabricksGenerator.timeserieskey_sql.
func databricksTimeserieskeySQL(g *Generator, e *Expr) string {
	return g.sqlKey(e, "this") + " TIMESERIES"
}

// databricksJsonpathSQL mirrors DatabricksGenerator.jsonpath_sql.
func databricksJsonpathSQL(g *Generator, e *Expr) string {
	path := g.baseJsonpathSQL(e)

	if e.Parent().IsA(KJSONExtractScalar) {
		path = g.escapeStr(path, true, "", "", false)
		return g.d.S.QUOTE_START + path + g.d.S.QUOTE_END
	}

	return path
}

// databricksUniformSQL mirrors DatabricksGenerator.uniform_sql.
func databricksUniformSQL(g *Generator, e *Expr) string {
	gen := e.ArgE("gen")
	seed := e.Arg("seed")

	// From Snowflake UNIFORM(min, max, gen) as RANDOM(), RANDOM(seed), or constant value -> Extract seed
	// (gen.this may be a raw string, e.g. for a Literal gen; Generator.func renders it verbatim)
	if gen != nil {
		seed = gen.Arg("this")
	}

	return g.fn("UNIFORM", e.Arg("this"), e.Arg("expression"), seed)
}

// databricksRegrSQL mirrors DatabricksGenerator._regr_sql.
func databricksRegrSQL(g *Generator, e *Expr) string {
	name := e.Kind().SQLName()
	x := e.Expression()
	if x.IsA(KDistinct) {
		args := []any{New(KDistinct, "expressions", []*Expr{e.This()})}
		args = append(args, dhExprsToAny(x.Expressions())...)
		return g.fn(name, args...)
	}
	return g.fn(name, e.Arg("this"), x)
}

// databricksClusterpropertySQL mirrors DatabricksGenerator.clusterproperty_sql.
func databricksClusterpropertySQL(g *Generator, e *Expr) string {
	this := g.sqlKey(e, "this")
	if this == "" {
		this = "(" + g.expressions(e, exprsOpts{flat: true}) + ")"
	}
	return "CLUSTER BY " + this
}
