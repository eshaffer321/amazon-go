package amazon

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/PuerkitoBio/goquery"
)

// ErrSignInRequired indicates that Amazon rejected the request due to missing
// or expired authentication (such as a sign-in page, MFA/CVF challenge,
// sign-in redirect, or HTTP 401/403 status).
var ErrSignInRequired = errors.New("amazon sign-in required")

// ErrBlocked indicates that Amazon blocked, throttled, or returned an
// unexpected non-2xx response (such as a robot-check/captcha page, HTTP 503,
// or exhausted HTTP 429 retries).
var ErrBlocked = errors.New("amazon request blocked")

const (
	baseURL           = "https://www.amazon.com"
	ordersURL         = baseURL + "/gp/css/order-history?disableCsd=no-js"
	orderDetailsURL   = baseURL + "/gp/css/summary/print.html"
	transactionsURL   = baseURL + "/cpe/yourpayments/transactions"
	defaultRateLimit  = 1 * time.Second
	defaultTimeout    = 30 * time.Second
	defaultMaxRetries = 3
)

// ClientConfig holds configuration options for the Amazon client
type ClientConfig struct {
	CookieFile          string
	AccountName         string // For multi-account support (e.g., "personal", "work")
	RateLimit           time.Duration
	MaxRetries          int
	AutoSave            bool
	Logger              *slog.Logger
	UserAgent           string
	BrowserFingerprint  *BrowserFingerprint
	userAgentExplicit   bool
	fingerprintExplicit bool
}

// Client represents an Amazon client for fetching order data
type Client struct {
	httpClient  *http.Client
	cookieStore *CookieStore
	rateLimit   time.Duration
	maxRetries  int
	autoSave    bool
	logger      *slog.Logger
	userAgent   string
	fingerprint *BrowserFingerprint
	lastRequest time.Time
	mu          sync.RWMutex
}

// Option is a function that configures the client
type Option func(*ClientConfig)

// WithCookieFile sets the cookie file path
func WithCookieFile(path string) Option {
	return func(c *ClientConfig) {
		c.CookieFile = path
	}
}

// WithRateLimit sets the rate limit between requests
func WithRateLimit(d time.Duration) Option {
	return func(c *ClientConfig) {
		c.RateLimit = d
	}
}

// WithMaxRetries sets the maximum number of retries for failed requests
func WithMaxRetries(n int) Option {
	return func(c *ClientConfig) {
		c.MaxRetries = n
	}
}

// WithAutoSave enables automatic cookie saving after each request
func WithAutoSave(enabled bool) Option {
	return func(c *ClientConfig) {
		c.AutoSave = enabled
	}
}

// WithLogger sets the logger for the client
func WithLogger(logger *slog.Logger) Option {
	return func(c *ClientConfig) {
		c.Logger = logger
	}
}

// WithUserAgent sets a custom user agent
func WithUserAgent(ua string) Option {
	return func(c *ClientConfig) {
		c.UserAgent = ua
		c.userAgentExplicit = true
	}
}

// WithBrowserFingerprint sets the browser user agent and user-agent client
// hints associated with an authenticated cookie snapshot.
func WithBrowserFingerprint(fingerprint BrowserFingerprint) Option {
	return func(c *ClientConfig) {
		c.BrowserFingerprint = cloneBrowserFingerprint(&fingerprint)
		c.fingerprintExplicit = true
		if fingerprint.UserAgent != "" {
			c.UserAgent = fingerprint.UserAgent
			c.userAgentExplicit = true
		}
	}
}

// WithAccount sets the account name for multi-account support
// Cookies will be stored in ~/.amazon-go/cookies-{accountName}.json
func WithAccount(name string) Option {
	return func(c *ClientConfig) {
		c.AccountName = name
	}
}

