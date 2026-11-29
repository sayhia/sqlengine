package sqlengine

// Port of sqlglot/dialects/sqlite.py, sqlglot/parsers/sqlite.py and sqlglot/generators/sqlite.py.
// Data-only class attributes live in the generated zz_*_settings.go files.

import (
	"math/big"
	"strings"
)

func init() { registerCustomizer("sqlite", customizeSQLite) }

var (
	sqliteNow              = New(KAtTimeZone, "this", New(KCurrentTimestamp), "zone", LiteralString("UTC"))
	sqliteDatetimeTypesAny = []any{DT_DATETIME, DT_TIMESTAMP, DT_TIMESTAMPNTZ, DT_TIMESTAMPTZ, DT_TIMESTAMPLTZ}
	sqliteDatePartFormats  = map[string]string{
		"YEAR":      "%Y",
		"MONTH":     "%m",
		"DAY":       "%d",
		"DOY":       "%j",
		"DAYOFYEAR": "%j",
		"QUARTER":   "%m",
	}
	sqliteConcatOperators = map[TokenType]func(*Parser, *Expr, *Expr) *Expr{
		TK_DPIPE:  sqliteBuildDpipe,
		TK_ARROW:  buildJSONExtract,
		TK_DARROW: buildJSONExtractScalar,
	}
)

func sqliteVersionLT(d *Dialect, major, minor int) bool {
	v := d.Version
	return v[0] < major || (v[0] == major && v[1] < minor)
}

func sqliteArithmeticTokens(P *ParserSettings) TokenSet {
	var toks []TokenType
	for tk := range P.BITWISE {
		if tk != TK_COLLATE {
			toks = append(toks, tk)
		}
	}
	for tk := range P.TERM {
		if tk != TK_COLLATE {
			toks = append(toks, tk)
		}
	}
	for tk := range P.FACTOR {
		if tk != TK_COLLATE {
			toks = append(toks, tk)
		}
	}
	return newTokenSet(toks...)
}

