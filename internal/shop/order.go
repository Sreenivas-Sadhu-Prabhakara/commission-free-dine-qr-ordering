package shop

import (
	"errors"
	"fmt"
	"regexp"
	"sort"
	"strings"
	"time"
)

// Status is where an order is in the kitchen.
type Status string

const (
	AwaitingPayment Status = "awaiting-payment" // pay-first shops: not yet sent to the kitchen
	Queued          Status = "queued"
	Preparing       Status = "preparing"
	Ready           Status = "ready"
	Served          Status = "served"
	Cancelled       Status = "cancelled"
)

// next lists the moves a kitchen can make from each state. Cancelling is
// allowed from anything not yet served.
var next = map[Status][]Status{
	AwaitingPayment: {Cancelled},
	Queued:          {Preparing, Ready, Cancelled},
	Preparing:       {Ready, Queued, Cancelled},
	Ready:           {Served, Preparing, Cancelled},
	Served:          {},
	Cancelled:       {},
}

// Open reports whether the order is still on the kitchen board.
func (st Status) Open() bool { return st != Served && st != Cancelled }

// Limits on a public order, so a phone on the café Wi-Fi cannot flood the
// kitchen.
const (
	MaxLines         = 40
	MaxQty           = 20
	MaxNoteRunes     = 200
	MaxOpenPerTable  = 8
	MaxOrdersInStore = 50_000
)

// LineRequest is one line of the cart as the customer's phone sends it: an
// item and a quantity, never a price.
type LineRequest struct {
	ItemID string `json:"itemId"`
	Qty    int    `json:"qty"`
	Note   string `json:"note"`
}

// Line is a priced line, with the name and price copied at the moment of
// ordering so a later menu edit does not rewrite history.
type Line struct {
	ItemID     string `json:"itemId"`
	Name       string `json:"name"`
	Diet       Diet   `json:"diet"`
	UnitMinor  int64  `json:"unitMinor"`
	Qty        int    `json:"qty"`
	Note       string `json:"note"`
	TotalMinor int64  `json:"totalMinor"`
}

// Totals is the bill.
type Totals struct {
	SubtotalMinor int64  `json:"subtotalMinor"`
	TaxMinor      int64  `json:"taxMinor"`
	TotalMinor    int64  `json:"totalMinor"`
	TaxLabel      string `json:"taxLabel"`
	TaxRateBP     int    `json:"taxRateBp"`
	TaxInclusive  bool   `json:"taxInclusive"`
}

// Payment records money that has arrived.
type Payment struct {
	Paid      bool      `json:"paid"`
	Method    Method    `json:"method,omitempty"`
	Reference string    `json:"reference,omitempty"`
	At        time.Time `json:"at,omitzero"`
	// Refunded is set when a paid order was cancelled and the money has gone
	// back to the customer.
	Refunded        bool   `json:"refunded,omitempty"`
	RefundReference string `json:"refundReference,omitempty"`
}

// RefundDue reports a paid order that was cancelled and not yet refunded.
func (o Order) RefundDue() bool {
	return o.Status == Cancelled && o.Payment.Paid && !o.Payment.Refunded
}

// Order is one order from one table.
type Order struct {
	Token      string    `json:"token"`
	Number     int       `json:"number"`
	Day        string    `json:"day"`
	TableCode  string    `json:"tableCode"`
	TableLabel string    `json:"tableLabel"`
	Lines      []Line    `json:"lines"`
	Note       string    `json:"note"`
	Totals     Totals    `json:"totals"`
	Status     Status    `json:"status"`
	Payment    Payment   `json:"payment"`
	PlacedAt   time.Time `json:"placedAt"`
	UpdatedAt  time.Time `json:"updatedAt"`
}

// Quote prices a cart against the current menu. The phone shows this total
// before the customer commits, and Place uses the same function, so the two
// cannot disagree.
func (s *Shop) Quote(req []LineRequest) ([]Line, Totals, error) {
	if len(req) == 0 {
		return nil, Totals{}, errors.New("the order is empty")
	}
	if len(req) > MaxLines {
		return nil, Totals{}, fmt.Errorf("an order can have at most %d lines", MaxLines)
	}
	lines := make([]Line, 0, len(req))
	var subtotal int64
	for _, r := range req {
		it, ok := s.item(r.ItemID)
		if !ok {
			return nil, Totals{}, fmt.Errorf("item %q is no longer on the menu", r.ItemID)
		}
		if !it.Available {
			return nil, Totals{}, fmt.Errorf("%s is not available right now", it.Name)
		}
		if r.Qty < 1 || r.Qty > MaxQty {
			return nil, Totals{}, fmt.Errorf("quantity for %s must be 1 to %d", it.Name, MaxQty)
		}
		note := strings.TrimSpace(r.Note)
		if len([]rune(note)) > 80 {
			return nil, Totals{}, fmt.Errorf("the note on %s is longer than 80 characters", it.Name)
		}
		total := it.PriceMinor * int64(r.Qty)
		subtotal += total
		lines = append(lines, Line{ItemID: it.ID, Name: it.Name, Diet: it.Diet, UnitMinor: it.PriceMinor, Qty: r.Qty, Note: note, TotalMinor: total})
	}
	return lines, s.totals(subtotal), nil
}

