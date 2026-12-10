package amazon

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"os"
	"strings"
	"testing"
	"time"
)

func TestClientUsesPersistedBrowserFingerprint(t *testing.T) {
	cookieFile := t.TempDir() + "/cookies.json"
	store, err := NewCookieStore(cookieFile)
	if err != nil {
		t.Fatalf("NewCookieStore failed: %v", err)
	}
	addEssentialTestCookies(store)
	fingerprint := BrowserFingerprint{
		UserAgent:       "Mozilla/5.0 Chrome/143.0.7499.4 Safari/537.36",
		SecCHUA:         `"Chromium";v="143", "Not A(Brand";v="24"`,
		SecCHUAMobile:   "?0",
		SecCHUAPlatform: `"macOS"`,
	}
	store.SetBrowserFingerprint(fingerprint)
	if err := store.Save(); err != nil {
		t.Fatalf("Save failed: %v", err)
	}

	var requestHeaders http.Header
	restore := replaceDefaultTransport(roundTripFunc(func(req *http.Request) (*http.Response, error) {
		requestHeaders = req.Header.Clone()
		return ordersPageResponse(req), nil
	}))
	t.Cleanup(restore)

	client, err := NewClient(WithCookieFile(cookieFile), WithAutoSave(false))
	if err != nil {
		t.Fatalf("NewClient failed: %v", err)
	}
	if err := client.HealthCheck(); err != nil {
		t.Fatalf("HealthCheck failed: %v", err)
	}

	if got := requestHeaders.Get("User-Agent"); got != fingerprint.UserAgent {
		t.Fatalf("User-Agent = %q, want %q", got, fingerprint.UserAgent)
	}
	if got := requestHeaders.Get("Sec-CH-UA"); got != fingerprint.SecCHUA {
		t.Fatalf("Sec-CH-UA = %q, want %q", got, fingerprint.SecCHUA)
	}
	if got := requestHeaders.Get("Sec-CH-UA-Mobile"); got != fingerprint.SecCHUAMobile {
		t.Fatalf("Sec-CH-UA-Mobile = %q, want %q", got, fingerprint.SecCHUAMobile)
	}
	if got := requestHeaders.Get("Sec-CH-UA-Platform"); got != fingerprint.SecCHUAPlatform {
		t.Fatalf("Sec-CH-UA-Platform = %q, want %q", got, fingerprint.SecCHUAPlatform)
	}
}

func TestClientSendsOnlyCookiesApplicableToRequest(t *testing.T) {
	cookieFile := t.TempDir() + "/cookies.json"
	store, err := NewCookieStore(cookieFile)
	if err != nil {
		t.Fatalf("NewCookieStore failed: %v", err)
	}
	addEssentialTestCookies(store)
	store.Set(&Cookie{Name: "expired", Value: "old", Domain: ".amazon.com", Path: "/", Expires: time.Now().Add(-time.Hour).Unix()})
	store.Set(&Cookie{Name: "signin-only", Value: "wrong-path", Domain: ".amazon.com", Path: "/ap/"})
	store.Set(&Cookie{Name: "other-domain", Value: "wrong-domain", Domain: ".example.com", Path: "/"})
	if err := store.Save(); err != nil {
		t.Fatalf("Save failed: %v", err)
	}

	var cookieHeader string
	restore := replaceDefaultTransport(roundTripFunc(func(req *http.Request) (*http.Response, error) {
		cookieHeader = req.Header.Get("Cookie")
		return ordersPageResponse(req), nil
	}))
	t.Cleanup(restore)

	client, err := NewClient(WithCookieFile(cookieFile), WithAutoSave(false))
	if err != nil {
		t.Fatalf("NewClient failed: %v", err)
	}
	if err := client.HealthCheck(); err != nil {
		t.Fatalf("HealthCheck failed: %v", err)
	}

	if !strings.Contains(cookieHeader, "session-id=session") {
		t.Fatalf("essential cookie missing from request: %q", cookieHeader)
	}
	for _, excluded := range []string{"expired=", "signin-only=", "other-domain="} {
		if strings.Contains(cookieHeader, excluded) {
			t.Fatalf("request included inapplicable cookie %q: %q", excluded, cookieHeader)
		}
	}
}

