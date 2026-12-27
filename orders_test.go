package amazon

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"
)

func orderCardHTML(id, dateText, total string) string {
	return fmt.Sprintf(
		`<div class="js-order-card"><div class="order-header__header-list-item">%s</div><div class="order-header__header-list-item">Order Total %s</div><a href="/gp/css/summary/print.html?orderID=%s">%s</a></div>`,
		dateText, total, id, id,
	)
}

func orderListPageHTML(cards ...string) string {
	return `<html><body>` + strings.Join(cards, "\n") + `</body></html>`
}

func orderDetailPageHTML(id, dateText, total string, itemLinks ...string) string {
	return fmt.Sprintf(
		`<html><body><span>Order #%s</span><div>Order placed %s</div><div>Grand Total: %s</div>%s</body></html>`,
		id, dateText, total, strings.Join(itemLinks, ""),
	)
}

type errBodyReader struct {
	prefix string
	sent   bool
	onErr  func() error
}

func (r *errBodyReader) Read(p []byte) (int, error) {
	if !r.sent {
		r.sent = true
		n := copy(p, r.prefix)
		return n, nil
	}
	return 0, r.onErr()
}

func (r *errBodyReader) Close() error { return nil }

type timeoutDeadlineErr struct {
	msg string
}

func (e timeoutDeadlineErr) Error() string   { return e.msg }
func (e timeoutDeadlineErr) Timeout() bool   { return true }
func (e timeoutDeadlineErr) Temporary() bool { return true }
func (e timeoutDeadlineErr) Unwrap() error   { return context.DeadlineExceeded }

func newTestClientWithOptions(t *testing.T, opts ...Option) *Client {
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

	baseOpts := []Option{
		WithCookieFile(cookieFile),
		WithAutoSave(false),
		WithRateLimit(0),
		WithMaxRetries(0),
	}
	client, err := NewClient(append(baseOpts, opts...)...)
	if err != nil {
		t.Fatalf("NewClient failed: %v", err)
	}
	return client
}

func orderIDs(orders []*Order) []string {
	ids := make([]string, len(orders))
	for i, o := range orders {
		ids[i] = o.ID
	}
	return ids
}

func TestFetchOrdersWithResult_MultiYearPartialError(t *testing.T) {
	netErr := errors.New("connection reset by peer")
	restore := replaceDefaultTransport(roundTripFunc(func(req *http.Request) (*http.Response, error) {
		switch req.URL.Query().Get("timeFilter") {
		case "year-2026":
			return htmlResponse(req, http.StatusOK, orderListPageHTML(
				orderCardHTML("111-1111111-1111111", "January 10, 2026", "$12.50"),
				orderCardHTML("111-1111111-2222222", "February 5, 2026", "$24.00"),
			)), nil
		case "year-2025":
			return nil, netErr
		case "year-2024":
			return htmlResponse(req, http.StatusOK, orderListPageHTML(
				orderCardHTML("111-1111111-3333333", "December 1, 2024", "$9.99"),
			)), nil
		default:
			t.Errorf("unexpected request URL: %s", req.URL.String())
			return htmlResponse(req, http.StatusInternalServerError, ""), nil
		}
	}))
	t.Cleanup(restore)

	client, _ := newTestClient(t, false)
	res, err := client.FetchOrdersWithResult(context.Background(), FetchOptions{
		StartDate: time.Date(2024, 1, 1, 0, 0, 0, 0, time.UTC),
		EndDate:   time.Date(2026, 12, 31, 0, 0, 0, 0, time.UTC),
	})
	if err != nil {
		t.Fatalf("FetchOrdersWithResult() unexpected error: %v", err)
	}

	wantIDs := []string{"111-1111111-1111111", "111-1111111-2222222", "111-1111111-3333333"}
	if got := orderIDs(res.Orders); strings.Join(got, ",") != strings.Join(wantIDs, ",") {
		t.Fatalf("Orders IDs = %v, want %v", got, wantIDs)
	}
	if len(res.PartialErrors) != 1 {
		t.Fatalf("len(PartialErrors) = %d, want 1 (%v)", len(res.PartialErrors), res.PartialErrors)
	}
	if !errors.Is(res.PartialErrors[0], netErr) {
		t.Fatalf("PartialErrors[0] = %v, want errors.Is(_, %v)", res.PartialErrors[0], netErr)
	}
	if msg := res.PartialErrors[0].Error(); !strings.Contains(msg, "year 2025") || !strings.Contains(msg, "startIndex 0") {
		t.Fatalf("PartialErrors[0] = %q, want year 2025 and startIndex 0 context", msg)
	}
}

func TestFetchOrdersWithResult_PaginatedYearKeepsEarlierPages(t *testing.T) {
	netErr := errors.New("EOF")
	var page1Cards []string
	for i := 0; i < 10; i++ {
		page1Cards = append(page1Cards, orderCardHTML(fmt.Sprintf("111-0000000-%07d", i), "March 1, 2026", "$10.00"))
	}

	restore := replaceDefaultTransport(roundTripFunc(func(req *http.Request) (*http.Response, error) {
		if req.URL.Query().Get("startIndex") == "" {
			return htmlResponse(req, http.StatusOK, orderListPageHTML(page1Cards...)), nil
		}
		if req.URL.Query().Get("startIndex") == "10" {
			return nil, netErr
		}
		t.Errorf("unexpected startIndex: %s", req.URL.Query().Get("startIndex"))
		return htmlResponse(req, http.StatusInternalServerError, ""), nil
	}))
	t.Cleanup(restore)

	client, _ := newTestClient(t, false)
	res, err := client.FetchOrdersWithResult(context.Background(), FetchOptions{Year: 2026})
	if err != nil {
		t.Fatalf("FetchOrdersWithResult() unexpected error: %v", err)
	}
	if len(res.Orders) != 10 {
		t.Fatalf("len(Orders) = %d, want 10", len(res.Orders))
	}
	if len(res.PartialErrors) != 1 {
		t.Fatalf("len(PartialErrors) = %d, want 1", len(res.PartialErrors))
	}
	if !errors.Is(res.PartialErrors[0], netErr) {
		t.Fatalf("PartialErrors[0] = %v, want errors.Is(_, %v)", res.PartialErrors[0], netErr)
	}
	if msg := res.PartialErrors[0].Error(); !strings.Contains(msg, "year 2026") || !strings.Contains(msg, "startIndex 10") {
		t.Fatalf("PartialErrors[0] = %q, want year 2026 and startIndex 10 context", msg)
	}
}

