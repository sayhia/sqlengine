package sqlengine

// Port of sqlglot/dialects/trino.py, sqlglot/parsers/trino.py and sqlglot/generators/trino.py.
// Trino inherits from Presto (d_presto*.go). Data-only class attributes live in zz_*_settings.go.

import (
	"math/big"
	"regexp"
	"strings"
)

func init() { registerCustomizer("trino", customizeTrino) }

var trinoFractionalSecondsRE = regexp.MustCompile(`:\d+\.(\d+)`)

func trinoIntLiteralType(d *Dialect, e *Expr) DType {
	if e == nil {
		return DT_INT
	}
	val, isInt := e.toPyNumber()
	if val == nil || !isInt {
		return DT_INT
	}
	iv, _ := val.Int(nil)
	if e.Parent().IsA(KNeg) {
		iv = new(big.Int).Sub(iv, big.NewInt(1))
	}
	return d.IntegerTypeForBigInt(iv)
}

func customizeTrino(d *Dialect) {
	d.hooks.intLiteralType = trinoIntLiteralType

	// ---- TrinoParser ----
	P := d.P
	P.STRING_AGG_DEFAULT_SEPARATOR_SET = true

	P.STATEMENT_PARSERS[TK_EXECUTE] = trinoParseExecute
	for _, dt := range []DType{DT_TIMESTAMP, DT_TIMESTAMPTZ, DT_TIME, DT_TIMETZ} {
		P.TYPE_LITERAL_PARSERS[dt] = trinoParseTemporalLiteral
	}

	P.NO_PAREN_FUNCTIONS[TK_CURRENT_SCHEMA] = KCurrentSchema
	P.NO_PAREN_FUNCTION_PARSERS["CURRENT_PATH"] = func(p *Parser) *Expr {
		return p.expression(New(KCurrentPath))
	}

	P.FUNCTIONS["APPROX_PERCENTILE"] = func(args []*Expr, _ *Dialect) *Expr {
		if len(args) == 3 {
			return New(KApproxQuantile, "this", args[0], "weight", args[1], "quantile", args[2])
		}
		return prestoBuildApproxPercentile(args, d)
	}
	P.FUNCTIONS["VERSION"] = fromArgList(KCurrentVersion)

	P.FUNCTION_PARSERS["TRIM"] = func(p *Parser) *Expr { return p.parseTrim() }
	P.FUNCTION_PARSERS["JSON_QUERY"] = trinoParseJSONQuery
	P.FUNCTION_PARSERS["JSON_VALUE"] = func(p *Parser) *Expr { return p.parseJsonValue() }
	P.FUNCTION_PARSERS["LISTAGG"] = func(p *Parser) *Expr { return p.parseStringAgg() }

	P.h.parseCte = trinoParseCte

	// ---- TrinoGenerator ----
	G := d.G

	T := G.TRANSFORMS
	T[KArraySum] = func(g *Generator, e *Expr) string {
		return "REDUCE(" + g.sqlKey(e, "this") + ", 0, (acc, x) -> acc + x, acc -> acc)"
	}
	T[KArrayUniqueAgg] = func(g *Generator, e *Expr) string {
		return "ARRAY_AGG(DISTINCT " + g.sqlKey(e, "this") + ")"
	}
	T[KCurrentPath] = func(*Generator, *Expr) string { return "CURRENT_PATH" }
	T[KCurrentVersion] = renameFunc("VERSION")
	T[KFromISO8601TimestampNanos] = renameFunc("FROM_ISO8601_TIMESTAMP_NANOS")
	T[KGroupConcat] = func(g *Generator, e *Expr) string {
		return groupconcatSQL(g, e, "LISTAGG", ",", true, true)
	}
	T[KLocationProperty] = func(g *Generator, e *Expr) string { return g.propertySQL(e) }
	T[KMerge] = mergeWithoutTargetSQL
	T[KSelect] = transformPreprocess([]func(*Expr) *Expr{
		transformEliminateQualify,
		transformEliminateDistinctOn,
		transformExplodeProjectionToUnnestOpts(1, true),
		transformEliminateSemiAndAntiJoins,
		prestoAmendExplodedColumnTable,
	}, nil)
	T[KStabilityProperty] = func(g *Generator, e *Expr) string {
		if e.Name() == "IMMUTABLE" {
			return "DETERMINISTIC"
		}
		return "NOT DETERMINISTIC"
	}
	T[KTimeStrToTime] = func(g *Generator, e *Expr) string { return timestrtotimeSQL(g, e, true) }
	T[KTrim] = func(g *Generator, e *Expr) string { return trimSQL(g, e, "") }

	G.h.unnestSQL = trinoUnnestSQL
	G.methods[KCurrentSchema] = trinoCurrentschemaSQL
	G.h.concatwsSQL = trinoConcatwsSQL
	G.methods[KFunctionSpecification] = trinoFunctionspecificationSQL
	G.h.ifblockSQL = trinoIfblockSQL
	G.methods[KCaseStatement] = trinoCasestatementSQL
	G.h.whileblockSQL = trinoWhileblockSQL
	G.methods[KLoopBlock] = trinoLoopblockSQL
	G.methods[KRepeatBlock] = trinoRepeatblockSQL
	G.methods[KLeave] = trinoLeaveSQL
	G.methods[KIterate] = trinoIterateSQL
	G.methods[KJSONExtract] = trinoJSONExtractSQL
}

