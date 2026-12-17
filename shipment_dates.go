package amazon

import (
	"regexp"
	"strings"
	"time"
)

var weekdayPrefix = regexp.MustCompile(`(?i)^(?:monday|tuesday|wednesday|thursday|friday|saturday|sunday|mon|tue|tues|wed|thu|thur|thurs|fri|sat|sun),?\s+`)

func normalizeDateText(text string) string {
	text = strings.TrimSpace(text)
	return strings.TrimSpace(weekdayPrefix.ReplaceAllString(text, ""))
}

func relativeDay(text string, reference time.Time) (*time.Time, bool) {
	switch strings.ToLower(normalizeDateText(text)) {
	case "today":
		day := reference
		return &day, true
	case "tomorrow":
		day := reference.AddDate(0, 0, 1)
		return &day, true
	case "yesterday":
		day := reference.AddDate(0, 0, -1)
		return &day, true
	default:
		return nil, false
	}
}

// Shipment dates are calendar days. A caller supplies the same UTC midnight
// for all relative dates on one page.
func shipmentDay(text string, reference time.Time) *time.Time {
	if day, ok := relativeDay(text, reference); ok {
		return day
	}
	if day, err := parseAmazonDate(normalizeDateText(text)); err == nil {
		return &day
	}
	return nil
}

func monthDay(text string) (time.Time, bool) {
	text = normalizeDateText(text)
	for _, layout := range []string{"January 2", "Jan 2"} {
		if day, err := time.Parse(layout, text); err == nil {
			return day, true
		}
	}
	return time.Time{}, false
}

func deliveryDay(text string, ordered, reference time.Time) *time.Time {
	if day, ok := relativeDay(text, reference); ok {
		if day.After(reference) || (!ordered.IsZero() && day.Before(ordered)) {
			return nil
		}
		return day
	}
	if day, err := parseAmazonDate(normalizeDateText(text)); err == nil {
		return &day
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

var deliveryWindow = regexp.MustCompile(`(?i)\s+(?:by\s+` + clockTime + `|` + clockTime + `\s*[-–—]\s*` + clockTime + `)$`)
var rangeSeparator = regexp.MustCompile(`\s+[-–—]\s+|[–—]`)

func estimatedDays(text string, reference time.Time) (*time.Time, *time.Time) {
	// A trailing time window or deadline describes a single day. Preserve it in
	// StatusText, but strip it before calendar date and range parsing.
	text = strings.TrimSpace(deliveryWindow.ReplaceAllString(text, ""))
	parts := rangeSeparator.Split(text, 2)
	if len(parts) == 1 {
		day := shipmentDay(text, reference)
		if day == nil {
			return nil, nil
		}
		end := *day
		return day, &end
	}
	left, right := strings.TrimSpace(parts[0]), strings.TrimSpace(parts[1])
	start, end := shipmentDay(left, reference), shipmentDay(right, reference)
	// A trailing year can anchor both endpoints, including cross-year ranges
	// such as December 31 – January 2, 2027 or November 28 – January 5, 2027.
	if start == nil && end != nil {
		if partial, ok := monthDay(left); ok {
			year := end.Year()
			if partial.Month() > end.Month() {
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
