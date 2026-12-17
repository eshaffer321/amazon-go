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

func TestItemConnectionsButtonDoesNotOverwriteTitle(t *testing.T) {
	const html = `<div data-component="shipments">
 <div data-component="shipmentsLeftGrid">
  <div data-component="shipmentStatus"><h4><span>Delivered</span><span>December 24, 2026</span></h4></div>
  <div data-component="purchasedItems">
   <div class="a-fixed-left-grid"><div class="a-fixed-left-grid-inner">
    <div data-component="itemImage"><a href="/dp/B09XV8WDY6"><img alt="Winter Hat Set"></a></div>
    <div data-component="itemTitle"><a href="/dp/B09XV8WDY6">Winter Hat Set</a></div>
    <div data-component="unitPrice"><span class="a-offscreen">$14.99</span></div>
    <div data-component="itemConnections">
     <a href="/your-orders/pop?orderId=114-9733092-9360267&amp;asin=B09XV8WDY6" class="a-button-text"> View your item </a>
    </div>
   </div></div>
  </div>
 </div>
</div>`
	o, err := NewParser().ParseOrderDetails(strings.NewReader(html))
	if err != nil {
		t.Fatal(err)
	}
	if len(o.Items) != 1 || len(o.Shipments) != 1 {
		t.Fatalf("got %d items and %d shipments, want 1 and 1", len(o.Items), len(o.Shipments))
	}
	item := o.Items[0]
	if item.Name != "Winter Hat Set" || item.ASIN != "B09XV8WDY6" || item.Price != 14.99 {
		t.Fatalf("unexpected item: %+v", item)
	}
	if o.Shipments[0].Status != ShipmentDelivered || o.Shipments[0].StatusText != "Delivered December 24, 2026" {
		t.Fatalf("unexpected shipment: %+v", o.Shipments[0])
	}
}

func TestShipmentBoxesWithoutLeftGridStaySeparate(t *testing.T) {
	const html = `<div data-component="shipments">
 <div class="a-box">
  <div data-component="shipmentStatus"><h4>Delivered December 24, 2026</h4></div>
  <div data-component="purchasedItems"><a href="/dp/B000000001">Delivered item</a></div>
 </div>
 <div class="a-box">
  <div data-component="shipmentStatus"><h4>Now expected December 28, 2026</h4></div>
  <div data-component="purchasedItems"><a href="/dp/B000000002">Expected item</a></div>
 </div>
 <div data-component="purchasedItems"><a href="/dp/B000000003">Unassigned item</a></div>
</div>`
	o, err := NewParser().ParseOrderDetails(strings.NewReader(html))
	if err != nil {
		t.Fatal(err)
	}
	if len(o.Shipments) != 2 || len(o.Items) != 3 {
		t.Fatalf("got %d shipments and %d items, want 2 and 3", len(o.Shipments), len(o.Items))
	}
	if o.Shipments[0].Status != ShipmentDelivered || len(o.Shipments[0].Items) != 1 || o.Shipments[0].Items[0].Name != "Delivered item" {
		t.Fatalf("unexpected first shipment: %+v", o.Shipments[0])
	}
	if o.Shipments[1].Status != ShipmentExpected || len(o.Shipments[1].Items) != 1 || o.Shipments[1].Items[0].Name != "Expected item" {
		t.Fatalf("unexpected second shipment: %+v", o.Shipments[1])
	}
	if o.Items[2].Name != "Unassigned item" {
		t.Fatalf("unexpected unassigned item: %+v", o.Items[2])
	}
}