// totals applies the owner's tax setting. Inclusive: the menu price already
// contains the tax and the tax shown is the part of it that is tax,
// subtotal x r / (1 + r). Exclusive: the tax is added on top, subtotal x r.
// Both round half up to the paisa or centavo.
func (s *Shop) totals(subtotal int64) Totals {
	st := s.Settings
	t := Totals{SubtotalMinor: subtotal, TaxLabel: st.TaxLabel, TaxRateBP: st.TaxRateBP, TaxInclusive: st.TaxInclusive}
	switch {
	case st.TaxRateBP == 0:
		t.TotalMinor = subtotal
	case st.TaxInclusive:
		t.TaxMinor = roundDiv(subtotal*int64(st.TaxRateBP), int64(10_000+st.TaxRateBP))
		t.TotalMinor = subtotal
	default:
		t.TaxMinor = shareBP(subtotal, st.TaxRateBP)
		t.TotalMinor = subtotal + t.TaxMinor
	}
	return t
}

// Place records a new order from a table. Prices come from the menu, never
// from the phone.
func (s *Shop) Place(tableCode string, req []LineRequest, note string, now time.Time) (Order, error) {
	table, ok := s.Table(tableCode)
	if !ok || !table.Active {
		return Order{}, errors.New("this table's QR code is not active — please ask the staff")
	}
	note = strings.TrimSpace(note)
	if len([]rune(note)) > MaxNoteRunes {
		return Order{}, fmt.Errorf("the note is longer than %d characters", MaxNoteRunes)
	}
	open := 0
	for _, o := range s.Orders {
		if o.TableCode == table.Code && o.Status.Open() {
			open++
		}
	}
	if open >= MaxOpenPerTable {
		return Order{}, errors.New("this table already has several orders waiting — please ask the staff")
	}
	if len(s.Orders) >= MaxOrdersInStore {
		return Order{}, errors.New("the order book is full — the owner needs to clear old days")
	}
	lines, totals, err := s.Quote(req)
	if err != nil {
		return Order{}, err
	}
	if s.Settings.KitchenOn == KitchenOnPayment && len(s.Methods()) == 0 {
		return Order{}, errors.New("this shop has not set up a way to pay yet — please ask the staff")
	}

	day := DayOf(now)
	number := 1
	for _, o := range s.Orders {
		if o.Day == day && o.Number >= number {
			number = o.Number + 1
		}
	}
	status := Queued
	if s.Settings.KitchenOn == KitchenOnPayment {
		status = AwaitingPayment
	}
	o := Order{
		Token: strings.ToLower(RandomCode(24)), Number: number, Day: day,
		TableCode: table.Code, TableLabel: table.Label,
		Lines: lines, Note: note, Totals: totals, Status: status,
		PlacedAt: now, UpdatedAt: now,
	}
	s.Orders = append(s.Orders, o)
	return o, nil
}

// DayOf is the trading day an instant belongs to, in the clock's own zone.
func DayOf(t time.Time) string { return t.Format("2006-01-02") }

// Order finds an order by its secret token.
func (s *Shop) Order(token string) (*Order, bool) {
	for i := range s.Orders {
		if s.Orders[i].Token == token {
			return &s.Orders[i], true
		}
	}
	return nil, false
}

// SetStatus moves an order through the kitchen. A pay-first order leaves
// AwaitingPayment only by being paid (or cancelled).
func (s *Shop) SetStatus(token string, to Status, now time.Time) (Order, error) {
	o, ok := s.Order(token)
	if !ok {
		return Order{}, errors.New("no such order")
	}
	for _, allowed := range next[o.Status] {
		if allowed == to {
			o.Status = to
			o.UpdatedAt = now
			return *o, nil
		}
	}
	if o.Status == AwaitingPayment && to == Queued {
		return Order{}, errors.New("this shop takes payment first: record the payment and the order goes to the kitchen")
	}
	return Order{}, fmt.Errorf("an order that is %s cannot be marked %s", o.Status, to)
}

// CustomerCancel lets the person who placed an order withdraw it, but only
// before the kitchen has started on it.
func (s *Shop) CustomerCancel(token string, now time.Time) (Order, error) {
	o, ok := s.Order(token)
	if !ok {
		return Order{}, errors.New("no such order")
	}
	if o.Status != Queued && o.Status != AwaitingPayment {
		return Order{}, errors.New("the kitchen has already started this order — please ask the staff")
	}
	if o.Payment.Paid {
		return Order{}, errors.New("this order is already paid — please ask the staff to cancel and refund it")
	}
	o.Status = Cancelled
	o.UpdatedAt = now
	return *o, nil
}