func addEssentialTestCookies(store *CookieStore) {
	store.Set(&Cookie{Name: "session-id", Value: "session", Domain: ".amazon.com", Path: "/"})
	store.Set(&Cookie{Name: "session-token", Value: "token", Domain: ".amazon.com", Path: "/"})
	store.Set(&Cookie{Name: "ubid-main", Value: "ubid", Domain: ".amazon.com", Path: "/"})
	store.Set(&Cookie{Name: "at-main", Value: "at", Domain: ".amazon.com", Path: "/"})
}

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(req *http.Request) (*http.Response, error) {
	return f(req)
}

func replaceDefaultTransport(transport http.RoundTripper) func() {
	original := http.DefaultTransport
	http.DefaultTransport = transport
	return func() {
		http.DefaultTransport = original
	}
}

func ordersPageResponse(req *http.Request) *http.Response {
	return &http.Response{
		StatusCode: http.StatusOK,
		Header:     make(http.Header),
		Body:       io.NopCloser(strings.NewReader(`<html><title>Your Orders</title></html>`)),
		Request:    req,
	}
}

func htmlResponse(req *http.Request, statusCode int, body string) *http.Response {
	return &http.Response{
		StatusCode: statusCode,
		Header:     make(http.Header),
		Body:       io.NopCloser(strings.NewReader(body)),
		Request:    req,
	}
}

func newTestClient(t *testing.T, autoSave bool) (*Client, string) {
	t.Helper()
	cookieFile := t.TempDir() + "/cookies.json"
	store, err := NewCookieStore(cookieFile)
	if err != nil {
		t.Fatalf("NewCookieStore failed: %v", err)
	}
	addEssentialTestCookies(store)
	if err := store.Save(); err != nil {
		t.Fatalf("Save failed: %v", err)
	}

	client, err := NewClient(
		WithCookieFile(cookieFile),
		WithAutoSave(autoSave),
		WithRateLimit(0),
		WithMaxRetries(0),
	)
	if err != nil {
		t.Fatalf("NewClient failed: %v", err)
	}
	return client, cookieFile
}

const (
	signInPageHTML  = `<html><head><title>Amazon Sign-In</title></head><body><form><input id="ap_email"></form></body></html>`
	mfaPageHTML     = `<html><head><title>Two-Step Verification</title></head><body><form action="/ap/cvf/verify"><input id="auth-mfa-otpcode"></form></body></html>`
	captchaPageHTML = `<html><head><title>Robot Check</title></head><body><form action="/errors/validateCaptcha"><input id="captchacharacters"><p>Enter the characters you see below</p></form></body></html>`
	emptyTxPageHTML = `<html><head><title>Your Payments</title></head><body><div>No transactions yet</div></body></html>`
	orderDetailHTML = `<html><body><div>Order #114-9733092-9360267</div><div>Order placed November 26, 2025</div><div>Grand Total: $42.37</div><a href="/dp/B09XV8WDY6">Useful Kitchen Thing</a></body></html>`
)