// trinoParseExecute mirrors TrinoParser._parse_execute.
func trinoParseExecute(p *Parser) *Expr {
	start := p.prev
	if !p.matchTextSeq("IMMEDIATE") || !p.curr.ok() || (p.curr.Type != TK_STRING && p.curr.Type != TK_UNICODE_STRING) {
		return p.parseAsCommandOpts(start, true)
	}
	parseArgument := func() *Expr {
		argument := p.parseDisjunction()
		if argument == nil {
			p.raiseError("Expected an expression in EXECUTE IMMEDIATE USING", nil)
		}
		return argument
	}
	this := p.parseString()
	var exprs any
	if p.match(TK_USING) {
		exprs = p.parseCSV(parseArgument, TK_COMMA)
	}
	return p.expression(New(KExecuteImmediate, "this", this, "expressions", exprs))
}

// trinoParseCte mirrors TrinoParser._parse_cte.
func trinoParseCte(p *Parser) *Expr {
	if p.matchNoAdvance(TK_FUNCTION) && p.next.ok() && p.s.ID_VAR_TOKENS.Has(p.next.Type) {
		p.advance(1)
		return trinoParseFunctionSpecification(p)
	}
	return p.baseParseCte()
}

func trinoParseFunctionSpecification(p *Parser) *Expr {
	this := p.parseUserDefinedFunction(TK_FUNCTION)

	var characteristics, properties []*Expr
	for {
		if p.match(TK_WITH) {
			properties = append(properties, p.parseWrappedCSV(func() *Expr { return p.parseKeyValueProperty(nil) }, TK_COMMA, false)...)
			continue
		}
		c := p.parseProperty()
		if !truthy(c) {
			break
		}
		characteristics = append(characteristics, chunkFEnsureList(c)...)
	}

	var charProps, withProps *Expr
	if len(characteristics) > 0 {
		charProps = p.expression(New(KProperties, "expressions", characteristics))
	}
	if len(properties) > 0 {
		withProps = p.expression(New(KProperties, "expressions", properties))
	}
	return p.expression(New(
		KFunctionSpecification,
		"this", this,
		"characteristics", charProps,
		"properties", withProps,
		"expression", trinoParseRoutineStatement(p),
	))
}

func trinoParseRoutineStatements(p *Parser, terminators ...string) []*Expr {
	var statements []*Expr
	for !p.matchTexts(terminators...) {
		if !p.curr.ok() {
			if p.chunkIndex >= len(p.chunks) {
				p.raiseError("Unexpected end of routine body", nil)
				break
			}
			p.advanceChunk()
		} else if !p.match(TK_SEMICOLON) {
			stmt := trinoParseRoutineStatement(p)
			if stmt == nil {
				break
			}
			statements = append(statements, stmt)
		}
	}
	return statements
}

func trinoParseRoutineBlock(p *Parser) *Expr {
	p.match(TK_BEGIN)
	statements := trinoParseRoutineStatements(p, "END")
	statements = append(statements, New(KEndStatement))
	return p.expression(New(KBlock, "expressions", statements, "begin", true))
}

