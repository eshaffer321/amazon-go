package amazon

import (
	"strings"
	"testing"
)

const splitOrder = `
<div data-component="shipments">
 <div data-component="shipmentsLeftGrid">
  <div data-component="shipmentStatus"><h4><span>Delivered</span><span>December 24, 2026</span></h4><div>Left outside</div></div>
  <div data-component="purchasedItems">
   <div class="a-fixed-left-grid-inner">
    <div data-component="itemImage"><a href="/dp/B000000001"><img></a><span class="od-item-view-qty">2</span></div>
    <div data-component="itemTitle"><a href="/dp/B000000001">First line</a></div>
    <div data-component="unitPrice"><span class="a-offscreen">$10.00</span></div>
   </div>
  </div>
 </div>
 <div data-component="shipmentsLeftGrid">
  <div data-component="shipmentStatus"><h4>Now arriving tomorrow</h4></div>
  <div data-component="purchasedItems">
   <div class="a-fixed-left-grid-inner">
    <a href="/dp/B000000001">Second line</a>
    <div data-component="unitPrice"><span class="a-price">$12.00</span></div>
   </div>
  </div>
 </div>
</div>
<div>Order placed December 20, 2026</div>
<div>Item(s) Subtotal: $32.00</div>
<div>Shipping: $1.00</div>
<div>Tax: $2.00</div>
<div>Grand Total: $35.00</div>`

func TestSplitOrderPreservesRepeatedASIN(t *testing.T) {
	order, err := NewParser().ParseOrderDetails(strings.NewReader(splitOrder))
	if err != nil {
		t.Fatal(err)
	}
	if len(order.GetItems()) != 2 {
		t.Fatalf("got %d lines, want 2", len(order.Items))
	}
	a, b := order.Items[0], order.Items[1]
	if a == b || a.ASIN != b.ASIN || a.Name != "First line" || b.Name != "Second line" || a.Quantity != 2 || a.UnitPrice != 10 || a.Price != 20 || b.Quantity != 1 || b.UnitPrice != 12 || b.Price != 12 {
		t.Fatalf("wrong item association: %+v, %+v", a, b)
	}
}

func TestShipmentGroups(t *testing.T) {
	order, err := NewParser().ParseOrderDetails(strings.NewReader(splitOrder))
	if err != nil {
		t.Fatal(err)
	}
	if len(order.Shipments) != 2 || len(order.Items) != 2 {
		t.Fatalf("got %d shipments and %d items", len(order.Shipments), len(order.Items))
	}
	for i, s := range order.Shipments {
		if len(s.Items) != 1 || s.Items[0] != order.Items[i] {
			t.Fatalf("shipment %d lost its purchased line", i)
		}
	}
	a, b := order.Shipments[0], order.Shipments[1]
	if a.Status != ShipmentDelivered || a.StatusText != "Delivered December 24, 2026" || b.Status != ShipmentExpected || b.StatusText != "Now arriving tomorrow" {
		t.Fatalf("unexpected headings: %+v", order.Shipments)
	}
	if order.Date.Format("2006-01-02") != "2026-12-20" || order.GetTotal() != 35 || order.GetFees() != 1 || order.GetTax() != 2 || order.GetSubtotal() != 32 {
		t.Fatalf("unexpected order summary: %+v", order)
	}
}

func TestUnassignedAndUnknownShipments(t *testing.T) {
	const html = `
    <div data-component="purchasedItems"><a href="/dp/B000000001">Unassigned item</a></div>
    <div data-component="shipments"><a href="/dp/B000000002">Delivered</a></div>
    <div data-component="shipmentsLeftGrid">
        <div data-component="shipmentStatus"><h4>Return complete</h4><span>Delivered December 24</span></div>
        <a href="/dp/B000000003">Last item</a>
    </div>`
	o, err := NewParser().ParseOrderDetails(strings.NewReader(html))
	if err != nil {
		t.Fatal(err)
	}
	if len(o.Shipments) != 2 || len(o.Items) != 3 || o.Items[0].Name != "Unassigned item" {
		t.Fatalf("unexpected groups: %+v", o)
	}
	for i, s := range o.Shipments {
		if s.Status != ShipmentUnknown || s.DeliveredOn != nil || len(s.Items) != 1 || s.Items[0] != o.Items[i+1] {
			t.Fatalf("unexpected shipment: %+v", s)
		}
	}
	if o.Shipments[1].StatusText != "Return complete" {
		t.Fatal(o.Shipments[1].StatusText)
	}
}