// NewClient creates a new Amazon client with the given options
func NewClient(opts ...Option) (*Client, error) {
	// Set defaults
	config := &ClientConfig{
		RateLimit:  defaultRateLimit,
		MaxRetries: defaultMaxRetries,
		AutoSave:   true,
		UserAgent:  "Mozilla/5.0 (Macintosh; Intel Mac OS X 10_15_7) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/120.0.0.0 Safari/537.36",
	}

	// Apply options
	for _, opt := range opts {
		opt(config)
	}

	// Use default cookie path if not specified
	if config.CookieFile == "" {
		var path string
		var err error
		if config.AccountName != "" {
			path, err = CookiePathForAccount(config.AccountName)
		} else {
			path, err = DefaultCookiePath()
		}
		if err != nil {
			return nil, fmt.Errorf("failed to get cookie path: %w", err)
		}
		config.CookieFile = path
	}

	// Create cookie store
	cookieStore, err := NewCookieStore(config.CookieFile)
	if err != nil {
		return nil, fmt.Errorf("failed to create cookie store: %w", err)
	}
	if !config.fingerprintExplicit {
		config.BrowserFingerprint = cookieStore.BrowserFingerprint()
		if config.BrowserFingerprint != nil &&
			config.BrowserFingerprint.UserAgent != "" &&
			!config.userAgentExplicit {
			config.UserAgent = config.BrowserFingerprint.UserAgent
		}
	}

	// Create logger if not provided
	logger := config.Logger
	if logger == nil {
		logger = slog.New(slog.NewTextHandler(io.Discard, nil))
	}

	// Create HTTP client with redirect handling
	httpClient := &http.Client{
		Timeout: defaultTimeout,
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			if err := checkAmazonRedirectURL(req); err != nil {
				return err
			}
			if len(via) >= 10 {
				return errors.New("stopped after 10 redirects")
			}
			return nil
		},
	}

	return &Client{
		httpClient:  httpClient,
		cookieStore: cookieStore,
		rateLimit:   config.RateLimit,
		maxRetries:  config.MaxRetries,
		autoSave:    config.AutoSave,
		logger:      logger.With("client", "amazon"),
		userAgent:   config.UserAgent,
		fingerprint: cloneBrowserFingerprint(config.BrowserFingerprint),
	}, nil
}

// CookieStore returns the cookie store for manual cookie management
func (c *Client) CookieStore() *CookieStore {
	return c.cookieStore
}

// sleepWithContext pauses for d or until ctx is canceled or expires.
func sleepWithContext(ctx context.Context, d time.Duration) error {
	if d <= 0 {
		return ctx.Err()
	}
	timer := time.NewTimer(d)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-timer.C:
		return nil
	}
}

// doRequest performs an HTTP request with rate limiting and retry logic
func (c *Client) doRequest(req *http.Request) (*http.Response, error) {
	ctx := req.Context()
	c.mu.Lock()
	// Rate limiting
	if !c.lastRequest.IsZero() {
		elapsed := time.Since(c.lastRequest)
		if elapsed < c.rateLimit {
			if err := sleepWithContext(ctx, c.rateLimit-elapsed); err != nil {
				c.mu.Unlock()
				return nil, err
			}
		}
	}
	if err := ctx.Err(); err != nil {
		c.mu.Unlock()
		return nil, err
	}
	c.lastRequest = time.Now()
	c.mu.Unlock()

	// Set headers
	c.setHeaders(req)

	// Set cookies
	c.setCookies(req)

	maxRetries := c.maxRetries
	if maxRetries < 0 {
		maxRetries = 0
	}

	var resp *http.Response
	var err error

	for attempt := 0; attempt <= maxRetries; attempt++ {
		if attempt > 0 {
			c.logger.Warn("retrying request",
				"attempt", attempt,
				"url", req.URL.String(),
			)
			if err := sleepWithContext(ctx, time.Duration(attempt)*time.Second); err != nil {
				return nil, err
			}
		}

		resp, err = c.httpClient.Do(req)
		if err != nil {
			if resp != nil && resp.Body != nil {
				resp.Body.Close()
			}
			if isAuthOrBlockError(err) || errors.Is(err, context.Canceled) {
				return nil, err
			}
			if ctxErr := ctx.Err(); ctxErr != nil {
				if errors.Is(err, ctxErr) {
					return nil, err
				}
				return nil, ctxErr
			}
			continue
		}

		if redirectErr := checkAmazonRedirectURL(resp.Request); redirectErr != nil {
			resp.Body.Close()
			return nil, redirectErr
		}

		// Check for rate limiting
		if resp.StatusCode == http.StatusTooManyRequests {
			resp.Body.Close()
			if attempt == maxRetries {
				return nil, fmt.Errorf("rate limited after %d attempts (status %d): %w", maxRetries+1, resp.StatusCode, ErrBlocked)
			}
			c.logger.Warn("rate limited, waiting before retry",
				"attempt", attempt+1,
				"url", req.URL.String(),
			)
			if err := sleepWithContext(ctx, 5*time.Second); err != nil {
				return nil, err
			}
			continue
		}

		if resp.StatusCode == http.StatusForbidden || resp.StatusCode == http.StatusUnauthorized {
			resp.Body.Close()
			return nil, fmt.Errorf("authentication failed: cookies may be expired (status %d): %w", resp.StatusCode, ErrSignInRequired)
		}

		if resp.StatusCode < http.StatusOK || resp.StatusCode >= http.StatusMultipleChoices {
			resp.Body.Close()
			return nil, fmt.Errorf("unexpected HTTP status %d: %w", resp.StatusCode, ErrBlocked)
		}

		// Success
		break
	}

	if err != nil {
		return nil, fmt.Errorf("request failed after %d attempts: %w", maxRetries+1, err)
	}

	return resp, nil
}

