package shop

import (
	"errors"
	"fmt"
	"net/url"
	"regexp"
	"sort"
	"strconv"
	"strings"
)

// Payment goes straight from the customer's own app to the shop's own account.
// The tool never touches the money and never talks to a bank: it only builds
// the code the customer scans or taps, and lets the cashier record that the
// money arrived. That is what makes it commission-free — there is nobody in
// the middle to take a cut.

// ---------- UPI (India) ----------

// vpaPattern is the shape of a UPI virtual payment address: a handle, an @,
// and the PSP's suffix. It is a sanity check for typos, not a lookup — whether
// the address exists is something only the customer's UPI app can tell.
var vpaPattern = regexp.MustCompile(`^[a-zA-Z0-9.\-_]{2,256}@[a-zA-Z][a-zA-Z0-9.\-]{1,63}$`)

// ValidVPA reports whether vpa looks like a UPI address.
func ValidVPA(vpa string) bool { return vpaPattern.MatchString(vpa) }

// UPIIntent builds a upi://pay link in the form of NPCI's UPI deep-linking
// specification: pa (payee address), pn (payee name), am (amount), cu (INR)
// and tn (a note the customer sees). Tapping it on a phone offers every
// installed UPI app with the amount already filled in; the same text in a QR
// code works from any UPI app's scanner.
//
// No tr or mc parameter is sent: those identify a registered merchant, and
// some apps refuse a link that carries them for an ordinary bank VPA.
func UPIIntent(vpa, payee string, amountMinor int64, note string) (string, error) {
	if !ValidVPA(vpa) {
		return "", fmt.Errorf("%q is not a UPI address (it should look like name@bank)", vpa)
	}
	if amountMinor <= 0 {
		return "", errors.New("a UPI request needs an amount above zero")
	}
	esc := func(s string) string { return strings.ReplaceAll(url.QueryEscape(s), "+", "%20") }
	link := "upi://pay?pa=" + esc(vpa)
	if p := strings.TrimSpace(payee); p != "" {
		link += "&pn=" + esc(p)
	}
	link += "&am=" + Decimal(amountMinor) + "&cu=INR"
	if n := strings.TrimSpace(note); n != "" {
		link += "&tn=" + esc(truncate(n, 50))
	}
	return link, nil
}

// ---------- QR Ph (Philippines) ----------

// QR Ph is the Philippines' national QR standard, built on the EMVCo
// Merchant-Presented Mode specification: a string of ID-length-value fields,
// two digits of ID, two digits of length, then the value, closed by a CRC in
// field 63. The owner's bank or e-wallet issues the shop a static QR Ph code;
// the owner scans it once with any QR reader and pastes the text here.

// TLV is one top-level field of an EMV QR payload.
type TLV struct {
	ID    string `json:"id"`
	Value string `json:"value"`
}

// ParseEMV splits a payload into its top-level fields and checks the CRC.
func ParseEMV(payload string) ([]TLV, error) {
	payload = strings.TrimSpace(payload)
	if !strings.HasPrefix(payload, "000201") {
		return nil, errors.New("this is not an EMV QR payload: it should start with 000201")
	}
	var fields []TLV
	for i := 0; i < len(payload); {
		if i+4 > len(payload) {
			return nil, fmt.Errorf("the payload ends mid-field at character %d", i)
		}
		id := payload[i : i+2]
		n, err := strconv.Atoi(payload[i+2 : i+4])
		if err != nil || !isDigits(id) {
			return nil, fmt.Errorf("bad field header %q at character %d", payload[i:i+4], i)
		}
		if i+4+n > len(payload) {
			return nil, fmt.Errorf("field %s says it is %d long but the payload ends first", id, n)
		}
		fields = append(fields, TLV{ID: id, Value: payload[i+4 : i+4+n]})
		i += 4 + n
	}
	last := fields[len(fields)-1]
	if last.ID != "63" || len(last.Value) != 4 {
		return nil, errors.New("the payload has no CRC (field 63) at the end — it may have been cut short")
	}
	want := fmt.Sprintf("%04X", CRC16(payload[:len(payload)-4]))
	if !strings.EqualFold(last.Value, want) {
		return nil, fmt.Errorf("the CRC is %s but the content gives %s — the text was changed or mistyped", last.Value, want)
	}
	return fields, nil
}