func TestMixedGridRows(t *testing.T) {
	const html = `<div data-component="shipments">
 <div data-component="shipmentsLeftGrid"><div data-component="purchasedItems">
 <div class="a-fixed-left-grid"><div class="a-fixed-left-grid-inner"><a href="/dp/B000000001">First item</a></div></div>
 <div class="a-fixed-left-grid"><a href="/dp/B000000001">Second item</a></div>
 </div></div>
 <div data-component="purchasedItems"><a href="/dp/B000000002">Unassigned</a></div>
 <div data-component="shipmentsLeftGrid"><a href="/dp/B000000003">Last item</a></div>
 </div>`
	o, err := NewParser().ParseOrderDetails(strings.NewReader(html))
	if err != nil {
		t.Fatal(err)
	}
	if len(o.Items) != 4 || len(o.Shipments) != 2 || len(o.Shipments[0].Items) != 2 || o.Items[1].Name != "Second item" || o.Items[2].Name != "Unassigned" || o.Shipments[1].Items[0] != o.Items[3] {
		t.Fatalf("got %d items in %+v", len(o.Items), o.Shipments)
	}
}

func TestStatusCannotSupplyShippingFee(t *testing.T) {
	const html = `<div data-component="shipments">
 <div data-component="shipmentStatus"><h4>Out for delivery</h4></div>
 <a href="/dp/B000000001">First item</a><div data-component="unitPrice"><span class="a-price">$12</span></div>
 </div>`
	o, err := NewParser().ParseOrderDetails(strings.NewReader(html))
	if err != nil {
		t.Fatal(err)
	}
	if o.ShippingFees != 0 {
		t.Fatalf("got spurious shipping fee %v", o.ShippingFees)
	}
}

func TestSingleGridKeepsUnassignedLineSeparate(t *testing.T) {
	const html = `<div data-component="shipments">
 <div data-component="shipmentsLeftGrid">
 <div data-component="shipmentStatus"><h4>Delivered</h4></div>
 <div data-component="purchasedItems"><a href="/dp/B000000001">Delivered item</a></div>
 </div>
 <div data-component="purchasedItems"><a href="/dp/B000000002">Unassigned item</a></div>
 </div>`
	o, err := NewParser().ParseOrderDetails(strings.NewReader(html))
	if err != nil {
		t.Fatal(err)
	}
	if len(o.Items) != 2 || len(o.Shipments) != 1 || len(o.Shipments[0].Items) != 1 || o.Shipments[0].Items[0] != o.Items[0] {
		t.Fatalf("unexpected groups: %+v", o)
	}
}

func TestPartialPurchasedLayout(t *testing.T) {
	const html = `<div data-component="shipments">
 <div data-component="purchasedItems">
 <div class="a-fixed-left-grid"><a href="/dp/B000000001">First item</a></div>
 <div data-component="itemTitle"><a href="/dp/B000000002">Second item</a></div>
 </div>
 <a href="/dp/B000000003">Third item</a>
 </div>`
	o, err := NewParser().ParseOrderDetails(strings.NewReader(html))
	if err != nil {
		t.Fatal(err)
	}
	if len(o.Items) != 3 || o.Items[1].Name != "Second item" || o.Items[2].Name != "Third item" {
		t.Fatalf("got %d items, want 3", len(o.Items))
	}
}

func TestPurchasedRowsWithinPageGrid(t *testing.T) {
	o, err := NewParser().ParseOrderDetails(strings.NewReader(`<div class="a-fixed-left-grid"><div data-component="shipments"><div data-component="purchasedItems">
 <div class="a-fixed-left-grid"><a href="/dp/B000000001">First line</a></div>
 <div class="a-fixed-left-grid"><a href="/dp/B000000001">Second line</a></div>
 </div></div></div>`))
	if err != nil {
		t.Fatal(err)
	}
	if len(o.Items) != 2 {
		t.Fatalf("got %d items, want 2", len(o.Items))
	}
}