func customizeSQLite(d *Dialect) {
	// ---- SQLiteParser ----
	P := d.P
	arithTokens := sqliteArithmeticTokens(P)

	P.UNARY_PARSERS[TK_PLUS] = func(p *Parser) *Expr {
		return p.expression(New(KPos, "this", p.parseUnary()))
	}
	P.PRIMARY_PARSERS[TK_HEX_STRING] = sqliteParseHexString
	delete(P.COLUMN_OPERATORS, TK_ARROW)
	delete(P.COLUMN_OPERATORS, TK_DARROW)

	P.FUNCTIONS["DATE"] = sqliteBuildDate
	P.FUNCTIONS["DATETIME"] = func(args []*Expr, _ *Dialect) *Expr {
		return New(KAnonymous, "this", "DATETIME", "expressions", args)
	}
	P.FUNCTIONS["EDITDIST3"] = fromArgList(KLevenshtein)
	P.FUNCTIONS["JSON_EXTRACT"] = sqliteBuildJSONExtract
	P.FUNCTIONS["JSON_GROUP_ARRAY"] = fromArgList(KJSONArrayAgg)
	P.FUNCTIONS["JSON_GROUP_OBJECT"] = func(args []*Expr, _ *Dialect) *Expr {
		return New(KJSONObjectAgg, "expressions", args)
	}
	P.FUNCTIONS["LENGTH"] = func(args []*Expr, _ *Dialect) *Expr {
		return New(KLength, "this", seqGet(args, 0), "null_terminated", true)
	}
	P.FUNCTIONS["MAX"] = sqliteBuildMax
	P.FUNCTIONS["MIN"] = sqliteBuildMin
	P.FUNCTIONS["RANDOM"] = func(_ []*Expr, _ *Dialect) *Expr {
		return New(KRand, "lower", LiteralNumber("-9223372036854775807"), "upper", LiteralNumber("9223372036854775807"))
	}
	P.FUNCTIONS["ROUND"] = func(args []*Expr, _ *Dialect) *Expr {
		return New(KRound, "this", seqGet(args, 0), "decimals", seqGet(args, 1), "negative_decimals_are_zero", true)
	}
	P.FUNCTIONS["STRFTIME"] = sqliteBuildStrftime
	P.FUNCTIONS["SQLITE_VERSION"] = fromArgList(KCurrentVersion)
	P.FUNCTIONS["TIME"] = func(args []*Expr, _ *Dialect) *Expr {
		return New(KAnonymous, "this", "TIME", "expressions", args)
	}
	P.FUNCTIONS["UNICODE"] = func(args []*Expr, _ *Dialect) *Expr {
		return New(KUnicode, "this", seqGet(args, 0), "empty_is_null", true)
	}

	P.FUNCTION_PARSERS["GROUP_CONCAT"] = func(p *Parser) *Expr { return p.parseStringAgg() }
	P.FUNCTION_PARSERS["IF"] = sqliteParseIif
	P.FUNCTION_PARSERS["IIF"] = sqliteParseIif

	P.CONSTRAINT_PARSERS["NULL"] = func(p *Parser) *Expr {
		return p.expression(New(KNotNullColumnConstraint, "allow_null", true, "on_conflict", sqliteParseDdlOnConflict(p)))
	}

	// "USING" is `lambda self, **kwargs: ...` (accepts any kwargs).
	P.PROPERTY_PARSERS["USING"] = func(p *Parser, _ propKwargs) any {
		return anyExpr(sqliteParseModuleProperty(p))
	}
	P.PROPERTY_PARSERS["VIRTUAL"] = noKwargsE(func(p *Parser) *Expr {
		return p.expression(New(KVirtualProperty))
	})
	P.PROPERTY_PARSERS["WITHOUT"] = noKwargsE(sqliteParseWithoutRowid)

	P.STATEMENT_PARSERS[TK_ATTACH] = func(p *Parser) *Expr { return sqliteParseAttachDetach(p, true) }
	P.STATEMENT_PARSERS[TK_DETACH] = func(p *Parser) *Expr { return sqliteParseAttachDetach(p, false) }
	P.STATEMENT_PARSERS[TK_PRAGMA] = sqliteParsePragma

	// https://www.sqlite.org/lang_expr.html
	P.RANGE_PARSERS[TK_MATCH] = binaryRangeParser(KMatch, false)

	P.h.parseStatement = sqliteParseStatement
	P.h.parseBatchEnd = sqliteParseBatchEnd
	P.h.parseIs = sqliteParseIs
	P.h.parseIsRHS = sqliteParseIsRhs
	P.h.parseIf = sqliteParseIf
	P.h.parseStringAgg = sqliteParseStringAgg
	P.h.parseFactorOperand = func(p *Parser) *Expr { return sqliteParseFactorOperand(p, arithTokens) }
	P.h.parseLimit = sqliteParseLimit
	P.h.parseDdlOnConflict = sqliteParseDdlOnConflict
	P.h.parseGeneratedAsIdentity = sqliteParseGeneratedAsIdentity

	// ---- SQLiteGenerator ----
	G := d.G

	// AFTER_HAVING_MODIFIER_TRANSFORMS = generator.AFTER_HAVING_MODIFIER_TRANSFORMS (module level)
	for _, k := range []string{"cluster", "distribute", "sort"} {
		delete(G.AFTER_HAVING_MODIFIER_TRANSFORMS, k)
	}
	keys := make([]string, 0, len(G.AFTER_HAVING_MODIFIER_TRANSFORMS_KEYS))
	for _, k := range G.AFTER_HAVING_MODIFIER_TRANSFORMS_KEYS {
		if k != "cluster" && k != "distribute" && k != "sort" {
			keys = append(keys, k)
		}
	}
	G.AFTER_HAVING_MODIFIER_TRANSFORMS_KEYS = keys

	T := G.TRANSFORMS
	delete(T, KConcat)
	delete(T, KJSONExtractScalar)
	delete(T, KRand)

	T[KAnyValue] = anyValueToMaxSQL
	T[KChr] = renameFunc("CHAR")
	T[KCountIf] = countIfToSum
	T[KCreate] = transformPreprocess([]func(*Expr) *Expr{sqliteTransformCreate}, nil)
	T[KCurrentDate] = func(_ *Generator, _ *Expr) string { return "CURRENT_DATE" }
	T[KCurrentTime] = func(_ *Generator, _ *Expr) string { return "CURRENT_TIME" }
	T[KCurrentTimestamp] = func(_ *Generator, _ *Expr) string { return "CURRENT_TIMESTAMP" }
	T[KCurrentVersion] = func(_ *Generator, _ *Expr) string { return "SQLITE_VERSION()" }
	T[KColumnDef] = transformPreprocess([]func(*Expr) *Expr{sqliteGeneratedToAutoIncrement}, nil)
	T[KDateStrToDate] = func(g *Generator, e *Expr) string { return g.sqlKey(e, "this") }
	T[KIf] = renameFunc("IIF")
	T[KILike] = noIlikeSQL
	jsonGroupArray := renameFunc("JSON_GROUP_ARRAY")
	T[KJSONArrayAgg] = func(g *Generator, e *Expr) string {
		dhUnsupportedArgs(g, e, "order", "null_handling", "return_type", "strict")
		return jsonGroupArray(g, e)
	}
	T[KJSONObjectAgg] = func(g *Generator, e *Expr) string { return g.jsonobjectSQL(e, "JSON_GROUP_OBJECT") }
	editdist3 := renameFunc("EDITDIST3")
	T[KLevenshtein] = func(g *Generator, e *Expr) string {
		dhUnsupportedArgs(g, e, "ins_cost", "del_cost", "sub_cost", "max_dist")
		return editdist3(g, e)
	}
	T[KLogicalOr] = renameFunc("MAX")
	T[KLogicalAnd] = renameFunc("MIN")
	T[KPivot] = noPivotSQL
	T[KRegexpLike] = func(g *Generator, e *Expr) string { return g.binary(e, "REGEXP") }
	T[KSelect] = transformPreprocess([]func(*Expr) *Expr{
		transformEliminateDistinctOn,
		transformEliminateQualify,
		transformEliminateSemiAndAntiJoins,
	}, nil)
	T[KStrPosition] = func(g *Generator, e *Expr) string {
		return strpositionSQL(g, e, "INSTR", false, false, true)
	}
	T[KTableSample] = noTablesampleSQL
	T[KTimeStrToTime] = func(g *Generator, e *Expr) string { return g.sqlKey(e, "this") }
	T[KTimeToStr] = func(g *Generator, e *Expr) string {
		var fmtArg any
		if f := g.formatTime(e, nil, nil); f != "" {
			fmtArg = f
		}
		return g.fn("STRFTIME", fmtArg, e.Arg("this"))
	}
	T[KTryCast] = noTrycastSQL
	T[KTsOrDsToTimestamp] = func(g *Generator, e *Expr) string { return g.sqlKey(e, "this") }

	// <key>_sql method overrides of base methods
	G.methods[KNullSafeEQ] = func(g *Generator, e *Expr) string { return g.binary(e, "IS") }
	G.methods[KNullSafeNEQ] = func(g *Generator, e *Expr) string { return g.binary(e, "IS NOT") }
	G.methods[KInsert] = sqliteInsertSQL
	G.methods[KRand] = sqliteRandSQL
	G.methods[KDateAdd] = sqliteDateaddSQL
	G.methods[KAdd] = sqliteAddSQL
	G.methods[KSub] = sqliteSubSQL
	G.methods[KDateSub] = sqliteDatesubSQL
	G.methods[KWindowSpec] = sqliteWindowspecSQL

	// <key>_sql method overrides (hooks)
	G.h.rootProperties = sqliteRootProperties
	G.h.groupSQL = sqliteGroupSQL
	G.h.offsetLimitModifiers = sqliteOffsetLimitModifiers
	G.h.subquerySQL = sqliteSubquerySQL
	G.h.attimezoneSQL = sqliteAttimezoneSQL
	G.h.extractSQL = sqliteExtractSQL
	G.h.castSQL = sqliteCastSQL
	G.h.computedcolumnconstraintSQL = sqliteComputedcolumnconstraintSQL
	G.h.transactionSQL = sqliteTransactionSQL
	G.h.ignorenullsSQL = sqliteIgnorenullsSQL
	G.h.respectnullsSQL = sqliteRespectnullsSQL

	// dialect-only <key>_sql methods
	G.methods[KBitwiseAndAgg] = sqliteBitwiseandaggSQL
	G.methods[KBitwiseOrAgg] = sqliteBitwiseoraggSQL
	G.methods[KBitwiseXorAgg] = sqliteBitwisexoraggSQL
	G.methods[KJSONExtract] = sqliteJsonextractSQL
	G.methods[KJSONExtractScalar] = sqliteJsonextractscalarSQL
	G.methods[KTrunc] = sqliteTruncSQL
	G.methods[KGenerateSeries] = sqliteGenerateseriesSQL
	G.methods[KDateDiff] = sqliteDatediffSQL
	G.methods[KGroupConcat] = sqliteGroupconcatSQL
	G.methods[KLeast] = sqliteLeastSQL
	G.methods[KGreatest] = sqliteGreatestSQL
	G.methods[KIsAscii] = sqliteIsasciiSQL
	G.methods[KCurrentSchema] = sqliteCurrentschemaSQL
}

