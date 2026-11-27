# sqlengine

Standalone pure-Go port of Python [sqlglot](https://github.com/tobymao/sqlglot) (`v30.13.0`), extracted from [bruin-data/bruin](https://github.com/bruin-data/bruin) (`pkg/sqlengine`).

- **Zero external Go dependencies** (100% Go standard library, no CGO)
- **21 SQL dialects**: base (`""`), `athena`, `bigquery`, `clickhouse`, `databricks`, `doris`, `duckdb`, `fabric`, `hive`, `mysql`, `oracle`, `postgres`, `presto`, `redshift`, `snowflake`, `spark`, `spark2`, `sqlite`, `starrocks`, `trino`, `tsql`
- **Full pipeline**: tokenizer, AST (`*Expr`), parser, formatter/generator, cross-dialect transpiler, scope/schema/optimizer rules, column lineage

## Quick Start

Install as a Go module:

```bash
go get github.com/sayhia/sqlengine
```

Or use locally from another Go module via `replace` in `go.mod`:

```go
require github.com/sayhia/sqlengine v0.0.0

replace github.com/sayhia/sqlengine => ../sqlengine
```

Example usage:

```go
package main

import (
	"fmt"
	"github.com/sayhia/sqlengine"
)

func main() {
	pg := sqlengine.MustDialect("postgres")
	mysql := sqlengine.MustDialect("mysql")

	// Parse SQL into AST
	expr, err := mysql.ParseOne("WITH c AS (INSERT INTO t VALUES (1) RETURNING id) SELECT * FROM c", nil)
	if err != nil {
		panic(err)
	}

	// Walk / inspect AST nodes (e.g., detect write operations inside CTEs)
	for node := range expr.FindAll(sqlengine.KInsert, sqlengine.KUpdate, sqlengine.KDelete) {
		fmt.Println("write node:", node.Kind)
	}

	// Pretty-print / transpile to another dialect
	out, err := pg.Generate(expr, &sqlengine.GenerateOptions{Pretty: true})
	if err != nil {
		panic(err)
	}
	fmt.Println(out)
}
```

## Verification

```bash
go test ./...
```

## License

- Extracted Go code: Apache License 2.0 (see [LICENSE](LICENSE), upstream `bruin-data/bruin`).
- Ported SQLGlot design & test corpus: MIT License (see [LICENSE.sqlglot](LICENSE.sqlglot)).
