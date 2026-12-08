package main

import (
	"crypto/subtle"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"mime"
	"net/http"
	"strings"
	"time"

	"github.com/sreenivas-sadhu-prabhakara/commission-free-dine-qr-ordering/internal/qr"
	"github.com/sreenivas-sadhu-prabhakara/commission-free-dine-qr-ordering/internal/shop"
)

// maxBodyBytes caps every request body; nothing the pages send is large.
const maxBodyBytes = 256 << 10

// Server wires two interfaces over one Store: the customer's menu, reached by
// anyone on the shop's Wi-Fi who scans a table card, and the staff screens —
// kitchen board, cashier, menu, tables, settings — which need the staff key.
type Server struct {
	store *Store
	ui    fs.FS
	mux   *http.ServeMux
	now   func() time.Time
	// lanURLs are addresses this machine was found at on startup, offered to
	// the owner as the public address for table cards.
	lanURLs []string
}

// NewServer builds the router.
func NewServer(store *Store, ui fs.FS, lanURLs []string) *Server {
	s := &Server{store: store, ui: ui, mux: http.NewServeMux(), now: time.Now, lanURLs: lanURLs}
	if s.lanURLs == nil {
		s.lanURLs = []string{}
	}
	s.routes()
	return s
}

func (s *Server) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Referrer-Policy", "no-referrer")
	w.Header().Set("X-Frame-Options", "DENY")
	w.Header().Set("Cache-Control", "no-store")
	s.mux.ServeHTTP(w, r)
}

func (s *Server) routes() {
	s.mux.Handle("GET /", http.FileServerFS(s.ui))
	s.mux.HandleFunc("GET /t/{code}", s.customerPage)
	s.mux.HandleFunc("GET /o/{token}", s.customerPage)

	// customer side: no key, scoped to one table or one order token
	s.mux.HandleFunc("GET /api/public/menu", s.handleMenu)
	s.mux.HandleFunc("POST /api/public/quote", s.handleQuote)
	s.mux.HandleFunc("POST /api/public/orders", s.handlePlace)
	s.mux.HandleFunc("GET /api/public/orders/{token}", s.handleOrderView)
	s.mux.HandleFunc("GET /api/public/orders/{token}/pay.svg", s.handlePaySVG)
	s.mux.HandleFunc("POST /api/public/orders/{token}/cancel", s.handleCustomerCancel)

	// staff side
	staff := func(pattern string, h http.HandlerFunc) { s.mux.Handle(pattern, s.requireStaff(h)) }
	staff("GET /api/staff/state", s.handleState)
	staff("PUT /api/staff/settings", s.handlePutSettings)
	staff("PUT /api/staff/item", s.handlePutItem)
	staff("DELETE /api/staff/item", s.handleDeleteItem)
	staff("PUT /api/staff/table", s.handlePutTable)
	staff("DELETE /api/staff/table", s.handleDeleteTable)
	staff("GET /api/staff/table-card", s.handleTableCard)
	staff("GET /api/staff/board", s.handleBoard)
	staff("POST /api/staff/orders/{token}/status", s.handleStatus)
	staff("POST /api/staff/orders/{token}/payment", s.handlePayment)
	staff("POST /api/staff/orders/{token}/refund", s.handleRefund)
	staff("GET /api/staff/close", s.handleClose)
	staff("GET /api/staff/close.csv", s.handleCloseCSV)
	staff("POST /api/staff/prune", s.handlePrune)
}

func (s *Server) customerPage(w http.ResponseWriter, r *http.Request) {
	page, err := fs.ReadFile(s.ui, "customer.html")
	if err != nil {
		writeError(w, http.StatusInternalServerError, err)
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	_, _ = w.Write(page)
}

// requireStaff checks the X-Staff-Key header. A custom header also means a
// page on another origin cannot make the browser send the request without a
// CORS preflight, which this server never answers.
func (s *Server) requireStaff(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var key string
		s.store.Read(func(sh *shop.Shop) { key = sh.StaffKey })
		got := r.Header.Get("X-Staff-Key")
		if got == "" || subtle.ConstantTimeCompare([]byte(got), []byte(key)) != 1 {
			writeError(w, http.StatusUnauthorized, errors.New("staff key missing or wrong — it is printed in the terminal when the tool starts"))
			return
		}
		next.ServeHTTP(w, r)
	})
}

// ---------- customer side ----------

type menuResponse struct {
	ShopName   string        `json:"shopName"`
	Market     shop.Market   `json:"market"`
	TableLabel string        `json:"tableLabel"`
	Allergens  []string      `json:"allergens"`
	Menu       shop.MenuView `json:"menu"`
	Methods    []shop.Method `json:"methods"`
	PayFirst   bool          `json:"payFirst"`
	TaxLabel   string        `json:"taxLabel"`
	TaxRateBP  int           `json:"taxRateBp"`
	TaxIncl    bool          `json:"taxInclusive"`
}

