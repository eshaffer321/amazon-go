package amazon

import (
	"strings"
	"testing"
	"time"

	"github.com/PuerkitoBio/goquery"
)

func TestShipmentDates(t *testing.T) {
	reference := time.Date(2026, 12, 30, 0, 0, 0, 0, time.UTC)
	ordered := reference.AddDate(0, 0, -10)
	for _, tc := range []struct {
		heading            string
		status             ShipmentStatus
		start, end, actual string
	}{
		{"Now arriving today 1 PM - 5 PM", ShipmentExpected, "2026-12-30", "2026-12-30", ""},
		{"Now arriving today 1:30 PM - 5:30 PM", ShipmentExpected, "2026-12-30", "2026-12-30", ""},
		{"Now arriving tomorrow 9:00 am – 11:00 am", ShipmentExpected, "2026-12-31", "2026-12-31", ""},
		{"Arriving tomorrow by 10 PM", ShipmentExpected, "2026-12-31", "2026-12-31", ""},
		{"Arriving today by 8:00 pm", ShipmentExpected, "2026-12-30", "2026-12-30", ""},
		{"Arriving Thursday, December 24, 2026", ShipmentExpected, "2026-12-24", "2026-12-24", ""},
		{"Arriving Thu, Dec 31 – Sat, Jan 2, 2027", ShipmentExpected, "2026-12-31", "2027-01-02", ""},
		{"Arriving Thursday", ShipmentExpected, "", "", ""},
		{"Now arriving today 9:00 AM - tomorrow 1:00 PM", ShipmentExpected, "", "", ""},
		{"Now arriving tomorrow <s>December 28, 2026</s>", ShipmentExpected, "2026-12-31", "2026-12-31", ""},
		{"Now arriving tomorrow Previously expected December 28, 2026", ShipmentExpected, "2026-12-31", "2026-12-31", ""},
		{"Previously expected December 28, 2026 Now arriving tomorrow", ShipmentExpected, "2026-12-31", "2026-12-31", ""},
		{"Now expected December 28, 2026", ShipmentExpected, "2026-12-28", "2026-12-28", ""},
		{"Previously expected December 24, 2026 Now expected January 2, 2027", ShipmentExpected, "2027-01-02", "2027-01-02", ""},
		{"Previously expected December 24, 2026", ShipmentUnknown, "", "", ""},
		{"Now arriving later <del>December 28, 2026</del>", ShipmentExpected, "", "", ""},
		{"Arriving December 31 – January 2, 2027", ShipmentExpected, "2026-12-31", "2027-01-02", ""},
		{"Arriving December 31 –January 2, 2027", ShipmentExpected, "2026-12-31", "2027-01-02", ""},
		{"Arriving today– tomorrow", ShipmentExpected, "2026-12-30", "2026-12-31", ""},
		{"Arriving November 28 – January 5, 2027", ShipmentExpected, "2026-11-28", "2027-01-05", ""},
		{"Arriving December 20 – February 3, 2027", ShipmentExpected, "2026-12-20", "2027-02-03", ""},
		{"Arriving Jan 2, 2027 - Jan 1, 2027", ShipmentExpected, "", "", ""},
		{"Arriving December 31", ShipmentExpected, "", "", ""},
		{"Arriving December 28, 2026", ShipmentExpected, "2026-12-28", "2026-12-28", ""},
		{"Out for delivery today", ShipmentOutForDelivery, "2026-12-30", "2026-12-30", ""},
		{"Out for delivery today by 10 PM", ShipmentOutForDelivery, "2026-12-30", "2026-12-30", ""},
		{"Shipped December 20, 2026", ShipmentShipped, "", "", ""},
		{"Delivered December 24", ShipmentDelivered, "", "", "2026-12-24"},
		{"Delivered Thu, Dec 24", ShipmentDelivered, "", "", "2026-12-24"},
		{"Delivered yesterday", ShipmentDelivered, "", "", "2026-12-29"},
		{"Delivered tomorrow", ShipmentDelivered, "", "", ""},
		{"Delivered December 19", ShipmentDelivered, "", "", ""},
		{"Delivered December 31", ShipmentDelivered, "", "", ""},
		{"Delivered December 30", ShipmentDelivered, "", "", "2026-12-30"},
		{"Delivered December 20", ShipmentDelivered, "", "", "2026-12-20"},
		{"Delivered February 30, 2026", ShipmentDelivered, "", "", ""},
		{"Not delivered", ShipmentUnknown, "", "", ""},
	} {
		t.Run(tc.heading, func(t *testing.T) {
			doc, err := goquery.NewDocumentFromReader(strings.NewReader("<div><h4>" + tc.heading + "</h4><p>Unrelated note</p></div>"))
			if err != nil {
				t.Fatal(err)
			}
			var s Shipment
			s.readStatus(doc.Find("div"), nil, ordered, reference)
			if s.Status != tc.status || s.StatusText != doc.Find("h4").Text() {
				t.Fatalf("unexpected status: %+v", s)
			}
			check := func(label string, got *time.Time, want string) {
				t.Helper()
				if want == "" && got == nil {
					return
				}
				if got == nil || got.Location() != time.UTC || got.Format(time.RFC3339) != want+"T00:00:00Z" {
					t.Errorf("%s: got %v, want %q", label, got, want)
				}
			}
			check("start", s.EstimatedStart, tc.start)
			check("end", s.EstimatedEnd, tc.end)
			check("actual", s.DeliveredOn, tc.actual)
		})
	}
}

