package shop

import (
	"bytes"
	"encoding/csv"
	"strings"
	"testing"
	"time"
)

var t0 = time.Date(2026, 12, 8, 12, 0, 0, 0, time.UTC)

// fixture: an Indian cafe with UPI and cash, three items, one table.
func fixture(t *testing.T) (*Shop, Table, map[string]Item) {
	t.Helper()
	s := New()
	st := s.Settings
	st.ShopName = "Kaapi Corner"
	st.UPIVPA = "kaapi.corner@okhdfcbank"
	st.AcceptCash = true
	st.AggregatorRateBP = 2500
	if err := s.PutSettings(st); err != nil {
		t.Fatal(err)
	}
	items := map[string]Item{}
	for _, in := range []Item{
		{Name: "Filter coffee", Category: "Drinks", PriceMinor: 4000, Diet: Veg, Allergens: []string{"milk"}, AllergensReviewed: true, Available: true},
		{Name: "Masala dosa", Category: "Tiffin", PriceMinor: 9000, Diet: Vegan, AllergensReviewed: true, Available: true},
		{Name: "Egg puff", Category: "Bakes", PriceMinor: 3500, Diet: Egg, Allergens: []string{"Eggs", "Cereals containing gluten"}, AllergensReviewed: true, Available: true},
		{Name: "Chicken roll", Category: "Bakes", PriceMinor: 12000, Diet: NonVeg, Available: true},
		{Name: "Sold-out cake", Category: "Bakes", PriceMinor: 15000, Diet: Egg, Available: false},
	} {
		got, err := s.PutItem(in)
		if err != nil {
			t.Fatal(err)
		}
		items[got.Name] = got
	}
	table, err := s.PutTable(Table{Label: "Table 4", Active: true})
	if err != nil {
		t.Fatal(err)
	}
	return s, table, items
}

func TestPutItemValidation(t *testing.T) {
	s, _, items := fixture(t)
	if items["Filter coffee"].Allergens[0] != "Milk" {
		t.Fatalf("allergen not canonicalised: %v", items["Filter coffee"].Allergens)
	}
	bad := []Item{
		{Name: "", PriceMinor: 100, Diet: Veg},
		{Name: "x", PriceMinor: 0, Diet: Veg},
		{Name: "x", PriceMinor: MaxPriceMinor + 1, Diet: Veg},
		{Name: "x", PriceMinor: 100, Diet: "pescatarian"},
		{Name: "x", PriceMinor: 100, Diet: Veg, Allergens: []string{"Lupin"}},
		{ID: "i999", Name: "x", PriceMinor: 100, Diet: Veg},
	}
	for _, in := range bad {
		if _, err := s.PutItem(in); err == nil {
			t.Errorf("accepted %+v", in)
		}
	}
}

func TestMenuDietFilter(t *testing.T) {
	s, _, _ := fixture(t)
	names := func(v MenuView) string {
		var out []string
		for _, sec := range v.Sections {
			for _, it := range sec.Items {
				out = append(out, it.Name)
			}
		}
		return strings.Join(out, ",")
	}
	cases := map[Diet]string{
		"":     "Filter coffee,Masala dosa,Egg puff,Chicken roll",
		NonVeg: "Filter coffee,Masala dosa,Egg puff,Chicken roll",
		Egg:    "Filter coffee,Masala dosa,Egg puff",
		Veg:    "Filter coffee,Masala dosa",
		Vegan:  "Masala dosa",
	}
	for diet, want := range cases {
		if got := names(s.Menu(Filter{Diet: diet})); got != want {
			t.Errorf("diet %q: %s, want %s", diet, got, want)
		}
	}
	v := s.Menu(Filter{})
	if len(v.Sections) != 3 || v.Sections[0].Category != "Drinks" || v.Hidden != 0 {
		t.Fatalf("sections = %+v", v)
	}
	if v.Sections[0].Items[0].Price != "₹40.00" {
		t.Fatalf("price = %s", v.Sections[0].Items[0].Price)
	}
}