func TestFetchOrdersWithResult_DetailFailureOmitsOrder(t *testing.T) {
	detailErr := errors.New("connection reset by peer")
	listHTML := orderListPageHTML(
		orderCardHTML("111-1111111-1111111", "January 1, 2026", "$10.00"),
		orderCardHTML("111-1111111-2222222", "January 2, 2026", "$20.00"),
		orderCardHTML("111-1111111-3333333", "January 3, 2026", "$30.00"),
	)

	restore := replaceDefaultTransport(roundTripFunc(func(req *http.Request) (*http.Response, error) {
		if strings.Contains(req.URL.Path, "order-history") {
			return htmlResponse(req, http.StatusOK, listHTML), nil
		}
		switch req.URL.Query().Get("orderID") {
		case "111-1111111-1111111":
			return htmlResponse(req, http.StatusOK, orderDetailPageHTML(
				"111-1111111-1111111", "January 1, 2026", "$10.00",
				`<a href="/dp/B000000001">Widget One</a>`,
			)), nil
		case "111-1111111-2222222":
			return nil, detailErr
		case "111-1111111-3333333":
			return htmlResponse(req, http.StatusOK, orderDetailPageHTML(
				"111-1111111-3333333", "January 3, 2026", "$30.00",
				`<a href="/dp/B000000003">Widget Three</a>`,
			)), nil
		default:
			t.Errorf("unexpected orderID: %s", req.URL.Query().Get("orderID"))
			return htmlResponse(req, http.StatusInternalServerError, ""), nil
		}
	}))
	t.Cleanup(restore)

	client, _ := newTestClient(t, false)
	res, err := client.FetchOrdersWithResult(context.Background(), FetchOptions{
		Year:           2026,
		IncludeDetails: true,
	})
	if err != nil {
		t.Fatalf("FetchOrdersWithResult() unexpected error: %v", err)
	}

	wantIDs := []string{"111-1111111-1111111", "111-1111111-3333333"}
	if got := orderIDs(res.Orders); strings.Join(got, ",") != strings.Join(wantIDs, ",") {
		t.Fatalf("Orders IDs = %v, want %v", got, wantIDs)
	}
	for _, o := range res.Orders {
		if len(o.Items) != 1 {
			t.Fatalf("order %s has %d items, want 1", o.ID, len(o.Items))
		}
	}
	if len(res.PartialErrors) != 1 {
		t.Fatalf("len(PartialErrors) = %d, want 1", len(res.PartialErrors))
	}
	if !errors.Is(res.PartialErrors[0], detailErr) {
		t.Fatalf("PartialErrors[0] = %v, want errors.Is(_, %v)", res.PartialErrors[0], detailErr)
	}
	if !strings.Contains(res.PartialErrors[0].Error(), "111-1111111-2222222") {
		t.Fatalf("PartialErrors[0] = %q, want order ID 111-1111111-2222222", res.PartialErrors[0].Error())
	}
}

func TestFetchOrdersWithResult_TrulyItemlessOrderIsClean(t *testing.T) {
	restore := replaceDefaultTransport(roundTripFunc(func(req *http.Request) (*http.Response, error) {
		if strings.Contains(req.URL.Path, "order-history") {
			return htmlResponse(req, http.StatusOK, orderListPageHTML(
				orderCardHTML("114-9733092-9360267", "November 26, 2025", "$42.37"),
			)), nil
		}
		return htmlResponse(req, http.StatusOK, orderDetailPageHTML(
			"114-9733092-9360267", "November 26, 2025", "$42.37",
		)), nil
	}))
	t.Cleanup(restore)

	client, _ := newTestClient(t, false)
	res, err := client.FetchOrdersWithResult(context.Background(), FetchOptions{
		Year:           2025,
		IncludeDetails: true,
	})
	if err != nil {
		t.Fatalf("FetchOrdersWithResult() unexpected error: %v", err)
	}
	if len(res.PartialErrors) != 0 {
		t.Fatalf("PartialErrors = %v, want empty", res.PartialErrors)
	}
	if len(res.Orders) != 1 {
		t.Fatalf("len(Orders) = %d, want 1", len(res.Orders))
	}
	if res.Orders[0].ID != "114-9733092-9360267" || res.Orders[0].Total != 42.37 || len(res.Orders[0].Items) != 0 {
		t.Fatalf("Orders[0] = %+v, want ID 114-9733092-9360267, total 42.37, 0 items", res.Orders[0])
	}
}