func TestYearlessDeliveryRequiresUniqueDay(t *testing.T) {
	ref := time.Date(2026, 12, 30, 0, 0, 0, 0, time.UTC)
	for _, placed := range []time.Time{{}, ref.AddDate(-2, 0, 0)} {
		doc, err := goquery.NewDocumentFromReader(strings.NewReader("<h4>Delivered December 24</h4>"))
		if err != nil {
			t.Fatal(err)
		}
		var s Shipment
		s.readStatus(doc.Selection, nil, placed, ref)
		if s.StatusText != "Delivered December 24" || s.DeliveredOn != nil || s.Status != ShipmentDelivered {
			t.Fatalf("unexpected year inference: %+v", s)
		}
	}
	leap := deliveryDay("Feb 29", ref.AddDate(-3, 0, 0), ref)
	if leap == nil || leap.Format(time.DateOnly) != "2024-02-29" {
		t.Fatalf("leap day: %v", leap)
	}
}

func TestDeliveryOnlyDateStaysOffOrder(t *testing.T) {
	o, err := NewParser().ParseOrderDetails(strings.NewReader(`<div data-component="shipments"><div data-component="shipmentStatus">Delivered December 24, 2026</div></div>`))
	if err != nil {
		t.Fatal(err)
	}
	if !o.Date.IsZero() || len(o.Shipments) != 1 || o.Shipments[0].DeliveredOn == nil {
		t.Fatalf("unexpected dates: %+v", o)
	}
}

func TestRevisedHeading(t *testing.T) {
	doc, err := goquery.NewDocumentFromReader(strings.NewReader("<div><h4><s>Arriving today</s></h4><h4>Now arriving tomorrow</h4><p>Delivery instructions</p></div>"))
	if err != nil {
		t.Fatal(err)
	}
	var s Shipment
	ref := time.Date(2026, 12, 30, 0, 0, 0, 0, time.UTC)
	s.readStatus(doc.Find("div"), nil, time.Time{}, ref)
	if s.StatusText != "Arriving today Now arriving tomorrow" || s.Status != ShipmentExpected || s.EstimatedStart == nil || !s.EstimatedStart.Equal(ref.AddDate(0, 0, 1)) {
		t.Fatalf("revised heading: %+v", s)
	}
}

func TestStruckHeading(t *testing.T) {
	o, err := NewParser().ParseOrderDetails(strings.NewReader(`<div data-component="shipments"><div data-component="shipmentStatus"><s><h4>Arriving December 24, 2026</h4></s></div></div>`))
	if err != nil {
		t.Fatal(err)
	}
	if len(o.Shipments) != 1 {
		t.Fatalf("got %d shipments", len(o.Shipments))
	}
	s := o.Shipments[0]
	if s.StatusText != "Arriving December 24, 2026" || s.Status != ShipmentUnknown || s.EstimatedStart != nil || s.EstimatedEnd != nil {
		t.Fatalf("superseded heading: %+v", s)
	}
}

func TestUnrelatedDateCannotAnchorDelivery(t *testing.T) {
	ref := time.Date(2026, 12, 30, 0, 0, 0, 0, time.UTC)
	const html = `<div>Return deadline December 20, 2026</div><div data-component="shipments"><div data-component="shipmentStatus"><h4>Delivered December 24</h4></div></div>`
	doc, err := parseAndCheckAmazonPage(strings.NewReader(html))
	if err != nil {
		t.Fatal(err)
	}
	o := NewParser().parseOrderDetailsDoc(doc, time.Time{}, ref)
	if len(o.Shipments) != 1 || o.Shipments[0].DeliveredOn != nil {
		t.Fatal("inferred delivery year from unrelated date")
	}
}

