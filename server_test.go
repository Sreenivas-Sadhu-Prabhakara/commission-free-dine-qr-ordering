package main

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"testing/fstest"
	"time"

	"github.com/sreenivas-sadhu-prabhakara/commission-free-dine-qr-ordering/internal/shop"
)

type harness struct {
	t     *testing.T
	srv   *httptest.Server
	store *Store
	key   string
}

func newHarness(t *testing.T) *harness {
	t.Helper()
	store, err := OpenStore(filepath.Join(t.TempDir(), "shop-data.json"))
	if err != nil {
		t.Fatal(err)
	}
	ui := fstest.MapFS{
		"index.html":    {Data: []byte("<title>staff</title>")},
		"customer.html": {Data: []byte("<title>customer</title>")},
	}
	s := NewServer(store, ui, nil)
	s.now = func() time.Time { return time.Date(2026, 12, 8, 13, 0, 0, 0, time.Local) }
	h := &harness{t: t, srv: httptest.NewServer(s), store: store}
	t.Cleanup(h.srv.Close)
	store.Read(func(sh *shop.Shop) { h.key = sh.StaffKey })
	return h
}

func (h *harness) do(method, path string, body any, staff bool, out any) int {
	h.t.Helper()
	var rd *bytes.Reader
	if body != nil {
		raw, _ := json.Marshal(body)
		rd = bytes.NewReader(raw)
	} else {
		rd = bytes.NewReader(nil)
	}
	req, _ := http.NewRequest(method, h.srv.URL+path, rd)
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if staff {
		req.Header.Set("X-Staff-Key", h.key)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		h.t.Fatal(err)
	}
	defer resp.Body.Close()
	if out != nil {
		_ = json.NewDecoder(resp.Body).Decode(out)
	}
	return resp.StatusCode
}

// setup configures an Indian cafe with one item and one table.
func (h *harness) setup(kitchenOn string) (itemID, table string) {
	var st stateResponse
	if c := h.do("GET", "/api/staff/state", nil, true, &st); c != 200 {
		h.t.Fatalf("state %d", c)
	}
	in := st.Settings
	in.ShopName, in.UPIVPA, in.AcceptCash, in.KitchenOn = "Kaapi Corner", "kaapi@okaxis", true, kitchenOn
	in.PublicURL = "http://192.168.1.20:8080"
	if c := h.do("PUT", "/api/staff/settings", in, true, nil); c != 200 {
		h.t.Fatalf("settings %d", c)
	}
	var item shop.Item
	if c := h.do("PUT", "/api/staff/item", shop.Item{Name: "Masala dosa", Category: "Tiffin", PriceMinor: 9000, Diet: shop.Vegan, AllergensReviewed: true, Available: true}, true, &item); c != 200 {
		h.t.Fatalf("item %d", c)
	}
	var tb shop.Table
	if c := h.do("PUT", "/api/staff/table", shop.Table{Label: "Table 4", Active: true}, true, &tb); c != 200 {
		h.t.Fatalf("table %d", c)
	}
	return item.ID, tb.Code
}

func TestStaffKeyRequired(t *testing.T) {
	h := newHarness(t)
	for _, p := range []string{"/api/staff/state", "/api/staff/board", "/api/staff/close"} {
		if c := h.do("GET", p, nil, false, nil); c != http.StatusUnauthorized {
			t.Errorf("%s without key: %d", p, c)
		}
	}
	req, _ := http.NewRequest("GET", h.srv.URL+"/api/staff/state", nil)
	req.Header.Set("X-Staff-Key", "WRONGWRONGWRONG1")
	resp, _ := http.DefaultClient.Do(req)
	if resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("wrong key: %d", resp.StatusCode)
	}
	resp.Body.Close()
}

func TestStaffKeySurvivesRestart(t *testing.T) {
	path := filepath.Join(t.TempDir(), "d.json")
	a, err := OpenStore(path)
	if err != nil {
		t.Fatal(err)
	}
	b, err := OpenStore(path)
	if err != nil {
		t.Fatal(err)
	}
	var ka, kb string
	a.Read(func(sh *shop.Shop) { ka = sh.StaffKey })
	b.Read(func(sh *shop.Shop) { kb = sh.StaffKey })
	if ka == "" || ka != kb {
		t.Fatalf("keys %q %q", ka, kb)
	}
	info, _ := os.Stat(path)
	if info.Mode().Perm() != 0o600 {
		t.Fatalf("data file mode %v", info.Mode().Perm())
	}
}

