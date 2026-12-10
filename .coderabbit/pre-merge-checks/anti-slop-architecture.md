---
id: anti-slop-architecture
name: Anti-AI-Slop Architecture Check
paths:
  - "**/*.go"
exclude:
  - "**/*_test.go"
  - "**/testdata/**"
  - "examples/**"
mode: warning
---

Evaluate the pull request holistically across changed production Go files for architectural drift, broken auth/cookie invariants, and hollow abstractions.

## Failure Conditions
FAIL if the PR introduces any concrete instance of:
1. **Pattern drift or duplicated helpers**: Re-implementing Amazon page classification outside `checkAmazonPage` / `parseAndCheckAmazonPage` (`parser.go`), bypassing `Client.getDocument` / `Client.doRequest` (`client.go`), or duplicating cookie parsing/scoping outside `auth.go`.
2. **Auth, redirect, or cookie-jar safety regressions**: Persisting response cookies before HTTP status, redirect, and HTML validation succeed; swallowing `ErrSignInRequired` / `ErrBlocked` in composite fetchers (`orders.go`); dropping `%w` wrapping on sentinel errors; or leaking raw cookies/session tokens into logs or errors.
3. **Hollow abstractions or dead code**: Single-implementation interfaces or pass-through wrappers with no real I/O or invariant boundary, or orphaned helpers and half-migrated call sites left after a refactor.

## Output & Pass Criteria
- **FAIL**: Cite exact `file:line` references, the existing repo counterpart (for drift/duplication), concrete failure mode or maintenance cost, and minimal fix.
- **PASS**: Pass if no concrete violations exist. Do NOT fail on style, formatting, `make check`-owned diagnostics, `types.go` consumer-compatibility getters, documented single-user sequential client boundaries, or untouched pre-existing code.
