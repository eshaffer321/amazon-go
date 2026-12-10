---
id: scraper-and-auth-invariants
name: Scraper, Auth & Cookie Safety Invariants
paths:
  - "**/*.go"
exclude:
  - "**/*_test.go"
  - "examples/**"
---

Audit changes as a skeptical Staff Engineer. Flag only concrete failure modes, broken invariants, or measurable maintenance costs.

## 1. Unified Page Classification & Redirect Guards
- **Single classifier path:** All Amazon HTML fetchers must validate pages through `Client.getDocument` (`client.go`) or `parseAndCheckAmazonPage` / `checkAmazonPage` (`parser.go`). Flag duplicate sign-in, MFA/CVF, or robot-check/captcha detectors and raw string scanning of HTML bodies.
- **Redirect interception:** Auth and captcha redirect checks belong in `http.Client.CheckRedirect` + `checkAmazonRedirectURL` (`client.go`), stopping before following `/ap/signin`, `/ap/mfa`, `/ap/cvf`, or `/errors/validateCaptcha` and short-circuiting retry loops on `isAuthOrBlockError(err)`.
- **Negative classification over rigid shells:** Do not require strict positive page shells (such as `<title>Your Payments</title>`) that break minimal fixtures or Amazon markup variations. Keep loose text-only captcha phrase heuristics gated when recognized order/transaction DOM containers are present, and never let arbitrary echoed text (such as an order ID) suppress a block notice.

## 2. Cookie-Jar & Credential Safety
- **Validate before persisting response cookies:** Never call `CookieStore.UpdateFromResponse` or persist response-derived cookies with `CookieStore.Save` before HTTP status, redirect, and HTML page validation all succeed. Rejected responses (200 sign-in/MFA/captcha, 401/403, exhausted 429, non-2xx, auth/captcha redirects) must leave both in-memory cookies and the saved cookie file untouched. Explicit manual imports (`ImportFromCurl`, `ImportFromCookieHeader` in `auth.go`) have no HTTP response and are outside this rule.
- **No secret leakage:** Flag logging, formatting, or returning raw Amazon cookies, `Cookie`/`Set-Cookie` headers, or browser session tokens in `slog` records, errors, or CLI output.
- **Cookie scoping:** Preserve expiration, `Secure`, domain, and path matching via `CookieStore.CookiesForURL` (`auth.go`).

## 3. Typed Sentinel Errors & Fail-Fast Propagation
- **Sentinel wrapping:** Auth/block errors must wrap `ErrSignInRequired` or `ErrBlocked` with `%w` so `errors.Is` works through every `Client` and `Parser` method, and non-2xx / exhausted `429` errors must include the HTTP status code.
- **Fail-fast composite fetchers:** `FetchOrders`, `fetchOrderSummaries`, `FetchOrderWithTransactions`, and `FetchAllTransactions` (`orders.go`) must abort immediately on `isAuthOrBlockError(err)` rather than logging a warning and continuing to send requests.

## 4. Scope & Evidence Gate
- `Client` is a single-user local library with rate-limited sequential fetchers. Do not flag multi-tenant assumptions, distributed-systems concerns, or pre-existing concurrent cookie-ordering behavior unless a PR modifies concurrency.
- Verify callers and types in this repository before commenting. Omit speculative findings without a reachable call path.
- Do NOT flag checks already enforced by CI (`make check`: `gofmt`, `go mod tidy`, `go build ./...`, `go vet ./...`, `go test -race ./...`).
