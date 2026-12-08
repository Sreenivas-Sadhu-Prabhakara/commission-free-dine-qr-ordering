package shop

import (
	"encoding/csv"
	"fmt"
	"io"
	"sort"
	"strconv"
)

// MethodTotal is the money taken one way in a day.
type MethodTotal struct {
	Method Method `json:"method"`
	Orders int    `json:"orders"`
	Minor  int64  `json:"minor"`
}

// OrderRef is a short pointer to an order in a report.
type OrderRef struct {
	Token      string `json:"token"`
	Number     int    `json:"number"`
	TableLabel string `json:"tableLabel"`
	Status     Status `json:"status"`
	TotalMinor int64  `json:"totalMinor"`
}

// DayClose is the end-of-day reconciliation: what was sold, what came in by
// which route, and what is still owed either way. The cashier compares the
// UPI or QR Ph line with the shop's own bank or e-wallet statement for the
// day, and the cash line with the drawer.
type DayClose struct {
	Day      string `json:"day"`
	Currency string `json:"currency"`

	Orders    int `json:"orders"`    // not cancelled
	Cancelled int `json:"cancelled"` // cancelled, whether or not paid

	SalesMinor int64  `json:"salesMinor"` // total of orders not cancelled
	TaxMinor   int64  `json:"taxMinor"`
	TaxLabel   string `json:"taxLabel"`

	ByMethod  []MethodTotal `json:"byMethod"`
	PaidMinor int64         `json:"paidMinor"` // money received for orders not cancelled

	Unpaid      []OrderRef `json:"unpaid"`
	UnpaidMinor int64      `json:"unpaidMinor"`

	RefundsDue      []OrderRef `json:"refundsDue"`
	RefundsDueMinor int64      `json:"refundsDueMinor"`
	RefundedMinor   int64      `json:"refundedMinor"`

	AverageTicketMinor int64 `json:"averageTicketMinor"`

	AggregatorRateBP       int   `json:"aggregatorRateBp"`
	CommissionAvoidedMinor int64 `json:"commissionAvoidedMinor"`
}

// Close builds the reconciliation for one day.
func (s *Shop) Close(day string) (DayClose, error) {
	if !dayPattern.MatchString(day) {
		return DayClose{}, fmt.Errorf("%q is not a date (YYYY-MM-DD)", day)
	}
	c := DayClose{
		Day: day, Currency: s.Settings.Market.Currency(), TaxLabel: s.Settings.TaxLabel,
		ByMethod: []MethodTotal{}, Unpaid: []OrderRef{}, RefundsDue: []OrderRef{},
		AggregatorRateBP: s.Settings.AggregatorRateBP,
	}
	methods := map[Method]*MethodTotal{}
	for _, o := range s.Orders {
		if o.Day != day {
			continue
		}
		ref := OrderRef{Token: o.Token, Number: o.Number, TableLabel: o.TableLabel, Status: o.Status, TotalMinor: o.Totals.TotalMinor}
		if o.Status == Cancelled {
			c.Cancelled++
			switch {
			case o.RefundDue():
				c.RefundsDue = append(c.RefundsDue, ref)
				c.RefundsDueMinor += o.Totals.TotalMinor
			case o.Payment.Paid:
				c.RefundedMinor += o.Totals.TotalMinor
			}
			continue
		}
		c.Orders++
		c.SalesMinor += o.Totals.TotalMinor
		c.TaxMinor += o.Totals.TaxMinor
		if !o.Payment.Paid {
			c.Unpaid = append(c.Unpaid, ref)
			c.UnpaidMinor += o.Totals.TotalMinor
			continue
		}
		c.PaidMinor += o.Totals.TotalMinor
		m := methods[o.Payment.Method]
		if m == nil {
			m = &MethodTotal{Method: o.Payment.Method}
			methods[o.Payment.Method] = m
		}
		m.Orders++
		m.Minor += o.Totals.TotalMinor
	}
	for _, m := range methods {
		c.ByMethod = append(c.ByMethod, *m)
	}
	sort.Slice(c.ByMethod, func(i, j int) bool { return c.ByMethod[i].Method < c.ByMethod[j].Method })
	if c.Orders > 0 {
		c.AverageTicketMinor = roundDiv(c.SalesMinor, int64(c.Orders))
	}
	c.CommissionAvoidedMinor = shareBP(c.PaidMinor, c.AggregatorRateBP)
	return c, nil
}

// WriteDayCSV writes every order of a day, one row per line item, for the
// owner's accounts. Amounts are plain decimals in the shop's currency.
func (s *Shop) WriteDayCSV(w io.Writer, day string) error {
	if !dayPattern.MatchString(day) {
		return fmt.Errorf("%q is not a date (YYYY-MM-DD)", day)
	}
	out := csv.NewWriter(w)
	header := []string{"day", "order", "table", "placed", "status", "item", "qty", "unit", "line_total",
		"order_subtotal", "order_tax", "order_total", "paid", "method", "reference", "refunded"}
	if err := out.Write(header); err != nil {
		return err
	}
	for _, o := range s.Orders {
		if o.Day != day {
			continue
		}
		for i, l := range o.Lines {
			row := []string{o.Day, strconv.Itoa(o.Number), safeCell(o.TableLabel), o.PlacedAt.Format("15:04"), string(o.Status),
				safeCell(l.Name), strconv.Itoa(l.Qty), Decimal(l.UnitMinor), Decimal(l.TotalMinor), "", "", "", "", "", "", ""}
			if i == 0 { // order-level figures once per order, so a column sum is right
				row[9], row[10], row[11] = Decimal(o.Totals.SubtotalMinor), Decimal(o.Totals.TaxMinor), Decimal(o.Totals.TotalMinor)
				row[12] = strconv.FormatBool(o.Payment.Paid)
				row[13], row[14] = string(o.Payment.Method), safeCell(o.Payment.Reference)
				row[15] = strconv.FormatBool(o.Payment.Refunded)
			}
			if err := out.Write(row); err != nil {
				return err
			}
		}
	}
	out.Flush()
	return out.Error()
}

// safeCell stops a spreadsheet treating owner-typed text as a formula.
func safeCell(s string) string {
	if s != "" && (s[0] == '=' || s[0] == '+' || s[0] == '-' || s[0] == '@') {
		return "'" + s
	}
	return s
}