// persistResponseCookies updates the in-memory cookie store from a validated
// response and saves to disk when autoSave is enabled.
func (c *Client) persistResponseCookies(resp *http.Response) {
	c.cookieStore.UpdateFromResponse(resp)

	if c.autoSave {
		if err := c.cookieStore.Save(); err != nil {
			c.logger.Warn("failed to save cookies", "error", err)
		}
	}
}

// getDocument fetches an Amazon HTML page, validates that it is neither a
// sign-in/MFA challenge nor a robot-check/captcha page, and only then persists
// any refreshed response cookies.
func (c *Client) getDocument(ctx context.Context, url string) (*goquery.Document, error) {
	resp, err := c.get(ctx, url)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()

	doc, err := parseAndCheckAmazonPage(resp.Body)
	if err != nil {
		return nil, err
	}

	c.persistResponseCookies(resp)
	return doc, nil
}

// setHeaders sets common request headers
func (c *Client) setHeaders(req *http.Request) {
	headers := map[string]string{
		"accept":          "text/html,application/xhtml+xml,application/xml;q=0.9,image/avif,image/webp,image/apng,*/*;q=0.8",
		"accept-language": "en-US,en;q=0.9",
		"cache-control":   "no-cache",
		"pragma":          "no-cache",
		"user-agent":      c.userAgent,
		"dnt":             "1",
	}
	if c.fingerprint != nil {
		headers["sec-ch-ua"] = c.fingerprint.SecCHUA
		headers["sec-ch-ua-mobile"] = c.fingerprint.SecCHUAMobile
		headers["sec-ch-ua-platform"] = c.fingerprint.SecCHUAPlatform
	}

	for k, v := range headers {
		if v != "" {
			req.Header.Set(k, v)
		}
	}
}

// setCookies sets cookies on the request from the cookie store
func (c *Client) setCookies(req *http.Request) {
	for _, cookie := range c.cookieStore.CookiesForURL(req.URL) {
		req.AddCookie(cookie)
	}
}

// get performs a GET request to the given URL using ctx.
func (c *Client) get(ctx context.Context, url string) (*http.Response, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return nil, fmt.Errorf("failed to create request: %w", err)
	}

	return c.doRequest(req)
}

// checkAmazonRedirectURL inspects the final request URL after redirects for
// Amazon sign-in, MFA/CVF, or captcha paths.
func checkAmazonRedirectURL(req *http.Request) error {
	if req == nil || req.URL == nil {
		return nil
	}
	path := strings.ToLower(req.URL.Path)
	switch {
	case strings.Contains(path, "/ap/signin"),
		strings.Contains(path, "/ap/mfa"),
		strings.Contains(path, "/ap/cvf/"),
		strings.HasSuffix(path, "/ap/cvf"):
		return fmt.Errorf("amazon redirected to sign-in or verification page (%s): %w", req.URL.Path, ErrSignInRequired)
	case strings.Contains(path, "/errors/validatecaptcha"):
		return fmt.Errorf("amazon redirected to captcha page (%s): %w", req.URL.Path, ErrBlocked)
	default:
		return nil
	}
}

// HealthCheck verifies that the client can authenticate with Amazon
func (c *Client) HealthCheck() error {
	if !c.cookieStore.HasEssentialCookies() {
		return fmt.Errorf("missing essential cookies: please import cookies from a browser session: %w", ErrSignInRequired)
	}

	// Try to fetch and validate the orders page
	resp, err := c.get(context.Background(), ordersURL)
	if err != nil {
		return fmt.Errorf("health check failed: %w", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("health check failed: unexpected status %d: %w", resp.StatusCode, ErrBlocked)
	}

	if _, err := parseAndCheckAmazonPage(resp.Body); err != nil {
		return fmt.Errorf("health check failed: %w", err)
	}

	c.persistResponseCookies(resp)
	return nil
}

// SaveCookies saves cookies to the file
func (c *Client) SaveCookies() error {
	return c.cookieStore.Save()
}

// ImportCookiesFromCurl imports cookies from a curl command string
func (c *Client) ImportCookiesFromCurl(curlCmd string) error {
	return c.cookieStore.ImportFromCurl(curlCmd)
}

// ImportCookiesFromHeader imports cookies from a raw Cookie header string
func (c *Client) ImportCookiesFromHeader(header string) error {
	return c.cookieStore.ImportFromCookieHeader(header)
}