func trinoParseRoutineIf(p *Parser) *Expr {
	parseBranch := func() *Expr {
		condition := p.parseDisjunction()
		p.matchTextSeq("THEN")
		trueBlock := p.expression(New(KBlock, "expressions", trinoParseRoutineStatements(p, "ELSEIF", "ELSE", "END")))
		return p.expression(New(KIfBlock, "this", condition, "true", trueBlock))
	}
	root := parseBranch()
	tail := root
	for p.prev.ok() && upperText(p.prev) == "ELSEIF" {
		node := parseBranch()
		tail.Set("false", node)
		tail = node
	}
	if p.prev.ok() && upperText(p.prev) == "ELSE" {
		tail.Set("false", p.expression(New(KBlock, "expressions", trinoParseRoutineStatements(p, "END"))))
	}
	p.matchTextSeq("IF")
	return root
}

func trinoParseRoutineCase(p *Parser) *Expr {
	this := p.parseDisjunction()
	parseBranch := func() *Expr {
		condition := p.parseDisjunction()
		p.matchTextSeq("THEN")
		trueBlock := p.expression(New(KBlock, "expressions", trinoParseRoutineStatements(p, "WHEN", "ELSE", "END")))
		return p.expression(New(KIf, "this", condition, "true", trueBlock))
	}
	var ifs []*Expr
	p.matchTextSeq("WHEN")
	for p.prev.ok() && upperText(p.prev) == "WHEN" {
		ifs = append(ifs, parseBranch())
	}
	var def *Expr
	if p.prev.ok() && upperText(p.prev) == "ELSE" {
		def = p.expression(New(KBlock, "expressions", trinoParseRoutineStatements(p, "END")))
	}
	p.matchTextSeq("CASE")
	return p.expression(New(KCaseStatement, "this", this, "ifs", ifs, "default", def))
}

func trinoParseRoutineWhile(p *Parser, label *Expr) *Expr {
	condition := p.parseDisjunction()
	p.matchTextSeq("DO")
	body := p.expression(New(KBlock, "expressions", trinoParseRoutineStatements(p, "END")))
	p.matchTextSeq("WHILE")
	return p.expression(New(KWhileBlock, "this", condition, "body", body, "label", label))
}

func trinoParseRoutineLoop(p *Parser, label *Expr) *Expr {
	body := p.expression(New(KBlock, "expressions", trinoParseRoutineStatements(p, "END")))
	p.matchTextSeq("LOOP")
	return p.expression(New(KLoopBlock, "body", body, "label", label))
}

func trinoParseRoutineRepeat(p *Parser, label *Expr) *Expr {
	body := p.expression(New(KBlock, "expressions", trinoParseRoutineStatements(p, "UNTIL")))
	until := p.parseDisjunction()
	p.matchTextSeq("END", "REPEAT")
	return p.expression(New(KRepeatBlock, "body", body, "until", until, "label", label))
}

func trinoParseRoutineStatement(p *Parser) *Expr {
	var label *Expr
	if p.next.ok() && p.next.Type == TK_COLON {
		label = p.parseIdVar(true, nil)
		p.match(TK_COLON)
	}
	if p.matchNoAdvance(TK_BEGIN) {
		return trinoParseRoutineBlock(p)
	}
	if p.matchTextSeq("RETURN") {
		return p.expression(New(KReturn, "this", p.parseDisjunction()))
	}
	if p.matchTextSeq("IF") {
		return trinoParseRoutineIf(p)
	}
	if p.matchTextSeq("CASE") {
		return trinoParseRoutineCase(p)
	}
	if p.match(TK_DECLARE) {
		return p.parseDeclare()
	}
	if p.match(TK_SET) {
		return p.parseSet(false, false)
	}
	if p.matchTextSeq("ITERATE") {
		return p.expression(New(KIterate, "this", p.parseIdVar(true, nil)))
	}
	if p.matchTextSeq("LEAVE") {
		return p.expression(New(KLeave, "this", p.parseIdVar(true, nil)))
	}
	if p.matchTextSeq("WHILE") {
		return trinoParseRoutineWhile(p, label)
	}
	if p.matchTextSeq("LOOP") {
		return trinoParseRoutineLoop(p, label)
	}
	if p.matchTextSeq("REPEAT") {
		return trinoParseRoutineRepeat(p, label)
	}
	p.raiseError("Expected routine statement", nil)
	return nil
}