func TestExplicitPlacementAnchorsDelivery(t *testing.T) {
	for _, placement := range []string{
		`<div data-component="orderDate">December 20, 2026</div>`,
		`<div>Order placed December 20, 2026</div>`,
		`<div>Order placed 2026-12-20</div>`,
		`<div>Order placed | Total</div><div>Order placed December 20, 2026</div>`,
	} {
		doc, err := parseAndCheckAmazonPage(strings.NewReader(`<div>Return deadline January 15, 2027</div> ` + placement + `
        <div data-component="shipments"><div data-component="shipmentStatus"><h4>Delivered December 24</h4></div></div>`))
		if err != nil {
			t.Fatal(err)
		}
		o := NewParser().parseOrderDetailsDoc(doc, time.Time{}, time.Date(2026, 12, 30, 0, 0, 0, 0, time.UTC))
		if o.Date.Format(time.DateOnly) != "2026-12-20" || len(o.Shipments) != 1 || o.Shipments[0].DeliveredOn == nil || o.Shipments[0].DeliveredOn.Format(time.DateOnly) != "2026-12-24" {
			t.Fatalf("unexpected placement or delivery: %+v", o)
		}
	}
}

func TestProductTitleCannotAnchorPlacementDate(t *testing.T) {
	ref := time.Date(2026, 12, 30, 0, 0, 0, 0, time.UTC)
	const html = `<div data-component="shipments">
		<div data-component="shipmentStatus"><h4>Delivered December 24</h4></div>
		<div data-component="purchasedItems">
			<div data-component="itemTitle"><a href="/dp/B000000001">Order Placed December 20, 2026 Planner</a></div>
		</div>
	</div>`
	doc, err := parseAndCheckAmazonPage(strings.NewReader(html))
	if err != nil {
		t.Fatal(err)
	}
	o := NewParser().parseOrderDetailsDoc(doc, time.Time{}, ref)
	if len(o.Shipments) != 1 || o.Shipments[0].DeliveredOn != nil {
		t.Fatalf("product title anchored delivery year: %+v", o)
	}
}

func TestRelativeDeliveryRespectsOrderBounds(t *testing.T) {
	ref := time.Date(2026, 12, 30, 0, 0, 0, 0, time.UTC)
	if got := deliveryDay("yesterday", ref, ref); got != nil {
		t.Fatalf("yesterday before order date should be nil, got %v", got)
	}
	if got := deliveryDay("tomorrow", ref.AddDate(0, 0, -5), ref); got != nil {
		t.Fatalf("tomorrow delivery should be nil, got %v", got)
	}
	if got := deliveryDay("today", ref, ref); got == nil || !got.Equal(ref) {
		t.Fatalf("today on order date should resolve to %v, got %v", ref, got)
	}
}

func TestStruckStatusWrapperIgnored(t *testing.T) {
	const html = `<div data-component="shipments"><s><div data-component="shipmentStatus"><h4>Arriving December 24, 2026</h4></div></s></div>`
	o, err := NewParser().ParseOrderDetails(strings.NewReader(html))
	if err != nil {
		t.Fatal(err)
	}
	if len(o.Shipments) != 1 {
		t.Fatalf("got %d shipments, want 1", len(o.Shipments))
	}
	s := o.Shipments[0]
	if s.StatusText != "Arriving December 24, 2026" || s.Status != ShipmentUnknown || s.EstimatedStart != nil || s.EstimatedEnd != nil {
		t.Fatalf("struck status wrapper published current estimate: %+v", s)
	}
}

func TestHeadingTextPreservesPunctuation(t *testing.T) {
	const html = `<div data-component="shipments"><div data-component="shipmentStatus"><h4><span>Delivered</span><span>December 24</span><span>, 2026</span></h4></div></div>`
	o, err := NewParser().ParseOrderDetails(strings.NewReader(html))
	if err != nil {
		t.Fatal(err)
	}
	if len(o.Shipments) != 1 {
		t.Fatalf("got %d shipments, want 1", len(o.Shipments))
	}
	s := o.Shipments[0]
	if s.StatusText != "Delivered December 24, 2026" || s.DeliveredOn == nil || s.DeliveredOn.Format(time.DateOnly) != "2026-12-24" {
		t.Fatalf("unexpected heading punctuation handling: %+v", s)
	}
}

func TestFallbackPlacedDateAnchorsYearlessDelivery(t *testing.T) {
	ref := time.Date(2026, 12, 30, 0, 0, 0, 0, time.UTC)
	placed := time.Date(2026, 12, 20, 0, 0, 0, 0, time.UTC)
	const html = `<div>Return deadline January 15, 2027</div><div data-component="shipments"><div data-component="shipmentStatus"><h4>Delivered December 24</h4></div></div>`
	doc, err := parseAndCheckAmazonPage(strings.NewReader(html))
	if err != nil {
		t.Fatal(err)
	}
	o := NewParser().parseOrderDetailsDoc(doc, placed, ref)
	if o.Date.Format(time.DateOnly) != "2026-12-20" || len(o.Shipments) != 1 || o.Shipments[0].DeliveredOn == nil || o.Shipments[0].DeliveredOn.Format(time.DateOnly) != "2026-12-24" {
		t.Fatalf("fallback placement did not take precedence over unrelated date: %+v", o)
	}
}
