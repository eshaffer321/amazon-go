package amazon

import (
	"regexp"
	"strings"
	"time"

	"github.com/PuerkitoBio/goquery"
	"golang.org/x/net/html"
)

const (
	shipmentsSelector      = "[data-component='shipments']"
	leftGridSelector       = "[data-component='shipmentsLeftGrid']"
	shipmentStatusSelector = "[data-component='shipmentStatus']"
	purchasedSelector      = "[data-component='purchasedItems']"
)

// outermost returns matching containers in document order without visiting
// both a wrapper and its nested content as separate lines or shipments.
func outermost(root *goquery.Selection, selector string) *goquery.Selection {
	return root.Find(selector).FilterFunction(func(_ int, node *goquery.Selection) bool {
		return node.ParentsUntilSelection(root).Filter(selector).Length() == 0
	})
}

func (p *Parser) parseShipmentItems(doc *goquery.Document, order *Order, placed, reference time.Time) {
	reference = reference.UTC().Truncate(24 * time.Hour)
	const parts = leftGridSelector + ", " + purchasedSelector
	outermost(doc.Selection, shipmentsSelector+", "+parts).Each(func(_ int, group *goquery.Selection) {
		// A single grid may have image and title in sibling panels. Multiple
		// shipment grids must stay independent, including any unassigned rows.
		sections := group
		if group.Is(shipmentsSelector) {
			children := outermost(group, parts)
			if children.Length() > 1 && children.Is(leftGridSelector) {
				sections = children
			}
		}
		sections.Each(func(_ int, section *goquery.Selection) {
			if section.Is(purchasedSelector) {
				order.Items = append(order.Items, purchasedLines(section)...)
				return
			}
			var shipment Shipment
			status := section.Find(shipmentStatusSelector).First()
			shipment.readStatus(status, placed, reference)
			shipment.Items = purchasedLines(section)
			if len(shipment.Items) > 0 || status.Length() > 0 {
				order.Shipments = append(order.Shipments, shipment)
				order.Items = append(order.Items, shipment.Items...)
			}
		})
	})
}

func purchasedLines(section *goquery.Selection) []*OrderItem {
	// Walk all product links in order. A partially recognized layout can
	// contain both grid rows and standalone lines in the same shipment.
	const grids = ".a-fixed-left-grid, .a-fixed-left-grid-inner"
	type lineGroup struct {
		row    *goquery.Selection
		byASIN map[string]*OrderItem
	}
	groups := make(map[*html.Node]*lineGroup)
	var items []*OrderItem
	section.Find("a[href*='/dp/'], a[href*='asin=']").Each(func(_ int, link *goquery.Selection) {
		asin := extractASINFromURL(link.AttrOr("href", ""))
		if asin == "" {
			return
		}
		container := link.ParentsUntilSelection(section).Filter(purchasedSelector).First()
		if container.Length() == 0 {
			container = section
		}
		row := link.ParentsUntilSelection(container).Filter(grids).Last()
		if row.Length() == 0 {
			row = container
		}
		key := row.Get(0)
		group := groups[key]
		if group == nil {
			group = &lineGroup{row: row, byASIN: make(map[string]*OrderItem)}
			groups[key] = group
		}
		item := group.byASIN[asin]
		if item == nil {
			item = &OrderItem{ASIN: asin, Quantity: 1}
			group.byASIN[asin] = item
			items = append(items, item)
		}
		if name := normalizedText(link); name != "" {
			item.Name = name
		}
	})
	for _, group := range groups {
		// Unwrapped links must never inherit a neighboring row's price.
		if len(group.byASIN) != 1 {
			continue
		}
		if !group.row.Is(grids) && group.row.Find(grids+", "+purchasedSelector).Length() > 0 {
			continue
		}
		for _, item := range group.byASIN {
			readLinePrice(group.row, item)
		}
	}
	return items
}

func readLinePrice(row *goquery.Selection, item *OrderItem) {
	price := row.Find("[data-component='unitPrice']").First()
	value := price.Find(".a-offscreen").First().Text()
	if value == "" {
		value = price.Find(".a-price").Text()
	}
	item.UnitPrice = parsePrice(value)
	qty := parseQuantity(row.Find("[data-component='quantity']").First().Text())
	if qty == 0 {
		qty = parseQuantity(row.Find(".od-item-view-qty").First().Text())
	}
	if qty > 0 {
		item.Quantity = qty
	}
	item.Price = item.UnitPrice * item.Quantity
}

var (
	statusPrefix     = regexp.MustCompile(`(?i)^(now arriving|arriving|out for delivery|shipped|delivered)\b`)
	previousEstimate = regexp.MustCompile(`(?i)\b(previously|previous|originally|original|was)\b`)
	revisedEstimate  = regexp.MustCompile(`(?i)\bnow arriving\b`)
)

func (s *Shipment) readStatus(status *goquery.Selection, ordered, reference time.Time) {
	heading := status.Find("h1,h2,h3,h4,h5,h6")
	if heading.Length() == 0 {
		heading = status
	}
	s.StatusText = headingText(heading)
	// A wholly struck heading is historical only. Keep its original
	// wording but derive neither a current status nor dates from it.
	const struck = "s,del,strike,.a-text-strike,.a-text-strikethrough,[style*='line-through']"
	if status.Is(struck) {
		return
	}
	current := heading.FilterFunction(func(_ int, node *goquery.Selection) bool {
		return !node.Is(struck) && !node.ParentsUntilSelection(status).Is(struck)
	}).Clone()
	current.Find(struck).Remove()
	text := headingText(current)
	if revised := revisedEstimate.FindStringIndex(text); revised != nil {
		text = text[revised[0]:]
	}
	if old := previousEstimate.FindStringIndex(text); old != nil {
		text = strings.TrimSpace(text[:old[0]])
	}
	prefix := statusPrefix.FindString(text)
	date := strings.TrimSpace(strings.TrimPrefix(text, prefix))
	switch strings.ToLower(prefix) {
	case "delivered":
		s.Status = ShipmentDelivered
		s.DeliveredOn = deliveryDay(date, ordered, reference)
	case "out for delivery":
		s.Status = ShipmentOutForDelivery
		s.EstimatedStart, s.EstimatedEnd = estimatedDays(date, reference)
	case "shipped":
		s.Status = ShipmentShipped
	case "arriving", "now arriving":
		s.Status = ShipmentExpected
		s.EstimatedStart, s.EstimatedEnd = estimatedDays(date, reference)
	}
}

// Amazon often puts the label and date in adjacent spans without a space.
func headingText(heading *goquery.Selection) string {
	var parts []string
	heading.Contents().Each(func(_ int, child *goquery.Selection) {
		if child.Contents().Length() > 0 {
			parts = append(parts, headingText(child))
		} else {
			parts = append(parts, child.Text())
		}
	})
	return strings.Join(strings.Fields(strings.Join(parts, " ")), " ")
}
