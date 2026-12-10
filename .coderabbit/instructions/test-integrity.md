---
id: test-integrity
name: Test Integrity & Anti-Test-Theater
paths:
  - "**/*_test.go"
---

Audit tests for behavioral validity, offline isolation, and race safety. Ignore minor naming, helper duplication, or formatting nits (`make check` runs `gofmt` and `go test -race ./...`).

## 1. Offline Transport & Isolation
- Reuse `roundTripFunc`, `replaceDefaultTransport`, and `addEssentialTestCookies` (`client_auth_test.go`) for `Client` tests instead of adding test-only production hooks or mutating package URL constants.
- Always restore `http.DefaultTransport` via `t.Cleanup` and isolate cookie files inside `t.TempDir()`.
- Tests must never make live Amazon network requests and must skip cleanly (`t.Skip`) when gitignored `internal/testdata/*.html` fixtures are unavailable.
- Avoid unnecessary `time.Sleep` waits in tests: configure `WithRateLimit(0)` and `WithMaxRetries(0)` for single-attempt client error and exhaustion tests; nonzero retry counts (and unavoidable backoff waits while retry delay is fixed) are permitted when explicitly testing multi-attempt retry or non-retry-on-redirect behavior.

## 2. Anti-Test-Theater
- Flag tautological assertions that stay green if core logic breaks: bare `err != nil` when `errors.Is(err, ErrSignInRequired)` / `ErrBlocked` or status codes are part of the contract, or bare `err == nil` on functions that return parsed data or mutate `CookieStore`.
- Flag masked fixtures where an earlier guard (missing essential cookies, wrong HTTP status, or earlier redirect) short-circuits before the intended branch executes.
- Require behavioral coverage when production parsing, auth, redirect, cookie-persistence, or composite-fetcher behavior changes.