// ---------------------------------------------------------------------------------------------
// Parser

func sqliteBuildTimeValue(value *Expr, asTimestamp bool) *Expr {
	if value == nil || (value.IsString() && pyLower(value.Name()) == "now") {
		return sqliteNow.Copy()
	}
	if asTimestamp {
		return New(KTsOrDsToTimestamp, "this", value)
	}
	return value
}

func sqliteBuildDate(args []*Expr, _ *Dialect) *Expr {
	if len(args) <= 1 {
		var this *Expr
		if len(args) > 0 {
			this = sqliteBuildTimeValue(args[0], false)
		}
		return New(KDate, "this", this)
	}
	return New(KAnonymous, "this", "DATE", "expressions", args)
}

func sqliteBuildStrftime(args []*Expr, d *Dialect) *Expr {
	if len(args) >= 1 && len(args) <= 2 {
		return New(
			KTimeToStr,
			"this", sqliteBuildTimeValue(seqGet(args, 1), true),
			"format", d.formatTimeExpr(args[0]),
		)
	}
	return New(KAnonymous, "this", "STRFTIME", "expressions", args)
}

func sqliteBuildMax(args []*Expr, _ *Dialect) *Expr {
	if len(args) > 1 {
		return New(KGreatest, "this", args[0], "expressions", args[1:], "ignore_nulls", false)
	}
	return FromArgList(KMax, args)
}

func sqliteBuildMin(args []*Expr, _ *Dialect) *Expr {
	if len(args) > 1 {
		return New(KLeast, "this", args[0], "expressions", args[1:], "ignore_nulls", false)
	}
	return FromArgList(KMin, args)
}

func sqliteBuildDpipe(p *Parser, this, expression *Expr) *Expr {
	return p.expression(New(KDPipe, "this", this, "expression", expression, "safe", !p.d.S.STRICT_STRING_CONCAT))
}

func sqliteBuildJSONExtract(args []*Expr, d *Dialect) *Expr {
	if len(args) == 2 {
		extract := buildExtractJSONWithPath(KJSONExtractScalar)(args, d)
		extract.Set("json_subtype", true)
		return extract
	}
	return buildExtractJSONWithPath(KJSONExtract)(args, d)
}

func sqliteParseStatement(p *Parser) *Expr {
	if (!p.next.ok() && p.match(TK_END)) || (p.tokensSize-p.index == 2 && p.matchTextSeq("END", "TRANSACTION")) {
		return p.expression(New(KCommit))
	}
	return p.baseParseStatement()
}

func sqliteParseBatchEnd(p *Parser) *Expr {
	// A trigger body can span several semicolon-delimited statements before its END.
	for i := p.chunkIndex - 2; i >= 0; i-- {
		chunk := p.chunks[i]
		if len(chunk) == 0 {
			continue
		}
		if chunk[0].Type == TK_END {
			break
		}

		if len(chunk) > 1 && chunk[0].Type == TK_COMMAND && pyUpper(chunk[0].Text) == "EXPLAIN" {
			// The tokenizer keeps the rest of an EXPLAIN command in a single string.
			if toks, err := p.d.Tokenize(chunk[1].Text); err == nil {
				chunk = toks
				if len(chunk) > 0 && pyUpper(chunk[0].Text) == "QUERY" {
					chunk = chunk[2:]
				}
			}
		}

		if len(chunk) >= 2 && chunk[0].Type == TK_CREATE {
			var kind *Token
			if len(chunk) > 2 && chunk[1].Type == TK_TEMPORARY {
				kind = chunk[2]
			} else if chunk[1].Type != TK_TEMPORARY {
				kind = chunk[1]
			}
			if kind != nil && kind.Type == TK_TRIGGER {
				return p.baseParseBatchEnd()
			}
		}
	}

	return p.expression(New(KCommit))
}

func sqliteParseIs(p *Parser, this *Expr) *Expr {
	this = p.baseParseIs(this)

	isNode := this
	wrappedInNot := false
	if this != nil && this.IsA(KNot) && this.This().IsA(KIs) {
		isNode = this.This()
		wrappedInNot = true
	}

	if isNode != nil && isNode.IsA(KIs) {
		rhs := isNode.Expression().Unnest()
		if rhs.IsA(KNull, KBoolean) {
			isNode.Set("expression", rhs)
		} else {
			kind := KNullSafeEQ
			if wrappedInNot {
				kind = KNullSafeNEQ
			}
			this = New(kind, "this", isNode.This(), "expression", isNode.Expression())
		}
	}

	return this
}

func sqliteParseIf(p *Parser) *Expr {
	if !p.match(TK_L_PAREN) {
		return p.baseParseIf()
	}

	expression := sqliteParseIif(p)

	var commentTarget *Expr
	if expression.IsA(KAnonymous) {
		commentTarget = expression
	}
	p.matchExpr(TK_R_PAREN, commentTarget)
	return expression
}