// RecordPayment marks an order paid once the cashier has seen the money arrive
// in the shop's own bank or e-wallet app. A reference is required for UPI and
// QR Ph, and the same reference cannot be used for two orders — the usual way
// one payment gets counted twice.
func (s *Shop) RecordPayment(token string, method Method, reference string, now time.Time) (Order, error) {
	o, ok := s.Order(token)
	if !ok {
		return Order{}, errors.New("no such order")
	}
	if o.Status == Cancelled {
		return Order{}, errors.New("this order was cancelled")
	}
	if o.Payment.Paid {
		return Order{}, fmt.Errorf("already recorded as paid by %s", o.Payment.Method)
	}
	if !s.accepts(method) {
		return Order{}, fmt.Errorf("%q is not a payment method this shop has set up", method)
	}
	reference = strings.TrimSpace(reference)
	if method != MethodCash || reference != "" {
		if !refPattern.MatchString(reference) {
			return Order{}, errors.New("enter the payment reference from the bank or e-wallet app (4 to 35 letters or digits)")
		}
		for _, other := range s.Orders {
			if other.Payment.Paid && strings.EqualFold(other.Payment.Reference, reference) {
				return Order{}, fmt.Errorf("reference %s is already recorded against order #%d on %s", reference, other.Number, other.Day)
			}
		}
	}
	o.Payment = Payment{Paid: true, Method: method, Reference: reference, At: now}
	if o.Status == AwaitingPayment {
		o.Status = Queued
	}
	o.UpdatedAt = now
	return *o, nil
}

// MarkRefunded records that a cancelled, paid order's money was sent back.
func (s *Shop) MarkRefunded(token, reference string) (Order, error) {
	o, ok := s.Order(token)
	if !ok {
		return Order{}, errors.New("no such order")
	}
	if !o.RefundDue() {
		return Order{}, errors.New("only a paid order that was cancelled can be refunded")
	}
	reference = strings.TrimSpace(reference)
	if reference != "" && !refPattern.MatchString(reference) {
		return Order{}, errors.New("the refund reference must be 4 to 35 letters or digits")
	}
	o.Payment.Refunded = true
	o.Payment.RefundReference = reference
	return *o, nil
}

// Board is the kitchen's view: every open order, oldest first, across days
// so that nothing placed just before midnight is lost.
func (s *Shop) Board() []Order {
	out := []Order{}
	for _, o := range s.Orders {
		if o.Status.Open() {
			out = append(out, o)
		}
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].PlacedAt.Before(out[j].PlacedAt) })
	return out
}

// PayCode is what the customer scans or taps to pay an order.
type PayCode struct {
	Method Method `json:"method"`
	// Text is the exact string inside the QR code.
	Text string `json:"text"`
	// Link is a tappable upi:// link (India only); QR Ph has no app-opening
	// link standard, so the customer scans the code instead.
	Link string `json:"link,omitempty"`
	// AmountInCode is false when the code is the shop's static QR Ph and the
	// customer types the amount themselves.
	AmountInCode bool `json:"amountInCode"`
}

// PayCodeFor builds the payment code for an order.
func (s *Shop) PayCodeFor(o Order) (PayCode, error) {
	st := s.Settings
	note := fmt.Sprintf("%s %s #%d", truncate(st.ShopName, 20), o.TableLabel, o.Number)
	switch {
	case st.Market == India && st.UPIVPA != "":
		payee := st.UPIPayeeName
		if payee == "" {
			payee = st.ShopName
		}
		link, err := UPIIntent(st.UPIVPA, payee, o.Totals.TotalMinor, note)
		if err != nil {
			return PayCode{}, err
		}
		return PayCode{Method: MethodUPI, Text: link, Link: link, AmountInCode: true}, nil
	case st.Market == Philippines && st.QRPhPayload != "":
		if st.QRPhEmbedAmount {
			text, err := QRPhWithAmount(st.QRPhPayload, o.Totals.TotalMinor)
			if err != nil {
				return PayCode{}, err
			}
			return PayCode{Method: MethodQRPh, Text: text, AmountInCode: true}, nil
		}
		return PayCode{Method: MethodQRPh, Text: st.QRPhPayload}, nil
	}
	return PayCode{}, errors.New("no QR payment method is set up")
}

var dayPattern = regexp.MustCompile(`^\d{4}-\d{2}-\d{2}$`)

// PruneBefore deletes finished orders from days before the given day, to keep
// the data file small. Open orders and unsettled ones — cancelled after being
// paid and not yet refunded — are kept whatever their age.
func (s *Shop) PruneBefore(day string) (int, error) {
	if !dayPattern.MatchString(day) {
		return 0, fmt.Errorf("%q is not a date (YYYY-MM-DD)", day)
	}
	kept := s.Orders[:0]
	removed := 0
	for _, o := range s.Orders {
		unsettled := o.Status.Open() || o.RefundDue()
		if o.Day < day && !unsettled {
			removed++
			continue
		}
		kept = append(kept, o)
	}
	s.Orders = kept
	return removed, nil
}
