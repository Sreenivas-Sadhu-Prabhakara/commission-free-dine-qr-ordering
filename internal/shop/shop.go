// Package shop is the whole of the ordering logic: the menu with its diet and
// allergen marks, the tables and stalls that carry a QR card, orders and their
// kitchen states, the payment codes, and the end-of-day close. It does no I/O;
// the caller passes in the clock and stores the result.
package shop

import (
	"crypto/rand"
	"encoding/base32"
	"errors"
	"fmt"
	"net/url"
	"regexp"
	"strings"
)

// Market decides the currency and the payment rail.
type Market string

const (
	India       Market = "IN"
	Philippines Market = "PH"
)

// Symbol is the currency sign shown on prices.
func (m Market) Symbol() string {
	if m == Philippines {
		return "₱"
	}
	return "₹"
}

// Currency is the ISO 4217 code.
func (m Market) Currency() string {
	if m == Philippines {
		return "PHP"
	}
	return "INR"
}

// Method is how an order was paid.
type Method string

const (
	MethodUPI  Method = "upi"
	MethodQRPh Method = "qrph"
	MethodCash Method = "cash"
)

// When decides when an order reaches the kitchen.
const (
	KitchenOnOrder   = "order"   // dine-in, pay after eating
	KitchenOnPayment = "payment" // counter service, pay first
)

// DefaultAllergens follows the allergen list in the Codex General Standard for
// the Labelling of Prepackaged Foods (CXS 1-1985) as a starting point. Codex
// has been revising that list and national rules differ, so the owner adds or
// removes entries to match the rules and the menu they have.
var DefaultAllergens = []string{
	"Cereals containing gluten",
	"Crustaceans",
	"Eggs",
	"Fish",
	"Peanuts",
	"Soybeans",
	"Milk",
	"Tree nuts",
	"Sulphites",
}

// Settings is everything the owner configures once.
type Settings struct {
	ShopName  string `json:"shopName"`
	Market    Market `json:"market"`
	KitchenOn string `json:"kitchenOn"`

	// PublicURL is the address customers' phones reach this machine at on
	// the shop's Wi-Fi, e.g. http://192.168.1.20:8080. Table cards encode it.
	PublicURL string `json:"publicUrl"`

	UPIVPA       string `json:"upiVpa"`
	UPIPayeeName string `json:"upiPayeeName"`

	QRPhPayload     string `json:"qrphPayload"`
	QRPhEmbedAmount bool   `json:"qrphEmbedAmount"`

	AcceptCash bool `json:"acceptCash"`

	// Tax is a user-set rate, never a built-in one: what applies depends on
	// the business's own registration. Zero means prices are shown as final.
	TaxLabel     string `json:"taxLabel"`
	TaxRateBP    int    `json:"taxRateBp"`
	TaxInclusive bool   `json:"taxInclusive"`

	// AggregatorRateBP is the commission the owner would otherwise pay, used
	// only to show what the day's own-channel sales saved.
	AggregatorRateBP int `json:"aggregatorRateBp"`

	Allergens []string `json:"allergens"`
}

// Diet is the vegetarian mark on an item, ordered from most to least strict.
type Diet string

const (
	Vegan  Diet = "vegan"
	Veg    Diet = "veg"
	Egg    Diet = "egg"
	NonVeg Diet = "nonveg"
)

func (d Diet) rank() int {
	switch d {
	case Vegan:
		return 0
	case Veg:
		return 1
	case Egg:
		return 2
	case NonVeg:
		return 3
	}
	return -1
}

// Item is one dish or drink on the menu.
type Item struct {
	ID                string   `json:"id"`
	Name              string   `json:"name"`
	Category          string   `json:"category"`
	Description       string   `json:"description"`
	PriceMinor        int64    `json:"priceMinor"`
	Diet              Diet     `json:"diet"`
	Allergens         []string `json:"allergens"`
	AllergensReviewed bool     `json:"allergensReviewed"`
	Available         bool     `json:"available"`
}

// Table is a table, a counter seat or a food-court stall: anything with its
// own QR card.
type Table struct {
	Code   string `json:"code"`
	Label  string `json:"label"`
	Active bool   `json:"active"`
}

// Shop is the whole saved state.
type Shop struct {
	StaffKey string   `json:"staffKey"`
	Settings Settings `json:"settings"`
	Items    []Item   `json:"items"`
	Tables   []Table  `json:"tables"`
	Orders   []Order  `json:"orders"`
	NextItem int      `json:"nextItem"`
}

// New returns an empty shop with defaults and a fresh staff key.
func New() *Shop {
	s := &Shop{}
	s.Normalise()
	return s
}