func TestMenuAllergenFilterHidesUnreviewed(t *testing.T) {
	s, _, _ := fixture(t)
	v := s.Menu(Filter{Avoid: []string{"Milk"}})
	// coffee has milk; chicken roll's allergens were never reviewed, so it is
	// hidden too rather than presented as milk-free.
	got := []string{}
	for _, sec := range v.Sections {
		for _, it := range sec.Items {
			got = append(got, it.Name)
		}
	}
	if strings.Join(got, ",") != "Masala dosa,Egg puff" || v.Hidden != 2 {
		t.Fatalf("got %v hidden %d", got, v.Hidden)
	}
	if err := (Filter{Avoid: []string{"Lupin"}}).Validate(s); err == nil {
		t.Fatal("unknown allergen accepted")
	}
	if err := (Filter{Avoid: []string{"milk"}, Diet: Veg}).Validate(s); err != nil {
		t.Fatal(err)
	}
}

func TestQuoteUsesMenuPrices(t *testing.T) {
	s, _, items := fixture(t)
	lines, totals, err := s.Quote([]LineRequest{{ItemID: items["Filter coffee"].ID, Qty: 2}, {ItemID: items["Masala dosa"].ID, Qty: 1}})
	if err != nil {
		t.Fatal(err)
	}
	if lines[0].TotalMinor != 8000 || totals.SubtotalMinor != 17000 || totals.TotalMinor != 17000 || totals.TaxMinor != 0 {
		t.Fatalf("lines %+v totals %+v", lines, totals)
	}
	for _, bad := range [][]LineRequest{
		nil,
		{{ItemID: "nope", Qty: 1}},
		{{ItemID: items["Filter coffee"].ID, Qty: 0}},
		{{ItemID: items["Filter coffee"].ID, Qty: MaxQty + 1}},
		{{ItemID: items["Sold-out cake"].ID, Qty: 1}},
		{{ItemID: items["Filter coffee"].ID, Qty: 1, Note: strings.Repeat("x", 81)}},
	} {
		if _, _, err := s.Quote(bad); err == nil {
			t.Errorf("quote accepted %+v", bad)
		}
	}
}

func TestTax(t *testing.T) {
	s, _, items := fixture(t)
	req := []LineRequest{{ItemID: items["Masala dosa"].ID, Qty: 1}, {ItemID: items["Egg puff"].ID, Qty: 1}} // 125.00
	st := s.Settings
	st.TaxRateBP, st.TaxLabel, st.TaxInclusive = 500, "GST", false
	if err := s.PutSettings(st); err != nil {
		t.Fatal(err)
	}
	_, tot, _ := s.Quote(req)
	if tot.TaxMinor != 625 || tot.TotalMinor != 13125 {
		t.Fatalf("exclusive: %+v", tot)
	}
	st.TaxInclusive = true
	_ = s.PutSettings(st)
	_, tot, _ = s.Quote(req)
	// 12500 x 500 / 10500 = 595.238 -> 595
	if tot.TaxMinor != 595 || tot.TotalMinor != 12500 {
		t.Fatalf("inclusive: %+v", tot)
	}
	st.TaxRateBP = 1200
	_ = s.PutSettings(st)
	_, tot, _ = s.Quote(req)
	// 12500 x 1200 / 11200 = 1339.2857 -> 1339
	if tot.TaxMinor != 1339 {
		t.Fatalf("inclusive 12%%: %+v", tot)
	}
	st.TaxRateBP = 6000
	if err := s.PutSettings(st); err == nil {
		t.Fatal("60% tax accepted")
	}
}