func TestClientFetchTransactionsErrorsAndEmptyPage(t *testing.T) {
	tests := []struct {
		name           string
		roundTrip      roundTripFunc
		wantErr        error
		wantErrContain string
	}{
		{
			name: "200 sign-in page",
			roundTrip: func(req *http.Request) (*http.Response, error) {
				return htmlResponse(req, http.StatusOK, signInPageHTML), nil
			},
			wantErr: ErrSignInRequired,
		},
		{
			name: "200 mfa/cvf page",
			roundTrip: func(req *http.Request) (*http.Response, error) {
				return htmlResponse(req, http.StatusOK, mfaPageHTML), nil
			},
			wantErr: ErrSignInRequired,
		},
		{
			name: "200 robot-check captcha page",
			roundTrip: func(req *http.Request) (*http.Response, error) {
				return htmlResponse(req, http.StatusOK, captchaPageHTML), nil
			},
			wantErr: ErrBlocked,
		},
		{
			name: "503 robot-check captcha page",
			roundTrip: func(req *http.Request) (*http.Response, error) {
				return htmlResponse(req, http.StatusServiceUnavailable, captchaPageHTML), nil
			},
			wantErr:        ErrBlocked,
			wantErrContain: "503",
		},
		{
			name: "500 internal server error",
			roundTrip: func(req *http.Request) (*http.Response, error) {
				return htmlResponse(req, http.StatusInternalServerError, `<html><body>Server Error</body></html>`), nil
			},
			wantErr:        ErrBlocked,
			wantErrContain: "500",
		},
		{
			name: "401 unauthorized",
			roundTrip: func(req *http.Request) (*http.Response, error) {
				return htmlResponse(req, http.StatusUnauthorized, `<html><body>Unauthorized</body></html>`), nil
			},
			wantErr:        ErrSignInRequired,
			wantErrContain: "401",
		},
		{
			name: "403 forbidden",
			roundTrip: func(req *http.Request) (*http.Response, error) {
				return htmlResponse(req, http.StatusForbidden, `<html><body>Forbidden</body></html>`), nil
			},
			wantErr:        ErrSignInRequired,
			wantErrContain: "403",
		},
		{
			name: "exhausted 429 rate limit",
			roundTrip: func(req *http.Request) (*http.Response, error) {
				return htmlResponse(req, http.StatusTooManyRequests, `<html><body>Too Many Requests</body></html>`), nil
			},
			wantErr:        ErrBlocked,
			wantErrContain: "429",
		},
		{
			name: "redirect to /ap/signin stops before following",
			roundTrip: func(req *http.Request) (*http.Response, error) {
				if req.URL.Path == "/ap/signin" {
					t.Errorf("unexpected follow-up request to %s", req.URL.Path)
					return htmlResponse(req, http.StatusServiceUnavailable, ""), nil
				}
				resp := htmlResponse(req, http.StatusFound, "")
				resp.Header.Set("Location", "https://www.amazon.com/ap/signin?openid.ns=test")
				return resp, nil
			},
			wantErr: ErrSignInRequired,
		},
		{
			name: "redirect to /ap/mfa stops before following",
			roundTrip: func(req *http.Request) (*http.Response, error) {
				if req.URL.Path == "/ap/mfa" {
					t.Errorf("unexpected follow-up request to %s", req.URL.Path)
					return htmlResponse(req, http.StatusTooManyRequests, ""), nil
				}
				resp := htmlResponse(req, http.StatusFound, "")
				resp.Header.Set("Location", "https://www.amazon.com/ap/mfa")
				return resp, nil
			},
			wantErr: ErrSignInRequired,
		},
		{
			name: "redirect to /ap/cvf/ stops before following",
			roundTrip: func(req *http.Request) (*http.Response, error) {
				if strings.HasPrefix(req.URL.Path, "/ap/cvf/") {
					t.Errorf("unexpected follow-up request to %s", req.URL.Path)
					return htmlResponse(req, http.StatusOK, `<html><body>generic</body></html>`), nil
				}
				resp := htmlResponse(req, http.StatusFound, "")
				resp.Header.Set("Location", "https://www.amazon.com/ap/cvf/request")
				return resp, nil
			},
			wantErr: ErrSignInRequired,
		},
		{
			name: "redirect to /errors/validateCaptcha stops before following",
			roundTrip: func(req *http.Request) (*http.Response, error) {
				if req.URL.Path == "/errors/validateCaptcha" {
					t.Errorf("unexpected follow-up request to %s", req.URL.Path)
					return htmlResponse(req, http.StatusForbidden, ""), nil
				}
				resp := htmlResponse(req, http.StatusFound, "")
				resp.Header.Set("Location", "https://www.amazon.com/errors/validateCaptcha")
				return resp, nil
			},
			wantErr: ErrBlocked,
		},
		{
			name: "genuine empty Your Payments page",
			roundTrip: func(req *http.Request) (*http.Response, error) {
				return htmlResponse(req, http.StatusOK, emptyTxPageHTML), nil
			},
			wantErr: nil,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			restore := replaceDefaultTransport(tc.roundTrip)
			t.Cleanup(restore)

			client, _ := newTestClient(t, false)
			txs, err := client.FetchTransactions(context.Background(), "114-9733092-9360267")
			if tc.wantErr == nil {
				if err != nil {
					t.Fatalf("FetchTransactions() unexpected error: %v", err)
				}
				if len(txs) != 0 {
					t.Fatalf("FetchTransactions() got %d transactions, want 0", len(txs))
				}
				return
			}
			if !errors.Is(err, tc.wantErr) {
				t.Fatalf("FetchTransactions() err = %v, want errors.Is(_, %v)", err, tc.wantErr)
			}
			if tc.wantErrContain != "" && !strings.Contains(err.Error(), tc.wantErrContain) {
				t.Fatalf("FetchTransactions() err = %q, want substring %q", err.Error(), tc.wantErrContain)
			}
		})
	}
}