func (s *Server) handleMenu(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	filter := shop.Filter{Diet: shop.Diet(strings.TrimSpace(q.Get("diet"))), Avoid: q["avoid"]}
	var out menuResponse
	var err error
	s.store.Read(func(sh *shop.Shop) {
		table, ok := sh.Table(q.Get("table"))
		if !ok || !table.Active {
			err = errNotFound("this table's QR code is not active — please ask the staff")
			return
		}
		if err = filter.Validate(sh); err != nil {
			return
		}
		st := sh.Settings
		out = menuResponse{
			ShopName: st.ShopName, Market: st.Market, TableLabel: table.Label,
			Allergens: append([]string{}, st.Allergens...), Menu: sh.Menu(filter),
			Methods: nonNil(sh.Methods()), PayFirst: st.KitchenOn == shop.KitchenOnPayment,
			TaxLabel: st.TaxLabel, TaxRateBP: st.TaxRateBP, TaxIncl: st.TaxInclusive,
		}
	})
	if err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, out)
}

type cartRequest struct {
	Table string             `json:"table"`
	Lines []shop.LineRequest `json:"lines"`
	Note  string             `json:"note"`
}

type quoteResponse struct {
	Lines  []shop.Line `json:"lines"`
	Totals shop.Totals `json:"totals"`
}

func (s *Server) handleQuote(w http.ResponseWriter, r *http.Request) {
	var in cartRequest
	if err := decodeBody(r, &in); err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	var out quoteResponse
	var err error
	s.store.Read(func(sh *shop.Shop) {
		if t, ok := sh.Table(in.Table); !ok || !t.Active {
			err = errNotFound("this table's QR code is not active — please ask the staff")
			return
		}
		out.Lines, out.Totals, err = sh.Quote(in.Lines)
	})
	if err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, out)
}

func (s *Server) handlePlace(w http.ResponseWriter, r *http.Request) {
	var in cartRequest
	if err := decodeBody(r, &in); err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	var placed shop.Order
	if err := s.store.Write(func(sh *shop.Shop) error {
		var err error
		placed, err = sh.Place(in.Table, in.Lines, in.Note, s.now())
		return err
	}); err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	writeJSON(w, http.StatusCreated, map[string]any{"token": placed.Token, "number": placed.Number})
}

// orderView is an order as its customer sees it: no payment reference, no
// other order's details.
type orderView struct {
	ShopName   string        `json:"shopName"`
	Market     shop.Market   `json:"market"`
	Number     int           `json:"number"`
	Day        string        `json:"day"`
	TableLabel string        `json:"tableLabel"`
	TableCode  string        `json:"tableCode"`
	Lines      []shop.Line   `json:"lines"`
	Note       string        `json:"note"`
	Totals     shop.Totals   `json:"totals"`
	Status     shop.Status   `json:"status"`
	Paid       bool          `json:"paid"`
	PaidBy     shop.Method   `json:"paidBy,omitempty"`
	PlacedAt   time.Time     `json:"placedAt"`
	Methods    []shop.Method `json:"methods"`
	PayFirst   bool          `json:"payFirst"`
	Pay        *shop.PayCode `json:"pay,omitempty"`
}

func (s *Server) handleOrderView(w http.ResponseWriter, r *http.Request) {
	var out orderView
	var err error
	s.store.Read(func(sh *shop.Shop) {
		o, ok := sh.Order(r.PathValue("token"))
		if !ok {
			err = errNotFound("no such order")
			return
		}
		out = orderView{
			ShopName: sh.Settings.ShopName, Market: sh.Settings.Market,
			Number: o.Number, Day: o.Day, TableLabel: o.TableLabel, TableCode: o.TableCode,
			Lines: o.Lines, Note: o.Note, Totals: o.Totals, Status: o.Status,
			Paid: o.Payment.Paid, PaidBy: o.Payment.Method, PlacedAt: o.PlacedAt,
			Methods: nonNil(sh.Methods()), PayFirst: sh.Settings.KitchenOn == shop.KitchenOnPayment,
		}
		if !o.Payment.Paid && o.Status != shop.Cancelled {
			if pc, perr := sh.PayCodeFor(*o); perr == nil {
				out.Pay = &pc
			}
		}
	})
	if err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, out)
}