// Normalise fills in defaults after loading, so an older or hand-edited data
// file still works.
func (s *Shop) Normalise() {
	if s.StaffKey == "" {
		s.StaffKey = RandomCode(16)
	}
	if s.Settings.Market != Philippines {
		s.Settings.Market = India
	}
	if s.Settings.KitchenOn != KitchenOnPayment {
		s.Settings.KitchenOn = KitchenOnOrder
	}
	if s.Settings.Allergens == nil {
		s.Settings.Allergens = append([]string(nil), DefaultAllergens...)
	}
	if s.Settings.ShopName == "" {
		s.Settings.ShopName = "Our cafe"
	}
	if s.Items == nil {
		s.Items = []Item{}
	}
	if s.Tables == nil {
		s.Tables = []Table{}
	}
	if s.Orders == nil {
		s.Orders = []Order{}
	}
}

// RandomCode returns n characters of unguessable base32.
func RandomCode(n int) string {
	buf := make([]byte, n)
	if _, err := rand.Read(buf); err != nil {
		panic("crypto/rand failed: " + err.Error()) // the OS has no entropy; nothing safe to do
	}
	return base32.StdEncoding.EncodeToString(buf)[:n]
}

// ---------- settings ----------

// PutSettings validates and saves the settings.
func (s *Shop) PutSettings(in Settings) error {
	in.ShopName = strings.TrimSpace(in.ShopName)
	if in.ShopName == "" || len([]rune(in.ShopName)) > 60 {
		return errors.New("the shop name must be 1 to 60 characters")
	}
	if in.Market != India && in.Market != Philippines {
		return fmt.Errorf("market %q is not IN or PH", in.Market)
	}
	if in.KitchenOn != KitchenOnOrder && in.KitchenOn != KitchenOnPayment {
		return fmt.Errorf("kitchenOn %q is not %q or %q", in.KitchenOn, KitchenOnOrder, KitchenOnPayment)
	}
	publicURL, err := cleanPublicURL(in.PublicURL)
	if err != nil {
		return err
	}
	in.PublicURL = publicURL
	in.UPIVPA = strings.TrimSpace(in.UPIVPA)
	if in.UPIVPA != "" && !ValidVPA(in.UPIVPA) {
		return fmt.Errorf("%q is not a UPI address (it should look like name@bank)", in.UPIVPA)
	}
	in.UPIPayeeName = strings.TrimSpace(truncate(in.UPIPayeeName, 50))
	in.QRPhPayload = strings.TrimSpace(in.QRPhPayload)
	if in.QRPhPayload != "" {
		if _, err := CheckQRPh(in.QRPhPayload); err != nil {
			return fmt.Errorf("QR Ph code: %w", err)
		}
	}
	if in.TaxRateBP < 0 || in.TaxRateBP > 5000 {
		return errors.New("the tax rate must be between 0% and 50%")
	}
	in.TaxLabel = strings.TrimSpace(truncate(in.TaxLabel, 20))
	if in.TaxRateBP > 0 && in.TaxLabel == "" {
		in.TaxLabel = "Tax"
	}
	if in.AggregatorRateBP < 0 || in.AggregatorRateBP > 5000 {
		return errors.New("the aggregator commission must be between 0% and 50%")
	}
	clean := []string{}
	seen := map[string]bool{}
	for _, a := range in.Allergens {
		a = strings.TrimSpace(a)
		if a == "" || seen[strings.ToLower(a)] {
			continue
		}
		if len([]rune(a)) > 40 {
			return fmt.Errorf("allergen %q is longer than 40 characters", a)
		}
		seen[strings.ToLower(a)] = true
		clean = append(clean, a)
	}
	if len(clean) > 30 {
		return errors.New("at most 30 allergens can be listed")
	}
	in.Allergens = clean
	s.Settings = in
	return nil
}

func cleanPublicURL(raw string) (string, error) {
	raw = strings.TrimRight(strings.TrimSpace(raw), "/")
	if raw == "" {
		return "", nil
	}
	u, err := url.Parse(raw)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" || u.Path != "" || u.RawQuery != "" || u.Fragment != "" || u.User != nil {
		return "", fmt.Errorf("%q is not an address like http://192.168.1.20:8080", raw)
	}
	return u.String(), nil
}

// TableURL is the address a table's QR card opens.
func (s *Shop) TableURL(code string) (string, error) {
	if s.Settings.PublicURL == "" {
		return "", errors.New("set the address customers' phones use (Settings, public address) before printing cards")
	}
	return s.Settings.PublicURL + "/t/" + code, nil
}