func TestCorruptDataFileRefused(t *testing.T) {
	path := filepath.Join(t.TempDir(), "d.json")
	_ = os.WriteFile(path, []byte("{not json"), 0o600)
	if _, err := OpenStore(path); err == nil {
		t.Fatal("corrupt file accepted")
	}
}

func TestCustomerToKitchenToCashier(t *testing.T) {
	h := newHarness(t)
	itemID, table := h.setup(shop.KitchenOnOrder)

	var menu menuResponse
	if c := h.do("GET", "/api/public/menu?table="+table, nil, false, &menu); c != 200 {
		t.Fatalf("menu %d", c)
	}
	if menu.ShopName != "Kaapi Corner" || menu.TableLabel != "Table 4" || menu.Menu.Shown != 1 {
		t.Fatalf("menu %+v", menu)
	}
	if c := h.do("GET", "/api/public/menu?table=AAAAAA", nil, false, nil); c != 404 {
		t.Fatalf("unknown table menu %d", c)
	}
	if c := h.do("GET", "/api/public/menu?table="+table+"&avoid=Lupin", nil, false, nil); c != 400 {
		t.Fatalf("unknown allergen %d", c)
	}

	cart := cartRequest{Table: table, Lines: []shop.LineRequest{{ItemID: itemID, Qty: 2}}, Note: "no onion"}
	var q quoteResponse
	if c := h.do("POST", "/api/public/quote", cart, false, &q); c != 200 || q.Totals.TotalMinor != 18000 {
		t.Fatalf("quote %d %+v", c, q)
	}
	var placed struct {
		Token  string `json:"token"`
		Number int    `json:"number"`
	}
	if c := h.do("POST", "/api/public/orders", cart, false, &placed); c != 201 || placed.Number != 1 {
		t.Fatalf("place %d %+v", c, placed)
	}

	var view orderView
	h.do("GET", "/api/public/orders/"+placed.Token, nil, false, &view)
	if view.Status != shop.Queued || view.Pay == nil || !strings.Contains(view.Pay.Link, "am=180.00") {
		t.Fatalf("view %+v", view)
	}

	resp, err := http.Get(h.srv.URL + "/api/public/orders/" + placed.Token + "/pay.svg")
	if err != nil {
		t.Fatal(err)
	}
	if resp.Header.Get("Content-Type") != "image/svg+xml" || resp.StatusCode != 200 {
		t.Fatalf("pay.svg %d %s", resp.StatusCode, resp.Header.Get("Content-Type"))
	}
	resp.Body.Close()

	var board boardResponse
	h.do("GET", "/api/staff/board", nil, true, &board)
	if len(board.Orders) != 1 || board.Orders[0].Note != "no onion" {
		t.Fatalf("board %+v", board)
	}
	for _, st := range []shop.Status{shop.Preparing, shop.Ready} {
		if c := h.do("POST", "/api/staff/orders/"+placed.Token+"/status", map[string]any{"status": st}, true, nil); c != 200 {
			t.Fatalf("-> %s: %d", st, c)
		}
	}
	if c := h.do("POST", "/api/staff/orders/"+placed.Token+"/payment", map[string]any{"method": "upi", "reference": "634512345678"}, true, nil); c != 200 {
		t.Fatalf("payment %d", c)
	}
	if c := h.do("POST", "/api/staff/orders/"+placed.Token+"/payment", map[string]any{"method": "cash"}, true, nil); c != 409 {
		t.Fatalf("second payment %d", c)
	}
	h.do("POST", "/api/staff/orders/"+placed.Token+"/status", map[string]any{"status": "served"}, true, nil)

	// the customer sees paid, but never the reference
	raw := h.raw("/api/public/orders/" + placed.Token)
	if strings.Contains(raw, "634512345678") || !strings.Contains(raw, `"paid":true`) {
		t.Fatalf("customer view %s", raw)
	}
	if c := h.do("GET", "/api/public/orders/"+placed.Token+"/pay.svg", nil, false, nil); c != 404 {
		t.Fatalf("pay.svg after paying %d", c)
	}

	var closeOut shop.DayClose
	h.do("GET", "/api/staff/close?day=2026-12-08", nil, true, &closeOut)
	if closeOut.Orders != 1 || closeOut.PaidMinor != 18000 || len(closeOut.ByMethod) != 1 {
		t.Fatalf("close %+v", closeOut)
	}
	req, _ := http.NewRequest("GET", h.srv.URL+"/api/staff/close.csv?day=2026-12-08", nil)
	req.Header.Set("X-Staff-Key", h.key)
	resp, _ = http.DefaultClient.Do(req)
	var buf bytes.Buffer
	_, _ = buf.ReadFrom(resp.Body)
	resp.Body.Close()
	if !strings.Contains(buf.String(), "Masala dosa,2,90.00,180.00") {
		t.Fatalf("csv %s", buf.String())
	}
}

