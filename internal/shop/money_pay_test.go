package shop

import (
	"fmt"
	"strings"
	"testing"
)

func TestParseMinor(t *testing.T) {
	good := map[string]int64{
		"120": 12000, "120.5": 12050, "120.05": 12005, "1,20,000.50": 12000050,
		"₹ 45": 4500, "₱1,234.00": 123400, ".75": 75, "0.01": 1,
	}
	for in, want := range good {
		got, err := ParseMinor(in)
		if err != nil || got != want {
			t.Errorf("ParseMinor(%q) = %d, %v; want %d", in, got, err, want)
		}
	}
	for _, bad := range []string{"", "12.345", "12.", "abc", "-5", "1e3", "12.3.4", "9999999999999"} {
		if _, err := ParseMinor(bad); err == nil {
			t.Errorf("ParseMinor(%q) accepted", bad)
		}
	}
}

func TestFormat(t *testing.T) {
	cases := []struct {
		minor int64
		m     Market
		want  string
	}{
		{0, India, "₹0.00"},
		{12345, India, "₹123.45"},
		{12345678, India, "₹1,23,456.78"},
		{1234567890, India, "₹1,23,45,678.90"},
		{12345678, Philippines, "₱123,456.78"},
		{100000000, Philippines, "₱1,000,000.00"},
		{-505, India, "-₹5.05"},
	}
	for _, c := range cases {
		if got := Format(c.minor, c.m); got != c.want {
			t.Errorf("Format(%d, %s) = %q, want %q", c.minor, c.m, got, c.want)
		}
	}
	if Decimal(24500) != "245.00" || Decimal(7) != "0.07" {
		t.Fatal("Decimal")
	}
}

func TestRounding(t *testing.T) {
	// 5% of 10.10 = 0.505 -> 0.51 (half up); 5% of 10.09 = 0.5045 -> 0.50
	if shareBP(1010, 500) != 51 || shareBP(1009, 500) != 50 {
		t.Fatalf("shareBP: %d %d", shareBP(1010, 500), shareBP(1009, 500))
	}
	if roundDiv(5, 2) != 3 || roundDiv(4, 3) != 1 || roundDiv(0, 7) != 0 {
		t.Fatal("roundDiv")
	}
}

func TestVPA(t *testing.T) {
	for _, ok := range []string{"kaapi.corner@okhdfcbank", "9876543210@ybl", "shop-1_a@paytm"} {
		if !ValidVPA(ok) {
			t.Errorf("%q refused", ok)
		}
	}
	for _, bad := range []string{"", "nobank", "@ybl", "a@", "x@ybl", "sp ace@ybl", "a@b@c"} {
		if ValidVPA(bad) {
			t.Errorf("%q accepted", bad)
		}
	}
}

func TestUPIIntent(t *testing.T) {
	link, err := UPIIntent("kaapi.corner@okhdfcbank", "Kaapi & Co", 24550, "Table 4 #17")
	if err != nil {
		t.Fatal(err)
	}
	want := "upi://pay?pa=kaapi.corner%40okhdfcbank&pn=Kaapi%20%26%20Co&am=245.50&cu=INR&tn=Table%204%20%2317"
	if link != want {
		t.Fatalf("link\n got %s\nwant %s", link, want)
	}
	if strings.Contains(link, "&tr=") || strings.Contains(link, "&mc=") {
		t.Fatal("merchant-only parameters must not be sent")
	}
	if _, err := UPIIntent("bad", "x", 100, ""); err == nil {
		t.Fatal("bad VPA accepted")
	}
	if _, err := UPIIntent("a.b@ybl", "x", 0, ""); err == nil {
		t.Fatal("zero amount accepted")
	}
}

func TestCRC16KnownVector(t *testing.T) {
	// CRC-16/CCITT-FALSE check value.
	if got := CRC16("123456789"); got != 0x29B1 {
		t.Fatalf("CRC16 = %04X, want 29B1", got)
	}
}

// staticQRPh builds a plausible static merchant payload with a valid CRC.
func staticQRPh() string {
	tlv := func(id, v string) string { return fmt.Sprintf("%s%02d%s", id, len(v), v) }
	body := tlv("00", "01") + tlv("01", "11") +
		tlv("27", tlv("00", "com.p2pqrpay")+tlv("01", "TESTBANK")+tlv("03", "09171234567")) +
		tlv("52", "5814") + tlv("53", "608") + tlv("58", "PH") + tlv("59", "KAPE CORNER") + tlv("60", "MAKATI") + "6304"
	return body + fmt.Sprintf("%04X", CRC16(body))
}

func TestCheckQRPh(t *testing.T) {
	p := staticQRPh()
	info, err := CheckQRPh(p)
	if err != nil {
		t.Fatal(err)
	}
	if info.MerchantName != "KAPE CORNER" || info.City != "MAKATI" || info.Dynamic || info.HasAmount {
		t.Fatalf("info = %+v", info)
	}
	// one changed character breaks the CRC
	tampered := strings.Replace(p, "KAPE", "KAPA", 1)
	if _, err := CheckQRPh(tampered); err == nil || !strings.Contains(err.Error(), "CRC") {
		t.Fatalf("tampered payload: %v", err)
	}
	if _, err := CheckQRPh(p[:len(p)-8]); err == nil {
		t.Fatal("truncated payload accepted")
	}
	if _, err := CheckQRPh("hello"); err == nil {
		t.Fatal("non-EMV accepted")
	}
	withAmount, _ := QRPhWithAmount(p, 100)
	if _, err := CheckQRPh(withAmount); err == nil {
		t.Fatal("a payload with an amount must not be accepted as the shop's static code")
	}
}

func TestQRPhWithAmount(t *testing.T) {
	out, err := QRPhWithAmount(staticQRPh(), 35075)
	if err != nil {
		t.Fatal(err)
	}
	fields, err := ParseEMV(out) // CRC recomputed correctly or this fails
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]string{}
	prev := ""
	for _, f := range fields {
		got[f.ID] = f.Value
		if f.ID < prev {
			t.Fatalf("fields out of order: %s after %s", f.ID, prev)
		}
		prev = f.ID
	}
	if got["01"] != "12" || got["54"] != "350.75" || got["59"] != "KAPE CORNER" {
		t.Fatalf("fields = %v", got)
	}
	// re-issuing a different amount replaces, not duplicates, field 54
	again, _ := QRPhWithAmount(out, 100)
	if strings.Count(again, "5406350.75") != 0 || !strings.Contains(again, "54041.00") {
		t.Fatalf("amount not replaced: %s", again)
	}
}
