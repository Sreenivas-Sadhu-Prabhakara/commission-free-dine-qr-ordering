package shop

import (
	"errors"
	"fmt"
	"strconv"
	"strings"
)

// Money is always an integer count of minor units — paise in India, centavos in
// the Philippines. Nothing in this tool does currency arithmetic in floating
// point.

// MaxPriceMinor caps a menu price at 1,00,00,000.00 / 10,000,000.00 so that
// every total and every rate multiplication stays far inside int64.
const MaxPriceMinor int64 = 1_000_000_000

// ParseMinor reads an amount typed as "120", "120.5" or "1,20,000.50" into
// minor units, exactly. More than two decimal places is refused rather than
// rounded: a price is something the owner typed and should mean what it says.
func ParseMinor(s string) (int64, error) {
	raw := strings.TrimSpace(strings.ReplaceAll(s, ",", ""))
	for _, sym := range []string{"₹", "₱", "Rs.", "Rs", "PHP", "INR"} {
		raw = strings.TrimSpace(strings.TrimPrefix(raw, sym))
	}
	if raw == "" {
		return 0, errors.New("an amount is required")
	}
	whole, frac, hasDot := strings.Cut(raw, ".")
	if whole == "" {
		whole = "0"
	}
	if hasDot && (len(frac) == 0 || len(frac) > 2) {
		return 0, fmt.Errorf("%q: use at most two decimal places", s)
	}
	for _, part := range []string{whole, frac} {
		for _, r := range part {
			if r < '0' || r > '9' {
				return 0, fmt.Errorf("%q is not an amount", s)
			}
		}
	}
	if len(whole) > 12 {
		return 0, fmt.Errorf("%q is too large", s)
	}
	w, err := strconv.ParseInt(whole, 10, 64)
	if err != nil {
		return 0, fmt.Errorf("%q is not an amount", s)
	}
	for len(frac) < 2 {
		frac += "0"
	}
	f, _ := strconv.ParseInt(frac, 10, 64)
	return w*100 + f, nil
}

// Decimal renders minor units as a plain two-place decimal, "245.00": the
// form a UPI link's am parameter and a QR Ph amount field carry.
func Decimal(minor int64) string {
	sign := ""
	if minor < 0 {
		sign, minor = "-", -minor
	}
	return fmt.Sprintf("%s%d.%02d", sign, minor/100, minor%100)
}

// Format renders minor units for people: Indian digit grouping (1,23,456.00)
// with ₹ for India, Western grouping (123,456.00) with ₱ for the Philippines.
func Format(minor int64, m Market) string {
	sign := ""
	if minor < 0 {
		sign, minor = "-", -minor
	}
	whole := strconv.FormatInt(minor/100, 10)
	var grouped string
	if m == India {
		grouped = groupIndian(whole)
	} else {
		grouped = groupThousands(whole)
	}
	return fmt.Sprintf("%s%s%s.%02d", sign, m.Symbol(), grouped, minor%100)
}

func groupThousands(s string) string {
	for i := len(s) - 3; i > 0; i -= 3 {
		s = s[:i] + "," + s[i:]
	}
	return s
}

func groupIndian(s string) string {
	if len(s) <= 3 {
		return s
	}
	head, tail := s[:len(s)-3], s[len(s)-3:]
	for i := len(head) - 2; i > 0; i -= 2 {
		head = head[:i] + "," + head[i:]
	}
	return head + "," + tail
}

// shareBP returns amount x bp / 10000, rounded half up. Rates are held in
// basis points (1% = 100) so that 5% and 12% and 2.5% are all exact.
func shareBP(amount int64, bp int) int64 {
	return roundDiv(amount*int64(bp), 10_000)
}

// roundDiv divides non-negative n by positive d, rounding half up.
func roundDiv(n, d int64) int64 {
	return (2*n + d) / (2 * d)
}
