---
id: test-integrity-check
name: Behavioral Test Integrity Check
paths:
  - "**/*.go"
exclude:
  - "**/testdata/**"
  - "examples/**"
mode: warning
---

Evaluate whether production behavior changes and bug fixes in this PR are backed by non-tautological, offline behavioral tests in `*_test.go`.

## Failure Conditions
FAIL (citing exact `file:line` references) if any of the following apply:
1. **Missing behavioral tests**: A production behavior change or bug fix in any in-scope production Go file lacks a `*_test.go` test exercising the new behavior, sentinel error, or bug reproduction.
2. **Test theater or weak assertions**: Added or modified tests assert only bare `err != nil` where `ErrSignInRequired` / `ErrBlocked` or status-code contracts apply, assert only `err == nil` on state-mutating/value-returning calls without checking outputs or persisted cookies, or mirror production formulas in expectations.
3. **Masked or leaky tests**: Test setup short-circuits before the target branch executes, hits live network endpoints, mutates `http.DefaultTransport` without `t.Cleanup`, writes outside `t.TempDir()`, or breaks when optional `internal/testdata/*.html` files are absent.

## Output & Pass Criteria
- **PASS** if none of the failure conditions above apply (including docs/config/pure-refactor PRs with no behavioral change, and test-only PRs that introduce no test theater, masked fixtures, live network calls, or leaked global state).
- Do NOT fail on test naming, helper duplication, or formatting nits.