func sqliteParseIif(p *Parser) *Expr {
	var token *Token
	if p.index >= 2 {
		token = p.tokens[p.index-2]
	} else {
		token = sentinelNone
	}
	args := p.parseFunctionArgs(false)

	if p.curr.Type != TK_R_PAREN {
		p.raiseError("Expecting )", nil)
	}

	for _, c := range p.curr.Comments {
		if strings.HasPrefix(strings.TrimLeft(c, " \t\r\n"), chunkDSQLGlotAnonymous) {
			var name any = token.Text
			if token.Type == TK_IDENTIFIER {
				id := New(KIdentifier, "this", token.Text, "quoted", true)
				id.updatePositionsTok(token)
				name = id
			}
			return p.expressionTok(New(KAnonymous, "this", name, "expressions", args), token)
		}
	}

	if len(args) <= 3 {
		res := p.validateExpression(FromArgList(KIf, args), args)
		res.updatePositionsTok(token)
		return res
	}

	var ifs []*Expr
	for i := 0; i+1 < len(args); i += 2 {
		ifs = append(ifs, New(KIf, "this", args[i], "true", args[i+1]))
	}
	var def *Expr
	if len(args)%2 == 1 {
		def = args[len(args)-1]
	}
	return p.expressionTok(New(KCase, "ifs", ifs, "default", def), token)
}

func sqliteParseStringAgg(p *Parser) *Expr {
	expression := p.baseParseStringAgg()
	expression.Set("null_separator_is_empty", true)
	return expression
}

func sqliteParseIsRhs(p *Parser, _ bool) *Expr {
	this := p.parseBitwise()
	for chunkDMatchKey(p, p.s.COMPARISON) {
		klass := p.s.COMPARISON[p.prev.Type]
		comments := p.prevComments
		this = p.expressionC(New(klass, "this", this, "expression", p.parseBitwise()), comments)
	}
	return this
}

func sqliteParseHexString(p *Parser, tok *Token) *Expr {
	if int(tok.Start) >= 0 && int(tok.Start) <= len(p.sql) {
		rest := p.sql[tok.Start:]
		if strings.HasPrefix(rest, "0x") || strings.HasPrefix(rest, "0X") {
			val := new(big.Int)
			if _, ok := val.SetString(tok.Text, 16); ok {
				if val.BitLen() >= 64 {
					pow64 := new(big.Int).Lsh(big.NewInt(1), 64)
					val.Sub(val, pow64)
				}
				return p.expressionTok(LiteralNumber(val.String()), tok)
			}
		}
	}

	return p.expressionTok(New(KHexString, "this", tok.Text), tok)
}

func sqliteParseFactorOperand(p *Parser, arithTokens TokenSet) *Expr {
	inArithmeticOperand := arithTokens.Has(p.prev.Type)
	this := sqliteParseConcatOperand(p)
	parsedOp := false

	for p.curr.ok() {
		build, ok := sqliteConcatOperators[p.curr.Type]
		if !ok {
			break
		}
		if p.curr.Type != TK_DPIPE && this.IsA(KDPipe) {
			this = p.expression(New(KParen, "this", this))
		}
		p.advance(1)
		this = build(p, this, sqliteParseConcatOperand(p))
		parsedOp = true
	}

	if parsedOp && (inArithmeticOperand || (p.curr.ok() && arithTokens.Has(p.curr.Type))) {
		this = p.expression(New(KParen, "this", this))
	}

	return this
}

func sqliteParseConcatOperand(p *Parser) *Expr {
	this := p.parseUnary()

	// COLLATE binds tighter than any binary operator, including this tier
	for p.match(TK_COLLATE) {
		collate := p.expression(New(KCollate, "this", this, "expression", p.parseUnary()))
		p.normalizeCollate(collate)
		this = collate
	}

	return this
}

func sqliteParseDdlOnConflict(p *Parser) *Expr {
	if !p.matchTextSeq("ON", "CONFLICT") {
		return nil
	}
	if !p.matchTextSet(p.s.CONFLICT_ALGORITHMS) {
		p.raiseError("Expected a conflict resolution action", nil)
		return nil
	}
	return p.expression(New(KOnConflict, "action", VarExpr(pyUpper(p.prev.Text))))
}

func sqliteParseLimit(p *Parser, this *Expr, top bool, skipLimitToken bool) *Expr {
	limit := p.baseParseLimit(this, top, skipLimitToken)
	if limit.IsA(KLimit) {
		expression := limit.ArgE("expression")
		if expression != nil && expression.IsInt() {
			if n := chunkDToPyNumber(expression); n.i != nil && n.i.Sign() < 0 {
				limit.Set("expression", VarExpr("ALL"))
			}
		}
	}
	return limit
}

func sqliteParseWithoutRowid(p *Parser) *Expr {
	index := p.index
	if p.matchTextSeq("ROWID") {
		return p.expression(New(KWithoutRowidProperty))
	}
	p.retreat(index)
	return nil
}

// sqliteParseModuleProperty mirrors SQLiteParser._parse_module_property.
func sqliteParseModuleProperty(p *Parser) *Expr {
	name := p.parseIdVar(true, nil)
	var expressions any
	if p.matchNoAdvance(TK_L_PAREN) {
		expressions = p.parseWrappedCSV(func() *Expr { return p.parseIdVar(true, nil) }, TK_COMMA, false)
	}
	return p.expression(New(KModuleProperty, "this", name, "expressions", expressions))
}

// sqliteParsePragma mirrors SQLiteParser._parse_pragma.
func sqliteParsePragma(p *Parser) *Expr {
	name := p.parseIdVar(true, nil)

	if p.match(TK_DOT) {
		name = New(KDot, "this", name, "expression", p.parseIdVar(true, nil))
	}

	p.match(TK_EQ)

	value := p.parseWrapped(func() *Expr {
		if v := p.parseUnary(); v != nil {
			return v
		}
		return p.parseVar(true, nil, false)
	}, true)

	if value != nil {
		return p.expression(New(KPragma, "this", New(KEQ, "this", name, "expression", value)))
	}

	return p.expression(New(KPragma, "this", name))
}

// sqliteParseAttachDetach mirrors SQLiteParser._parse_attach_detach.
func sqliteParseAttachDetach(p *Parser, isAttach bool /*=True*/) *Expr {
	p.match(TK_DATABASE)
	this := p.parseExpression()

	if isAttach {
		return p.expression(New(KAttach, "this", this))
	}
	return p.expression(New(KDetach, "this", this))
}