func TestClientFetchOrderAndOrderWithTransactionsErrors(t *testing.T) {
	t.Run("FetchOrder 200 sign-in", func(t *testing.T) {
		restore := replaceDefaultTransport(roundTripFunc(func(req *http.Request) (*http.Response, error) {
			return htmlResponse(req, http.StatusOK, signInPageHTML), nil
		}))
		t.Cleanup(restore)

		client, _ := newTestClient(t, false)
		_, err := client.FetchOrder(context.Background(), "114-9733092-9360267")
		if !errors.Is(err, ErrSignInRequired) {
			t.Fatalf("FetchOrder() err = %v, want ErrSignInRequired", err)
		}
	})

	t.Run("FetchOrder 200 captcha", func(t *testing.T) {
		restore := replaceDefaultTransport(roundTripFunc(func(req *http.Request) (*http.Response, error) {
			return htmlResponse(req, http.StatusOK, captchaPageHTML), nil
		}))
		t.Cleanup(restore)

		client, _ := newTestClient(t, false)
		_, err := client.FetchOrder(context.Background(), "114-9733092-9360267")
		if !errors.Is(err, ErrBlocked) {
			t.Fatalf("FetchOrder() err = %v, want ErrBlocked", err)
		}
	})

	t.Run("FetchOrder 503 captcha", func(t *testing.T) {
		restore := replaceDefaultTransport(roundTripFunc(func(req *http.Request) (*http.Response, error) {
			return htmlResponse(req, http.StatusServiceUnavailable, captchaPageHTML), nil
		}))
		t.Cleanup(restore)

		client, _ := newTestClient(t, false)
		_, err := client.FetchOrder(context.Background(), "114-9733092-9360267")
		if !errors.Is(err, ErrBlocked) || !strings.Contains(err.Error(), "503") {
			t.Fatalf("FetchOrder() err = %v, want ErrBlocked containing 503", err)
		}
	})

	t.Run("FetchOrderWithTransactions propagates 200 sign-in from transactions", func(t *testing.T) {
		restore := replaceDefaultTransport(roundTripFunc(func(req *http.Request) (*http.Response, error) {
			if strings.Contains(req.URL.Path, "transactions") {
				return htmlResponse(req, http.StatusOK, signInPageHTML), nil
			}
			return htmlResponse(req, http.StatusOK, orderDetailHTML), nil
		}))
		t.Cleanup(restore)

		client, _ := newTestClient(t, false)
		order, txs, err := client.FetchOrderWithTransactions(context.Background(), "114-9733092-9360267")
		if !errors.Is(err, ErrSignInRequired) {
			t.Fatalf("FetchOrderWithTransactions() err = %v, want ErrSignInRequired", err)
		}
		if order != nil || txs != nil {
			t.Fatalf("FetchOrderWithTransactions() got (%v, %v), want (nil, nil)", order, txs)
		}
	})

	t.Run("FetchOrderWithTransactions propagates 503 captcha from transactions", func(t *testing.T) {
		restore := replaceDefaultTransport(roundTripFunc(func(req *http.Request) (*http.Response, error) {
			if strings.Contains(req.URL.Path, "transactions") {
				return htmlResponse(req, http.StatusServiceUnavailable, captchaPageHTML), nil
			}
			return htmlResponse(req, http.StatusOK, orderDetailHTML), nil
		}))
		t.Cleanup(restore)

		client, _ := newTestClient(t, false)
		order, txs, err := client.FetchOrderWithTransactions(context.Background(), "114-9733092-9360267")
		if !errors.Is(err, ErrBlocked) || !strings.Contains(err.Error(), "503") {
			t.Fatalf("FetchOrderWithTransactions() err = %v, want ErrBlocked containing 503", err)
		}
		if order != nil || txs != nil {
			t.Fatalf("FetchOrderWithTransactions() got (%v, %v), want (nil, nil)", order, txs)
		}
	})

	t.Run("FetchOrderWithTransactions preserves fallback on isolated transport error", func(t *testing.T) {
		restore := replaceDefaultTransport(roundTripFunc(func(req *http.Request) (*http.Response, error) {
			if strings.Contains(req.URL.Path, "transactions") {
				return nil, errors.New("connection reset by peer")
			}
			return htmlResponse(req, http.StatusOK, orderDetailHTML), nil
		}))
		t.Cleanup(restore)

		client, _ := newTestClient(t, false)
		order, txs, err := client.FetchOrderWithTransactions(context.Background(), "114-9733092-9360267")
		if err != nil {
			t.Fatalf("FetchOrderWithTransactions() unexpected error: %v", err)
		}
		if order == nil || order.ID != "114-9733092-9360267" || txs != nil {
			t.Fatalf("FetchOrderWithTransactions() got (%#v, %#v), want order with nil transactions", order, txs)
		}
	})
}

