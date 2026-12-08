# Commission-Free Dine-In QR Ordering

A QR card on each table or stall opens your own menu on the customer's phone, with vegan, vegetarian, egg and allergen filters. The order goes to a kitchen screen, and the customer pays by **UPI** (India) or **QR Ph** (Philippines) straight into the shop's own account. Nobody in the middle takes a per-order commission.

It is one Go binary with no dependencies outside the standard library. It runs on a laptop or mini-PC in the shop, keeps everything in one JSON file, and makes no outbound network call. Customers' phones reach it over the shop's own Wi-Fi.

Part of **[Open MSME](https://sreenivas-sadhu-prabhakara.github.io/openmsme/)**, a set of free, open-source tools for micro and small businesses in India and the Philippines.
Explainer: https://sreenivas-sadhu-prabhakara.github.io/commission-free-dine-qr-ordering/

## What it does

- **Table and stall QR cards.** Each table gets an unguessable code, and the tool draws the printable card itself with a built-in ISO/IEC 18004 encoder.
- **Phone menu with filters.** Diet filter (vegan ⊂ vegetarian ⊂ veg + egg ⊂ everything). Allergen avoidance hides any dish that contains the allergen, and also any dish whose allergens the owner has not confirmed.
- **Server-priced cart.** The phone sends item ids and quantities, never prices. Tax is an owner-set rate, either included in menu prices or added on top, and is rounded half up to the paisa or centavo. All money is integer minor units.
- **Kitchen board.** Shows open orders oldest first with an age in minutes. Orders move queued → preparing → ready → served (or get cancelled). The shop chooses **pay later** (orders reach the kitchen when placed) or **pay first** (they reach it only once paid).
- **Payment codes.**
  - India: a `upi://pay` link with UPI ID, payee name, exact amount, `INR` and a table/order note. It is tappable on the phone and shown as a QR for scanning.
  - Philippines: the shop's static QR Ph code, which is validated before use. Optionally the tool re-issues it per order with the amount in EMV field 54.
  - Cash at the counter can be turned on in either country.
- **Payment records.** The cashier marks an order paid once the credit shows in the shop's own app. A reference is required for UPI and QR Ph, and one reference can't be recorded against two orders. If a paid order is cancelled, it stays as a *refund owed* until a refund is recorded.
- **Day close.** Sales, money received by route, unpaid orders, refunds owed, average order, and the commission avoided at a rate you enter. Each day exports as a CSV with spreadsheet-formula injection neutralised. Old finished orders can be cleared; open orders and refunds owed are kept.

## Who it's for

Cafes, quick-service counters, dessert and juice bars, carinderias and food-court stalls in India and the Philippines. It fits shops whose dine-in and pickup customers don't need an aggregator. The setup assumes one shop, one Wi-Fi network and one machine to run it on.

## The named rules and standards it implements

| Rule / standard | Where | What the tool does with it |
|---|---|---|
| UPI, operated by NPCI: `upi://pay` deep-link parameters `pa`, `pn`, `am`, `cu`, `tn` | India | Builds the payment link and QR with the exact amount (`internal/shop/pay.go`, `UPIIntent`). Sends no merchant-only `tr`/`mc`. Checks the UPI ID's shape. |
| QR Ph: national QR code standard, BSP Circular No. 1055, Series of 2019 | Philippines | Uses the shop's own static QR Ph code (`CheckQRPh`). Rejects codes that aren't in pesos (608), aren't for PH, have been altered, or already carry an amount. |
| EMVCo QR Code Specification for Payment Systems, Merchant-Presented Mode | Philippines | Parses the payload field by field (`ParseEMV`). Verifies and recomputes the CRC-16/CCITT-FALSE in field 63. Optional amount in field 54 with field 01 = `12` (`QRPhWithAmount`). |
| ISO/IEC 18004 (QR Code) | both | Its own encoder: byte mode, level M, versions 1–40, standard mask penalty (`internal/qr`). Tested against the standard's Reed-Solomon worked example and format/version tables. |
| Codex General Standard for the Labelling of Pre-packaged Foods (CXS 1-1985), allergen list | both | Used only as the default, editable allergen list. Codex has been revising it and national rules differ, so check current rules. |

No tax rate, fee or threshold is built in. The tax rate, the tax-inclusive choice and the aggregator commission for comparison are all your own figures.

## Install and run

With Go 1.25 or later:

```sh
git clone https://github.com/Sreenivas-Sadhu-Prabhakara/commission-free-dine-qr-ordering
cd commission-free-dine-qr-ordering
go build -o commission-free-dine-qr-ordering .

# listen on the shop Wi-Fi so customers' phones can reach it
./commission-free-dine-qr-ordering -addr 0.0.0.0:8080 -data ~/shop/orders.json

# checks
gofmt -l . && go vet ./... && go test ./...
```

On start it prints the **staff key** and the address phones should use (for example `http://192.168.1.20:8080`). Open `http://localhost:8080/` and enter the staff key. Then:

1. **Settings.** Set the shop name, country, payment details and *public address*.
2. **Menu.** Add items with price, diet mark and allergens, and tick "allergens confirmed" for each item you have checked.
3. **Tables & QR cards.** Add tables, then *Show printable cards* and *Print cards*.
4. Keep the **Kitchen board** open on a screen the kitchen can see. Use **Cashier & day close** at the counter.

Without `-addr` it listens on `127.0.0.1:8080` only, which is useful for trying it out on one computer.

| Flag | Default | Meaning |
|---|---|---|
| `-addr` | `127.0.0.1:8080` | Listen address. Use `0.0.0.0:8080` for the shop Wi-Fi. |
| `-data` | `./commission-free-dine-qr-ordering-data.json` | The one data file, written atomically with owner-only permissions. |

## Scope and accuracy (what it does NOT do)

- **It doesn't process payments.** It builds the code the customer pays with and records what the cashier confirms. It can't see the shop's bank account and doesn't verify that a payment arrived. It isn't a payment aggregator or gateway. Any charges your own bank or payment provider makes are between you and them.
- **The QR Ph per-order amount is off by default.** Adding an amount to a static code follows the EMV spec, but we couldn't confirm that every Philippine bank or e-wallet app accepts it. Test it with your own account before turning it on. With it off, the customer types the amount shown.
- **UPI links to personal UPI IDs.** Some UPI apps limit or warn on link payments to a personal (non-merchant) UPI ID. A business UPI ID from your bank avoids this.
- **No official receipts or tax invoices.** It doesn't produce a BIR-registered receipt or a GST tax invoice. Keep using your registered billing system for those. Tax here is a rate you set, so check current rules with your accountant.
- **Allergen and diet marks are the owner's statements.** The tool filters on them faithfully, and a dish with unconfirmed allergens is hidden by any allergen filter. It can't know a recipe, and the default allergen list is a starting point, not a legal requirement.
- **Plain HTTP on the local network.** Anyone on the Wi-Fi who has a table's card can see the menu and order to that table, up to 8 open orders per table. Order pages use a long random token. Staff screens need the staff key, which is stored in each staff browser's local storage. Keep staff devices on a network you control.
- **Choices made in this build:**
  - QR encoding uses error-correction level M only.
  - One shop per data file.
  - Order numbers restart each day.
  - The data file keeps up to 50,000 orders. Clear old days from the close screen after exporting their CSV.
  - Kitchen and order screens refresh by polling every few seconds rather than by push.
  - There is no printer (KOT) integration, delivery, loyalty or inventory.

## Layout

```
main.go                 flags, startup, LAN address discovery
server.go               stdlib net/http JSON API + embedded web/
store.go                one JSON file, atomic write
internal/shop/          pure logic: menu & filters, orders & kitchen states,
                        tax, UPI link, QR Ph/EMV parse + CRC, day close, CSV
internal/qr/            ISO/IEC 18004 QR encoder + SVG
web/                    staff screens (index.html) and customer phone page (customer.html)
docs/                   GitHub Pages explainer
```

## Licence

MIT. See [LICENSE](LICENSE).