func sqliteParseGeneratedAsIdentity(p *Parser) *Expr {
	this := p.baseParseGeneratedAsIdentity()
	if this.IsA(KGeneratedAsIdentityColumnConstraint) && this.Expression() != nil {
		persisted := p.matchTexts("STORED", "VIRTUAL") && pyUpper(p.prev.Text) == "STORED"
		return p.expression(New(KComputedColumnConstraint, "this", this.Expression(), "persisted", persisted))
	}
	return this
}

// ---------------------------------------------------------------------------------------------
// Generator: module-level transforms & helpers

// sqliteListRemove mirrors Python list.remove(x) (first structurally equal element) on a copy.
func sqliteListRemove(list []*Expr, x *Expr) []*Expr {
	for i, y := range list {
		if y.Equal(x) {
			out := make([]*Expr, 0, len(list)-1)
			out = append(out, list[:i]...)
			return append(out, list[i+1:]...)
		}
	}
	panic(&ValueError{Msg: "list.remove(x): x not in list"})
}

// sqliteTransformCreate mirrors generators/sqlite.py:_transform_create.
// Move primary key to a column and place auto_increment after it.
func sqliteTransformCreate(expression *Expr) *Expr {
	schema := expression.This()

	if expression.IsA(KCreate) && schema.IsA(KSchema) {
		defs := map[string]*Expr{}
		var defsOrder []string
		var primaryKey *Expr

		for _, e := range schema.Expressions() {
			if e.IsA(KColumnDef) {
				name := e.Name()
				if _, ok := defs[name]; !ok {
					defsOrder = append(defsOrder, name)
				}
				defs[name] = e
			} else if e.IsA(KPrimaryKey) {
				primaryKey = e
			}
		}

		if primaryKey != nil && len(primaryKey.Expressions()) == 1 {
			key := primaryKey.Expressions()[0].Name()
			column, ok := defs[key]
			if !ok {
				panic(&ValueError{Msg: "'" + key + "'"})
			}
			column.Append("constraints", New(KColumnConstraint, "kind", New(KPrimaryKeyColumnConstraint)))
			schema.SetArgRaw("expressions", sqliteListRemove(schema.Expressions(), primaryKey))
		}

		for _, name := range defsOrder {
			column := defs[name]
			primaryKeyIndex := -1
			var autoIncrement *Expr
			autoIncrementIndex := -1

			constraints := column.ArgL("constraints")
			for i, constraint := range constraints {
				kind := constraint.ArgE("kind")
				if kind.IsA(KPrimaryKeyColumnConstraint) {
					primaryKeyIndex = i
				} else if kind.IsA(KAutoIncrementColumnConstraint) {
					autoIncrement = constraint
					autoIncrementIndex = i
				}
			}

			if autoIncrement != nil && autoIncrementIndex >= 0 && autoIncrementIndex < primaryKeyIndex {
				constraints = sqliteListRemove(constraints, autoIncrement)
				idx := min(primaryKeyIndex, len(constraints))
				out := make([]*Expr, 0, len(constraints)+1)
				out = append(out, constraints[:idx]...)
				out = append(out, autoIncrement)
				constraints = append(out, constraints[idx:]...)
				column.SetArgRaw("constraints", constraints)
			}
		}
	}

	return expression
}

// sqliteGeneratedToAutoIncrement mirrors generators/sqlite.py:_generated_to_auto_increment.
func sqliteGeneratedToAutoIncrement(expression *Expr) *Expr {
	if !expression.IsA(KColumnDef) {
		return expression
	}

	generated := expression.Find(KGeneratedAsIdentityColumnConstraint)

	// Only rewrite true identity columns. Expression-bearing forms are computed
	// columns (GENERATED ALWAYS AS (expr)) and must keep their expression.
	if generated != nil && generated.Expression() == nil {
		generated.Parent().Pop()

		notNull := expression.Find(KNotNullColumnConstraint)
		if notNull != nil {
			notNull.Parent().Pop()
		}

		expression.Append("constraints", New(KColumnConstraint, "kind", New(KAutoIncrementColumnConstraint)))
	}

	return expression
}

func sqliteIsSqliteAggregate(fn *Expr) bool {
	if !fn.IsA(KMin, KMax) {
		return true
	}
	return len(fn.Expressions()) == 0 && fn.Arg("count") == nil
}

func sqliteProjectionHasAggregate(projection *Expr, windows []*Expr) bool {
	windowedAggs := map[*Expr]bool{}
	remainingWindows := map[string]*Expr{}
	for _, w := range windows {
		remainingWindows[w.Name()] = w
	}

	for node := range WalkInScopeOpts(projection, nil, false) {
		if node.IsA(KWindow) {
			target := node.This()
			for target != nil && !target.IsA(KFunc) {
				target = target.This()
			}
			if target.IsA(KAggFunc) {
				windowedAggs[target] = true
			}
			name := node.Alias()
			for name != "" {
				w, ok := remainingWindows[name]
				if !ok {
					break
				}
				delete(remainingWindows, name)
				hasAgg := false
				for agg := range FindAllInScope(w, KAggFunc) {
					if sqliteIsSqliteAggregate(agg) {
						hasAgg = true
						break
					}
				}
				if hasAgg {
					return true
				}
				name = w.Alias()
			}
		} else if node.IsA(KAggFunc) && !windowedAggs[node] && sqliteIsSqliteAggregate(node) {
			return true
		}
	}
	return false
}

func sqliteHasAggregateProjection(selectExpr *Expr) bool {
	if selectExpr.ArgB("having") {
		for _, proj := range selectExpr.Selects() {
			for node := range proj.Walk(false, func(n *Expr) bool { return n.IsA(KQuery, KWindow) }) {
				if node.IsA(KAggFunc) && sqliteIsSqliteAggregate(node) {
					return true
				}
			}
		}
		return false
	}

	windows := selectExpr.ArgL("windows")
	for _, p := range selectExpr.Selects() {
		if sqliteProjectionHasAggregate(p, windows) {
			return true
		}
	}
	return false
}

// ---------------------------------------------------------------------------------------------
// Generator: methods