func (s *Server) handlePaySVG(w http.ResponseWriter, r *http.Request) {
	var text string
	var err error
	s.store.Read(func(sh *shop.Shop) {
		o, ok := sh.Order(r.PathValue("token"))
		if !ok {
			err = errNotFound("no such order")
			return
		}
		if o.Payment.Paid || o.Status == shop.Cancelled {
			err = errNotFound("this order needs no payment")
			return
		}
		var pc shop.PayCode
		pc, err = sh.PayCodeFor(*o)
		text = pc.Text
	})
	if err != nil {
		writeErr(w, err)
		return
	}
	writeSVG(w, text)
}

func (s *Server) handleCustomerCancel(w http.ResponseWriter, r *http.Request) {
	if err := requireJSON(r); err != nil {
		writeError(w, http.StatusUnsupportedMediaType, err)
		return
	}
	if err := s.store.Write(func(sh *shop.Shop) error {
		_, err := sh.CustomerCancel(r.PathValue("token"), s.now())
		return err
	}); err != nil {
		writeError(w, http.StatusConflict, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"status": string(shop.Cancelled)})
}

// ---------- staff side ----------

type stateResponse struct {
	Today     string         `json:"today"`
	DataFile  string         `json:"dataFile"`
	LANURLs   []string       `json:"lanUrls"`
	Settings  shop.Settings  `json:"settings"`
	QRPh      *shop.QRPhInfo `json:"qrph,omitempty"`
	Items     []shop.Item    `json:"items"`
	Tables    []shop.Table   `json:"tables"`
	Methods   []shop.Method  `json:"methods"`
	Allergens []string       `json:"defaultAllergens"`
}

func (s *Server) handleState(w http.ResponseWriter, r *http.Request) {
	out := stateResponse{Today: shop.DayOf(s.now()), DataFile: s.store.Path(), LANURLs: s.lanURLs, Allergens: shop.DefaultAllergens}
	s.store.Read(func(sh *shop.Shop) {
		out.Settings = sh.Settings
		out.Items = append([]shop.Item{}, sh.Items...)
		out.Tables = append([]shop.Table{}, sh.Tables...)
		out.Methods = nonNil(sh.Methods())
		if sh.Settings.QRPhPayload != "" {
			if info, err := shop.CheckQRPh(sh.Settings.QRPhPayload); err == nil {
				out.QRPh = &info
			}
		}
	})
	writeJSON(w, http.StatusOK, out)
}

func (s *Server) handlePutSettings(w http.ResponseWriter, r *http.Request) {
	var in shop.Settings
	if err := decodeBody(r, &in); err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	if err := s.store.Write(func(sh *shop.Shop) error { return sh.PutSettings(in) }); err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	s.handleState(w, r)
}

func (s *Server) handlePutItem(w http.ResponseWriter, r *http.Request) {
	var in shop.Item
	if err := decodeBody(r, &in); err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	var saved shop.Item
	if err := s.store.Write(func(sh *shop.Shop) error {
		var err error
		saved, err = sh.PutItem(in)
		return err
	}); err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	writeJSON(w, http.StatusOK, saved)
}

func (s *Server) handleDeleteItem(w http.ResponseWriter, r *http.Request) {
	id := r.URL.Query().Get("id")
	if err := s.store.Write(func(sh *shop.Shop) error {
		if !sh.RemoveItem(id) {
			return fmt.Errorf("no item %q", id)
		}
		return nil
	}); err != nil {
		writeError(w, http.StatusNotFound, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"removed": id})
}

func (s *Server) handlePutTable(w http.ResponseWriter, r *http.Request) {
	var in shop.Table
	if err := decodeBody(r, &in); err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	var saved shop.Table
	if err := s.store.Write(func(sh *shop.Shop) error {
		var err error
		saved, err = sh.PutTable(in)
		return err
	}); err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	writeJSON(w, http.StatusOK, saved)
}

func (s *Server) handleDeleteTable(w http.ResponseWriter, r *http.Request) {
	code := r.URL.Query().Get("code")
	if err := s.store.Write(func(sh *shop.Shop) error {
		if !sh.RemoveTable(code) {
			return fmt.Errorf("no table %q", code)
		}
		return nil
	}); err != nil {
		writeError(w, http.StatusNotFound, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"removed": code})
}

// handleTableCard returns the QR code for a table's card as SVG text inside
// JSON — the staff key travels in a header, which an <img> cannot send.
func (s *Server) handleTableCard(w http.ResponseWriter, r *http.Request) {
	var link, label string
	var err error
	s.store.Read(func(sh *shop.Shop) {
		t, ok := sh.Table(r.URL.Query().Get("code"))
		if !ok {
			err = errNotFound("no such table")
			return
		}
		label = t.Label
		link, err = sh.TableURL(t.Code)
	})
	if err != nil {
		writeErr(w, err)
		return
	}
	code, err := qr.Encode(link)
	if err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"label": label, "url": link, "svg": code.SVG()})
}