func TestClientCompositeFetchersShortCircuitOnAuthOrBlock(t *testing.T) {
	orderList3OrdersHTML := `<html><body>
		<div class="js-order-card"><a href="/gp/css/summary/print.html?orderID=111-1111111-1111111">1</a></div>
		<div class="js-order-card"><a href="/gp/css/summary/print.html?orderID=111-1111111-2222222">2</a></div>
		<div class="js-order-card"><a href="/gp/css/summary/print.html?orderID=111-1111111-3333333">3</a></div>
	</body></html>`

	cases := []struct {
		name    string
		status  int
		body    string
		wantErr error
	}{
		{"sign-in 200", http.StatusOK, signInPageHTML, ErrSignInRequired},
		{"captcha 503", http.StatusServiceUnavailable, captchaPageHTML, ErrBlocked},
	}

	for _, tc := range cases {
		t.Run("FetchAllTransactions "+tc.name, func(t *testing.T) {
			requests := 0
			restore := replaceDefaultTransport(roundTripFunc(func(req *http.Request) (*http.Response, error) {
				requests++
				return htmlResponse(req, tc.status, tc.body), nil
			}))
			t.Cleanup(restore)

			client, _ := newTestClient(t, false)
			_, err := client.FetchAllTransactions(context.Background(), []string{
				"111-1111111-1111111",
				"111-1111111-2222222",
				"111-1111111-3333333",
			})
			if !errors.Is(err, tc.wantErr) {
				t.Fatalf("FetchAllTransactions() err = %v, want %v", err, tc.wantErr)
			}
			if requests != 1 {
				t.Fatalf("FetchAllTransactions() made %d requests, want 1", requests)
			}
		})

		t.Run("FetchOrders details "+tc.name, func(t *testing.T) {
			detailRequests := 0
			restore := replaceDefaultTransport(roundTripFunc(func(req *http.Request) (*http.Response, error) {
				if strings.Contains(req.URL.Path, "order-history") {
					return htmlResponse(req, http.StatusOK, orderList3OrdersHTML), nil
				}
				detailRequests++
				return htmlResponse(req, tc.status, tc.body), nil
			}))
			t.Cleanup(restore)

			client, _ := newTestClient(t, false)
			_, err := client.FetchOrders(context.Background(), FetchOptions{
				Year:           2026,
				IncludeDetails: true,
			})
			if !errors.Is(err, tc.wantErr) {
				t.Fatalf("FetchOrders() err = %v, want %v", err, tc.wantErr)
			}
			if detailRequests != 1 {
				t.Fatalf("FetchOrders() made %d detail requests, want 1", detailRequests)
			}
		})

		t.Run("FetchOrders multi-year summaries "+tc.name, func(t *testing.T) {
			requests := 0
			restore := replaceDefaultTransport(roundTripFunc(func(req *http.Request) (*http.Response, error) {
				requests++
				return htmlResponse(req, tc.status, tc.body), nil
			}))
			t.Cleanup(restore)

			client, _ := newTestClient(t, false)
			_, err := client.FetchOrders(context.Background(), FetchOptions{
				StartDate: time.Date(2024, 1, 1, 0, 0, 0, 0, time.UTC),
				EndDate:   time.Date(2026, 12, 31, 0, 0, 0, 0, time.UTC),
			})
			if !errors.Is(err, tc.wantErr) {
				t.Fatalf("FetchOrders() err = %v, want %v", err, tc.wantErr)
			}
			if requests != 1 {
				t.Fatalf("FetchOrders() made %d summary requests, want 1", requests)
			}
		})
	}
}