func sqliteRootProperties(g *Generator, properties *Expr) string {
	return g.expressions(properties, exprsOpts{noIndent: true, sep: strp2(", ")})
}

func sqliteGroupSQL(g *Generator, e *Expr) string {
	hasEmptyTuple := false
	for _, expr := range e.Expressions() {
		if expr.IsA(KTuple) && len(expr.Expressions()) == 0 {
			hasEmptyTuple = true
			break
		}
	}
	if hasEmptyTuple {
		sel := e.Parent()
		if len(e.Expressions()) == 1 &&
			!e.ArgB("grouping_sets") && !e.ArgB("cube") && !e.ArgB("rollup") && !e.ArgB("totals") &&
			sel.IsA(KSelect) && sqliteHasAggregateProjection(sel) {
			return ""
		}
		g.unsupported("SQLite does not support GROUP BY ()")
	}
	return g.baseGroupSQL(e)
}

func sqliteOffsetLimitModifiers(g *Generator, e *Expr, fetch bool, limit *Expr) []string {
	if e.ArgB("offset") && (limit == nil || (limit.IsA(KLimit) && exprIsLimitAll(limit))) {
		limit = New(KLimit, "expression", LiteralInt(-1))
	}
	return g.baseOffsetLimitModifiers(e, fetch, limit)
}

func sqliteSubquerySQL(g *Generator, e *Expr, sep string) string {
	if e.ArgB("order") || e.ArgB("limit") || e.ArgB("offset") {
		query := e.This()
		keys := []string{"order", "limit", "offset", "with_"}
		conflict := false
		for _, k := range keys {
			if e.ArgB(k) && query.ArgB(k) {
				conflict = true
				break
			}
		}
		if conflict {
			query = SelectExpr(Star()).SelectFrom(query.QuerySubquery(nil, false), false)
		}
		for _, k := range keys {
			if v := e.ArgE(k); v != nil {
				query.Set(k, v.Pop())
			}
		}
		return g.sql(query)
	}
	return g.baseSubquerySQL(e, sep)
}

// sqliteInsertSQL mirrors SQLiteGenerator.insert_sql.
func sqliteInsertSQL(g *Generator, expression *Expr) string {
	if expression.ArgB("ignore") {
		expression.Set("ignore", false)
		expression.Set("alternative", "IGNORE")
	}

	return g.insertSQL(expression)
}

func sqliteRandSQL(g *Generator, e *Expr) string {
	random := g.fn("RANDOM", e.This())
	for _, k := range e.ArgKeys() {
		if truthy(e.Arg(k)) {
			return random
		}
	}
	return "(CAST(" + random + " & 9007199254740991 AS REAL) / 9007199254740992)"
}

// sqliteBitwiseandaggSQL mirrors SQLiteGenerator.bitwiseandagg_sql.
func sqliteBitwiseandaggSQL(g *Generator, expression *Expr) string {
	g.unsupported("BITWISE_AND aggregation is not supported in SQLite")
	return g.functionFallbackSQL(expression)
}

// sqliteBitwiseoraggSQL mirrors SQLiteGenerator.bitwiseoragg_sql.
func sqliteBitwiseoraggSQL(g *Generator, expression *Expr) string {
	g.unsupported("BITWISE_OR aggregation is not supported in SQLite")
	return g.functionFallbackSQL(expression)
}

// sqliteBitwisexoraggSQL mirrors SQLiteGenerator.bitwisexoragg_sql.
func sqliteBitwisexoraggSQL(g *Generator, expression *Expr) string {
	g.unsupported("BITWISE_XOR aggregation is not supported in SQLite")
	return g.functionFallbackSQL(expression)
}

// sqliteJsonextractSQL mirrors SQLiteGenerator.jsonextract_sql.
func sqliteJsonextractSQL(g *Generator, expression *Expr) string {
	if len(expression.Expressions()) > 0 {
		return g.functionFallbackSQL(expression)
	}
	return arrowJSONExtractSQL(g, expression)
}

func sqliteJsonextractscalarSQL(g *Generator, e *Expr) string {
	if e.ArgB("json_subtype") {
		return g.fn("JSON_EXTRACT", e.This(), e.Expression())
	}
	return arrowJSONExtractSQL(g, e)
}

func sqliteAttimezoneSQL(g *Generator, e *Expr) string {
	if e.Equal(sqliteNow) {
		if e.ArgKey() == "this" && e.Parent().IsA(KDate, KTimeToStr) {
			return "'now'"
		}
		return g.fn("STRFTIME", "'%Y-%m-%d %H:%M:%f'", "'now'")
	}
	return g.baseAttimezoneSQL(e)
}

func sqliteExtractSQL(g *Generator, e *Expr) string {
	part := pyUpper(e.Name())
	fmtStr, hasFmt := sqliteDatePartFormats[part]
	value := e.Expression()
	if hasFmt && value != nil && value.Unnest().IsTypeOf(DT_DATE) && !e.ArgB("date_part") {
		field := New(KTimeToStr, "this", value.Copy(), "format", LiteralString(fmtStr))
		if part == "QUARTER" {
			quarter := New(KDiv, "this", New(KAdd, "this", field, "expression", LiteralInt(2)), "expression", LiteralInt(3))
			quarter.Set("typed", true)
			field = quarter
		}
		dtype := DT_DOUBLE
		intAny := make([]any, 0, len(DataType_INTEGER_TYPES.Items()))
		for _, dt := range DataType_INTEGER_TYPES.Items() {
			intAny = append(intAny, dt)
		}
		if e.IsTypeOf(intAny...) {
			dtype = DT_INT
		}
		return g.sql(CastExpr(field, dtype, false, nil))
	}
	return g.baseExtractSQL(e)
}

// sqliteDateaddSQL mirrors SQLiteGenerator.dateadd_sql.
func sqliteDateaddSQL(g *Generator, expression *Expr) string {
	return sqliteDateDeltaSQL(g, expression, expression.This(), expression.Expression())
}

