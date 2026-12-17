package amazon

import (
	"context"
	"net/http"
	"slices"
	"testing"
	"time"
)

func TestClientFetchShipmentDetails(t *testing.T) {
	const (
		orderID    = "111-1111111-1111111"
		listPath   = "/gp/css/order-history"
		detailPath = "/gp/css/summary/print.html"
		listHTML   = `<div class="js-order-card">
			<a href="` + detailPath + `?orderID=` + orderID + `">Order details</a>
			<div>Order placed December 20, 2026</div>
		</div>`
		detailHTML = `<div>Order placed December 20, 2026</div>
			<div data-component="shipments">
				<div data-component="shipmentsLeftGrid">
					<div data-component="shipmentStatus">
						<h4 class="od-status-message"><span>Delivered</span><span>December 24, 2026</span></h4>
					</div>
					<div data-component="purchasedItems">
						<div data-component="itemTitle"><a href="/dp/B000000001">Test Widget</a></div>
					</div>
				</div>
			</div>`
	)

	for _, tc := range []struct {
		name      string
		single    bool
		details   bool
		wantPaths []string
	}{
		{"FetchOrder", true, true, []string{detailPath}},
		{"FetchOrders with details", false, true, []string{listPath, detailPath}},
		{"FetchOrders summaries", false, false, []string{listPath}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var paths []string
			restore := replaceDefaultTransport(roundTripFunc(func(req *http.Request) (*http.Response, error) {
				paths = append(paths, req.URL.Path)
				switch req.URL.Path {
				case listPath:
					return htmlResponse(req, http.StatusOK, listHTML), nil
				case detailPath:
					if got := req.URL.Query().Get("orderID"); got != orderID {
						t.Errorf("requested orderID = %q, want %q", got, orderID)
					}
					return htmlResponse(req, http.StatusOK, detailHTML), nil
				default:
					return htmlResponse(req, http.StatusNotFound, ""), nil
				}
			}))
			t.Cleanup(restore)

			client, _ := newTestClient(t, false)
			ctx := context.Background()
			var order *Order
			if tc.single {
				var err error
				order, err = client.FetchOrder(ctx, orderID)
				if err != nil {
					t.Fatal(err)
				}
			} else {
				orders, err := client.FetchOrders(ctx, FetchOptions{Year: 2026, IncludeDetails: tc.details})
				if err != nil {
					t.Fatal(err)
				}
				if len(orders) != 1 {
					t.Fatalf("got %d orders, want 1", len(orders))
				}
				order = orders[0]
			}

			if !slices.Equal(paths, tc.wantPaths) {
				t.Errorf("request paths = %v, want %v", paths, tc.wantPaths)
			}
			if order == nil || order.ID != orderID {
				t.Fatalf("got order %#v, want ID %q", order, orderID)
			}
			if !tc.details {
				if len(order.Shipments) != 0 {
					t.Errorf("summary unexpectedly has shipments: %+v", order.Shipments)
				}
				return
			}
			if len(order.Shipments) != 1 {
				t.Fatalf("got %d shipments, want 1", len(order.Shipments))
			}
			shipment := order.Shipments[0]
			wantDate := time.Date(2026, time.December, 24, 0, 0, 0, 0, time.UTC)
			if shipment.Status != ShipmentDelivered || shipment.DeliveredOn == nil || *shipment.DeliveredOn != wantDate {
				t.Errorf("got shipment %+v, want delivered on %v", shipment, wantDate)
			}
			if len(shipment.Items) != 1 || shipment.Items[0].ASIN != "B000000001" {
				t.Errorf("unexpected shipment items: %+v", shipment.Items)
			}
		})
	}
}