func TestPlaceNumbersPerDay(t *testing.T) {
	s, table, items := fixture(t)
	req := []LineRequest{{ItemID: items["Filter coffee"].ID, Qty: 1}}
	a, err := s.Place(table.Code, req, "less sugar", t0)
	if err != nil {
		t.Fatal(err)
	}
	b, _ := s.Place(strings.ToLower(table.Code), req, "", t0.Add(time.Minute))
	c, _ := s.Place(table.Code, req, "", t0.Add(24*time.Hour))
	if a.Number != 1 || b.Number != 2 || c.Number != 1 || c.Day != "2026-12-09" {
		t.Fatalf("numbers %d %d %d day %s", a.Number, b.Number, c.Number, c.Day)
	}
	if a.Status != Queued || a.Token == b.Token || len(a.Token) != 24 {
		t.Fatalf("order a = %+v", a)
	}
	if a.TableLabel != "Table 4" || a.Note != "less sugar" {
		t.Fatalf("order a = %+v", a)
	}
}

func TestPlaceRefusals(t *testing.T) {
	s, table, items := fixture(t)
	req := []LineRequest{{ItemID: items["Filter coffee"].ID, Qty: 1}}
	if _, err := s.Place("ZZZZZZ", req, "", t0); err == nil {
		t.Fatal("unknown table accepted")
	}
	off := table
	off.Active = false
	_, _ = s.PutTable(off)
	if _, err := s.Place(table.Code, req, "", t0); err == nil {
		t.Fatal("inactive table accepted")
	}
	_, _ = s.PutTable(table)
	if _, err := s.Place(table.Code, req, strings.Repeat("x", MaxNoteRunes+1), t0); err == nil {
		t.Fatal("long note accepted")
	}
	for i := 0; i < MaxOpenPerTable; i++ {
		if _, err := s.Place(table.Code, req, "", t0); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := s.Place(table.Code, req, "", t0); err == nil {
		t.Fatal("flood not stopped")
	}
}

func TestMenuEditDoesNotRewriteHistory(t *testing.T) {
	s, table, items := fixture(t)
	o, _ := s.Place(table.Code, []LineRequest{{ItemID: items["Filter coffee"].ID, Qty: 1}}, "", t0)
	coffee := items["Filter coffee"]
	coffee.PriceMinor = 5000
	coffee.Name = "Filter kaapi"
	_, _ = s.PutItem(coffee)
	got, _ := s.Order(o.Token)
	if got.Lines[0].UnitMinor != 4000 || got.Lines[0].Name != "Filter coffee" {
		t.Fatalf("history rewritten: %+v", got.Lines[0])
	}
}

func TestKitchenTransitions(t *testing.T) {
	s, table, items := fixture(t)
	o, _ := s.Place(table.Code, []LineRequest{{ItemID: items["Masala dosa"].ID, Qty: 1}}, "", t0)
	if _, err := s.SetStatus(o.Token, Served, t0); err == nil {
		t.Fatal("queued -> served skipped the kitchen")
	}
	for _, st := range []Status{Preparing, Ready, Served} {
		if _, err := s.SetStatus(o.Token, st, t0); err != nil {
			t.Fatalf("-> %s: %v", st, err)
		}
	}
	if _, err := s.SetStatus(o.Token, Cancelled, t0); err == nil {
		t.Fatal("served order cancelled")
	}
	if _, err := s.SetStatus("nope", Ready, t0); err == nil {
		t.Fatal("unknown order")
	}
	if len(s.Board()) != 0 {
		t.Fatal("served order still on the board")
	}
}

func TestPayFirstFlow(t *testing.T) {
	s, table, items := fixture(t)
	st := s.Settings
	st.KitchenOn = KitchenOnPayment
	_ = s.PutSettings(st)
	o, _ := s.Place(table.Code, []LineRequest{{ItemID: items["Masala dosa"].ID, Qty: 1}}, "", t0)
	if o.Status != AwaitingPayment {
		t.Fatalf("status %s", o.Status)
	}
	if _, err := s.SetStatus(o.Token, Queued, t0); err == nil || !strings.Contains(err.Error(), "payment first") {
		t.Fatalf("pay-first bypassed: %v", err)
	}
	paid, err := s.RecordPayment(o.Token, MethodUPI, "634512345678", t0)
	if err != nil {
		t.Fatal(err)
	}
	if paid.Status != Queued || !paid.Payment.Paid {
		t.Fatalf("after payment %+v", paid)
	}
}

func TestRecordPaymentRules(t *testing.T) {
	s, table, items := fixture(t)
	req := []LineRequest{{ItemID: items["Masala dosa"].ID, Qty: 1}}
	a, _ := s.Place(table.Code, req, "", t0)
	b, _ := s.Place(table.Code, req, "", t0)
	c, _ := s.Place(table.Code, req, "", t0)
	if _, err := s.RecordPayment(a.Token, MethodQRPh, "ABCD1234", t0); err == nil {
		t.Fatal("QR Ph accepted by an Indian shop")
	}
	if _, err := s.RecordPayment(a.Token, MethodUPI, "", t0); err == nil {
		t.Fatal("UPI without reference")
	}
	if _, err := s.RecordPayment(a.Token, MethodUPI, "634512345678", t0); err != nil {
		t.Fatal(err)
	}
	if _, err := s.RecordPayment(a.Token, MethodCash, "", t0); err == nil {
		t.Fatal("paid twice")
	}
	if _, err := s.RecordPayment(b.Token, MethodUPI, "634512345678", t0); err == nil || !strings.Contains(err.Error(), "#1") {
		t.Fatalf("duplicate reference: %v", err)
	}
	if _, err := s.RecordPayment(b.Token, MethodCash, "", t0); err != nil {
		t.Fatal(err)
	}
	_, _ = s.SetStatus(c.Token, Cancelled, t0)
	if _, err := s.RecordPayment(c.Token, MethodCash, "", t0); err == nil {
		t.Fatal("cancelled order paid")
	}
}

func TestCustomerCancel(t *testing.T) {
	s, table, items := fixture(t)
	req := []LineRequest{{ItemID: items["Masala dosa"].ID, Qty: 1}}
	a, _ := s.Place(table.Code, req, "", t0)
	if _, err := s.CustomerCancel(a.Token, t0); err != nil {
		t.Fatal(err)
	}
	b, _ := s.Place(table.Code, req, "", t0)
	_, _ = s.SetStatus(b.Token, Preparing, t0)
	if _, err := s.CustomerCancel(b.Token, t0); err == nil {
		t.Fatal("cancelled after kitchen started")
	}
	c, _ := s.Place(table.Code, req, "", t0)
	_, _ = s.RecordPayment(c.Token, MethodCash, "", t0)
	if _, err := s.CustomerCancel(c.Token, t0); err == nil {
		t.Fatal("paid order cancelled by customer")
	}
}

func TestPayCode(t *testing.T) {
	s, table, items := fixture(t)
	o, _ := s.Place(table.Code, []LineRequest{{ItemID: items["Masala dosa"].ID, Qty: 2}}, "", t0)
	pc, err := s.PayCodeFor(o)
	if err != nil {
		t.Fatal(err)
	}
	if pc.Method != MethodUPI || !pc.AmountInCode || pc.Link != pc.Text || !strings.Contains(pc.Text, "am=180.00") || !strings.Contains(pc.Text, "Table%204%20%231") {
		t.Fatalf("pay code %+v", pc)
	}

	st := s.Settings
	st.Market = Philippines
	st.QRPhPayload = staticQRPh()
	_ = s.PutSettings(st)
	pc, _ = s.PayCodeFor(o)
	if pc.Method != MethodQRPh || pc.AmountInCode || pc.Text != staticQRPh() || pc.Link != "" {
		t.Fatalf("static QR Ph %+v", pc)
	}
	st.QRPhEmbedAmount = true
	_ = s.PutSettings(st)
	pc, _ = s.PayCodeFor(o)
	if !pc.AmountInCode || !strings.Contains(pc.Text, "5406180.00") {
		t.Fatalf("dynamic QR Ph %+v", pc)
	}
	if got := s.Methods(); len(got) != 2 || got[0] != MethodQRPh || got[1] != MethodCash {
		t.Fatalf("methods %v", got)
	}
}

func TestSettingsValidation(t *testing.T) {
	s := New()
	if s.Settings.Market != India || len(s.Settings.Allergens) != 9 || len(s.StaffKey) != 16 {
		t.Fatalf("defaults %+v", s.Settings)
	}
	base := s.Settings
	for name, mutate := range map[string]func(*Settings){
		"empty name":   func(x *Settings) { x.ShopName = " " },
		"bad market":   func(x *Settings) { x.Market = "SG" },
		"bad vpa":      func(x *Settings) { x.UPIVPA = "not-a-vpa" },
		"bad qrph":     func(x *Settings) { x.QRPhPayload = "000201xyz" },
		"bad kitchen":  func(x *Settings) { x.KitchenOn = "later" },
		"agg too high": func(x *Settings) { x.AggregatorRateBP = 9000 },
	} {
		in := base
		mutate(&in)
		if err := s.PutSettings(in); err == nil {
			t.Errorf("%s accepted", name)
		}
	}
	in := base
	in.Allergens = []string{" Sesame ", "sesame", "", "Mustard"}
	if err := s.PutSettings(in); err != nil || strings.Join(s.Settings.Allergens, ",") != "Sesame,Mustard" {
		t.Fatalf("allergens %v %v", s.Settings.Allergens, err)
	}
}

func TestDayClose(t *testing.T) {
	s, table, items := fixture(t)
	dosa := []LineRequest{{ItemID: items["Masala dosa"].ID, Qty: 1}}     // 90.00
	coffee := []LineRequest{{ItemID: items["Filter coffee"].ID, Qty: 3}} // 120.00
	a, _ := s.Place(table.Code, dosa, "", t0)
	b, _ := s.Place(table.Code, coffee, "", t0)
	c, _ := s.Place(table.Code, dosa, "", t0)
	d, _ := s.Place(table.Code, coffee, "", t0)
	e, _ := s.Place(table.Code, dosa, "", t0)
	_, _ = s.Place(table.Code, dosa, "", t0.Add(24*time.Hour)) // another day
	_, _ = s.RecordPayment(a.Token, MethodUPI, "111122223333", t0)
	_, _ = s.RecordPayment(b.Token, MethodUPI, "111122224444", t0)
	_, _ = s.RecordPayment(c.Token, MethodCash, "", t0)
	_, _ = s.SetStatus(d.Token, Cancelled, t0)          // unpaid cancel
	_, _ = s.RecordPayment(e.Token, MethodCash, "", t0) // paid ...
	_, _ = s.SetStatus(e.Token, Cancelled, t0)          // ... then cancelled: refund due

	c1, err := s.Close("2026-12-08")
	if err != nil {
		t.Fatal(err)
	}
	if c1.Orders != 3 || c1.Cancelled != 2 || c1.SalesMinor != 30000 || c1.PaidMinor != 30000 || c1.UnpaidMinor != 0 {
		t.Fatalf("close %+v", c1)
	}
	if len(c1.ByMethod) != 2 || c1.ByMethod[0].Method != MethodCash || c1.ByMethod[0].Minor != 9000 || c1.ByMethod[1].Minor != 21000 || c1.ByMethod[1].Orders != 2 {
		t.Fatalf("by method %+v", c1.ByMethod)
	}
	if len(c1.RefundsDue) != 1 || c1.RefundsDueMinor != 9000 {
		t.Fatalf("refunds %+v", c1.RefundsDue)
	}
	if c1.AverageTicketMinor != 10000 || c1.CommissionAvoidedMinor != 7500 {
		t.Fatalf("avg %d commission %d", c1.AverageTicketMinor, c1.CommissionAvoidedMinor)
	}
	if _, err := s.MarkRefunded(e.Token, "R-778899"); err != nil {
		t.Fatal(err)
	}
	if _, err := s.MarkRefunded(a.Token, ""); err == nil {
		t.Fatal("refunded an order that was not cancelled")
	}
	c1, _ = s.Close("2026-12-08")
	if len(c1.RefundsDue) != 0 || c1.RefundedMinor != 9000 {
		t.Fatalf("after refund %+v", c1)
	}
	if _, err := s.Close("08/12/2026"); err == nil {
		t.Fatal("bad day accepted")
	}
}

func TestDayCSV(t *testing.T) {
	s, table, items := fixture(t)
	evil, _ := s.PutTable(Table{Label: "=HYPERLINK(1)", Active: true})
	_, _ = s.Place(table.Code, []LineRequest{{ItemID: items["Masala dosa"].ID, Qty: 1}, {ItemID: items["Filter coffee"].ID, Qty: 2}}, "", t0)
	_, _ = s.Place(evil.Code, []LineRequest{{ItemID: items["Egg puff"].ID, Qty: 1}}, "", t0)
	var buf bytes.Buffer
	if err := s.WriteDayCSV(&buf, "2026-12-08"); err != nil {
		t.Fatal(err)
	}
	rows, err := csv.NewReader(&buf).ReadAll()
	if err != nil {
		t.Fatal(err)
	}
	if len(rows) != 4 || rows[1][11] != "170.00" || rows[2][11] != "" || rows[1][8] != "90.00" {
		t.Fatalf("rows %v", rows)
	}
	if rows[3][2] != "'=HYPERLINK(1)" {
		t.Fatalf("formula not neutralised: %q", rows[3][2])
	}
}

func TestPrune(t *testing.T) {
	s, table, items := fixture(t)
	req := []LineRequest{{ItemID: items["Masala dosa"].ID, Qty: 1}}
	old := t0.Add(-72 * time.Hour)
	done, _ := s.Place(table.Code, req, "", old)
	_, _ = s.RecordPayment(done.Token, MethodCash, "", old)
	for _, st := range []Status{Ready, Served} {
		_, _ = s.SetStatus(done.Token, st, old)
	}
	open, _ := s.Place(table.Code, req, "", old)
	refund, _ := s.Place(table.Code, req, "", old)
	_, _ = s.RecordPayment(refund.Token, MethodCash, "", old)
	_, _ = s.SetStatus(refund.Token, Cancelled, old)
	today, _ := s.Place(table.Code, req, "", t0)

	n, err := s.PruneBefore("2026-12-08")
	if err != nil || n != 1 {
		t.Fatalf("pruned %d, %v", n, err)
	}
	for _, tok := range []string{open.Token, refund.Token, today.Token} {
		if _, ok := s.Order(tok); !ok {
			t.Fatalf("order %s should have been kept", tok)
		}
	}
	if _, err := s.PruneBefore("yesterday"); err == nil {
		t.Fatal("bad day accepted")
	}
}

func TestPublicURL(t *testing.T) {
	s, table, _ := fixture(t)
	if _, err := s.TableURL(table.Code); err == nil {
		t.Fatal("card printed with no address")
	}
	in := s.Settings
	for _, bad := range []string{"192.168.1.20:8080", "ftp://x", "http://", "http://x/menu", "http://x?a=1", "http://u:p@x"} {
		in.PublicURL = bad
		if err := s.PutSettings(in); err == nil {
			t.Errorf("%q accepted", bad)
		}
	}
	in.PublicURL = " http://192.168.1.20:8080/ "
	if err := s.PutSettings(in); err != nil {
		t.Fatal(err)
	}
	got, _ := s.TableURL(table.Code)
	if got != "http://192.168.1.20:8080/t/"+table.Code {
		t.Fatalf("url %s", got)
	}
}