func TestStandaloneLinkBetweenShipmentGridsPreserved(t *testing.T) {
	const html = `<div data-component="shipments">
 <div data-component="shipmentsLeftGrid">
  <div data-component="shipmentStatus"><h4>Delivered December 24, 2026</h4></div>
  <div data-component="purchasedItems"><a href="/dp/B000000001">First item</a><div data-component="unitPrice"><span class="a-price">$10.00</span></div></div>
 </div>
 <a href="/dp/B000000002">Standalone item</a>
 <div data-component="shipmentsLeftGrid">
  <div data-component="shipmentStatus"><h4>Arriving tomorrow</h4></div>
  <div data-component="purchasedItems"><a href="/dp/B000000003">Third item</a><div data-component="unitPrice"><span class="a-price">$15.00</span></div></div>
 </div>
</div>`
	o, err := NewParser().ParseOrderDetails(strings.NewReader(html))
	if err != nil {
		t.Fatal(err)
	}
	if len(o.Shipments) != 2 || len(o.Items) != 3 {
		t.Fatalf("got %d shipments and %d items, want 2 and 3", len(o.Shipments), len(o.Items))
	}
	if o.Items[2].Name != "Standalone item" || o.Items[2].ASIN != "B000000002" || o.Items[2].Price != 0 {
		t.Fatalf("unexpected standalone item: %+v", o.Items[2])
	}
}

func TestSingleStatusBoxSplitsFromOutsidePurchasedItems(t *testing.T) {
	const html = `<div data-component="shipments">
 <div class="a-box">
  <div data-component="shipmentStatus"><h4>Delivered December 24, 2026</h4></div>
  <div data-component="purchasedItems"><a href="/dp/B000000001">Delivered item</a></div>
 </div>
 <div data-component="purchasedItems"><a href="/dp/B000000002">Unassigned item</a></div>
</div>`
	o, err := NewParser().ParseOrderDetails(strings.NewReader(html))
	if err != nil {
		t.Fatal(err)
	}
	if len(o.Shipments) != 1 || len(o.Items) != 2 {
		t.Fatalf("got %d shipments and %d items, want 1 and 2", len(o.Shipments), len(o.Items))
	}
	if len(o.Shipments[0].Items) != 1 || o.Shipments[0].Items[0].Name != "Delivered item" || o.Items[1].Name != "Unassigned item" {
		t.Fatalf("unexpected grouping: shipments=%+v items=%+v", o.Shipments, o.Items)
	}
}

func TestHeaderOnlyStatusWrapperKeepsSiblingPurchasedItems(t *testing.T) {
	const html = `<div data-component="shipments">
 <div class="a-row"><div data-component="shipmentStatus"><h4>Delivered December 24, 2026</h4></div></div>
 <div data-component="purchasedItems"><a href="/dp/B000000001">Delivered item</a></div>
</div>`
	o, err := NewParser().ParseOrderDetails(strings.NewReader(html))
	if err != nil {
		t.Fatal(err)
	}
	if len(o.Shipments) != 1 || len(o.Shipments[0].Items) != 1 || o.Shipments[0].Items[0].Name != "Delivered item" {
		t.Fatalf("header-only status wrapper split sibling items: %+v", o.Shipments)
	}
}

func TestSharedGridWrapperKeepsNestedRowsSeparate(t *testing.T) {
	const html = `<div data-component="shipments"><div data-component="purchasedItems">
 <div class="a-fixed-left-grid">
  <div class="a-fixed-left-grid">
   <div class="a-fixed-left-grid-inner">
    <a href="/dp/B000000001">First line</a>
    <div data-component="unitPrice"><span class="a-offscreen">$10.00</span></div>
   </div>
  </div>
  <div class="a-fixed-left-grid">
   <div class="a-fixed-left-grid-inner">
    <a href="/dp/B000000001">Second line</a>
    <div data-component="unitPrice"><span class="a-offscreen">$12.00</span></div>
   </div>
  </div>
 </div>
</div></div>`
	o, err := NewParser().ParseOrderDetails(strings.NewReader(html))
	if err != nil {
		t.Fatal(err)
	}
	if len(o.Items) != 2 {
		t.Fatalf("got %d items, want 2", len(o.Items))
	}
	if o.Items[0] == o.Items[1] || o.Items[0].Name != "First line" || o.Items[0].Price != 10 || o.Items[1].Name != "Second line" || o.Items[1].Price != 12 {
		t.Fatalf("unexpected items: %+v, %+v", o.Items[0], o.Items[1])
	}
}