func (h *harness) raw(path string) string {
	resp, err := http.Get(h.srv.URL + path)
	if err != nil {
		h.t.Fatal(err)
	}
	defer resp.Body.Close()
	var buf bytes.Buffer
	_, _ = buf.ReadFrom(resp.Body)
	return buf.String()
}

func TestPayFirstAndCustomerCancel(t *testing.T) {
	h := newHarness(t)
	itemID, table := h.setup(shop.KitchenOnPayment)
	cart := cartRequest{Table: table, Lines: []shop.LineRequest{{ItemID: itemID, Qty: 1}}}
	var a, b struct{ Token string }
	h.do("POST", "/api/public/orders", cart, false, &a)
	h.do("POST", "/api/public/orders", cart, false, &b)

	var board boardResponse
	h.do("GET", "/api/staff/board", nil, true, &board)
	if board.Orders[0].Status != shop.AwaitingPayment {
		t.Fatalf("status %s", board.Orders[0].Status)
	}
	if c := h.do("POST", "/api/public/orders/"+a.Token+"/cancel", map[string]any{}, false, nil); c != 200 {
		t.Fatalf("cancel %d", c)
	}
	h.do("POST", "/api/staff/orders/"+b.Token+"/payment", map[string]any{"method": "cash"}, true, nil)
	if c := h.do("POST", "/api/public/orders/"+b.Token+"/cancel", map[string]any{}, false, nil); c != 409 {
		t.Fatalf("cancel paid %d", c)
	}
	h.do("GET", "/api/staff/board", nil, true, &board)
	if len(board.Orders) != 1 || board.Orders[0].Status != shop.Queued {
		t.Fatalf("board %+v", board.Orders)
	}
}

func TestPublicPostNeedsJSON(t *testing.T) {
	h := newHarness(t)
	_, table := h.setup(shop.KitchenOnOrder)
	resp, err := http.Post(h.srv.URL+"/api/public/orders", "text/plain", strings.NewReader(`{"table":"`+table+`","lines":[]}`))
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != 400 {
		t.Fatalf("text/plain post: %d", resp.StatusCode)
	}
	var e map[string]string
	if c := h.do("POST", "/api/public/orders", map[string]any{"table": table, "lines": []any{}, "price": 1}, false, &e); c != 400 || !strings.Contains(e["error"], "unknown field") {
		t.Fatalf("unknown field: %d %v", c, e)
	}
}

func TestTableCardAndPages(t *testing.T) {
	h := newHarness(t)
	_, table := h.setup(shop.KitchenOnOrder)
	var card map[string]string
	if c := h.do("GET", "/api/staff/table-card?code="+table, nil, true, &card); c != 200 {
		t.Fatalf("card %d", c)
	}
	if card["url"] != "http://192.168.1.20:8080/t/"+table || !strings.HasPrefix(card["svg"], "<svg") {
		t.Fatalf("card %v", card["url"])
	}
	if !strings.Contains(h.raw("/t/"+table), "<title>customer</title>") || !strings.Contains(h.raw("/o/whatever"), "customer") {
		t.Fatal("customer page not served")
	}
	if !strings.Contains(h.raw("/"), "<title>staff</title>") {
		t.Fatal("staff page not served")
	}
}

func TestPrune(t *testing.T) {
	h := newHarness(t)
	var out map[string]any
	if c := h.do("POST", "/api/staff/prune", map[string]string{"before": "2026-12-01"}, true, &out); c != 200 {
		t.Fatalf("prune %d %v", c, out)
	}
	if c := h.do("POST", "/api/staff/prune", map[string]string{"before": "last week"}, true, nil); c != 400 {
		t.Fatalf("bad prune %d", c)
	}
}