func TestDoRequestDoesNotClobberCookiesOnErrorOrAuthRedirect(t *testing.T) {
	tests := []struct {
		name      string
		roundTrip roundTripFunc
		wantErr   error
	}{
		{
			name: "200 sign-in HTML response with Set-Cookie",
			roundTrip: func(req *http.Request) (*http.Response, error) {
				resp := htmlResponse(req, http.StatusOK, signInPageHTML)
				resp.Header.Add("Set-Cookie", "session-token=clobbered-200-signin; Path=/; Domain=.amazon.com")
				return resp, nil
			},
			wantErr: ErrSignInRequired,
		},
		{
			name: "200 mfa HTML response with Set-Cookie",
			roundTrip: func(req *http.Request) (*http.Response, error) {
				resp := htmlResponse(req, http.StatusOK, mfaPageHTML)
				resp.Header.Add("Set-Cookie", "session-token=clobbered-200-mfa; Path=/; Domain=.amazon.com")
				return resp, nil
			},
			wantErr: ErrSignInRequired,
		},
		{
			name: "200 captcha HTML response with Set-Cookie",
			roundTrip: func(req *http.Request) (*http.Response, error) {
				resp := htmlResponse(req, http.StatusOK, captchaPageHTML)
				resp.Header.Add("Set-Cookie", "session-token=clobbered-200-captcha; Path=/; Domain=.amazon.com")
				return resp, nil
			},
			wantErr: ErrBlocked,
		},
		{
			name: "503 response with Set-Cookie",
			roundTrip: func(req *http.Request) (*http.Response, error) {
				resp := htmlResponse(req, http.StatusServiceUnavailable, captchaPageHTML)
				resp.Header.Add("Set-Cookie", "session-token=clobbered-503; Path=/; Domain=.amazon.com")
				return resp, nil
			},
			wantErr: ErrBlocked,
		},
		{
			name: "redirected /ap/signin response with Set-Cookie",
			roundTrip: func(req *http.Request) (*http.Response, error) {
				if req.URL.Path == "/ap/signin" {
					resp := htmlResponse(req, http.StatusOK, signInPageHTML)
					resp.Header.Add("Set-Cookie", "session-token=clobbered-signin; Path=/; Domain=.amazon.com")
					return resp, nil
				}
				resp := htmlResponse(req, http.StatusFound, "")
				resp.Header.Set("Location", "https://www.amazon.com/ap/signin")
				resp.Header.Add("Set-Cookie", "session-token=clobbered-redirect; Path=/; Domain=.amazon.com")
				return resp, nil
			},
			wantErr: ErrSignInRequired,
		},
		{
			name: "403 response with Set-Cookie",
			roundTrip: func(req *http.Request) (*http.Response, error) {
				resp := htmlResponse(req, http.StatusForbidden, `<html><body>Forbidden</body></html>`)
				resp.Header.Add("Set-Cookie", "session-token=clobbered-403; Path=/; Domain=.amazon.com")
				return resp, nil
			},
			wantErr: ErrSignInRequired,
		},
		{
			name: "exhausted 429 response with Set-Cookie",
			roundTrip: func(req *http.Request) (*http.Response, error) {
				resp := htmlResponse(req, http.StatusTooManyRequests, `<html><body>Rate Limited</body></html>`)
				resp.Header.Add("Set-Cookie", "session-token=clobbered-429; Path=/; Domain=.amazon.com")
				return resp, nil
			},
			wantErr: ErrBlocked,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			restore := replaceDefaultTransport(tc.roundTrip)
			t.Cleanup(restore)

			client, cookieFile := newTestClient(t, true)
			_, err := client.FetchTransactions(context.Background(), "114-9733092-9360267")
			if !errors.Is(err, tc.wantErr) {
				t.Fatalf("FetchTransactions() err = %v, want %v", err, tc.wantErr)
			}

			if got := client.CookieStore().Get("session-token"); got == nil || got.Value != "token" {
				t.Fatalf("in-memory session-token = %#v, want original value \"token\"", got)
			}

			raw, err := os.ReadFile(cookieFile)
			if err != nil {
				t.Fatalf("ReadFile failed: %v", err)
			}
			var stored CookieFile
			if err := json.Unmarshal(raw, &stored); err != nil {
				t.Fatalf("Unmarshal failed: %v", err)
			}
			for _, c := range stored.Cookies {
				if c.Name == "session-token" {
					if c.Value != "token" {
						t.Fatalf("persisted session-token = %q, want \"token\"", c.Value)
					}
					return
				}
			}
			t.Fatal("persisted session-token cookie missing")
		})
	}

	t.Run("200 genuine page persists refreshed Set-Cookie", func(t *testing.T) {
		restore := replaceDefaultTransport(roundTripFunc(func(req *http.Request) (*http.Response, error) {
			resp := htmlResponse(req, http.StatusOK, emptyTxPageHTML)
			resp.Header.Add("Set-Cookie", "session-token=refreshed-ok; Path=/; Domain=.amazon.com")
			return resp, nil
		}))
		t.Cleanup(restore)

		client, cookieFile := newTestClient(t, true)
		if _, err := client.FetchTransactions(context.Background(), "114-9733092-9360267"); err != nil {
			t.Fatalf("FetchTransactions() unexpected error: %v", err)
		}
		if got := client.CookieStore().Get("session-token"); got == nil || got.Value != "refreshed-ok" {
			t.Fatalf("in-memory session-token = %#v, want \"refreshed-ok\"", got)
		}

		raw, err := os.ReadFile(cookieFile)
		if err != nil {
			t.Fatalf("ReadFile failed: %v", err)
		}
		var stored CookieFile
		if err := json.Unmarshal(raw, &stored); err != nil {
			t.Fatalf("Unmarshal failed: %v", err)
		}
		for _, c := range stored.Cookies {
			if c.Name == "session-token" && c.Value == "refreshed-ok" {
				return
			}
		}
		t.Fatal("refreshed session-token cookie was not persisted")
	})
}

