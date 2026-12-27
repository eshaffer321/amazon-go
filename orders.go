package amazon

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"strconv"
	"time"
)

func isAuthOrBlockError(err error) bool {
	return errors.Is(err, ErrSignInRequired) || errors.Is(err, ErrBlocked)
}

// fatalFetchError returns a non-nil error when err indicates an expired session,
// throttling/block, or caller cancellation/deadline. Per-request HTTP timeouts
// while ctx is still live return nil so composite fetchers can report them as
// partial errors.
func fatalFetchError(ctx context.Context, err error) error {
	if err == nil {
		return nil
	}
	if isAuthOrBlockError(err) || errors.Is(err, context.Canceled) {
		return err
	}
	if ctxErr := ctx.Err(); ctxErr != nil {
		if errors.Is(err, ctxErr) {
			return err
		}
		return ctxErr
	}
	return nil
}

// FetchResult holds usable orders and any non-fatal per-year pagination or
// per-order detail errors returned by FetchOrdersWithResult.
type FetchResult struct {
	Orders        []*Order
	PartialErrors []error
}

// FetchOptions specifies options for fetching orders
type FetchOptions struct {
	StartDate      time.Time
	EndDate        time.Time
	Year           int
	MaxOrders      int
	IncludeDetails bool
}

// FetchOrders fetches orders within the specified date range.
// Non-fatal year-list errors are logged and skipped (while retaining earlier
// pages already fetched before a mid-year pagination failure), and non-fatal
// order-detail errors fall back to summary-only orders. Use
// FetchOrdersWithResult to surface partial failures explicitly.
func (c *Client) FetchOrders(ctx context.Context, opts FetchOptions) ([]*Order, error) {
	res, err := c.fetchOrders(ctx, opts, true)
	return res.Orders, err
}

// FetchOrdersWithResult fetches orders within the specified date range and
// returns non-fatal per-year pagination and per-order detail failures in
// FetchResult.PartialErrors alongside usable orders.
//
// Fatal errors (ErrSignInRequired, ErrBlocked, and caller context cancellation
// or expiration) fail fast with a zero FetchResult and non-nil error. Failed
// detail fetches are omitted from Orders instead of appending itemless summary
// placeholders, and if non-fatal failures leave zero usable orders, a non-nil
// error wrapping all failures is returned.
func (c *Client) FetchOrdersWithResult(ctx context.Context, opts FetchOptions) (FetchResult, error) {
	// WHY: Added alongside FetchOrders (instead of changing its signature) so
	// existing callers stay compatible under a minor release (RELEASE.md).
	// Failed detail fetches are omitted rather than stubbed so callers never
	// confuse a failed scrape with a genuinely itemless order.
	return c.fetchOrders(ctx, opts, false)
}

func (c *Client) fetchOrders(ctx context.Context, opts FetchOptions, includeSummaryFallback bool) (FetchResult, error) {
	// Get order summaries first
	summaries, partialErrors, err := c.fetchOrderSummaries(ctx, opts)
	if err != nil {
		return FetchResult{}, err
	}

	c.logger.Info("fetched order summaries", "count", len(summaries))

	// If details are not requested, convert summaries to orders
	if !opts.IncludeDetails {
		orders := make([]*Order, len(summaries))
		for i, summary := range summaries {
			orders[i] = &Order{
				ID:    summary.ID,
				Date:  summary.Date,
				Total: summary.Total,
			}
		}
		if !includeSummaryFallback && len(orders) == 0 && len(partialErrors) > 0 {
			return FetchResult{}, fmt.Errorf("failed to fetch Amazon orders (%d failed): %w", len(partialErrors), errors.Join(partialErrors...))
		}
		return FetchResult{Orders: orders, PartialErrors: partialErrors}, nil
	}

	// Fetch full details for each order
	var orders []*Order
	parser := NewParser()

	for _, summary := range summaries {
		if ctxErr := ctx.Err(); ctxErr != nil {
			if includeSummaryFallback {
				return FetchResult{Orders: orders}, ctxErr
			}
			return FetchResult{}, ctxErr
		}

		c.logger.Debug("fetching order details", "orderID", summary.ID)

		order, err := c.fetchOrderDetails(ctx, summary.ID, parser)
		if err != nil {
			if fatalErr := fatalFetchError(ctx, err); fatalErr != nil {
				if includeSummaryFallback {
					return FetchResult{Orders: orders}, fatalErr
				}
				return FetchResult{}, fatalErr
			}
			c.logger.Warn("failed to fetch order details",
				"orderID", summary.ID,
				"error", err,
			)
			if includeSummaryFallback {
				// Use summary data as fallback for legacy FetchOrders callers
				orders = append(orders, &Order{
					ID:    summary.ID,
					Date:  summary.Date,
					Total: summary.Total,
				})
				continue
			}
			partialErrors = append(partialErrors, fmt.Errorf("order %s: %w", summary.ID, err))
			continue
		}

		// Fill in date from summary if not parsed from details
		if order.Date.IsZero() {
			order.Date = summary.Date
		}

		orders = append(orders, order)
	}

	if !includeSummaryFallback && len(orders) == 0 && len(partialErrors) > 0 {
		return FetchResult{}, fmt.Errorf("failed to fetch Amazon orders (%d failed): %w", len(partialErrors), errors.Join(partialErrors...))
	}

	return FetchResult{Orders: orders, PartialErrors: partialErrors}, nil
}