func TestLegacySummaryParsesSplitCurrencySpans(t *testing.T) {
	const html = `<html><body>
 <div>Order #114-9733092-9360267</div>
 <div>Order placed December 20, 2026</div>
 <div>Item(s) Subtotal: <span>$</span><span>32</span><span>.</span><span>99</span></div>
 <div>Shipping &amp; Handling: <span>$</span><span>1.00</span></div>
 <div>Estimated tax: <span>$</span><span>2.00</span></div>
 <div>Grand Total: <span>$</span><span>35</span><span>.</span><span>99</span></div>
 <a href="/dp/B000000001">Widget Item</a>
</body></html>`
	o, err := NewParser().ParseOrderDetails(strings.NewReader(html))
	if err != nil {
		t.Fatal(err)
	}
	if o.Subtotal != 32.99 || o.ShippingFees != 1 || o.Tax != 2 || o.Total != 35.99 {
		t.Fatalf("unexpected totals from split currency spans: %+v", o)
	}
}

func TestOuterGridDoesNotInheritNestedGridPriceOrQty(t *testing.T) {
	const html = `<div data-component="shipments"><div data-component="purchasedItems">
 <div class="a-fixed-left-grid">
  <a href="/dp/B000000001">Outer unpriced item</a>
  <div class="a-fixed-left-grid">
   <a href="/dp/B000000002">Nested priced item</a>
   <div class="od-item-view-qty">3</div>
   <div data-component="unitPrice"><span class="a-offscreen">$12.00</span></div>
  </div>
 </div>
</div></div>`
	o, err := NewParser().ParseOrderDetails(strings.NewReader(html))
	if err != nil {
		t.Fatal(err)
	}
	if len(o.Items) != 2 {
		t.Fatalf("got %d items, want 2", len(o.Items))
	}
	if o.Items[0].UnitPrice != 0 || o.Items[0].Price != 0 || o.Items[0].Quantity != 1 {
		t.Fatalf("outer item inherited nested price/qty: %+v", o.Items[0])
	}
	if o.Items[1].UnitPrice != 12 || o.Items[1].Quantity != 3 || o.Items[1].Price != 36 {
		t.Fatalf("nested item lost price/qty: %+v", o.Items[1])
	}
}

func TestSiblingTitleOnlyRowsKeepRepeatedASIN(t *testing.T) {
	const html = `<div data-component="shipments"><div data-component="purchasedItems">
 <div data-component="itemTitle"><a href="/dp/B000000001">First title</a></div>
 <div data-component="itemTitle"><a href="/dp/B000000001">Second title</a></div>
</div></div>`
	o, err := NewParser().ParseOrderDetails(strings.NewReader(html))
	if err != nil {
		t.Fatal(err)
	}
	if len(o.Items) != 2 || o.Items[0] == o.Items[1] || o.Items[0].Name != "First title" || o.Items[1].Name != "Second title" {
		t.Fatalf("collapsed sibling itemTitle rows: %+v", o.Items)
	}
}

func TestEnclosingPurchasedItemsWrapperDoesNotDuplicateBoxItems(t *testing.T) {
	const html = `<div data-component="shipments"><div data-component="purchasedItems">
 <div class="a-box">
  <div data-component="shipmentStatus"><h4>Delivered December 24, 2026</h4></div>
  <a href="/dp/B000000001">First item</a>
 </div>
 <div class="a-box">
  <div data-component="shipmentStatus"><h4>Arriving tomorrow</h4></div>
  <a href="/dp/B000000002">Second item</a>
 </div>
</div></div>`
	o, err := NewParser().ParseOrderDetails(strings.NewReader(html))
	if err != nil {
		t.Fatal(err)
	}
	if len(o.Shipments) != 2 || len(o.Items) != 2 {
		t.Fatalf("duplicated enclosing wrapper items: shipments=%d items=%d", len(o.Shipments), len(o.Items))
	}
	if o.Shipments[0].Items[0] != o.Items[0] || o.Shipments[1].Items[0] != o.Items[1] {
		t.Fatalf("unexpected shipment item pointers: %+v", o.Shipments)
	}
}

