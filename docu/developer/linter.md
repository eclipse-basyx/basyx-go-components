# Linter
This Project uses golangci-lint as linter to ensure code quality and consistency across the codebase.

## Enabled Linters
- misspell
- errcheck
- ineffassign
- staticcheck
- revive
- unused
- gocritic
- gosec
- gocognit
- forbidigo

The repository script also runs `go vet ./...` after `golangci-lint`.

## Project Rules
These linters enforce coding rules from `AGENTS.md`:

| Rule | Linter | Scope |
|------|--------|-------|
| Cognitive complexity of at most 15 per function | `gocognit` (`min-complexity: 15`) | All Go files |
| No `context.Background()` or `context.TODO()`; pass the caller's context | `forbidigo` | Non-test files |
| No plain SQL strings passed to `*sql.DB`, `*sql.Tx` or `*sql.Conn` query methods; build queries with goqu | `gocritic` `ruleguard` rule in `scripts/ruleguard/rules.go` | Non-test files |

The SQL rule flags constant query strings only. It cannot see SQL built at runtime; `gosec` covers string concatenation and formatting.

Legitimate exceptions get a `//nolint:<linter> // <reason>` comment on the line, for example a process root context in `main` or DDL that goqu cannot express.

### Complexity Baseline
Functions that already exceeded a cognitive complexity of 15 when `gocognit` was introduced are listed per file under `linters.exclusions.rules` in `.golangci.yml`. New functions are always checked. When you refactor a listed function below the limit, remove it from the baseline. Do not add new entries. Baselined functions are still capped by the `revive` `cognitive-complexity` rule.

## Running the Linter
To run the linter locally, ensure you have golangci-lint installed. You can install it via:
### General
```sh
go install github.com/golangci/golangci-lint/v2/cmd/golangci-lint@v2.13.2
```
### macOS (Recommended)
```sh
brew install golangci-lint
```

## Usage
Navigate to the root directory of the project and execute:
```sh
bash scripts/lint.sh
```

## Rules
### Disabling Specific Linters for a Line or Block
You can disable specific linters for a single line by adding a comment before the line:
```go
//nolint:<linter1>,<linter2>
```
For example:
```go
//nolint:errcheck
someFunctionCall()
```
You should use this sparingly and only when you are certain that ignoring the linter warning is justified.

Also provide a brief comment explaining why the linter is being disabled.

`Note: This is not needed for model_*.go files as they are auto-generated and thus may not conform to all linter rules.`

## Common Issues
- **Linter has less errors locally than in CI/CD**: Ensure you are using the same version of golangci-lint as specified in the CI/CD pipeline. Additionally, clear the cache using `golangci-lint cache clean` and rerun the linter. The repository script `scripts/lint.sh` does this and is also available via the Actions Plugin or as a Task in your IDE.