// FetchOrder fetches a single order by ID
func (c *Client) FetchOrder(ctx context.Context, orderID string) (*Order, error) {
	parser := NewParser()
	return c.fetchOrderDetails(ctx, orderID, parser)
}

// fetchOrderSummaries fetches order list pages and returns summaries plus any
// non-fatal per-year pagination errors.
func (c *Client) fetchOrderSummaries(ctx context.Context, opts FetchOptions) ([]*OrderSummary, []error, error) {
	parser := NewParser()
	var allSummaries []*OrderSummary
	var partialErrors []error

	// Determine which years to fetch
	years := c.determineYears(opts)

	for _, year := range years {
		if ctxErr := ctx.Err(); ctxErr != nil {
			return allSummaries, partialErrors, ctxErr
		}

		yearOpts := opts
		if opts.MaxOrders > 0 {
			yearOpts.MaxOrders = opts.MaxOrders - len(allSummaries)
		}

		summaries, err := c.fetchYearOrders(ctx, year, parser, yearOpts)
		var fatalErr error
		if err != nil {
			fatalErr = fatalFetchError(ctx, err)
		}

		// Preserve already date-filtered summaries from earlier pages when a
		// later page fails with a non-fatal error.
		if fatalErr == nil {
			allSummaries = append(allSummaries, summaries...)
		}

		if err != nil {
			if fatalErr != nil {
				return allSummaries, partialErrors, fatalErr
			}
			c.logger.Warn("failed to fetch orders for year",
				"year", year,
				"error", err,
			)
			partialErrors = append(partialErrors, err)
		}

		// Check if we have enough orders
		if opts.MaxOrders > 0 && len(allSummaries) >= opts.MaxOrders {
			allSummaries = allSummaries[:opts.MaxOrders]
			break
		}
	}

	return allSummaries, partialErrors, nil
}

// determineYears returns the list of years to fetch based on options
func (c *Client) determineYears(opts FetchOptions) []int {
	if opts.Year > 0 {
		return []int{opts.Year}
	}

	currentYear := time.Now().Year()

	// If date range is specified, calculate years in range
	if !opts.StartDate.IsZero() && !opts.EndDate.IsZero() {
		startYear := opts.StartDate.Year()
		endYear := opts.EndDate.Year()

		var years []int
		for y := endYear; y >= startYear; y-- {
			years = append(years, y)
		}
		return years
	}

	// Default: current year only
	if !opts.EndDate.IsZero() {
		return []int{opts.EndDate.Year()}
	}

	return []int{currentYear}
}

// isWithinDateRange checks if a date is within the specified range
func (c *Client) isWithinDateRange(date time.Time, opts FetchOptions) bool {
	if date.IsZero() {
		return true // Include orders with unknown dates
	}

	if !opts.StartDate.IsZero() && date.Before(opts.StartDate) {
		return false
	}

	if !opts.EndDate.IsZero() && date.After(opts.EndDate) {
		return false
	}

	return true
}

// fetchYearOrders fetches all orders for a specific year
func (c *Client) fetchYearOrders(ctx context.Context, year int, parser *Parser, opts FetchOptions) ([]*OrderSummary, error) {
	var allSummaries []*OrderSummary
	startIndex := 0
	pageSize := 10 // Amazon typically shows 10 orders per page

	for {
		if ctxErr := ctx.Err(); ctxErr != nil {
			return allSummaries, ctxErr
		}

		// Build URL with pagination
		orderURL := c.buildOrderListURL(year, startIndex)

		c.logger.Debug("fetching order list page",
			"year", year,
			"startIndex", startIndex,
			"url", orderURL,
		)

		doc, err := c.getDocument(ctx, orderURL)
		if err != nil {
			return allSummaries, fmt.Errorf("failed to fetch orders for year %d (startIndex %d): %w", year, startIndex, err)
		}

		summaries := parser.parseOrderListDoc(doc)

		// No more orders found
		if len(summaries) == 0 {
			break
		}

		// Filter before checking MaxOrders so out-of-range summaries on early
		// pages do not stop pagination prematurely.
		for _, s := range summaries {
			if c.isWithinDateRange(s.Date, opts) {
				allSummaries = append(allSummaries, s)
			}
		}

		// Check if we've hit the limit
		if opts.MaxOrders > 0 && len(allSummaries) >= opts.MaxOrders {
			break
		}

		// Check if we got a full page (more pages likely available)
		if len(summaries) < pageSize {
			break
		}

		startIndex += pageSize
	}

	return allSummaries, nil
}