func sqliteDateDeltaSQL(g *Generator, expression, base, modifier *Expr) string {
	unit := expression.ArgE("unit")
	if modifier.IsA(KInterval) {
		if unit == nil {
			unit = modifier.ArgE("unit")
		}
		modifier = modifier.This()
	}

	if expression.IsA(KSub, KDateSub) {
		modifier = sqliteNegateDateModifier(modifier)
	}

	unitName := ""
	if unit != nil {
		unitName = strings.TrimSuffix(pyUpper(unit.Name()), "S")
	}
	if unitName == "WEEK" {
		modifier = New(KMul, "this", modifier, "expression", LiteralInt(7))
		unit = VarExpr("DAY")
	} else if unitName == "QUARTER" {
		modifier = New(KMul, "this", modifier, "expression", LiteralInt(3))
		unit = VarExpr("MONTH")
	}

	var floor any
	if unitName == "MONTH" || unitName == "QUARTER" || unitName == "YEAR" {
		if !sqliteVersionLT(g.d, 3, 46) {
			floor = "'floor'"
		} else {
			g.unsupported("Clamping month-end interval arithmetic requires SQLite 3.46+")
		}
	}

	temporalAny := make([]any, 0, len(DataType_TEMPORAL_TYPES.Items()))
	for _, dt := range DataType_TEMPORAL_TYPES.Items() {
		temporalAny = append(temporalAny, dt)
	}
	textUnknownAny := make([]any, 0, 1+len(DataType_TEXT_TYPES.Items()))
	textUnknownAny = append(textUnknownAny, DT_UNKNOWN)
	for _, dt := range DataType_TEXT_TYPES.Items() {
		textUnknownAny = append(textUnknownAny, dt)
	}

	var fnName string
	if expression.IsTypeOf(DT_DATE, DT_DATE32) {
		fnName = "DATE"
	} else if expression.IsTypeOf(DT_TIME, DT_TIMETZ) {
		fnName = "TIME"
	} else if expression.IsTypeOf(temporalAny...) ||
		unitName == "HOUR" || unitName == "MINUTE" || unitName == "SECOND" ||
		base.IsA(KCurrentTimestamp) ||
		base.IsTypeOf(sqliteDatetimeTypesAny...) {
		fnName = "DATETIME"
	} else {
		if (unitName == "DAY" || unitName == "WEEK" || unitName == "MONTH" || unitName == "QUARTER" || unitName == "YEAR") &&
			(base.Type() == nil || base.IsTypeOf(textUnknownAny...)) {
			g.unsupported("SQLite DATE() may discard the time in interval arithmetic. Cast text operands to a temporal type, or qualify untyped columns and use annotate_types with the source schema.")
		}
		fnName = "DATE"
	}

	modifier = modifier.Unnest()
	if unit != nil && !modifier.IsA(KLiteral) && !(modifier.IsA(KNeg) && modifier.This().IsNumber()) {
		modifier = New(KDPipe, "this", ParenExpr(modifier, true), "expression", LiteralString(" "+unit.Name()))
	} else {
		var value string
		if modifier.IsString() {
			value = modifier.Name()
		} else {
			value = g.sql(modifier)
		}
		if unit != nil {
			modifier = LiteralString(value + " " + unit.Name())
		} else {
			modifier = LiteralString(value)
		}
	}
	return g.fn(fnName, base, modifier, floor)
}

func sqliteAddSQL(g *Generator, e *Expr) string {
	this, other := e.This(), e.Expression()
	if this.IsA(KInterval) && !other.IsA(KInterval) {
		this, other = other, this
	}
	if other.IsA(KInterval) && other.Arg("unit") != nil {
		return sqliteDateDeltaSQL(g, e, this, other)
	}
	return g.addSQL(e)
}

func sqliteSubSQL(g *Generator, e *Expr) string {
	interval := e.Expression()
	if interval.IsA(KInterval) && interval.Arg("unit") != nil {
		return sqliteDateDeltaSQL(g, e, e.This(), interval)
	}
	return g.subSQL(e)
}

func sqliteDatesubSQL(g *Generator, e *Expr) string {
	return sqliteDateDeltaSQL(g, e, e.This(), e.Expression())
}

func sqliteNegateDateModifier(amount *Expr) *Expr {
	amount = amount.Unnest()
	if amount.IsA(KNeg) {
		return amount.This()
	}
	if amount.IsA(KLiteral) {
		text := strings.TrimPrefix(amount.Name(), "+")
		if strings.HasPrefix(text, "-") {
			return LiteralString(text[1:])
		}
		return LiteralString("-" + text)
	}
	this := amount
	if !amount.IsA(KColumn, KFunc) {
		this = ParenExpr(amount, false)
	}
	return New(KNeg, "this", this)
}

// sqliteCastSQL mirrors SQLiteGenerator.cast_sql.
func sqliteCastSQL(g *Generator, expression *Expr, safePrefix string) string {
	if expression.IsTypeOf(DT_DATE) {
		return g.fn("DATE", expression.Arg("this"))
	}
	if expression.IsTypeOf(sqliteDatetimeTypesAny...) {
		return g.fn("DATETIME", expression.Arg("this"))
	}
	if expression.IsTypeOf(DT_TIME) {
		return g.fn("TIME", expression.Arg("this"))
	}
	if expression.IsTypeOf(DT_JSON, DT_JSONB) {
		return g.fn("JSON", expression.Arg("this"))
	}

	return g.baseCastSQL(expression, "")
}

func sqliteComputedcolumnconstraintSQL(g *Generator, e *Expr) string {
	if e.Arg("data_type") != nil {
		g.unsupported("SQLite generated columns do not support a data type")
	}

	this := e.This()
	thisSQL := g.sql(this)
	if !this.IsA(KParen) {
		thisSQL = "(" + thisSQL + ")"
	}
	storage := ""
	if e.ArgB("persisted") {
		storage = " STORED"
	}
	notNull := ""
	if e.ArgB("not_null") {
		notNull = " NOT NULL"
	}
	return "AS " + thisSQL + storage + notNull
}

// sqliteTruncSQL mirrors SQLiteGenerator.trunc_sql.
func sqliteTruncSQL(g *Generator, expression *Expr) string {
	dhUnsupportedArgs(g, expression, "decimals")
	return g.fn("TRUNC", expression.Arg("this"))
}

