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
	itemTitleSelector      = "[data-component='itemTitle']"
	itemActionSelector     = "[data-component='itemConnections']"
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
			} else if boxes := shipmentBoxes(group); boxes != nil {
				sections = boxes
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
	namePriority := make(map[*OrderItem]int)
	var items []*OrderItem
	section.Find("a[href*='/dp/'], a[href*='asin=']").Each(func(_ int, link *goquery.Selection) {
		if link.HasClass("a-button-text") || link.ParentsUntilSelection(section).Filter(itemActionSelector).Length() > 0 {
			return
		}
		href := link.AttrOr("href", "")
		asin := extractASINFromURL(href)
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
			priority := 1
			if link.ParentsUntilSelection(row).Filter(itemTitleSelector).Length() > 0 {
				priority = 3
			} else if strings.Contains(href, "/dp/") {
				priority = 2
			}
			if item.Name == "" || priority > namePriority[item] {
				item.Name = name
				namePriority[item] = priority
			}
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
	statusPrefix     = regexp.MustCompile(`(?i)^(now arriving|now expected|arriving|expected|out for delivery|shipped|delivered)\b`)
	previousEstimate = regexp.MustCompile(`(?i)\b(previously|previous|originally|original|was)\b`)
	revisedEstimate  = regexp.MustCompile(`(?i)\bnow (?:arriving|expected)\b`)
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
	case "arriving", "now arriving", "expected", "now expected":
		s.Status = ShipmentExpected
		s.EstimatedStart, s.EstimatedEnd = estimatedDays(date, reference)
	}
}

// shipmentBoxes splits a shipments wrapper that contains multiple distinct
// shipmentStatus boxes without shipmentsLeftGrid containers, preserving any
// sibling purchasedItems blocks outside those boxes.
func shipmentBoxes(group *goquery.Selection) *goquery.Selection {
	statuses := outermost(group, shipmentStatusSelector)
	if statuses.Length() < 2 {
		return nil
	}
	boxes := make(map[*html.Node]bool)
	statuses.Each(func(_ int, status *goquery.Selection) {
		var box *html.Node
		status.ParentsUntilSelection(group).Each(func(_ int, ancestor *goquery.Selection) {
			if ancestor.Find(shipmentStatusSelector).Length() == 1 {
				box = ancestor.Get(0)
			}
		})
		if box != nil {
			boxes[box] = true
		}
	})
	if len(boxes) < 2 {
		return nil
	}
	keep := make(map[*html.Node]bool, len(boxes))
	for node := range boxes {
		keep[node] = true
	}
	outermost(group, purchasedSelector).Each(func(_ int, purchased *goquery.Selection) {
		insideBox := false
		purchased.ParentsUntilSelection(group).Each(func(_ int, ancestor *goquery.Selection) {
			if boxes[ancestor.Get(0)] {
				insideBox = true
			}
		})
		if !insideBox {
			keep[purchased.Get(0)] = true
		}
	})
	return group.Find("*").FilterFunction(func(_ int, node *goquery.Selection) bool {
		return keep[node.Get(0)]
	})
}

// headingText extracts normalized text from a selection, inserting spaces
// between adjacent elements (such as Amazon's adjacent status/date spans)
// without breaking punctuation or including script/style text.
func headingText(s *goquery.Selection) string {
	var b strings.Builder
	var walk func(*html.Node)
	walk = func(n *html.Node) {
		if n.Type == html.ElementNode && (n.Data == "script" || n.Data == "style") {
			return
		}
		if n.Type == html.TextNode {
			if part := strings.Join(strings.Fields(n.Data), " "); part != "" {
				if b.Len() > 0 && !startsWithClosingPunct(part) && !endsWithOpeningPunct(b.String()) {
					b.WriteByte(' ')
				}
				b.WriteString(part)
			}
			return
		}
		for c := n.FirstChild; c != nil; c = c.NextSibling {
			walk(c)
		}
	}
	for _, n := range s.Nodes {
		walk(n)
	}
	return b.String()
}

func startsWithClosingPunct(s string) bool {
	return strings.HasPrefix(s, ",") || strings.HasPrefix(s, ".") ||
		strings.HasPrefix(s, ":") || strings.HasPrefix(s, ";") ||
		strings.HasPrefix(s, ")") || strings.HasPrefix(s, "]")
}

func endsWithOpeningPunct(s string) bool {
	return strings.HasSuffix(s, "(") || strings.HasSuffix(s, "[")
}