// trinoParseTemporalLiteral mirrors TrinoParser._parse_temporal_literal.
func trinoParseTemporalLiteral(p *Parser, this, dataType *Expr) *Expr {
	if len(dataType.Expressions()) == 0 {
		n := 0
		if m := trinoFractionalSecondsRE.FindStringSubmatch(this.Name()); len(m) > 1 {
			n = len(m[1])
		}
		dataType.Set("expressions", []*Expr{New(KDataTypeParam, "this", LiteralInt(n))})
	}
	return p.expression(New(KCast, "this", this, "to", dataType))
}

// trinoUnnestSQL mirrors TrinoGenerator.unnest_sql.
func trinoUnnestSQL(g *Generator, e *Expr) string {
	cols := [2]string{"_value", "_ordinality"}
	if query := transformUnnestWithOffset(e, false, &cols); query != nil {
		if e.Parent().IsA(KJoin) {
			return g.sql(New(KLateral, "this", query))
		}
		return g.sql(query)
	}
	return g.baseUnnestSQL(e)
}

// trinoCurrentschemaSQL mirrors TrinoGenerator.currentschema_sql.
func trinoCurrentschemaSQL(g *Generator, e *Expr) string {
	dhUnsupportedArgs(g, e, "this")
	return "CURRENT_SCHEMA"
}

// trinoConcatwsSQL mirrors TrinoGenerator.concatws_sql.
func trinoConcatwsSQL(g *Generator, e *Expr) string {
	if e.ArgB("flatten") {
		exprs := e.Expressions()
		var arrays []*Expr
		hasArray := false
		hasUnknown := false
		for i := 1; i < len(exprs); i++ {
			arg := exprs[i]
			if arg.IsA(KArray) || dhIsType(arg, DT_ARRAY) {
				hasArray = true
				arg = dhFunc("COALESCE", CastExpr(arg, "ARRAY<TEXT>", true, nil), New(KArray))
			} else {
				if (arg.Type() == nil || dhIsType(arg, DT_UNKNOWN)) && !arg.IsA(KLiteral, KBoolean, KNull) {
					hasUnknown = true
				}
				arg = New(KArray, "expressions", []*Expr{CastExpr(arg, DT_TEXT, true, nil)})
			}
			arrays = append(arrays, arg)
		}
		if hasUnknown {
			g.unsupported("Cannot transpile CONCAT_WS with unknown argument types to Trino.")
		}
		if hasArray && len(arrays) > 0 {
			arr := arrays[0]
			if len(arrays) > 1 {
				arr = New(KArrayConcat, "this", arrays[0], "expressions", arrays[1:])
			}
			return g.fn("CONCAT_WS", exprs[0], arr)
		}
	}
	return g.baseConcatwsSQL(e)
}

// trinoFunctionspecificationSQL mirrors TrinoGenerator.functionspecification_sql.
func trinoFunctionspecificationSQL(g *Generator, e *Expr) string {
	characteristics := e.ArgE("characteristics")
	charSQL := ""
	if characteristics != nil {
		charSQL = g.properties(characteristics, " ", " ", "", false)
	}
	properties := e.ArgE("properties")
	withSQL := ""
	if properties != nil {
		withSQL = " " + g.withProperties(properties)
	}
	body := g.sqlKey(e, "expression")
	return "FUNCTION " + g.sqlKey(e, "this") + charSQL + withSQL + " " + body
}

// trinoIfblockSQL mirrors TrinoGenerator.ifblock_sql.
func trinoIfblockSQL(g *Generator, e *Expr) string {
	var branches []string
	node := e
	for node.IsA(KIfBlock) {
		kw := "ELSEIF"
		if len(branches) == 0 {
			kw = "IF"
		}
		branches = append(branches, kw+" "+g.sqlKey(node, "this")+" THEN "+g.sqlKey(node, "true")+";")
		node = node.ArgE("false")
	}
	if node != nil {
		branches = append(branches, "ELSE "+g.sql(node)+";")
	}
	return strings.Join(branches, " ") + " END IF"
}