// sqliteGenerateseriesSQL mirrors SQLiteGenerator.generateseries_sql.
func sqliteGenerateseriesSQL(g *Generator, expression *Expr) string {
	parent := expression.Parent()
	var alias *Expr
	if parent != nil {
		alias, _ = parent.Arg("alias").(*Expr)
	}

	var sql string
	if alias.IsA(KTableAlias) && len(alias.ArgL("columns")) > 0 {
		columnAlias := alias.ArgL("columns")[0]
		alias.Set("columns", nil)
		value := AliasExpr(MaybeParse("value", KNone, "", nil), columnAlias, nil, true)
		sql = g.sql(SelectExpr(value).SelectFrom(expression, true).QuerySubquery(nil, true))
	} else {
		sql = generateSeriesSQL("GENERATE_SERIES", "")(g, expression)
	}

	return sql
}

// sqliteDatediffSQL mirrors SQLiteGenerator.datediff_sql.
func sqliteDatediffSQL(g *Generator, expression *Expr) string {
	unitE := expression.ArgE("unit")
	unit := "DAY"
	if unitE != nil {
		unit = pyUpper(unitE.Name())
	}

	var modifier *Expr
	if unit == "DAY" && expression.ArgB("date_part_boundary") {
		modifier = LiteralString("start of day")
	}
	end := g.fn("JULIANDAY", expression.This(), modifier)
	start := g.fn("JULIANDAY", expression.Expression(), modifier)
	sql := "(" + end + " - " + start + ")"

	switch unit {
	case "MONTH":
		sql = sql + " / 30.0"
	case "YEAR":
		sql = sql + " / 365.0"
	case "HOUR":
		sql = sql + " * 24.0"
	case "MINUTE":
		sql = sql + " * 1440.0"
	case "SECOND":
		sql = sql + " * 86400.0"
	case "MILLISECOND":
		sql = sql + " * 86400000.0"
	case "MICROSECOND":
		sql = sql + " * 86400000000.0"
	case "NANOSECOND":
		sql = sql + " * 86400000000000.0"
	default:
		if unit != "DAY" {
			g.unsupported("DATEDIFF unsupported for '" + unit + "'.")
		}
	}

	return "CAST(" + sql + " AS INTEGER)"
}

// sqliteGroupconcatSQL mirrors SQLiteGenerator.groupconcat_sql.
func sqliteGroupconcatSQL(g *Generator, expression *Expr) string {
	node := expression
	if expression.Parent().IsA(KFilter) {
		node = expression.Parent()
	}
	window := node.Parent()

	if expression.This().IsA(KOrder) && window.IsA(KWindow) && window.This() == node {
		g.unsupported("SQLite GROUP_CONCAT window functions do not support argument ORDER BY")
		expression.Set("this", expression.This().This())
	}

	this := expression.This()
	if this.IsA(KOrder) {
		this = this.This()
	}
	if this.IsA(KDistinct) {
		sep := expression.ArgE("separator")
		if sep != nil && sep.Equal(LiteralString(",")) {
			// DISTINCT aggregates accept one argument; SQLite already defaults to a comma separator.
			expression.Set("separator", nil)
		}
	}

	return groupconcatSQL(g, expression, "GROUP_CONCAT", "", false, false)
}

func sqliteGreatestLeastSQL(g *Generator, expression *Expr, name string) string {
	if len(expression.Expressions()) == 0 {
		return g.sqlKey(expression, "this")
	}
	if !expression.ArgB("ignore_nulls") {
		return renameFunc(name)(g, expression)
	}
	args := append([]*Expr{expression.This()}, expression.Expressions()...)
	coalesces := make([]any, 0, len(args))
	for i := range args {
		rotated := make([]*Expr, 0, len(args))
		rotated = append(rotated, args[i:]...)
		rotated = append(rotated, args[:i]...)
		coalesces = append(coalesces, New(KCoalesce, "this", rotated[0], "expressions", rotated[1:]))
	}
	return g.fn(name, coalesces...)
}

// sqliteLeastSQL mirrors SQLiteGenerator.least_sql.
func sqliteLeastSQL(g *Generator, expression *Expr) string {
	return sqliteGreatestLeastSQL(g, expression, "MIN")
}

// sqliteGreatestSQL mirrors SQLiteGenerator.greatest_sql.
func sqliteGreatestSQL(g *Generator, expression *Expr) string {
	return sqliteGreatestLeastSQL(g, expression, "MAX")
}

// sqliteTransactionSQL mirrors SQLiteGenerator.transaction_sql.
func sqliteTransactionSQL(g *Generator, expression *Expr) string {
	this := ""
	if v := expression.Arg("this"); truthy(v) {
		this = " " + gchunkCPyStr(v)
	}
	return "BEGIN" + this + " TRANSACTION"
}

// sqliteIsasciiSQL mirrors SQLiteGenerator.isascii_sql.
func sqliteIsasciiSQL(g *Generator, expression *Expr) string {
	return "(NOT " + g.sql(expression.Arg("this")) + " GLOB CAST(x'2a5b5e012d7f5d2a' AS TEXT))"
}

// sqliteCurrentschemaSQL mirrors SQLiteGenerator.currentschema_sql.
func sqliteCurrentschemaSQL(g *Generator, expression *Expr) string {
	dhUnsupportedArgs(g, expression, "this")
	return "'main'"
}

// sqliteIgnorenullsSQL mirrors SQLiteGenerator.ignorenulls_sql.
func sqliteIgnorenullsSQL(g *Generator, expression *Expr) string {
	g.unsupported("SQLite does not support IGNORE NULLS.")
	return g.sql(expression.Arg("this"))
}

// sqliteRespectnullsSQL mirrors SQLiteGenerator.respectnulls_sql.
func sqliteRespectnullsSQL(g *Generator, expression *Expr) string {
	return g.sql(expression.Arg("this"))
}

// sqliteWindowspecSQL mirrors SQLiteGenerator.windowspec_sql.
func sqliteWindowspecSQL(g *Generator, expression *Expr) string {
	if pyUpper(expression.Text("kind")) == "RANGE" && pyUpper(expression.Text("start")) == "CURRENT ROW" && expression.Arg("end") == nil {
		return "RANGE CURRENT ROW"
	}

	return g.windowspecSQL(expression)
}
