package amazon

import (
	"regexp"
	"strings"
	"time"
)

// Shipment dates are calendar days. A caller supplies the same UTC midnight
// for all relative dates on one page.
func shipmentDay(text string, reference time.Time) *time.Time {
	switch strings.ToLower(text) {
	case "today":
		return &reference
	case "tomorrow":
		day := reference.AddDate(0, 0, 1)
		return &day
	case "yesterday":
		day := reference.AddDate(0, 0, -1)
		return &day
	}
	if day, err := parseAmazonDate(text); err == nil {
		return &day
	}
	return nil
}

func monthDay(text string) (time.Time, bool) {
	for _, layout := range []string{"January 2", "Jan 2"} {
		if day, err := time.Parse(layout, text); err == nil {
			return day, true
		}
	}
	return time.Time{}, false
}

func deliveryDay(text string, ordered, reference time.Time) *time.Time {
	if day := shipmentDay(text, reference); day != nil {
		return day
	}
	partial, ok := monthDay(text)
	if !ok || ordered.IsZero() {
		return nil
	}
	var match *time.Time
	for year := ordered.Year(); year <= reference.Year(); year++ {
		day := time.Date(year, partial.Month(), partial.Day(), 0, 0, 0, 0, time.UTC)
		// time.Date normalizes Feb 29 to March 1 in non-leap years.
		if day.Month() != partial.Month() || day.Before(ordered) || day.After(reference) {
			continue
		}
		if match != nil {
			return nil
		}
		match = &day
	}
	return match
}

const clockTime = `(?:0?[1-9]|1[0-2])(?::[0-5][0-9])? ?[AP]M`

var deliveryWindow = regexp.MustCompile(`(?i) ` + clockTime + ` *[-–—] *` + clockTime + `$`)
var rangeSeparator = regexp.MustCompile(`\s+[-–—]\s+|[–—]`)

func estimatedDays(text string, reference time.Time) (*time.Time, *time.Time) {
	// A trailing time window describes a single day. Preserve it in
	// StatusText, but keep its dash out of the calendar range parser.
	text = deliveryWindow.ReplaceAllString(text, "")
	parts := rangeSeparator.Split(text, 2)
	if len(parts) == 1 {
		day := shipmentDay(text, reference)
		return day, day
	}
	start, end := shipmentDay(parts[0], reference), shipmentDay(parts[1], reference)
	// A trailing year can anchor both endpoints, including a December
	// start immediately before a January end.
	if start == nil && end != nil {
		if partial, ok := monthDay(parts[0]); ok {
			year := end.Year()
			if partial.Month() == time.December && end.Month() == time.January {
				year--
			}
			day := time.Date(year, partial.Month(), partial.Day(), 0, 0, 0, 0, time.UTC)
			if day.Month() == partial.Month() {
				start = &day
			}
		}
	}
	if start == nil || end == nil || start.After(*end) {
		return nil, nil
	}
	return start, end
}