func TestDoRequestAuthRedirectDoesNotRetryEvenWithRetriesEnabled(t *testing.T) {
	requests := 0
	restore := replaceDefaultTransport(roundTripFunc(func(req *http.Request) (*http.Response, error) {
		requests++
		resp := htmlResponse(req, http.StatusFound, "")
		resp.Header.Set("Location", "https://www.amazon.com/ap/signin")
		return resp, nil
	}))
	t.Cleanup(restore)

	cookieFile := t.TempDir() + "/cookies.json"
	store, err := NewCookieStore(cookieFile)
	if err != nil {
		t.Fatalf("NewCookieStore failed: %v", err)
	}
	addEssentialTestCookies(store)
	if err := store.Save(); err != nil {
		t.Fatalf("Save failed: %v", err)
	}

	client, err := NewClient(
		WithCookieFile(cookieFile),
		WithAutoSave(false),
		WithRateLimit(0),
		WithMaxRetries(3),
	)
	if err != nil {
		t.Fatalf("NewClient failed: %v", err)
	}

	_, err = client.FetchTransactions(context.Background(), "114-9733092-9360267")
	if !errors.Is(err, ErrSignInRequired) {
		t.Fatalf("FetchTransactions() err = %v, want ErrSignInRequired", err)
	}
	if requests != 1 {
		t.Fatalf("expected 1 request (no redirect follow or retry), got %d", requests)
	}
}

