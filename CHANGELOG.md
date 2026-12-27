# Changelog

All notable changes to this project will be documented in this file.

The format is based on [Keep a Changelog](https://keepachangelog.com/en/1.0.0/),
and this project adheres to [Semantic Versioning](https://semver.org/spec/v2.0.0.html).

## [Unreleased]

## [0.7.1] - 2026-12-26

### Fixed
- `fetchYearOrders` now filters orders with `isWithinDateRange` before counting toward `MaxOrders` (while keeping the short-page check on the unfiltered page length), so out-of-range orders on early pages no longer stop pagination prematurely and return empty results with a `nil` error.
- `fetchOrderSummaries` now passes the remaining `MaxOrders` budget to each year fetch so multi-year queries stop once the cap is satisfied instead of fetching unneeded extra pages.

## [0.7.0] - 2026-12-26

### Added
- Added `FetchResult` and `Client.FetchOrdersWithResult(ctx, opts)` to return usable orders alongside non-fatal per-year pagination and per-order detail failures in `PartialErrors`, omitting failed detail fetches instead of appending itemless summary placeholders and returning a wrapped error if zero usable orders remain.

### Fixed
- `fetchOrderSummaries` now retains date-filtered summaries from earlier pages when a later page of the same year fails non-fatally, instead of discarding the entire year (applies to both `FetchOrdersWithResult` and `FetchOrders`), and wraps pagination errors with year and `startIndex` context.
- Threaded `ctx` through `getDocument`, `get`, `fetchYearOrders`, `fetchOrderDetails`, `GetOrderYears`, `FetchTransactions`, and `FetchOrderWithTransactions`, and made rate-limit and retry/`429` sleeps interruptible via `sleepWithContext`.
- Added shared `fatalFetchError(ctx, err)` handling across `doRequest`, `fetchOrders`, `fetchOrderSummaries`, `FetchOrderWithTransactions`, and `FetchAllTransactions` so caller cancellation/expiration fails fast while per-request HTTP timeouts (with a live caller `ctx`) remain non-fatal.

## [0.6.1] - 2026-12-19

### Security
- Upgraded `golang.org/x/net` from `v0.7.0` to `v0.60.0` to address the HTTP/2 server flow-control double-refund vulnerability (bumps minimum Go version in `go.mod` to `1.26.0`).

## [0.6.0] - 2026-12-10

### Added
- Added exported sentinel errors `ErrSignInRequired` and `ErrBlocked` so callers can distinguish genuine empty results from expired sessions, MFA/CVF challenges, robot-check/captcha pages, exhausted `429` rate limits, and non-2xx HTTP responses via `errors.Is`.

### Fixed
- `ParseTransactions`, `ParseOrderDetails`, `ParseOrderList`, and `HealthCheck` now share a unified Amazon page classifier that detects sign-in, MFA/CVF, and robot-check/captcha HTML pages instead of returning empty results with a `nil` error.
- `Client` HTTP handling now validates non-2xx statuses, checks redirected sign-in/MFA/CVF/captcha URLs, returns an `ErrBlocked` error when `429` retries are exhausted (instead of a closed response with `nil` error), and avoids overwriting saved cookies from rejected or redirected responses.
- Composite fetchers (`FetchOrderWithTransactions`, `FetchAllTransactions`, `FetchOrders`, and year summary fetching) now fail fast on `ErrSignInRequired` and `ErrBlocked` instead of logging a warning and continuing to send requests.

## [0.5.0] - 2026-10-13

### Added
- Added `Transaction.IsRefund`, set when Amazon lists a payment-method credit (`+$31.24`, "Refund: Order #...") so callers can tell refunds from charges and see how a refund was divided between a card and points or gift-card balance. `Amount` remains positive.

### Fixed
- `ParseTransactions` no longer reports refund rows as additional charges for the order.
- `ParseTransactions` now dates each transaction from its own date heading. Previously every transaction on the page took the last date listed, so later charges and refunds carried the earliest charge's date.
- `Transaction.Status` now reflects the section a transaction is listed under instead of the last section on the page.

## [0.4.0] - 2026-07-25

### Added
- Added `BrowserFingerprint`, `WithBrowserFingerprint`, and cookie-store fingerprint persistence so clients can reuse the user agent and User-Agent Client Hints from the browser session that authenticated the cookies.
- Added complete cookie snapshot replacement and URL-scoped cookie selection APIs.

### Changed
- Browser-profile import now captures and persists the browser fingerprint, replaces the previous cookie snapshot, retains cookies refreshed by successful validation, and leaves the saved file untouched when validation fails.
- HTTP requests now honor cookie expiration, secure, domain, and path attributes instead of sending every stored cookie to every Amazon URL.

### Fixed
- Prevented Amazon sessions from appearing expired when a current browser cookie set was sent with the library's stale Chrome 120 fingerprint.
- Prevented deleted and expired anti-bot cookies from surviving later browser imports or being sent in health-check and order requests.
- Normalized browser-exported cookie values that retain surrounding quotes before constructing HTTP Cookie headers.

## [0.3.0] - 2026-07-06

### Changed
- Replaced the Arc-specific cookie importer and browser setup command with `import-browser-profile`, which exports cookies from an explicitly selected Chromium/Playwright user-data directory.
- Removed the `chromedp` dependency from the helper CLI; Playwright is used only as an external helper for browser-profile cookie export.
- `import-browser-profile` now opens headed Chromium by default for session renewal, supports `-headless` for automation, and normalizes the obvious headless browser fingerprint signals.
- The example fetcher no longer auto-discovers Arc-imported accounts.

### Fixed
- `import-browser-profile` now refuses to save cookies when the profile opens an Amazon sign-in page instead of an authenticated orders page.
- Printable order parsing now reads Amazon's image-overlay quantity marker, so repeated items are returned with the correct line total.

## [0.2.0] - 2026-06-27

### Added
- Added `cmd/amazon-go` helper CLI with commands for browser-assisted setup, Arc cookie import, and auth checking.
- Added macOS Arc profile discovery and cookie import, including multi-profile account storage like `cookies-arc-profile-1.json`.
- Added safer example flags for stdin/file cookie imports and account-specific fetching.
- Added CI quality gates, release workflow, pull request checklist, and documented release process.

### Changed
- Order scraping now uses Amazon's legacy no-JS order history and printable order detail pages instead of the encrypted modern `/your-orders` pages.
- A bare example fetch now tries all authenticated imported Arc accounts when no explicit account or cookie file is provided.
- README now documents the current setup, limitations, and release-ready usage flow.

### Fixed
- Fixed printable order detail fetching so the requested order ID is preserved.
- Improved parsing of legacy order cards, printable order detail pages, and Chromium cookie values with host digest prefixes.

## [0.1.0] - 2025-12-06

### Fixed
- **CRITICAL:** Fixed `ExtractFromCurl()` regex to handle cookies with quotes in values
  - Cookies like `x-main="..."` were being truncated because the regex `[^'"]+` stopped at the first quote inside the cookie string
  - Now uses separate regexes for single-quoted and double-quoted cookie strings, allowing the opposite quote type inside values
  - This was causing authentication failures when importing cookies from browser curl commands

- **HealthCheck()** now correctly detects expired cookies
  - Previously only checked for HTTP 200 status, but Amazon returns 200 with a login page when cookies are expired
  - Now checks for login form fields (`ap_email`/`ap_password`) and verifies order content is present
  - Fixed false positive that was checking for `/ap/signin` which appears in navigation on all Amazon pages

## [0.0.1] - 2025-11-28

### Added
- Initial release
- Cookie-based authentication with persistence to `~/.amazon-go/cookies.json`
- Multi-account support via `WithAccount()` option
- Order fetching with `FetchOrders()` and `FetchOrder()`
- Transaction fetching with `FetchTransactions()`
- HTML parsing for order lists, order details, and payment transactions
- Rate limiting and retry logic
- Cookie import from curl commands via `ImportCookiesFromCurl()`