// buildOrderListURL builds the URL for the order list page
func (c *Client) buildOrderListURL(year int, startIndex int) string {
	u, _ := url.Parse(ordersURL)
	q := u.Query()
	q.Set("timeFilter", fmt.Sprintf("year-%d", year))
	if startIndex > 0 {
		q.Set("startIndex", strconv.Itoa(startIndex))
	}
	u.RawQuery = q.Encode()
	return u.String()
}

// fetchOrderDetails fetches and parses a single order's details
func (c *Client) fetchOrderDetails(ctx context.Context, orderID string, parser *Parser) (*Order, error) {
	u, _ := url.Parse(orderDetailsURL)
	q := u.Query()
	q.Set("orderID", orderID)
	u.RawQuery = q.Encode()

	doc, err := c.getDocument(ctx, u.String())
	if err != nil {
		return nil, fmt.Errorf("failed to fetch order details: %w", err)
	}

	order := parser.parseOrderDetailsDoc(doc)

	// The printable summary page can contain other orderID links; the requested
	// order ID is the reliable identity for this fetch.
	order.ID = orderID

	return order, nil
}

// GetOrderYears returns the list of years that have orders
func (c *Client) GetOrderYears(ctx context.Context) ([]int, error) {
	// Fetch and validate the order list page
	if _, err := c.getDocument(ctx, ordersURL); err != nil {
		return nil, fmt.Errorf("failed to fetch orders page: %w", err)
	}

	// For now, return reasonable defaults
	// Could enhance to parse the year dropdown from the page
	currentYear := time.Now().Year()
	years := make([]int, 0, 5)
	for y := currentYear; y >= currentYear-4; y-- {
		years = append(years, y)
	}

	return years, nil
}

// FetchTransactions fetches payment transactions for an order
// This returns the actual charges made to payment methods
func (c *Client) FetchTransactions(ctx context.Context, orderID string) ([]*Transaction, error) {
	parser := NewParser()

	// Build transactions URL
	u, _ := url.Parse(transactionsURL)
	q := u.Query()
	q.Set("transactionTag", orderID)
	u.RawQuery = q.Encode()

	c.logger.Debug("fetching transactions", "orderID", orderID, "url", u.String())

	doc, err := c.getDocument(ctx, u.String())
	if err != nil {
		return nil, fmt.Errorf("failed to fetch transactions: %w", err)
	}

	transactions := parser.parseTransactionsDoc(doc)

	// Ensure order ID is set on all transactions
	for _, tx := range transactions {
		if tx.OrderID == "" {
			tx.OrderID = orderID
		}
	}

	c.logger.Debug("parsed transactions", "orderID", orderID, "count", len(transactions))

	return transactions, nil
}

// FetchOrderWithTransactions fetches an order with its payment transactions
func (c *Client) FetchOrderWithTransactions(ctx context.Context, orderID string) (*Order, []*Transaction, error) {
	parser := NewParser()

	// Fetch order details
	order, err := c.fetchOrderDetails(ctx, orderID, parser)
	if err != nil {
		return nil, nil, fmt.Errorf("failed to fetch order: %w", err)
	}

	// Fetch transactions
	transactions, err := c.FetchTransactions(ctx, orderID)
	if err != nil {
		if fatalErr := fatalFetchError(ctx, err); fatalErr != nil {
			return nil, nil, fatalErr
		}
		c.logger.Warn("failed to fetch transactions", "orderID", orderID, "error", err)
		// Return order without transactions if transaction fetch fails
		return order, nil, nil
	}

	return order, transactions, nil
}

// FetchAllTransactions fetches transactions for multiple orders
func (c *Client) FetchAllTransactions(ctx context.Context, orderIDs []string) (map[string][]*Transaction, error) {
	result := make(map[string][]*Transaction)

	for _, orderID := range orderIDs {
		select {
		case <-ctx.Done():
			return result, ctx.Err()
		default:
		}

		transactions, err := c.FetchTransactions(ctx, orderID)
		if err != nil {
			if fatalErr := fatalFetchError(ctx, err); fatalErr != nil {
				return result, fatalErr
			}
			c.logger.Warn("failed to fetch transactions for order",
				"orderID", orderID,
				"error", err,
			)
			continue
		}

		result[orderID] = transactions
	}

	return result, nil
}