func TestNonGridRowsWithImagesKeepIdentityAndPricesSeparate(t *testing.T) {
	const html = `<div data-component="shipments"><div data-component="purchasedItems">
 <div class="item-row">
  <div data-component="itemImage"><a href="/dp/B000000001"><img alt="First"></a></div>
  <div data-component="itemTitle"><a href="/dp/B000000001">First copy</a></div>
  <div data-component="unitPrice"><span class="a-offscreen">$10.00</span></div>
 </div>
 <div class="item-row">
  <div data-component="itemImage"><a href="/dp/B000000001"><img alt="Second"></a></div>
  <div data-component="itemTitle"><a href="/dp/B000000001">Second copy</a></div>
  <div data-component="unitPrice"><span class="a-offscreen">$12.00</span></div>
 </div>
</div></div>`
	o, err := NewParser().ParseOrderDetails(strings.NewReader(html))
	if err != nil {
		t.Fatal(err)
	}
	if len(o.Items) != 2 {
		t.Fatalf("got %d items, want 2", len(o.Items))
	}
	if o.Items[0] == o.Items[1] || o.Items[0].Name != "First copy" || o.Items[0].Price != 10 || o.Items[1].Name != "Second copy" || o.Items[1].Price != 12 {
		t.Fatalf("unexpected non-grid items: %+v, %+v", o.Items[0], o.Items[1])
	}
}

func TestStruckBoxRootDoesNotPublishStatus(t *testing.T) {
	const html = `<div data-component="shipments">
 <div class="a-box a-text-strike">
  <div data-component="shipmentStatus"><h4>Arriving December 24, 2026</h4></div>
  <div data-component="purchasedItems"><a href="/dp/B000000001">First</a></div>
 </div>
 <div class="a-box">
  <div data-component="shipmentStatus"><h4>Arriving December 28, 2026</h4></div>
  <div data-component="purchasedItems"><a href="/dp/B000000002">Second</a></div>
 </div>
</div>`
	o, err := NewParser().ParseOrderDetails(strings.NewReader(html))
	if err != nil {
		t.Fatal(err)
	}
	if len(o.Shipments) != 2 {
		t.Fatalf("got %d shipments, want 2", len(o.Shipments))
	}
	if o.Shipments[0].Status != ShipmentUnknown || o.Shipments[0].EstimatedStart != nil || o.Shipments[0].StatusText != "Arriving December 24, 2026" {
		t.Fatalf("struck box root published status: %+v", o.Shipments[0])
	}
	if o.Shipments[1].Status != ShipmentExpected || o.Shipments[1].EstimatedStart == nil {
		t.Fatalf("second box should still parse: %+v", o.Shipments[1])
	}
}

func TestSingleGridDoesNotAssignStatusToSiblingStandaloneLink(t *testing.T) {
	const html = `<div data-component="shipments">
 <div data-component="shipmentsLeftGrid">
  <div data-component="shipmentStatus"><h4>Delivered December 24, 2026</h4></div>
  <div data-component="purchasedItems"><a href="/dp/B000000001">Delivered item</a></div>
 </div>
 <a href="/dp/B000000002">Standalone item</a>
</div>`
	o, err := NewParser().ParseOrderDetails(strings.NewReader(html))
	if err != nil {
		t.Fatal(err)
	}
	if len(o.Shipments) != 1 || len(o.Items) != 2 {
		t.Fatalf("got %d shipments and %d items, want 1 and 2", len(o.Shipments), len(o.Items))
	}
	if len(o.Shipments[0].Items) != 1 || o.Shipments[0].Items[0].Name != "Delivered item" || o.Items[1].Name != "Standalone item" {
		t.Fatalf("standalone link inherited grid status: shipments=%+v items=%+v", o.Shipments, o.Items)
	}
}