func TestFetchOrdersWithResult_AllFailedReturnsError(t *testing.T) {
	t.Run("all years fail", func(t *testing.T) {
		err2026 := errors.New("dns lookup failed")
		err2025 := errors.New("connection refused")
		restore := replaceDefaultTransport(roundTripFunc(func(req *http.Request) (*http.Response, error) {
			if req.URL.Query().Get("timeFilter") == "year-2026" {
				return nil, err2026
			}
			return nil, err2025
		}))
		t.Cleanup(restore)

		client, _ := newTestClient(t, false)
		res, err := client.FetchOrdersWithResult(context.Background(), FetchOptions{
			StartDate: time.Date(2025, 1, 1, 0, 0, 0, 0, time.UTC),
			EndDate:   time.Date(2026, 12, 31, 0, 0, 0, 0, time.UTC),
		})
		if err == nil {
			t.Fatal("FetchOrdersWithResult() err = nil, want non-nil error")
		}
		if len(res.Orders) != 0 || len(res.PartialErrors) != 0 {
			t.Fatalf("FetchOrdersWithResult() got non-zero result %+v alongside error %v", res, err)
		}
		if !errors.Is(err, err2026) || !errors.Is(err, err2025) {
			t.Fatalf("err = %v, want both %v and %v wrapped", err, err2026, err2025)
		}
		if !strings.Contains(err.Error(), "2026") || !strings.Contains(err.Error(), "2025") {
			t.Fatalf("err = %q, want both years in error message", err.Error())
		}
	})

	t.Run("all details fail", func(t *testing.T) {
		err1 := errors.New("reset order 1")
		err2 := errors.New("reset order 2")
		restore := replaceDefaultTransport(roundTripFunc(func(req *http.Request) (*http.Response, error) {
			if strings.Contains(req.URL.Path, "order-history") {
				return htmlResponse(req, http.StatusOK, orderListPageHTML(
					orderCardHTML("111-1111111-1111111", "January 1, 2026", "$10.00"),
					orderCardHTML("111-1111111-2222222", "January 2, 2026", "$20.00"),
				)), nil
			}
			if req.URL.Query().Get("orderID") == "111-1111111-1111111" {
				return nil, err1
			}
			return nil, err2
		}))
		t.Cleanup(restore)

		client, _ := newTestClient(t, false)
		res, err := client.FetchOrdersWithResult(context.Background(), FetchOptions{
			Year:           2026,
			IncludeDetails: true,
		})
		if err == nil {
			t.Fatal("FetchOrdersWithResult() err = nil, want non-nil error")
		}
		if len(res.Orders) != 0 || len(res.PartialErrors) != 0 {
			t.Fatalf("FetchOrdersWithResult() got non-zero result %+v alongside error %v", res, err)
		}
		if !errors.Is(err, err1) || !errors.Is(err, err2) {
			t.Fatalf("err = %v, want both %v and %v wrapped", err, err1, err2)
		}
		if !strings.Contains(err.Error(), "111-1111111-1111111") || !strings.Contains(err.Error(), "111-1111111-2222222") {
			t.Fatalf("err = %q, want both order IDs", err.Error())
		}
	})

	t.Run("year error plus remaining detail error joins both", func(t *testing.T) {
		yearErr := errors.New("year 2025 reset")
		detailErr := errors.New("order detail reset")
		restore := replaceDefaultTransport(roundTripFunc(func(req *http.Request) (*http.Response, error) {
			if strings.Contains(req.URL.Path, "order-history") {
				if req.URL.Query().Get("timeFilter") == "year-2026" {
					return htmlResponse(req, http.StatusOK, orderListPageHTML(
						orderCardHTML("111-1111111-1111111", "January 1, 2026", "$10.00"),
					)), nil
				}
				return nil, yearErr
			}
			return nil, detailErr
		}))
		t.Cleanup(restore)

		client, _ := newTestClient(t, false)
		res, err := client.FetchOrdersWithResult(context.Background(), FetchOptions{
			StartDate:      time.Date(2025, 1, 1, 0, 0, 0, 0, time.UTC),
			EndDate:        time.Date(2026, 12, 31, 0, 0, 0, 0, time.UTC),
			IncludeDetails: true,
		})
		if err == nil {
			t.Fatal("FetchOrdersWithResult() err = nil, want non-nil error")
		}
		if len(res.Orders) != 0 || len(res.PartialErrors) != 0 {
			t.Fatalf("FetchOrdersWithResult() got non-zero result %+v alongside error %v", res, err)
		}
		if !errors.Is(err, yearErr) || !errors.Is(err, detailErr) {
			t.Fatalf("err = %v, want both %v and %v wrapped", err, yearErr, detailErr)
		}
	})

	t.Run("genuinely empty year returns empty result with nil error", func(t *testing.T) {
		restore := replaceDefaultTransport(roundTripFunc(func(req *http.Request) (*http.Response, error) {
			return htmlResponse(req, http.StatusOK, `<html><title>Your Orders</title></html>`), nil
		}))
		t.Cleanup(restore)

		client, _ := newTestClient(t, false)
		res, err := client.FetchOrdersWithResult(context.Background(), FetchOptions{Year: 2026})
		if err != nil {
			t.Fatalf("FetchOrdersWithResult() unexpected error: %v", err)
		}
		if len(res.Orders) != 0 || len(res.PartialErrors) != 0 {
			t.Fatalf("FetchOrdersWithResult() got %+v, want empty result", res)
		}
	})
}

func TestFetchOrdersWithResult_ShortCircuitsOnAuthOrBlock(t *testing.T) {
	listHTML := orderListPageHTML(
		orderCardHTML("111-1111111-1111111", "January 1, 2026", "$10.00"),
		orderCardHTML("111-1111111-2222222", "January 2, 2026", "$20.00"),
	)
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
		t.Run("summaries "+tc.name, func(t *testing.T) {
			requests := 0
			restore := replaceDefaultTransport(roundTripFunc(func(req *http.Request) (*http.Response, error) {
				requests++
				return htmlResponse(req, tc.status, tc.body), nil
			}))
			t.Cleanup(restore)

			client, _ := newTestClient(t, false)
			res, err := client.FetchOrdersWithResult(context.Background(), FetchOptions{
				StartDate: time.Date(2024, 1, 1, 0, 0, 0, 0, time.UTC),
				EndDate:   time.Date(2026, 12, 31, 0, 0, 0, 0, time.UTC),
			})
			if !errors.Is(err, tc.wantErr) {
				t.Fatalf("err = %v, want %v", err, tc.wantErr)
			}
			if len(res.Orders) != 0 || len(res.PartialErrors) != 0 {
				t.Fatalf("got non-zero result %+v on fatal error", res)
			}
			if requests != 1 {
				t.Fatalf("made %d requests, want 1", requests)
			}
		})

		t.Run("details "+tc.name, func(t *testing.T) {
			detailRequests := 0
			restore := replaceDefaultTransport(roundTripFunc(func(req *http.Request) (*http.Response, error) {
				if strings.Contains(req.URL.Path, "order-history") {
					return htmlResponse(req, http.StatusOK, listHTML), nil
				}
				detailRequests++
				if detailRequests == 1 {
					return htmlResponse(req, http.StatusOK, orderDetailPageHTML(
						"111-1111111-1111111", "January 1, 2026", "$10.00",
						`<a href="/dp/B000000001">Widget One</a>`,
					)), nil
				}
				return htmlResponse(req, tc.status, tc.body), nil
			}))
			t.Cleanup(restore)

			client, _ := newTestClient(t, false)
			res, err := client.FetchOrdersWithResult(context.Background(), FetchOptions{
				Year:           2026,
				IncludeDetails: true,
			})
			if !errors.Is(err, tc.wantErr) {
				t.Fatalf("err = %v, want %v", err, tc.wantErr)
			}
			if len(res.Orders) != 0 || len(res.PartialErrors) != 0 {
				t.Fatalf("got non-zero result %+v on fatal error", res)
			}
			if detailRequests != 2 {
				t.Fatalf("made %d detail requests, want 2", detailRequests)
			}
		})
	}
}

