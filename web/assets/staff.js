/* Staff screens: kitchen board, cashier and day close, menu, tables and cards,
 * settings. Every rule lives in the Go package behind /api; this file draws
 * the answers and sends the staff's choices back. */
(function () {
  "use strict";
  var Q = window.QR, el = Q.el, byId = Q.byId, clear = Q.clear;
  var KEY = "omsme-dineqr-staff-key";

  var state = null;
  var boardTimer = null;

  function key() { try { return localStorage.getItem(KEY) || ""; } catch (e) { return ""; } }

  function flash(message, level) {
    var box = byId("flash");
    box.textContent = message || "";
    if (level) box.setAttribute("data-level", level); else box.removeAttribute("data-level");
    box.hidden = !message;
  }

  function fail(err) {
    if (err && err.status === 401) { lock(); return; }
    flash(err && err.message ? err.message : String(err), "bad");
  }

  function api(method, path, body) {
    return Q.request(method, path, body, { "X-Staff-Key": key() });
  }

  function button(text, cls, onClick) {
    var b = el("button", cls || "btn ghost small", text);
    b.type = "button";
    b.addEventListener("click", onClick);
    return b;
  }

  function cell(tr, text, cls) { var td = el("td", cls, text); tr.appendChild(td); return td; }

  function market() { return state ? state.settings.market : "IN"; }

  /* ---------- login ---------- */

  function lock() {
    try { localStorage.removeItem(KEY); } catch (e) { /* ignore */ }
    clearInterval(boardTimer);
    byId("app").hidden = true;
    byId("logout").hidden = true;
    byId("login").hidden = false;
  }

  function unlock() {
    return loadState().then(function () {
      byId("login").hidden = true;
      byId("app").hidden = false;
      byId("logout").hidden = false;
      showTab("kitchen");
    });
  }

  byId("login-form").addEventListener("submit", function (e) {
    e.preventDefault();
    try { localStorage.setItem(KEY, byId("key").value.trim()); } catch (err) { /* ignore */ }
    unlock().catch(function (err) {
      lock();
      flash("");
      byId("key").setCustomValidity(err.message);
      byId("key").reportValidity();
      byId("key").setCustomValidity("");
    });
  });
  byId("logout").addEventListener("click", lock);

  /* ---------- tabs ---------- */

  var TABS = ["kitchen", "close", "menu", "tables", "settings"];

  function showTab(name) {
    TABS.forEach(function (t) {
      byId("panel-" + t).hidden = t !== name;
      document.querySelector('[data-tab="' + t + '"]').setAttribute("aria-pressed", String(t === name));
    });
    flash("");
    clearInterval(boardTimer);
    if (name === "kitchen") {
      loadBoard();
      boardTimer = setInterval(loadBoard, 4000);
    }
    if (name === "close") loadClose();
    if (name === "menu") drawItems();
    if (name === "tables") drawTables();
    if (name === "settings") drawSettings();
  }

  document.querySelectorAll("[data-tab]").forEach(function (b) {
    b.addEventListener("click", function () { showTab(b.getAttribute("data-tab")); });
  });

  /* ---------- state ---------- */

  function loadState() {
    return api("GET", "/api/staff/state").then(function (s) {
      state = s;
      byId("data-file").textContent = s.dataFile;
      byId("price-hint").textContent = s.settings.market === "PH" ? "in pesos" : "in rupees";
      var warn = [];
      if (!s.methods.length) warn.push("No way to pay is set up yet — add your " + (s.settings.market === "PH" ? "QR Ph code" : "UPI ID") + " or turn on cash under Settings.");
      if (!s.settings.publicUrl) warn.push("Set the public address under Settings before printing table cards.");
      if (!s.items.length) warn.push("The menu is empty — add items under Menu.");
      if (!s.tables.length) warn.push("No tables yet — add them under Tables & QR cards.");
      byId("setup-warn").hidden = !warn.length;
      byId("setup-warn").textContent = warn.join(" ");
    });
  }

  /* ---------- payment controls (board and close) ---------- */

  function payForm(order, after) {
    var form = el("div", "payform");
    var sel = el("select");
    sel.setAttribute("aria-label", "Payment method for order " + order.number);
    state.methods.forEach(function (m) { var o = el("option", null, Q.METHOD[m]); o.value = m; sel.appendChild(o); });
    var ref = el("input");
    ref.type = "text";
    ref.placeholder = "reference no.";
    ref.setAttribute("aria-label", "Payment reference for order " + order.number);
    ref.maxLength = 35;
    var go = button("Paid", "btn primary small", function () {
      api("POST", "/api/staff/orders/" + order.token + "/payment", { method: sel.value, reference: ref.value })
        .then(function () { flash("Order #" + order.number + " recorded as paid.", "ok"); after(); }).catch(fail);
    });
    form.appendChild(sel); form.appendChild(ref); form.appendChild(go);
    if (!state.methods.length) { go.disabled = true; sel.disabled = true; ref.disabled = true; }
    return form;
  }

  function showPayQR(order) {
    byId("pd-title").textContent = "Order #" + order.number + " · " + order.tableLabel;
    byId("pd-amount").textContent = Q.money(order.totals.totalMinor, market());
    var img = byId("pd-qr");
    img.src = "/api/public/orders/" + order.token + "/pay.svg?t=" + Date.now();
    var hint = market() === "PH"
      ? (state.settings.qrphEmbedAmount ? "The amount is in the code." : "The customer enters the amount shown above.") + " Mark it paid once the credit shows in your own app."
      : "The amount is in the code. Mark it paid once the credit shows in your own UPI app or soundbox, and type its reference number.";
    byId("pd-hint").textContent = hint;
    byId("pay-dialog").showModal();
  }
  byId("pd-close").addEventListener("click", function () { byId("pay-dialog").close(); });

  /* ---------- kitchen board ---------- */

  var NEXT = {
    "awaiting-payment": [],
    "queued": [["Start", "preparing"], ["Ready", "ready"]],
    "preparing": [["Ready", "ready"]],
    "ready": [["Served", "served"]]
  };

  function loadBoard() {
    return api("GET", "/api/staff/board").then(drawBoard).catch(fail);
  }

  function drawBoard(b) {
    var root = byId("board");
    clear(root);
    var counts = { "awaiting-payment": 0, queued: 0, preparing: 0, ready: 0 };
    var now = new Date(b.now).getTime();
    b.orders.forEach(function (o) {
      counts[o.status]++;
      var t = el("article", "ticket " + o.status);
      var head = el("div", "head");
      head.appendChild(el("span", "num", "#" + o.number));
      head.appendChild(el("span", "tbl", o.tableLabel));
      var mins = Math.max(0, Math.floor((now - new Date(o.placedAt).getTime()) / 60000));
      head.appendChild(el("span", "age" + (mins >= 20 ? " late" : ""), mins + " min"));
      t.appendChild(head);
      t.appendChild(Q.statusChip(o.status));

      var ul = el("ul");
      o.lines.forEach(function (l) {
        var li = el("li");
        li.appendChild(el("span", "q", l.qty + "×"));
        li.appendChild(Q.dietMark(l.diet));
        li.appendChild(document.createTextNode(" " + l.name));
        if (l.note) li.appendChild(el("span", "ln", l.note));
        ul.appendChild(li);
      });
      t.appendChild(ul);
      if (o.note) t.appendChild(el("p", "onote", o.note));

      var m = el("div", "money");
      m.appendChild(el("b", null, Q.money(o.totals.totalMinor, b.market)));
      m.appendChild(o.payment.paid ? el("span", "chip green", "Paid · " + Q.METHOD[o.payment.method]) : el("span", "chip red", "Unpaid"));
      t.appendChild(m);

      var acts = el("div", "acts");
      (NEXT[o.status] || []).forEach(function (n) {
        acts.appendChild(button(n[0], "btn primary small", function () { setStatus(o, n[1]); }));
      });
      if (o.status === "preparing") acts.appendChild(button("Back to queue", null, function () { setStatus(o, "queued"); }));
      if (!o.payment.paid && state.methods.some(function (x) { return x !== "cash"; })) acts.appendChild(button("Show pay QR", null, function () { showPayQR(o); }));
      acts.appendChild(button("Cancel", "btn danger small", function () {
        if (window.confirm("Cancel order #" + o.number + " from " + o.tableLabel + "?" + (o.payment.paid ? " It is paid — you will owe a refund." : ""))) setStatus(o, "cancelled");
      }));
      t.appendChild(acts);
      if (!o.payment.paid) t.appendChild(payForm(o, loadBoard));
      root.appendChild(t);
    });
    if (!b.orders.length) root.appendChild(el("p", "empty", "No open orders. New ones appear here by themselves."));

    var c = byId("k-counts");
    clear(c);
    [["awaiting-payment", "Awaiting payment", "amber"], ["queued", "To start", ""], ["preparing", "Preparing", "amber"], ["ready", "Ready to serve", "green"]]
      .forEach(function (x) {
        var box = el("div", "c " + x[2]);
        box.appendChild(el("div", "n", counts[x[0]]));
        box.appendChild(el("div", "l", x[1]));
        c.appendChild(box);
      });
  }

  function setStatus(o, to) {
    api("POST", "/api/staff/orders/" + o.token + "/status", { status: to }).then(loadBoard).catch(fail);
  }

  /* ---------- close ---------- */

  function loadClose() {
    var day = byId("close-day").value || state.today;
    byId("close-day").value = day;
    return api("GET", "/api/staff/close?day=" + encodeURIComponent(day)).then(drawClose).catch(fail);
  }

  function drawClose(c) {
    var mk = market(), m = function (v) { return Q.money(v, mk); };
    var counts = byId("close-counts");
    clear(counts);
    [[m(c.salesMinor), "Sales (" + c.orders + (c.orders === 1 ? " order)" : " orders)"), ""],
      [m(c.paidMinor), "Received", "green"],
      [m(c.unpaidMinor), "Not yet paid", c.unpaidMinor ? "red" : ""],
      [m(c.refundsDueMinor), "Refunds owed", c.refundsDueMinor ? "amber" : ""],
      [m(c.averageTicketMinor), "Average order", ""]]
      .forEach(function (x) {
        var box = el("div", "c " + x[2]);
        box.appendChild(el("div", "n", x[0]));
        box.appendChild(el("div", "l", x[1]));
        counts.appendChild(box);
      });

    var t = byId("close-methods");
    clear(t);
    var hr = el("tr");
    ["Route", "Orders", "Amount"].forEach(function (h, i) { hr.appendChild(el("th", i ? "num" : null, h)); });
    t.appendChild(hr);
    c.byMethod.forEach(function (x) {
      var tr = el("tr");
      cell(tr, Q.METHOD[x.method] || x.method); cell(tr, x.orders, "num"); cell(tr, m(x.minor), "num");
      t.appendChild(tr);
    });
    if (!c.byMethod.length) { var e = el("tr"); cell(e, "Nothing received on this day."); t.appendChild(e); }
    if (c.taxMinor) { var tx = el("tr", "sub"); cell(tx, (c.taxLabel || "Tax") + " within sales"); cell(tx, ""); cell(tx, m(c.taxMinor), "num"); t.appendChild(tx); }

    var u = byId("close-unpaid");
    clear(u);
    c.unpaid.forEach(function (o) {
      var tr = el("tr");
      cell(tr, "#" + o.number + " · " + o.tableLabel);
      cell(tr, "").appendChild(Q.statusChip(o.status));
      cell(tr, m(o.totalMinor), "num");
      cell(tr, "").appendChild(payForm(o, loadClose));
      u.appendChild(tr);
    });
    if (!c.unpaid.length) { var ue = el("tr"); cell(ue, "Every order is paid."); u.appendChild(ue); }

    var r = byId("close-refunds");
    clear(r);
    c.refundsDue.forEach(function (o) {
      var tr = el("tr");
      cell(tr, "#" + o.number + " · " + o.tableLabel);
      cell(tr, m(o.totalMinor), "num");
      var ref = el("input");
      ref.type = "text"; ref.placeholder = "refund reference (optional)"; ref.maxLength = 35;
      ref.setAttribute("aria-label", "Refund reference for order " + o.number);
      var td = cell(tr, "");
      td.appendChild(ref);
      cell(tr, "", "acts").appendChild(button("Refunded", "btn primary small", function () {
        api("POST", "/api/staff/orders/" + o.token + "/refund", { reference: ref.value }).then(loadClose).catch(fail);
      }));
      r.appendChild(tr);
    });
    if (!c.refundsDue.length) { var re = el("tr"); cell(re, "No refunds owed."); r.appendChild(re); }

    byId("close-commission").textContent = c.aggregatorRateBp
      ? "At the " + Q.bpToPct(c.aggregatorRateBp) + "% commission you entered, an aggregator would have taken " + m(c.commissionAvoidedMinor) + " of today's " + m(c.paidMinor) + " received. This channel took nothing."
      : "Enter the commission rate you pay an aggregator under Settings to see what this channel saves you each day.";
  }

  byId("close-refresh").addEventListener("click", loadClose);
  byId("close-day").addEventListener("change", loadClose);
  byId("close-csv").addEventListener("click", function () {
    var day = byId("close-day").value || state.today;
    fetch("/api/staff/close.csv?day=" + encodeURIComponent(day), { headers: { "X-Staff-Key": key() } }).then(function (res) {
      if (!res.ok) throw new Error("download failed: " + res.status);
      return res.blob();
    }).then(function (blob) {
      var a = el("a");
      a.href = URL.createObjectURL(blob);
      a.download = "orders-" + day + ".csv";
      document.body.appendChild(a);
      a.click();
      a.remove();
      setTimeout(function () { URL.revokeObjectURL(a.href); }, 1000);
    }).catch(fail);
  });
  byId("prune").addEventListener("click", function () {
    var day = byId("prune-day").value;
    if (!day) { flash("Pick a date first.", "bad"); return; }
    if (!window.confirm("Delete every finished order from before " + day + "? This cannot be undone.")) return;
    api("POST", "/api/staff/prune", { before: day }).then(function (r) {
      flash(r.removed + " old order" + (r.removed === 1 ? "" : "s") + " deleted.", "ok");
      loadClose();
    }).catch(fail);
  });

  /* ---------- menu ---------- */

  function drawItemAllergens(selected) {
    var box = byId("item-allergens");
    clear(box);
    state.settings.allergens.forEach(function (a) {
      var label = el("label"), cb = el("input");
      cb.type = "checkbox"; cb.value = a; cb.checked = selected.indexOf(a) >= 0;
      label.appendChild(cb); label.appendChild(document.createTextNode(a));
      box.appendChild(label);
    });
  }

  function resetItemForm() {
    byId("item-form").reset();
    byId("item-id").value = "";
    byId("item-available").checked = true;
    byId("item-form-title").textContent = "Add a menu item";
    drawItemAllergens([]);
  }

  function editItem(it) {
    byId("item-id").value = it.id;
    byId("item-name").value = it.name;
    byId("item-category").value = it.category;
    byId("item-price").value = Q.minorToText(it.priceMinor);
    byId("item-diet").value = it.diet;
    byId("item-desc").value = it.description;
    byId("item-reviewed").checked = it.allergensReviewed;
    byId("item-available").checked = it.available;
    byId("item-form-title").textContent = "Edit " + it.name;
    drawItemAllergens(it.allergens);
    byId("item-name").focus();
  }

  function saveItem(it) {
    return api("PUT", "/api/staff/item", it).then(loadState).then(drawItems);
  }

  function drawItems() {
    if (!byId("item-id").value) resetItemForm();
    var t = byId("items");
    clear(t);
    var hr = el("tr");
    ["Item", "Category", "Price", "Allergens", ""].forEach(function (h, i) { hr.appendChild(el("th", i === 2 ? "num" : null, h)); });
    t.appendChild(hr);
    state.items.forEach(function (it) {
      var tr = el("tr", it.available ? "" : "off");
      var name = cell(tr, "");
      name.appendChild(Q.dietMark(it.diet));
      name.appendChild(document.createTextNode(" " + it.name));
      if (!it.available) name.appendChild(el("span", "sub2", "not available"));
      cell(tr, it.category);
      cell(tr, Q.money(it.priceMinor, market()), "num");
      cell(tr, it.allergensReviewed ? (it.allergens.join(", ") || "none") : "not confirmed");
      var acts = cell(tr, "", "acts");
      acts.appendChild(button("Edit", null, function () { editItem(it); }));
      acts.appendChild(button(it.available ? "Sold out" : "Back on", null, function () {
        var copy = JSON.parse(JSON.stringify(it));
        copy.available = !it.available;
        saveItem(copy).catch(fail);
      }));
      acts.appendChild(button("Delete", "btn danger small", function () {
        if (!window.confirm("Delete " + it.name + " from the menu?")) return;
        api("DELETE", "/api/staff/item?id=" + encodeURIComponent(it.id)).then(loadState).then(drawItems).catch(fail);
      }));
      t.appendChild(tr);
    });
    if (!state.items.length) { var e = el("tr"); cell(e, "No items yet."); t.appendChild(e); }
  }

  byId("item-form").addEventListener("submit", function (e) {
    e.preventDefault();
    var price = Q.minorFromText(byId("item-price").value);
    if (price === null) { flash("Type the price as a number like 120 or 120.50.", "bad"); return; }
    var allergens = Array.prototype.map.call(byId("item-allergens").querySelectorAll("input:checked"), function (x) { return x.value; });
    saveItem({
      id: byId("item-id").value, name: byId("item-name").value, category: byId("item-category").value,
      description: byId("item-desc").value, priceMinor: price, diet: byId("item-diet").value,
      allergens: allergens, allergensReviewed: byId("item-reviewed").checked, available: byId("item-available").checked
    }).then(function () { flash("Saved.", "ok"); resetItemForm(); }).catch(fail);
  });
  byId("item-reset").addEventListener("click", resetItemForm);

  /* ---------- tables ---------- */

  function drawTables() {
    var t = byId("tables");
    clear(t);
    var hr = el("tr");
    ["Label", "Code", "Status", ""].forEach(function (h) { hr.appendChild(el("th", null, h)); });
    t.appendChild(hr);
    state.tables.forEach(function (tb) {
      var tr = el("tr", tb.active ? "" : "off");
      cell(tr, tb.label);
      cell(tr, tb.code, "mono");
      cell(tr, tb.active ? "taking orders" : "paused");
      var acts = cell(tr, "", "acts");
      acts.appendChild(button(tb.active ? "Pause" : "Resume", null, function () {
        api("PUT", "/api/staff/table", { code: tb.code, label: tb.label, active: !tb.active }).then(loadState).then(drawTables).catch(fail);
      }));
      acts.appendChild(button("Delete", "btn danger small", function () {
        if (!window.confirm("Delete " + tb.label + "? Its printed card will stop working.")) return;
        api("DELETE", "/api/staff/table?code=" + encodeURIComponent(tb.code)).then(loadState).then(drawTables).catch(fail);
      }));
      t.appendChild(tr);
    });
    if (!state.tables.length) { var e = el("tr"); cell(e, "No tables yet."); t.appendChild(e); }
  }

  byId("table-form").addEventListener("submit", function (e) {
    e.preventDefault();
    api("PUT", "/api/staff/table", { label: byId("table-label").value, active: true }).then(function () {
      byId("table-label").value = "";
      return loadState();
    }).then(drawTables).catch(fail);
  });

  byId("cards-make").addEventListener("click", function () {
    var root = byId("cards");
    clear(root);
    var active = state.tables.filter(function (t) { return t.active; });
    Promise.all(active.map(function (tb) { return api("GET", "/api/staff/table-card?code=" + encodeURIComponent(tb.code)); }))
      .then(function (cards) {
        cards.forEach(function (c) {
          var card = el("div", "tcard");
          card.appendChild(el("h4", null, state.settings.shopName));
          card.appendChild(el("div", "lbl", c.label));
          var img = el("img");
          img.alt = "QR code to order at " + c.label;
          img.src = "data:image/svg+xml;charset=utf-8," + encodeURIComponent(c.svg);
          card.appendChild(img);
          card.appendChild(el("p", null, "Scan to see the menu, order and pay. No app needed — connect to our Wi-Fi first."));
          card.appendChild(el("p", "u", c.url));
          root.appendChild(card);
        });
        byId("cards-print").hidden = !cards.length;
        if (!cards.length) flash("No active tables to print.", "bad");
      }).catch(fail);
  });
  byId("cards-print").addEventListener("click", function () {
    document.body.classList.add("printing-cards");
    window.print();
    document.body.classList.remove("printing-cards");
  });

  /* ---------- settings ---------- */

  function showMarketFields() {
    var mk = byId("s-market").value;
    document.querySelectorAll("[data-market]").forEach(function (n) { n.hidden = n.getAttribute("data-market") !== mk; });
  }

  function drawSettings() {
    var s = state.settings;
    byId("s-name").value = s.shopName;
    byId("s-market").value = s.market;
    byId("s-kitchen").value = s.kitchenOn;
    byId("s-url").value = s.publicUrl;
    byId("s-vpa").value = s.upiVpa;
    byId("s-payee").value = s.upiPayeeName;
    byId("s-qrph").value = s.qrphPayload;
    byId("s-qrph-amount").checked = s.qrphEmbedAmount;
    byId("s-cash").checked = s.acceptCash;
    byId("s-tax-label").value = s.taxLabel;
    byId("s-tax-rate").value = Q.bpToPct(s.taxRateBp);
    byId("s-tax-incl").value = String(s.taxInclusive);
    byId("s-agg").value = Q.bpToPct(s.aggregatorRateBp);
    byId("s-allergens").value = s.allergens.join("\n");
    byId("s-qrph-info").textContent = state.qrph
      ? "Reads as: " + state.qrph.merchantName + ", " + state.qrph.city + " — make sure this is your own account."
      : "";
    var lan = byId("s-lan");
    clear(lan);
    state.lanUrls.forEach(function (u) {
      lan.appendChild(button("Use " + u, null, function () { byId("s-url").value = u; }));
    });
    if (!state.lanUrls.length) lan.appendChild(el("p", "hintp", "The tool is listening on this computer only. Restart it with -addr 0.0.0.0:8080 so phones on your Wi-Fi can reach it; the addresses to use will then appear here."));
    showMarketFields();
  }

  byId("s-market").addEventListener("change", showMarketFields);

  byId("settings-form").addEventListener("submit", function (e) {
    e.preventDefault();
    var tax = Q.pctToBP(byId("s-tax-rate").value), agg = Q.pctToBP(byId("s-agg").value);
    if (tax === null || agg === null) { flash("Type rates as a number like 5 or 2.5.", "bad"); return; }
    api("PUT", "/api/staff/settings", {
      shopName: byId("s-name").value, market: byId("s-market").value, kitchenOn: byId("s-kitchen").value,
      publicUrl: byId("s-url").value, upiVpa: byId("s-vpa").value, upiPayeeName: byId("s-payee").value,
      qrphPayload: byId("s-qrph").value, qrphEmbedAmount: byId("s-qrph-amount").checked,
      acceptCash: byId("s-cash").checked, taxLabel: byId("s-tax-label").value, taxRateBp: tax,
      taxInclusive: byId("s-tax-incl").value === "true", aggregatorRateBp: agg,
      allergens: byId("s-allergens").value.split("\n")
    }).then(function () { return loadState(); }).then(function () {
      drawSettings();
      flash("Settings saved.", "ok");
    }).catch(fail);
  });

  /* ---------- start ---------- */

  if (key()) unlock().catch(function () { lock(); }); else lock();
})();