type boardResponse struct {
	Now    time.Time    `json:"now"`
	Market shop.Market  `json:"market"`
	Orders []shop.Order `json:"orders"`
}

func (s *Server) handleBoard(w http.ResponseWriter, r *http.Request) {
	out := boardResponse{Now: s.now()}
	s.store.Read(func(sh *shop.Shop) {
		out.Market = sh.Settings.Market
		out.Orders = sh.Board()
	})
	writeJSON(w, http.StatusOK, out)
}

func (s *Server) handleStatus(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Status shop.Status `json:"status"`
	}
	if err := decodeBody(r, &in); err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	s.orderWrite(w, func(sh *shop.Shop) (shop.Order, error) {
		return sh.SetStatus(r.PathValue("token"), in.Status, s.now())
	})
}

func (s *Server) handlePayment(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Method    shop.Method `json:"method"`
		Reference string      `json:"reference"`
	}
	if err := decodeBody(r, &in); err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	s.orderWrite(w, func(sh *shop.Shop) (shop.Order, error) {
		return sh.RecordPayment(r.PathValue("token"), in.Method, in.Reference, s.now())
	})
}

func (s *Server) handleRefund(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Reference string `json:"reference"`
	}
	if err := decodeBody(r, &in); err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	s.orderWrite(w, func(sh *shop.Shop) (shop.Order, error) {
		return sh.MarkRefunded(r.PathValue("token"), in.Reference)
	})
}

func (s *Server) orderWrite(w http.ResponseWriter, fn func(sh *shop.Shop) (shop.Order, error)) {
	var saved shop.Order
	if err := s.store.Write(func(sh *shop.Shop) error {
		var err error
		saved, err = fn(sh)
		return err
	}); err != nil {
		writeError(w, http.StatusConflict, err)
		return
	}
	writeJSON(w, http.StatusOK, saved)
}

func (s *Server) day(r *http.Request) string {
	if d := strings.TrimSpace(r.URL.Query().Get("day")); d != "" {
		return d
	}
	return shop.DayOf(s.now())
}

func (s *Server) handleClose(w http.ResponseWriter, r *http.Request) {
	var out shop.DayClose
	var err error
	s.store.Read(func(sh *shop.Shop) { out, err = sh.Close(s.day(r)) })
	if err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	writeJSON(w, http.StatusOK, out)
}

func (s *Server) handleCloseCSV(w http.ResponseWriter, r *http.Request) {
	day := s.day(r)
	var buf strings.Builder
	var err error
	s.store.Read(func(sh *shop.Shop) { err = sh.WriteDayCSV(&buf, day) })
	if err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	w.Header().Set("Content-Type", "text/csv; charset=utf-8")
	w.Header().Set("Content-Disposition", fmt.Sprintf(`attachment; filename="orders-%s.csv"`, day))
	_, _ = io.WriteString(w, buf.String())
}

func (s *Server) handlePrune(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Before string `json:"before"`
	}
	if err := decodeBody(r, &in); err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	var removed int
	if err := s.store.Write(func(sh *shop.Shop) error {
		var err error
		removed, err = sh.PruneBefore(in.Before)
		return err
	}); err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]int{"removed": removed})
}

// ---------- plumbing ----------

type notFound struct{ msg string }

func (e notFound) Error() string { return e.msg }

func errNotFound(msg string) error { return notFound{msg} }

func writeErr(w http.ResponseWriter, err error) {
	var nf notFound
	if errors.As(err, &nf) {
		writeError(w, http.StatusNotFound, err)
		return
	}
	writeError(w, http.StatusBadRequest, err)
}

// requireJSON insists on a JSON content type, so a plain HTML form on some
// other site cannot post to this server without a CORS preflight.
func requireJSON(r *http.Request) error {
	mt, _, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
	if err != nil || mt != "application/json" {
		return errors.New("requests must be sent as application/json")
	}
	return nil
}

func decodeBody(r *http.Request, target any) error {
	if err := requireJSON(r); err != nil {
		return err
	}
	decoder := json.NewDecoder(io.LimitReader(r.Body, maxBodyBytes))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(target); err != nil {
		return fmt.Errorf("could not read the request: %w", err)
	}
	return nil
}

func writeJSON(w http.ResponseWriter, status int, payload any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(payload)
}

func writeError(w http.ResponseWriter, status int, err error) {
	writeJSON(w, status, map[string]string{"error": err.Error()})
}

func writeSVG(w http.ResponseWriter, text string) {
	code, err := qr.Encode(text)
	if err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	w.Header().Set("Content-Type", "image/svg+xml")
	_, _ = io.WriteString(w, code.SVG())
}

func nonNil[T any](v []T) []T {
	if v == nil {
		return []T{}
	}
	return v
}