func TestClientFetchOrdersUsesSummaryDateForYearlessDelivery(t *testing.T) {
	const (
		orderID    = "111-2222222-3333333"
		listPath   = "/gp/css/order-history"
		detailPath = "/gp/css/summary/print.html"
	)
	nowUTC := time.Now().UTC().Truncate(24 * time.Hour)
	ordered := nowUTC.AddDate(0, 0, -5)
	delivered := nowUTC.AddDate(0, 0, -2)

	listHTML := `<div class="js-order-card">
		<a href="` + detailPath + `?orderID=` + orderID + `">Order details</a>
		<div>Order placed ` + ordered.Format("January 2, 2006") + `</div>
	</div>`
	detailHTML := `<div data-component="shipments">
		<div data-component="shipmentsLeftGrid">
			<div data-component="shipmentStatus">
				<h4><span>Delivered</span><span>` + delivered.Format("January 2") + `</span></h4>
			</div>
			<div data-component="purchasedItems">
				<div data-component="itemTitle"><a href="/dp/B000000001">Test Widget</a></div>
			</div>
		</div>
	</div>`

	restore := replaceDefaultTransport(roundTripFunc(func(req *http.Request) (*http.Response, error) {
		switch req.URL.Path {
		case listPath:
			return htmlResponse(req, http.StatusOK, listHTML), nil
		case detailPath:
			return htmlResponse(req, http.StatusOK, detailHTML), nil
		default:
			return htmlResponse(req, http.StatusNotFound, ""), nil
		}
	}))
	t.Cleanup(restore)

	client, _ := newTestClient(t, false)
	orders, err := client.FetchOrders(context.Background(), FetchOptions{Year: ordered.Year(), IncludeDetails: true})
	if err != nil {
		t.Fatal(err)
	}
	if len(orders) != 1 || len(orders[0].Shipments) != 1 {
		t.Fatalf("got orders %+v, want 1 order with 1 shipment", orders)
	}
	shipment := orders[0].Shipments[0]
	if shipment.Status != ShipmentDelivered || shipment.DeliveredOn == nil || !shipment.DeliveredOn.Equal(delivered) {
		t.Fatalf("got shipment %+v, want DeliveredOn %v", shipment, delivered)
	}
}

func TestClientFetchOrdersDoesNotAnchorDeliveryOnUnlabeledSummaryDate(t *testing.T) {
	const (
		orderID    = "111-3333333-4444444"
		listPath   = "/gp/css/order-history"
		detailPath = "/gp/css/summary/print.html"
	)
	nowUTC := time.Now().UTC().Truncate(24 * time.Hour)
	unlabeled := nowUTC.AddDate(0, 0, -5)
	delivered := nowUTC.AddDate(0, 0, -2)

	listHTML := `<div class="js-order-card">
		<a href="` + detailPath + `?orderID=` + orderID + `">Order details</a>
		<div>Return deadline ` + unlabeled.Format("January 2, 2006") + `</div>
	</div>`
	detailHTML := `<div data-component="shipments">
		<div data-component="shipmentsLeftGrid">
			<div data-component="shipmentStatus">
				<h4><span>Delivered</span><span>` + delivered.Format("January 2") + `</span></h4>
			</div>
			<div data-component="purchasedItems">
				<div data-component="itemTitle"><a href="/dp/B000000001">Test Widget</a></div>
			</div>
		</div>
	</div>`

	restore := replaceDefaultTransport(roundTripFunc(func(req *http.Request) (*http.Response, error) {
		switch req.URL.Path {
		case listPath:
			return htmlResponse(req, http.StatusOK, listHTML), nil
		case detailPath:
			return htmlResponse(req, http.StatusOK, detailHTML), nil
		default:
			return htmlResponse(req, http.StatusNotFound, ""), nil
		}
	}))
	t.Cleanup(restore)

	client, _ := newTestClient(t, false)
	orders, err := client.FetchOrders(context.Background(), FetchOptions{Year: unlabeled.Year(), IncludeDetails: true})
	if err != nil {
		t.Fatal(err)
	}
	if len(orders) != 1 || len(orders[0].Shipments) != 1 {
		t.Fatalf("got orders %+v, want 1 order with 1 shipment", orders)
	}
	if orders[0].Date.IsZero() {
		t.Fatalf("expected legacy summary date fallback on Order.Date")
	}
	if orders[0].Shipments[0].DeliveredOn != nil {
		t.Fatalf("unlabeled summary date anchored DeliveredOn: %+v", orders[0].Shipments[0])
	}
}