// QRPhInfo is what the settings screen shows back to the owner after reading
// their pasted code, so they can see it is the account they meant.
type QRPhInfo struct {
	MerchantName string `json:"merchantName"`
	City         string `json:"city"`
	Currency     string `json:"currency"`
	Country      string `json:"country"`
	Dynamic      bool   `json:"dynamic"`
	HasAmount    bool   `json:"hasAmount"`
}

// CheckQRPh validates a pasted static QR Ph payload: correct CRC, currency
// 608 (peso), country PH, and no amount already fixed in it.
func CheckQRPh(payload string) (QRPhInfo, error) {
	fields, err := ParseEMV(payload)
	if err != nil {
		return QRPhInfo{}, err
	}
	var info QRPhInfo
	for _, f := range fields {
		switch f.ID {
		case "01":
			info.Dynamic = f.Value == "12"
		case "53":
			info.Currency = f.Value
		case "54":
			info.HasAmount = true
		case "58":
			info.Country = f.Value
		case "59":
			info.MerchantName = f.Value
		case "60":
			info.City = f.Value
		}
	}
	if info.Currency != "608" {
		return info, fmt.Errorf("the code's currency is %q, not 608 (Philippine peso)", info.Currency)
	}
	if info.Country != "PH" {
		return info, fmt.Errorf("the code's country is %q, not PH", info.Country)
	}
	if info.HasAmount {
		return info, errors.New("this code already has an amount fixed in it — paste your shop's static code, not one generated for a single payment")
	}
	return info, nil
}

// QRPhWithAmount returns the static payload re-issued with the amount in field
// 54 and the point-of-initiation field 01 set to 12 (dynamic, one payment), with
// the CRC recomputed. Fields are written in ascending ID order.
//
// Whether a given bank's app honours an amount added this way is up to the
// bank; the owner turns this on only after testing it with their own account.
func QRPhWithAmount(payload string, amountMinor int64) (string, error) {
	if amountMinor <= 0 {
		return "", errors.New("an amount above zero is required")
	}
	fields, err := ParseEMV(payload)
	if err != nil {
		return "", err
	}
	kept := make([]TLV, 0, len(fields)+1)
	for _, f := range fields {
		switch f.ID {
		case "54", "63":
			continue
		case "01":
			f.Value = "12"
		}
		kept = append(kept, f)
	}
	kept = append(kept, TLV{ID: "54", Value: Decimal(amountMinor)})
	sort.SliceStable(kept, func(i, j int) bool { return kept[i].ID < kept[j].ID })
	var b strings.Builder
	for _, f := range kept {
		fmt.Fprintf(&b, "%s%02d%s", f.ID, len(f.Value), f.Value)
	}
	b.WriteString("6304")
	return b.String() + fmt.Sprintf("%04X", CRC16(b.String())), nil
}

// CRC16 is CRC-16/CCITT-FALSE (polynomial 0x1021, initial 0xFFFF), the
// checksum EMV QR codes carry in field 63.
func CRC16(s string) uint16 {
	crc := uint16(0xFFFF)
	for i := 0; i < len(s); i++ {
		crc ^= uint16(s[i]) << 8
		for range 8 {
			if crc&0x8000 != 0 {
				crc = crc<<1 ^ 0x1021
			} else {
				crc <<= 1
			}
		}
	}
	return crc
}

// ---------- recording a payment ----------

// refPattern is a payment reference as a cashier copies it from a bank app or
// a soundbox slip: the UPI reference number, a GCash or Maya reference.
var refPattern = regexp.MustCompile(`^[A-Za-z0-9\-]{4,35}$`)

func isDigits(s string) bool {
	for _, r := range s {
		if r < '0' || r > '9' {
			return false
		}
	}
	return s != ""
}

func truncate(s string, n int) string {
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	return string(r[:n])
}
