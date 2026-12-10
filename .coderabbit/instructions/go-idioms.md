---
id: go-idioms
name: Go Idiomatic Fit & Anti-Slop
paths:
  - "**/*.go"
exclude:
  - "**/*_test.go"
  - "examples/**"
---

Check production Go code for concrete runtime bugs, pattern drift, and hollow abstractions. Skip style, formatting, and linter-level diagnostics already covered by `make check` (`gofmt`, `go vet`, `go mod tidy`, `go build`, `go test -race`).

## 1. Error Chains & Control Flow
- Flag string-matching on `err.Error()` where `errors.Is` or `errors.As` should be used (`ErrSignInRequired`, `ErrBlocked`), `%v` formatting that drops wrapped errors callers inspect (use `%w`), silent error swallowing without a documented fallback, and `panic`/`recover` used for normal control flow.

## 2. Resource & HTTP Safety
- Flag unclosed `http.Response.Body` (including non-2xx, redirect-error, and retry paths), unclosed files/readers, unbounded redirect chains, and negative retry/limit edge cases (such as `maxRetries < 0`).
- Flag duplicated HTTP request/retry/cookie/parsing helpers; cite the existing counterpart in `client.go`, `auth.go`, `parser.go`, or `orders.go`.

## 3. Hollow Abstractions & Dead Code
- Flag producer-side single-implementation interfaces, pass-through wrappers, or option-forwarding helpers that add indirection without isolating an I/O boundary or enforcing an invariant.
- Flag orphaned helpers, unused compatibility shims, and half-migrated call sites left after a refactor.
- **Intentional contract exception:** Getter methods on `Order`, `OrderItem`, and `Transaction` in `types.go` (`OrderItemInterface` and downstream consumer compatibility) are intentional and MUST NOT be flagged as boilerplate.