func TestFetchOrdersWithResult_MaxOrdersAndPartialErrors(t *testing.T) {
	t.Run("stops before failing page 2 when page 1 fills cap", func(t *testing.T) {
		var cards []string
		for i := 0; i < 10; i++ {
			cards = append(cards, orderCardHTML(fmt.Sprintf("111-0000000-%07d", i), "March 1, 2026", "$10.00"))
		}
		requests := 0
		restore := replaceDefaultTransport(roundTripFunc(func(req *http.Request) (*http.Response, error) {
			requests++
			if requests > 1 {
				return nil, errors.New("should not request page 2")
			}
			return htmlResponse(req, http.StatusOK, orderListPageHTML(cards...)), nil
		}))
		t.Cleanup(restore)

		client, _ := newTestClient(t, false)
		res, err := client.FetchOrdersWithResult(context.Background(), FetchOptions{
			Year:      2026,
			MaxOrders: 10,
		})
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if len(res.Orders) != 10 || len(res.PartialErrors) != 0 || requests != 1 {
			t.Fatalf("got orders=%d partialErrors=%d requests=%d, want 10/0/1", len(res.Orders), len(res.PartialErrors), requests)
		}
	})

	t.Run("preserves earlier year partial error when later year fills cap", func(t *testing.T) {
		page2Err := errors.New("page 2 dropped")
		var cards2026 []string
		for i := 0; i < 2; i++ {
			cards2026 = append(cards2026, orderCardHTML(fmt.Sprintf("2026-000000-%07d", i), "March 1, 2026", "$10.00"))
		}
		restore := replaceDefaultTransport(roundTripFunc(func(req *http.Request) (*http.Response, error) {
			switch req.URL.Query().Get("timeFilter") {
			case "year-2026":
				if req.URL.Query().Get("startIndex") == "" {
					// 2 in-range + 8 out-of-range (< MaxOrders=12) forces page 2 fetch.
					cards := append([]string{}, cards2026...)
					for i := 0; i < 8; i++ {
						cards = append(cards, orderCardHTML(fmt.Sprintf("2024-000000-%07d", i), "March 1, 2024", "$10.00"))
					}
					return htmlResponse(req, http.StatusOK, orderListPageHTML(cards...)), nil
				}
				return nil, page2Err
			case "year-2025":
				if req.URL.Query().Get("startIndex") == "" {
					var cards []string
					for i := 0; i < 10; i++ {
						cards = append(cards, orderCardHTML(fmt.Sprintf("2025-000000-%07d", i), "March 1, 2025", "$10.00"))
					}
					return htmlResponse(req, http.StatusOK, orderListPageHTML(cards...)), nil
				}
				return htmlResponse(req, http.StatusOK, orderListPageHTML(
					orderCardHTML("2025-000000-0000010", "March 2, 2025", "$10.00"),
					orderCardHTML("2025-000000-0000011", "March 3, 2025", "$10.00"),
				)), nil
			default:
				t.Errorf("unexpected year: %s", req.URL.Query().Get("timeFilter"))
				return htmlResponse(req, http.StatusInternalServerError, ""), nil
			}
		}))
		t.Cleanup(restore)

		client, _ := newTestClient(t, false)
		res, err := client.FetchOrdersWithResult(context.Background(), FetchOptions{
			StartDate: time.Date(2025, 1, 1, 0, 0, 0, 0, time.UTC),
			EndDate:   time.Date(2026, 12, 31, 0, 0, 0, 0, time.UTC),
			MaxOrders: 12,
		})
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if len(res.Orders) != 12 {
			t.Fatalf("len(Orders) = %d, want 12", len(res.Orders))
		}
		if len(res.PartialErrors) != 1 || !errors.Is(res.PartialErrors[0], page2Err) {
			t.Fatalf("PartialErrors = %v, want [%v]", res.PartialErrors, page2Err)
		}
	})

	t.Run("stops across years using remaining MaxOrders without fetching unneeded page", func(t *testing.T) {
		var cards2025 []string
		for i := 0; i < 10; i++ {
			cards2025 = append(cards2025, orderCardHTML(fmt.Sprintf("2025-000000-%07d", i), "March 1, 2025", "$10.00"))
		}
		requests := 0
		restore := replaceDefaultTransport(roundTripFunc(func(req *http.Request) (*http.Response, error) {
			requests++
			switch req.URL.Query().Get("timeFilter") {
			case "year-2026":
				return htmlResponse(req, http.StatusOK, orderListPageHTML(
					orderCardHTML("2026-000000-0000001", "March 1, 2026", "$10.00"),
					orderCardHTML("2026-000000-0000002", "March 2, 2026", "$10.00"),
					orderCardHTML("2026-000000-0000003", "March 3, 2026", "$10.00"),
					orderCardHTML("2026-000000-0000004", "March 4, 2026", "$10.00"),
				)), nil
			case "year-2025":
				if req.URL.Query().Get("startIndex") == "" {
					return htmlResponse(req, http.StatusOK, orderListPageHTML(cards2025...)), nil
				}
				return nil, errors.New("should not request year-2025 page 2")
			case "year-2024":
				t.Errorf("should not request year-2024 after reaching MaxOrders")
				return htmlResponse(req, http.StatusInternalServerError, ""), nil
			default:
				return htmlResponse(req, http.StatusInternalServerError, ""), nil
			}
		}))
		t.Cleanup(restore)

		client, _ := newTestClient(t, false)
		res, err := client.FetchOrdersWithResult(context.Background(), FetchOptions{
			StartDate: time.Date(2024, 1, 1, 0, 0, 0, 0, time.UTC),
			EndDate:   time.Date(2026, 12, 31, 0, 0, 0, 0, time.UTC),
			MaxOrders: 12,
		})
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if len(res.Orders) != 12 {
			t.Fatalf("len(Orders) = %d, want 12", len(res.Orders))
		}
		if len(res.PartialErrors) != 0 {
			t.Fatalf("PartialErrors = %v, want empty", res.PartialErrors)
		}
		if requests != 2 {
			t.Fatalf("made %d requests, want 2", requests)
		}
	})

	t.Run("counts only in-range summaries toward MaxOrders across pages", func(t *testing.T) {
		var page1 []string
		for i := 0; i < 10; i++ {
			page1 = append(page1, orderCardHTML(fmt.Sprintf("dec-0000000-%07d", i), "December 10, 2026", "$10.00"))
		}
		var page2 []string
		for i := 0; i < 5; i++ {
			page2 = append(page2, orderCardHTML(fmt.Sprintf("mar-0000000-%07d", i), "March 15, 2026", "$10.00"))
		}
		for i := 0; i < 5; i++ {
			page2 = append(page2, orderCardHTML(fmt.Sprintf("jan-0000000-%07d", i), "January 5, 2026", "$10.00"))
		}
		page3 := []string{
			orderCardHTML("mar-0000000-0000005", "March 2, 2026", "$10.00"),
			orderCardHTML("mar-0000000-0000006", "March 1, 2026", "$10.00"),
		}
		requests := 0
		restore := replaceDefaultTransport(roundTripFunc(func(req *http.Request) (*http.Response, error) {
			requests++
			switch req.URL.Query().Get("startIndex") {
			case "":
				return htmlResponse(req, http.StatusOK, orderListPageHTML(page1...)), nil
			case "10":
				return htmlResponse(req, http.StatusOK, orderListPageHTML(page2...)), nil
			case "20":
				return htmlResponse(req, http.StatusOK, orderListPageHTML(page3...)), nil
			default:
				t.Errorf("unexpected startIndex: %s", req.URL.Query().Get("startIndex"))
				return htmlResponse(req, http.StatusInternalServerError, ""), nil
			}
		}))
		t.Cleanup(restore)

		client, _ := newTestClient(t, false)
		res, err := client.FetchOrdersWithResult(context.Background(), FetchOptions{
			StartDate: time.Date(2026, 3, 1, 0, 0, 0, 0, time.UTC),
			EndDate:   time.Date(2026, 3, 31, 0, 0, 0, 0, time.UTC),
			MaxOrders: 10,
		})
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		wantIDs := []string{
			"mar-0000000-0000000", "mar-0000000-0000001", "mar-0000000-0000002",
			"mar-0000000-0000003", "mar-0000000-0000004", "mar-0000000-0000005",
			"mar-0000000-0000006",
		}
		if got := orderIDs(res.Orders); strings.Join(got, ",") != strings.Join(wantIDs, ",") {
			t.Fatalf("Orders IDs = %v, want %v", got, wantIDs)
		}
		if len(res.PartialErrors) != 0 || requests != 3 {
			t.Fatalf("got partialErrors=%d requests=%d, want 0/3", len(res.PartialErrors), requests)
		}
	})

	t.Run("stops once in-range summaries fill MaxOrders after out-of-range page", func(t *testing.T) {
		var page1 []string
		for i := 0; i < 10; i++ {
			page1 = append(page1, orderCardHTML(fmt.Sprintf("dec-0000000-%07d", i), "December 10, 2026", "$10.00"))
		}
		var page2 []string
		for i := 0; i < 6; i++ {
			page2 = append(page2, orderCardHTML(fmt.Sprintf("mar-0000000-%07d", i), "March 15, 2026", "$10.00"))
		}
		for i := 0; i < 4; i++ {
			page2 = append(page2, orderCardHTML(fmt.Sprintf("jan-0000000-%07d", i), "January 5, 2026", "$10.00"))
		}
		requests := 0
		restore := replaceDefaultTransport(roundTripFunc(func(req *http.Request) (*http.Response, error) {
			requests++
			switch req.URL.Query().Get("startIndex") {
			case "":
				return htmlResponse(req, http.StatusOK, orderListPageHTML(page1...)), nil
			case "10":
				return htmlResponse(req, http.StatusOK, orderListPageHTML(page2...)), nil
			default:
				return nil, errors.New("should not request page 3")
			}
		}))
		t.Cleanup(restore)

		client, _ := newTestClient(t, false)
		res, err := client.FetchOrdersWithResult(context.Background(), FetchOptions{
			StartDate: time.Date(2026, 3, 1, 0, 0, 0, 0, time.UTC),
			EndDate:   time.Date(2026, 3, 31, 0, 0, 0, 0, time.UTC),
			MaxOrders: 5,
		})
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		wantIDs := []string{
			"mar-0000000-0000000", "mar-0000000-0000001", "mar-0000000-0000002",
			"mar-0000000-0000003", "mar-0000000-0000004",
		}
		if got := orderIDs(res.Orders); strings.Join(got, ",") != strings.Join(wantIDs, ",") {
			t.Fatalf("Orders IDs = %v, want %v", got, wantIDs)
		}
		if len(res.PartialErrors) != 0 || requests != 2 {
			t.Fatalf("got partialErrors=%d requests=%d, want 0/2", len(res.PartialErrors), requests)
		}
	})
}