// Methods lists the payment methods the shop can take right now.
func (s *Shop) Methods() []Method {
	var out []Method
	if s.Settings.Market == India && s.Settings.UPIVPA != "" {
		out = append(out, MethodUPI)
	}
	if s.Settings.Market == Philippines && s.Settings.QRPhPayload != "" {
		out = append(out, MethodQRPh)
	}
	if s.Settings.AcceptCash {
		out = append(out, MethodCash)
	}
	return out
}

func (s *Shop) accepts(m Method) bool {
	for _, have := range s.Methods() {
		if have == m {
			return true
		}
	}
	return false
}

// ---------- menu items ----------

// PutItem adds an item (empty ID) or replaces one, after validating it.
func (s *Shop) PutItem(in Item) (Item, error) {
	in.Name = strings.TrimSpace(in.Name)
	in.Category = strings.TrimSpace(in.Category)
	in.Description = strings.TrimSpace(in.Description)
	if in.Name == "" || len([]rune(in.Name)) > 80 {
		return Item{}, errors.New("an item name must be 1 to 80 characters")
	}
	if len([]rune(in.Category)) > 40 || len([]rune(in.Description)) > 300 {
		return Item{}, errors.New("category is limited to 40 characters and description to 300")
	}
	if in.Category == "" {
		in.Category = "Menu"
	}
	if in.PriceMinor <= 0 || in.PriceMinor > MaxPriceMinor {
		return Item{}, errors.New("the price must be above zero")
	}
	if in.Diet.rank() < 0 {
		return Item{}, fmt.Errorf("diet %q is not vegan, veg, egg or nonveg", in.Diet)
	}
	known := map[string]string{}
	for _, a := range s.Settings.Allergens {
		known[strings.ToLower(a)] = a
	}
	allergens := []string{}
	for _, a := range in.Allergens {
		canonical, ok := known[strings.ToLower(strings.TrimSpace(a))]
		if !ok {
			return Item{}, fmt.Errorf("%q is not in the shop's allergen list — add it under settings first", a)
		}
		allergens = append(allergens, canonical)
	}
	in.Allergens = allergens

	if in.ID == "" {
		s.NextItem++
		in.ID = fmt.Sprintf("i%d", s.NextItem)
		s.Items = append(s.Items, in)
		return in, nil
	}
	for i := range s.Items {
		if s.Items[i].ID == in.ID {
			s.Items[i] = in
			return in, nil
		}
	}
	return Item{}, fmt.Errorf("no item %q", in.ID)
}

// RemoveItem deletes an item. Orders already placed keep their own copy of
// the name and price, so history is unaffected.
func (s *Shop) RemoveItem(id string) bool {
	for i := range s.Items {
		if s.Items[i].ID == id {
			s.Items = append(s.Items[:i], s.Items[i+1:]...)
			return true
		}
	}
	return false
}

func (s *Shop) item(id string) (Item, bool) {
	for _, it := range s.Items {
		if it.ID == id {
			return it, true
		}
	}
	return Item{}, false
}

// ---------- tables ----------

var tableCodePattern = regexp.MustCompile(`^[A-Z2-7]{6}$`)

// PutTable adds a table (empty code: the server mints an unguessable one) or
// renames/disables an existing one.
func (s *Shop) PutTable(in Table) (Table, error) {
	in.Label = strings.TrimSpace(in.Label)
	if in.Label == "" || len([]rune(in.Label)) > 30 {
		return Table{}, errors.New("a table label must be 1 to 30 characters")
	}
	if in.Code == "" {
		if len(s.Tables) >= 500 {
			return Table{}, errors.New("500 tables is the limit")
		}
		for {
			in.Code = RandomCode(6)
			if _, taken := s.Table(in.Code); !taken {
				break
			}
		}
		s.Tables = append(s.Tables, in)
		return in, nil
	}
	for i := range s.Tables {
		if s.Tables[i].Code == in.Code {
			s.Tables[i] = in
			return in, nil
		}
	}
	return Table{}, fmt.Errorf("no table %q", in.Code)
}

// RemoveTable deletes a table's card. Its old QR code stops working.
func (s *Shop) RemoveTable(code string) bool {
	for i := range s.Tables {
		if s.Tables[i].Code == code {
			s.Tables = append(s.Tables[:i], s.Tables[i+1:]...)
			return true
		}
	}
	return false
}

// Table finds a table by its code.
func (s *Shop) Table(code string) (Table, bool) {
	code = strings.ToUpper(strings.TrimSpace(code))
	if !tableCodePattern.MatchString(code) {
		return Table{}, false
	}
	for _, t := range s.Tables {
		if t.Code == code {
			return t, true
		}
	}
	return Table{}, false
}
