/* The customer's phone: /t/<table> shows the menu, /o/<token> shows an order.
 * Prices and totals always come from the server; the phone sends item ids and
 * quantities only. */
(function () {
  "use strict";
  var Q = window.QR, el = Q.el, byId = Q.byId, clear = Q.clear;

  var parts = location.pathname.split("/");
  var kind = parts[1], id = decodeURIComponent(parts[2] || "");

  function flash(message, level) {
    var box = byId("flash");
    box.textContent = message || "";
    if (level) box.setAttribute("data-level", level); else box.removeAttribute("data-level");
    box.hidden = !message;
  }
  function fail(err) { flash(err && err.message ? err.message : String(err), "bad"); }

  /* ---------- menu ---------- */

  var menu = null, diet = "", avoid = [], cart = {}, quoteSeq = 0;
  var cartKey = "omsme-cart-" + id;

  function loadCart() {
    try { cart = JSON.parse(sessionStorage.getItem(cartKey) || "{}") || {}; } catch (e) { cart = {}; }
  }
  function saveCart() { try { sessionStorage.setItem(cartKey, JSON.stringify(cart)); } catch (e) { /* private mode */ } }

  function loadMenu() {
    var q = "?table=" + encodeURIComponent(id) + "&diet=" + encodeURIComponent(diet);
    avoid.forEach(function (a) { q += "&avoid=" + encodeURIComponent(a); });
    return Q.request("GET", "/api/public/menu" + q).then(function (m) {
      menu = m;
      document.title = m.shopName + " · " + m.tableLabel;
      byId("shop-name").textContent = m.shopName;
      byId("table-label").textContent = m.tableLabel;
      var how = m.methods.map(function (x) { return Q.METHOD[x]; }).join(", ");
      byId("pay-hint").textContent = (m.payFirst ? "Pay first and your order goes straight to the kitchen." : "Order now, pay when you are ready.") +
        (how ? " Pay by " + how + "." : "");
      if (!byId("allergens").firstChild) drawAllergens(m.allergens);
      drawMenu();
      byId("menu-view").hidden = false;
    });
  }

  function drawAllergens(list) {
    var box = byId("allergens");
    list.forEach(function (a) {
      var label = el("label"), cb = el("input");
      cb.type = "checkbox"; cb.value = a;
      cb.addEventListener("change", function () {
        avoid = Array.prototype.map.call(box.querySelectorAll("input:checked"), function (x) { return x.value; });
        loadMenu().catch(fail);
      });
      label.appendChild(cb); label.appendChild(document.createTextNode(a));
      box.appendChild(label);
    });
    byId("allergen-box").hidden = list.length === 0;
  }

  function drawMenu() {
    var root = byId("menu");
    clear(root);
    var sections = menu.menu.sections;
    if (!sections.length) root.appendChild(el("p", "empty", "Nothing on the menu matches these filters."));
    sections.forEach(function (sec) {
      var box = el("section", "menu-sec");
      box.appendChild(el("h2", null, sec.category));
      sec.items.forEach(function (it) { box.appendChild(itemRow(it)); });
      root.appendChild(box);
    });
    var hc = byId("hidden-count");
    hc.hidden = !menu.menu.hidden;
    hc.textContent = menu.menu.hidden + " item" + (menu.menu.hidden === 1 ? " is" : "s are") + " hidden by your filters.";
    refreshCart();
  }

  function itemRow(it) {
    var row = el("div", "mitem"), body = el("div", "body");
    var name = el("div", "name");
    name.appendChild(Q.dietMark(it.diet));
    name.appendChild(el("span", null, it.name));
    body.appendChild(name);
    if (it.description) body.appendChild(el("div", "desc", it.description));
    if (!it.allergensReviewed) body.appendChild(el("div", "alg unk", "Allergens not confirmed — ask the staff"));
    else body.appendChild(el("div", "alg", it.allergens.length ? "Contains: " + it.allergens.join(", ") : "No listed allergens"));
    body.appendChild(el("div", "price", it.price));
    row.appendChild(body);

    var step = el("div", "stepper");
    function draw() {
      clear(step);
      var n = cart[it.id] || 0;
      if (!n) {
        var add = el("button", "add", "Add");
        add.type = "button";
        add.setAttribute("aria-label", "Add " + it.name);
        add.addEventListener("click", function () { cart[it.id] = 1; changed(); draw(); });
        step.appendChild(add);
        return;
      }
      var minus = el("button", null, "−"), plus = el("button", null, "+");
      minus.type = plus.type = "button";
      minus.setAttribute("aria-label", "One less " + it.name);
      plus.setAttribute("aria-label", "One more " + it.name);
      minus.addEventListener("click", function () { cart[it.id] = n - 1; if (!cart[it.id]) delete cart[it.id]; changed(); draw(); });
      plus.addEventListener("click", function () { if (n < 20) { cart[it.id] = n + 1; changed(); draw(); } });
      step.appendChild(minus); step.appendChild(el("span", "n", n)); step.appendChild(plus);
    }
    draw();
    row.appendChild(step);
    return row;
  }

  function lines() {
    return Object.keys(cart).map(function (k) { return { itemId: k, qty: cart[k] }; });
  }

  function changed() { saveCart(); refreshCart(); }

  function refreshCart() {
    var ls = lines();
    byId("cartbar").hidden = !ls.length;
    if (!ls.length) return;
    var seq = ++quoteSeq;
    Q.request("POST", "/api/public/quote", { table: id, lines: ls, note: "" }).then(function (q) {
      if (seq !== quoteSeq) return;
      var count = q.lines.reduce(function (s, l) { return s + l.qty; }, 0);
      byId("cart-total").textContent = Q.money(q.totals.totalMinor, menu.market);
      var tax = q.totals.taxMinor ? " · incl. " + q.totals.taxLabel + " " + Q.money(q.totals.taxMinor, menu.market) : "";
      if (q.totals.taxMinor && !q.totals.taxInclusive) tax = " · " + q.totals.taxLabel + " " + Q.money(q.totals.taxMinor, menu.market) + " added";
      byId("cart-count").textContent = count + " item" + (count === 1 ? "" : "s") + tax;
      flash("");
    }).catch(function (err) {
      // something went off the menu since the page loaded: drop it from the cart
      fail(err);
      Q.request("GET", "/api/public/menu?table=" + encodeURIComponent(id)).then(function (full) {
        var known = {};
        full.menu.sections.forEach(function (s) { s.items.forEach(function (i) { known[i.id] = true; }); });
        Object.keys(cart).forEach(function (k) { if (!known[k]) delete cart[k]; });
        saveCart();
        drawMenu();
      }).catch(fail);
    });
  }

  function place() {
    var btn = byId("place");
    btn.disabled = true;
    Q.request("POST", "/api/public/orders", { table: id, lines: lines(), note: byId("order-note").value }).then(function (o) {
      cart = {}; saveCart();
      location.assign("/o/" + encodeURIComponent(o.token));
    }).catch(function (err) { btn.disabled = false; fail(err); });
  }

  /* ---------- an order ---------- */

  var STEPS = ["queued", "preparing", "ready", "served"];
  var timer = null, qrFor = "";

  function loadOrder() {
    return Q.request("GET", "/api/public/orders/" + encodeURIComponent(id)).then(drawOrder);
  }

  function drawOrder(o) {
    byId("order-view").hidden = false;
    byId("shop-name").textContent = o.shopName;
    document.title = "Order #" + o.number + " · " + o.shopName;
    byId("o-table").textContent = o.tableLabel;
    byId("o-title").textContent = "Order #" + o.number;
    var lede = Q.STATUS[o.status] ? Q.STATUS[o.status][0] : o.status;
    if (o.status === "ready") lede = "Ready — it is on its way.";
    if (o.status === "awaiting-payment") lede = "Waiting for payment. The kitchen starts as soon as it is paid.";
    byId("o-lede").textContent = lede + (o.paid ? " · Paid by " + Q.METHOD[o.paidBy] : "");

    var steps = byId("o-steps");
    clear(steps);
    steps.hidden = o.status === "cancelled";
    var flow = o.payFirst ? ["awaiting-payment"].concat(STEPS) : STEPS;
    var at = flow.indexOf(o.status);
    flow.forEach(function (s, i) { steps.appendChild(el("span", i <= at ? "on" : "", Q.STATUS[s][0])); });

    var t = byId("o-lines");
    clear(t);
    o.lines.forEach(function (l) {
      var tr = el("tr");
      tr.appendChild(el("td", null, l.qty + " × " + l.name + (l.note ? " (" + l.note + ")" : "")));
      tr.appendChild(el("td", "num", Q.money(l.totalMinor, o.market)));
      t.appendChild(tr);
    });
    if (o.totals.taxMinor) {
      var tx = el("tr", "sub");
      tx.appendChild(el("td", null, o.totals.taxLabel + " " + Q.bpToPct(o.totals.taxRateBp) + "%" + (o.totals.taxInclusive ? " (included)" : "")));
      tx.appendChild(el("td", "num", Q.money(o.totals.taxMinor, o.market)));
      t.appendChild(tx);
    }
    var tot = el("tr", "total");
    tot.appendChild(el("td", null, "Total"));
    tot.appendChild(el("td", "num", Q.money(o.totals.totalMinor, o.market)));
    t.appendChild(tot);
    byId("o-note").hidden = !o.note;
    byId("o-note").textContent = "Note: " + o.note;

    byId("o-cancel").hidden = !(!o.paid && (o.status === "queued" || o.status === "awaiting-payment"));
    byId("o-more").href = "/t/" + encodeURIComponent(o.tableCode);

    var pay = byId("o-pay");
    pay.hidden = !o.pay;
    if (o.pay) {
      byId("o-amount").textContent = Q.money(o.totals.totalMinor, o.market);
      var upi = byId("o-upi");
      upi.hidden = !o.pay.link;
      if (o.pay.link) upi.href = o.pay.link;
      var hint = o.pay.method === "upi"
        ? "Tap the button to open your UPI app with the amount filled in, or scan the code from another phone."
        : "Scan this QR Ph code with GCash, Maya or your bank app" + (o.pay.amountInCode ? "." : " and enter the amount shown above.") +
          " On this phone, take a screenshot and open it from your e-wallet's scanner, or show it at the counter.";
      if (o.methods.indexOf("cash") >= 0) hint += " You can also pay cash at the counter.";
      byId("o-pay-hint").textContent = hint;
      if (qrFor !== o.status + o.totals.totalMinor) {
        qrFor = o.status + o.totals.totalMinor;
        byId("o-qr").src = "/api/public/orders/" + encodeURIComponent(id) + "/pay.svg";
      }
    } else if (!o.paid && o.methods.indexOf("cash") >= 0 && o.status !== "cancelled") {
      flash("Please pay at the counter.");
    }
    if (o.status === "served" || o.status === "cancelled") { clearInterval(timer); timer = null; }
  }

  function cancelOrder() {
    Q.request("POST", "/api/public/orders/" + encodeURIComponent(id) + "/cancel", {}).then(function () {
      flash("Order cancelled.", "ok");
      return loadOrder();
    }).catch(fail);
  }

  /* ---------- start ---------- */

  document.querySelectorAll("[data-diet]").forEach(function (b) {
    b.addEventListener("click", function () {
      diet = b.getAttribute("data-diet");
      document.querySelectorAll("[data-diet]").forEach(function (x) { x.setAttribute("aria-pressed", String(x === b)); });
      loadMenu().catch(fail);
    });
  });
  byId("place").addEventListener("click", place);
  byId("o-cancel").addEventListener("click", cancelOrder);

  if (kind === "t" && id) {
    loadCart();
    loadMenu().catch(fail);
  } else if (kind === "o" && id) {
    loadOrder().catch(fail);
    timer = setInterval(function () { loadOrder().catch(fail); }, 5000);
  } else {
    flash("Scan the QR code on your table to see the menu.", "bad");
  }
})();