func TestFetchOrdersWithResult_PerRequestTimeoutVsCallerContext(t *testing.T) {
	t.Run("per-request timeout while caller ctx is live is partial error", func(t *testing.T) {
		timeoutErr := timeoutDeadlineErr{msg: "Client.Timeout exceeded while awaiting headers"}
		restore := replaceDefaultTransport(roundTripFunc(func(req *http.Request) (*http.Response, error) {
			if strings.Contains(req.URL.Path, "order-history") {
				return htmlResponse(req, http.StatusOK, orderListPageHTML(
					orderCardHTML("111-1111111-1111111", "January 1, 2026", "$10.00"),
					orderCardHTML("111-1111111-2222222", "January 2, 2026", "$20.00"),
				)), nil
			}
			if req.URL.Query().Get("orderID") == "111-1111111-1111111" {
				return nil, timeoutErr
			}
			return htmlResponse(req, http.StatusOK, orderDetailPageHTML(
				"111-1111111-2222222", "January 2, 2026", "$20.00",
				`<a href="/dp/B000000002">Widget Two</a>`,
			)), nil
		}))
		t.Cleanup(restore)

		client, _ := newTestClient(t, false)
		res, err := client.FetchOrdersWithResult(context.Background(), FetchOptions{
			Year:           2026,
			IncludeDetails: true,
		})
		if err != nil {
			t.Fatalf("FetchOrdersWithResult() unexpected error: %v", err)
		}
		if got := orderIDs(res.Orders); len(got) != 1 || got[0] != "111-1111111-2222222" {
			t.Fatalf("Orders IDs = %v, want [111-1111111-2222222]", got)
		}
		if len(res.PartialErrors) != 1 || !errors.Is(res.PartialErrors[0], context.DeadlineExceeded) {
			t.Fatalf("PartialErrors = %v, want DeadlineExceeded wrapped", res.PartialErrors)
		}
	})

	t.Run("caller ctx canceled mid-pagination fails fast", func(t *testing.T) {
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()

		var cards []string
		for i := 0; i < 10; i++ {
			cards = append(cards, orderCardHTML(fmt.Sprintf("111-0000000-%07d", i), "March 1, 2026", "$10.00"))
		}
		requests := 0
		restore := replaceDefaultTransport(roundTripFunc(func(req *http.Request) (*http.Response, error) {
			requests++
			cancel()
			return htmlResponse(req, http.StatusOK, orderListPageHTML(cards...)), nil
		}))
		t.Cleanup(restore)

		client, _ := newTestClient(t, false)
		res, err := client.FetchOrdersWithResult(ctx, FetchOptions{Year: 2026})
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("err = %v, want context.Canceled", err)
		}
		if len(res.Orders) != 0 || len(res.PartialErrors) != 0 {
			t.Fatalf("got non-zero result %+v on cancel", res)
		}
		if requests != 1 {
			t.Fatalf("made %d requests, want 1", requests)
		}
	})

	t.Run("caller ctx canceled during retry sleep stops promptly", func(t *testing.T) {
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()
		requests := 0
		restore := replaceDefaultTransport(roundTripFunc(func(req *http.Request) (*http.Response, error) {
			requests++
			if requests == 1 {
				time.AfterFunc(50*time.Millisecond, cancel)
			}
			return nil, errors.New("temporary reset")
		}))
		t.Cleanup(restore)

		client := newTestClientWithOptions(t, WithMaxRetries(2))

		start := time.Now()
		res, err := client.FetchOrdersWithResult(ctx, FetchOptions{Year: 2026})
		elapsed := time.Since(start)
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("err = %v, want context.Canceled", err)
		}
		if len(res.Orders) != 0 || len(res.PartialErrors) != 0 {
			t.Fatalf("got non-zero result %+v on cancel", res)
		}
		if requests != 1 {
			t.Fatalf("made %d requests, want 1", requests)
		}
		if elapsed > 500*time.Millisecond {
			t.Fatalf("elapsed = %v, expected prompt cancellation well under 1s retry sleep", elapsed)
		}
	})

	t.Run("caller ctx canceled during 429 retry sleep stops promptly", func(t *testing.T) {
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()
		requests := 0
		restore := replaceDefaultTransport(roundTripFunc(func(req *http.Request) (*http.Response, error) {
			requests++
			if requests == 1 {
				time.AfterFunc(50*time.Millisecond, cancel)
			}
			return htmlResponse(req, http.StatusTooManyRequests, "rate limited"), nil
		}))
		t.Cleanup(restore)

		client := newTestClientWithOptions(t, WithMaxRetries(2))

		start := time.Now()
		res, err := client.FetchOrdersWithResult(ctx, FetchOptions{Year: 2026})
		elapsed := time.Since(start)
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("err = %v, want context.Canceled", err)
		}
		if len(res.Orders) != 0 || len(res.PartialErrors) != 0 {
			t.Fatalf("got non-zero result %+v on cancel", res)
		}
		if requests != 1 {
			t.Fatalf("made %d requests, want 1", requests)
		}
		if elapsed > 500*time.Millisecond {
			t.Fatalf("elapsed = %v, expected prompt cancellation well under 5s retry sleep", elapsed)
		}
	})

	t.Run("caller ctx canceled during rate-limit sleep stops promptly", func(t *testing.T) {
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()
		requests := 0
		restore := replaceDefaultTransport(roundTripFunc(func(req *http.Request) (*http.Response, error) {
			requests++
			if requests == 1 {
				time.AfterFunc(50*time.Millisecond, cancel)
			}
			return htmlResponse(req, http.StatusOK, orderListPageHTML(
				orderCardHTML("111-1111111-1111111", "January 1, 2026", "$10.00"),
			)), nil
		}))
		t.Cleanup(restore)

		client := newTestClientWithOptions(t, WithRateLimit(5*time.Second))

		start := time.Now()
		res, err := client.FetchOrdersWithResult(ctx, FetchOptions{
			Year:           2026,
			IncludeDetails: true,
		})
		elapsed := time.Since(start)
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("err = %v, want context.Canceled", err)
		}
		if len(res.Orders) != 0 || len(res.PartialErrors) != 0 {
			t.Fatalf("got non-zero result %+v on cancel", res)
		}
		if requests != 1 {
			t.Fatalf("made %d requests, want 1", requests)
		}
		if elapsed > 500*time.Millisecond {
			t.Fatalf("elapsed = %v, expected prompt cancellation well under 5s rate-limit sleep", elapsed)
		}
	})

	t.Run("transport error after caller ctx canceled fails fast", func(t *testing.T) {
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()
		restore := replaceDefaultTransport(roundTripFunc(func(req *http.Request) (*http.Response, error) {
			cancel()
			return nil, errors.New("socket closed")
		}))
		t.Cleanup(restore)

		client, _ := newTestClient(t, false)
		res, err := client.FetchOrdersWithResult(ctx, FetchOptions{Year: 2026})
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("err = %v, want context.Canceled", err)
		}
		if len(res.Orders) != 0 || len(res.PartialErrors) != 0 {
			t.Fatalf("got non-zero result %+v on cancel", res)
		}
	})

	t.Run("body read error with live ctx is partial error while canceled ctx fails fast", func(t *testing.T) {
		readErr := errors.New("stream reset")
		t.Run("live ctx", func(t *testing.T) {
			restore := replaceDefaultTransport(roundTripFunc(func(req *http.Request) (*http.Response, error) {
				if req.URL.Query().Get("timeFilter") == "year-2026" {
					return &http.Response{
						StatusCode: http.StatusOK,
						Header:     make(http.Header),
						Body:       &errBodyReader{prefix: "<html><body>", onErr: func() error { return readErr }},
						Request:    req,
					}, nil
				}
				return htmlResponse(req, http.StatusOK, orderListPageHTML(
					orderCardHTML("111-1111111-2222222", "January 2, 2025", "$20.00"),
				)), nil
			}))
			t.Cleanup(restore)

			client, _ := newTestClient(t, false)
			res, err := client.FetchOrdersWithResult(context.Background(), FetchOptions{
				StartDate: time.Date(2025, 1, 1, 0, 0, 0, 0, time.UTC),
				EndDate:   time.Date(2026, 12, 31, 0, 0, 0, 0, time.UTC),
			})
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if got := orderIDs(res.Orders); len(got) != 1 || got[0] != "111-1111111-2222222" {
				t.Fatalf("Orders IDs = %v, want [111-1111111-2222222]", got)
			}
			if len(res.PartialErrors) != 1 || !errors.Is(res.PartialErrors[0], readErr) {
				t.Fatalf("PartialErrors = %v, want [%v]", res.PartialErrors, readErr)
			}
		})

		t.Run("canceled ctx", func(t *testing.T) {
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			restore := replaceDefaultTransport(roundTripFunc(func(req *http.Request) (*http.Response, error) {
				return &http.Response{
					StatusCode: http.StatusOK,
					Header:     make(http.Header),
					Body: &errBodyReader{
						prefix: "<html><body>",
						onErr: func() error {
							cancel()
							return readErr
						},
					},
					Request: req,
				}, nil
			}))
			t.Cleanup(restore)

			client, _ := newTestClient(t, false)
			res, err := client.FetchOrdersWithResult(ctx, FetchOptions{Year: 2026})
			if !errors.Is(err, context.Canceled) {
				t.Fatalf("err = %v, want context.Canceled", err)
			}
			if len(res.Orders) != 0 || len(res.PartialErrors) != 0 {
				t.Fatalf("got non-zero result %+v on cancel", res)
			}
		})
	})

	t.Run("already-canceled ctx makes zero requests", func(t *testing.T) {
		ctx, cancel := context.WithCancel(context.Background())
		cancel()
		requests := 0
		restore := replaceDefaultTransport(roundTripFunc(func(req *http.Request) (*http.Response, error) {
			requests++
			return htmlResponse(req, http.StatusOK, ""), nil
		}))
		t.Cleanup(restore)

		client, _ := newTestClient(t, false)
		if _, err := client.FetchOrder(ctx, "111-1111111-1111111"); !errors.Is(err, context.Canceled) {
			t.Fatalf("FetchOrder() err = %v, want context.Canceled", err)
		}
		if requests != 0 {
			t.Fatalf("made %d requests on canceled ctx, want 0", requests)
		}
	})

	t.Run("canceled err returned directly by transport aborts retries", func(t *testing.T) {
		requests := 0
		restore := replaceDefaultTransport(roundTripFunc(func(req *http.Request) (*http.Response, error) {
			requests++
			return nil, fmt.Errorf("wrapped: %w", context.Canceled)
		}))
		t.Cleanup(restore)

		client := newTestClientWithOptions(t, WithMaxRetries(2))
		_, err := client.FetchOrdersWithResult(context.Background(), FetchOptions{Year: 2026})
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("err = %v, want context.Canceled", err)
		}
		if requests != 1 {
			t.Fatalf("made %d requests, want 1", requests)
		}
	})
}