func TestHealthCheckReturnsTypedErrors(t *testing.T) {
	t.Run("missing essential cookies", func(t *testing.T) {
		client, err := NewClient(WithCookieFile(t.TempDir()+"/empty.json"), WithAutoSave(false))
		if err != nil {
			t.Fatalf("NewClient failed: %v", err)
		}
		if err := client.HealthCheck(); !errors.Is(err, ErrSignInRequired) {
			t.Fatalf("HealthCheck() err = %v, want ErrSignInRequired", err)
		}
	})

	tests := []struct {
		name    string
		status  int
		body    string
		wantErr error
	}{
		{"200 sign-in page", http.StatusOK, signInPageHTML, ErrSignInRequired},
		{"200 mfa page", http.StatusOK, mfaPageHTML, ErrSignInRequired},
		{"200 captcha page", http.StatusOK, captchaPageHTML, ErrBlocked},
		{"204 no content", http.StatusNoContent, "", ErrBlocked},
		{"503 captcha page", http.StatusServiceUnavailable, captchaPageHTML, ErrBlocked},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			restore := replaceDefaultTransport(roundTripFunc(func(req *http.Request) (*http.Response, error) {
				return htmlResponse(req, tc.status, tc.body), nil
			}))
			t.Cleanup(restore)

			client, _ := newTestClient(t, false)
			err := client.HealthCheck()
			if !errors.Is(err, tc.wantErr) {
				t.Fatalf("HealthCheck() err = %v, want %v", err, tc.wantErr)
			}
		})
	}
}

func TestGetOrderYearsClassifiesSignInAndCaptchaPages(t *testing.T) {
	tests := []struct {
		name    string
		body    string
		wantErr error
	}{
		{"200 sign-in page", signInPageHTML, ErrSignInRequired},
		{"200 captcha page", captchaPageHTML, ErrBlocked},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			restore := replaceDefaultTransport(roundTripFunc(func(req *http.Request) (*http.Response, error) {
				return htmlResponse(req, http.StatusOK, tc.body), nil
			}))
			t.Cleanup(restore)

			client, _ := newTestClient(t, false)
			_, err := client.GetOrderYears(context.Background())
			if !errors.Is(err, tc.wantErr) {
				t.Fatalf("GetOrderYears() err = %v, want %v", err, tc.wantErr)
			}
		})
	}
}