// trinoCasestatementSQL mirrors TrinoGenerator.casestatement_sql.
func trinoCasestatementSQL(g *Generator, e *Expr) string {
	this := g.sqlKey(e, "this")
	head := "CASE"
	if this != "" {
		head = "CASE " + this
	}
	branches := []string{head}
	for _, node := range e.ArgL("ifs") {
		branches = append(branches, "WHEN "+g.sqlKey(node, "this")+" THEN "+g.sqlKey(node, "true")+";")
	}
	if def := g.sqlKey(e, "default"); def != "" {
		branches = append(branches, "ELSE "+def+";")
	}
	branches = append(branches, "END CASE")
	return strings.Join(branches, " ")
}

func trinoWhileblockSQL(g *Generator, e *Expr) string {
	labelSQL := ""
	if l := e.ArgE("label"); l != nil {
		labelSQL = g.sql(l) + ": "
	}
	return labelSQL + "WHILE " + g.sqlKey(e, "this") + " DO " + g.sqlKey(e, "body") + "; END WHILE"
}

func trinoLoopblockSQL(g *Generator, e *Expr) string {
	labelSQL := ""
	if l := e.ArgE("label"); l != nil {
		labelSQL = g.sql(l) + ": "
	}
	return labelSQL + "LOOP " + g.sqlKey(e, "body") + "; END LOOP"
}

func trinoRepeatblockSQL(g *Generator, e *Expr) string {
	labelSQL := ""
	if l := e.ArgE("label"); l != nil {
		labelSQL = g.sql(l) + ": "
	}
	return labelSQL + "REPEAT " + g.sqlKey(e, "body") + "; UNTIL " + g.sqlKey(e, "until") + " END REPEAT"
}

func trinoLeaveSQL(g *Generator, e *Expr) string {
	return "LEAVE " + g.sqlKey(e, "this")
}

func trinoIterateSQL(g *Generator, e *Expr) string {
	return "ITERATE " + g.sqlKey(e, "this")
}

// trinoParseJSONQueryQuote mirrors TrinoParser._parse_json_query_quote.
func trinoParseJSONQueryQuote(p *Parser) *Expr {
	if !(p.matchTextSeq("KEEP", "QUOTES") || p.matchTextSeq("OMIT", "QUOTES")) {
		return nil
	}

	option := pyUpper(p.tokens[p.index-2].Text)
	return p.expression(New(
		KJSONExtractQuote,
		"option", option,
		"scalar", p.matchTextSeq("ON", "SCALAR", "STRING"),
	))
}

// trinoParseJSONQuery mirrors TrinoParser._parse_json_query.
func trinoParseJSONQuery(p *Parser) *Expr {
	this := p.parseBitwise()
	var expression any = false
	if p.match(TK_COMMA) {
		expression = p.parseBitwise()
	}
	option := p.parseVarFromOptions(p.s.JSON_QUERY_OPTIONS, false)
	quote := trinoParseJSONQueryQuote(p)
	onCondition := p.parseOnCondition()
	return p.expression(New(
		KJSONExtract,
		"this", this,
		"expression", expression,
		"option", option,
		"json_query", true,
		"quote", quote,
		"on_condition", onCondition,
	))
}

// trinoJSONExtractSQL mirrors TrinoGenerator.jsonextract_sql.
func trinoJSONExtractSQL(g *Generator, e *Expr) string {
	if !e.ArgB("json_query") {
		return prestoJSONExtractSQL(g, e)
	}

	jsonPath := g.sqlKey(e, "expression")
	if e.Expression().IsA(KJSONPath) {
		quote := g.d.S.QUOTE_START
		jsonPath = quote + "lax " + strings.TrimPrefix(jsonPath, quote)
	}
	option := g.sqlKey(e, "option")
	if option != "" {
		option = " " + option
	}

	quote := g.sqlKey(e, "quote")
	if quote != "" {
		quote = " " + quote
	}

	onCondition := g.sqlKey(e, "on_condition")
	if onCondition != "" {
		onCondition = " " + onCondition
	}

	return g.fn(
		"JSON_QUERY",
		e.Arg("this"),
		jsonPath+option+quote+onCondition,
	)
}