func TestFetchOrdersLegacyPreservesBehavior(t *testing.T) {
	t.Run("detail failure keeps summary fallback order", func(t *testing.T) {
		restore := replaceDefaultTransport(roundTripFunc(func(req *http.Request) (*http.Response, error) {
			if strings.Contains(req.URL.Path, "order-history") {
				return htmlResponse(req, http.StatusOK, orderListPageHTML(
					orderCardHTML("111-1111111-1111111", "January 1, 2026", "$12.34"),
					orderCardHTML("111-1111111-2222222", "January 2, 2026", "$56.78"),
				)), nil
			}
			if req.URL.Query().Get("orderID") == "111-1111111-1111111" {
				return nil, errors.New("connection reset")
			}
			return htmlResponse(req, http.StatusOK, orderDetailPageHTML(
				"111-1111111-2222222", "January 2, 2026", "$56.78",
				`<a href="/dp/B000000002">Widget Two</a>`,
			)), nil
		}))
		t.Cleanup(restore)

		client, _ := newTestClient(t, false)
		orders, err := client.FetchOrders(context.Background(), FetchOptions{
			Year:           2026,
			IncludeDetails: true,
		})
		if err != nil {
			t.Fatalf("FetchOrders() unexpected error: %v", err)
		}
		if len(orders) != 2 {
			t.Fatalf("len(orders) = %d, want 2", len(orders))
		}
		if orders[0].ID != "111-1111111-1111111" || orders[0].Total != 12.34 || orders[0].Date.IsZero() || len(orders[0].Items) != 0 {
			t.Fatalf("orders[0] = %+v, want summary fallback with ID/date/total and 0 items", orders[0])
		}
		if orders[1].ID != "111-1111111-2222222" || len(orders[1].Items) != 1 {
			t.Fatalf("orders[1] = %+v, want full order with 1 item", orders[1])
		}
	})

	t.Run("all years fail still returns nil error", func(t *testing.T) {
		restore := replaceDefaultTransport(roundTripFunc(func(req *http.Request) (*http.Response, error) {
			return nil, errors.New("dns failure")
		}))
		t.Cleanup(restore)

		client, _ := newTestClient(t, false)
		orders, err := client.FetchOrders(context.Background(), FetchOptions{Year: 2026})
		if err != nil {
			t.Fatalf("FetchOrders() err = %v, want nil", err)
		}
		if len(orders) != 0 {
			t.Fatalf("len(orders) = %d, want 0", len(orders))
		}
	})

	t.Run("paginated year failure retains earlier page summaries", func(t *testing.T) {
		var cards []string
		for i := 0; i < 10; i++ {
			cards = append(cards, orderCardHTML(fmt.Sprintf("111-0000000-%07d", i), "March 1, 2026", "$10.00"))
		}
		restore := replaceDefaultTransport(roundTripFunc(func(req *http.Request) (*http.Response, error) {
			if req.URL.Query().Get("startIndex") == "" {
				return htmlResponse(req, http.StatusOK, orderListPageHTML(cards...)), nil
			}
			return nil, io.ErrUnexpectedEOF
		}))
		t.Cleanup(restore)

		client, _ := newTestClient(t, false)
		orders, err := client.FetchOrders(context.Background(), FetchOptions{Year: 2026})
		if err != nil {
			t.Fatalf("FetchOrders() unexpected error: %v", err)
		}
		if len(orders) != 10 {
			t.Fatalf("len(orders) = %d, want 10", len(orders))
		}
	})

	t.Run("fatal error mid-details still returns previously fetched orders", func(t *testing.T) {
		restore := replaceDefaultTransport(roundTripFunc(func(req *http.Request) (*http.Response, error) {
			if strings.Contains(req.URL.Path, "order-history") {
				return htmlResponse(req, http.StatusOK, orderListPageHTML(
					orderCardHTML("111-1111111-1111111", "January 1, 2026", "$10.00"),
					orderCardHTML("111-1111111-2222222", "January 2, 2026", "$20.00"),
				)), nil
			}
			if req.URL.Query().Get("orderID") == "111-1111111-1111111" {
				return htmlResponse(req, http.StatusOK, orderDetailPageHTML(
					"111-1111111-1111111", "January 1, 2026", "$10.00",
					`<a href="/dp/B000000001">Widget One</a>`,
				)), nil
			}
			return htmlResponse(req, http.StatusOK, signInPageHTML), nil
		}))
		t.Cleanup(restore)

		client, _ := newTestClient(t, false)
		orders, err := client.FetchOrders(context.Background(), FetchOptions{
			Year:           2026,
			IncludeDetails: true,
		})
		if !errors.Is(err, ErrSignInRequired) {
			t.Fatalf("FetchOrders() err = %v, want ErrSignInRequired", err)
		}
		if len(orders) != 1 || orders[0].ID != "111-1111111-1111111" {
			t.Fatalf("orders = %+v, want [111-1111111-1111111]", orders)
		}
	})
}

