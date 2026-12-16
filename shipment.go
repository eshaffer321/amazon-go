package amazon

import (
	"regexp"
	"strings"
	"time"

	"github.com/PuerkitoBio/goquery"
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
		return node.ParentsFiltered(selector).Length() == 0
	})
}

func (p *Parser) parseShipmentItems(doc *goquery.Document, order *Order) {
	reference := time.Now().UTC().Truncate(24 * time.Hour)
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
			shipment.readStatus(status, order.Date, reference)
			rows := section.Find(purchasedSelector)
			if rows.Length() == 0 {
				rows = section
			}
			rows.Each(func(_ int, row *goquery.Selection) {
				shipment.Items = append(shipment.Items, purchasedLines(row)...)
			})
			if len(shipment.Items) > 0 || status.Length() > 0 {
				order.Shipments = append(order.Shipments, shipment)
				order.Items = append(order.Items, shipment.Items...)
			}
		})
	})
}

func purchasedLines(section *goquery.Selection) []*OrderItem {
	rows := outermost(section, ".a-fixed-left-grid, .a-fixed-left-grid-inner")
	if rows.Length() == 0 {
		rows = section
	}

	var items []*OrderItem
	rows.Each(func(_ int, row *goquery.Selection) {
		// Image and title links can both point at the same purchased line.
		byASIN := make(map[string]*OrderItem)
		row.Find("a[href*='/dp/'], a[href*='asin=']").Each(func(_ int, link *goquery.Selection) {
			asin := extractASINFromURL(link.AttrOr("href", ""))
			if asin == "" {
				return
			}
			item := byASIN[asin]
			if item == nil {
				item = &OrderItem{ASIN: asin, Quantity: 1}
				byASIN[asin] = item
				items = append(items, item)
			}
			if name := normalizedText(link); name != "" {
				item.Name = name
			}
		})
		// Only use metadata that belongs unambiguously to this line.
		if len(byASIN) != 1 {
			return
		}
		item := items[len(items)-1]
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
	})
	return items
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
	current := heading.Clone()
	current.Find("s,del,strike,.a-text-strike,.a-text-strikethrough,[style*='line-through']").Remove()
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