func TestTransactionFetchersPropagateCancellation(t *testing.T) {
	t.Run("FetchOrderWithTransactions returns context.Canceled instead of empty transactions", func(t *testing.T) {
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()
		restore := replaceDefaultTransport(roundTripFunc(func(req *http.Request) (*http.Response, error) {
			if strings.Contains(req.URL.Path, "transactions") {
				cancel()
				return nil, errors.New("socket closed")
			}
			return htmlResponse(req, http.StatusOK, orderDetailHTML), nil
		}))
		t.Cleanup(restore)

		client, _ := newTestClient(t, false)
		order, txs, err := client.FetchOrderWithTransactions(ctx, "114-9733092-9360267")
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("err = %v, want context.Canceled", err)
		}
		if order != nil || txs != nil {
			t.Fatalf("got (%v, %v), want (nil, nil)", order, txs)
		}
	})

	t.Run("FetchAllTransactions propagates cancellation on last order", func(t *testing.T) {
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()
		restore := replaceDefaultTransport(roundTripFunc(func(req *http.Request) (*http.Response, error) {
			if req.URL.Query().Get("transactionTag") == "111-1111111-2222222" {
				cancel()
				return nil, errors.New("socket closed")
			}
			return htmlResponse(req, http.StatusOK, emptyTxPageHTML), nil
		}))
		t.Cleanup(restore)

		client, _ := newTestClient(t, false)
		res, err := client.FetchAllTransactions(ctx, []string{
			"111-1111111-1111111",
			"111-1111111-2222222",
		})
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("err = %v, want context.Canceled", err)
		}
		if _, ok := res["111-1111111-1111111"]; !ok {
			t.Fatalf("expected earlier order in partial result, got %v", res)
		}
		if _, ok := res["111-1111111-2222222"]; ok {
			t.Fatalf("canceled order should not appear in result, got %v", res)
		}
	})
}
