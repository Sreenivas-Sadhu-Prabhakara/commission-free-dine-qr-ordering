/* Shared helpers for the staff and customer pages. Every value the owner or a
 * customer typed goes into the page with textContent, never as markup. Money
 * arrives from the server as integer minor units and is only formatted here —
 * no arithmetic on it happens in the browser. */
(function () {
  "use strict";

  function el(tag, className, text) {
    var node = document.createElement(tag);
    if (className) node.className = className;
    if (text !== undefined && text !== null) node.textContent = String(text);
    return node;
  }

  function clear(node) { while (node.firstChild) node.removeChild(node.firstChild); }

  function byId(id) { return document.getElementById(id); }

  function group(whole, indian) {
    if (!indian) return whole.replace(/\B(?=(\d{3})+(?!\d))/g, ",");
    if (whole.length <= 3) return whole;
    var head = whole.slice(0, -3), tail = whole.slice(-3);
    return head.replace(/\B(?=(\d{2})+(?!\d))/g, ",") + "," + tail;
  }

  /* money(12345, "IN") -> "₹123.45"; Indian grouping for IN, Western for PH. */
  function money(minor, market) {
    var neg = minor < 0;
    var abs = Math.abs(minor);
    var whole = String(Math.floor(abs / 100));
    var frac = String(abs % 100);
    if (frac.length < 2) frac = "0" + frac;
    var sym = market === "PH" ? "₱" : "₹";
    return (neg ? "-" : "") + sym + group(whole, market !== "PH") + "." + frac;
  }

  /* pctToBP("2.5") -> 250, exactly, by string parsing; null if malformed. */
  function pctToBP(text) {
    var s = String(text).trim();
    if (s === "") return 0;
    var m = /^(\d{1,3})(?:\.(\d{1,2}))?$/.exec(s);
    if (!m) return null;
    var frac = (m[2] || "").padEnd(2, "0");
    return parseInt(m[1], 10) * 100 + parseInt(frac, 10);
  }

  function bpToPct(bp) {
    var whole = Math.floor(bp / 100), frac = bp % 100;
    if (!frac) return String(whole);
    return whole + "." + (frac < 10 ? "0" + frac : String(frac)).replace(/0$/, "");
  }

  /* minorFromText("120.5") -> 12050 exactly; null if malformed. */
  function minorFromText(text) {
    var s = String(text).replace(/,/g, "").trim();
    var m = /^(\d{1,10})(?:\.(\d{1,2}))?$/.exec(s);
    if (!m) return null;
    return parseInt(m[1], 10) * 100 + parseInt((m[2] || "").padEnd(2, "0"), 10);
  }

  function minorToText(minor) {
    var frac = String(minor % 100);
    return Math.floor(minor / 100) + "." + (frac.length < 2 ? "0" + frac : frac);
  }

  var STATUS = {
    "awaiting-payment": ["Waiting for payment", "amber"],
    "queued": ["Sent to kitchen", "tool"],
    "preparing": ["Being prepared", "amber"],
    "ready": ["Ready", "green"],
    "served": ["Served", "green"],
    "cancelled": ["Cancelled", "red"]
  };

  function statusChip(status) {
    var s = STATUS[status] || [status, ""];
    return el("span", "chip " + s[1], s[0]);
  }

  var DIET = { vegan: "Vegan", veg: "Vegetarian", egg: "Contains egg", nonveg: "Non-vegetarian" };

  function dietMark(diet) {
    var mark = el("span", "diet " + diet);
    mark.setAttribute("role", "img");
    mark.setAttribute("aria-label", DIET[diet] || diet);
    mark.title = DIET[diet] || diet;
    return mark;
  }

  var METHOD = { upi: "UPI", qrph: "QR Ph", cash: "Cash" };

  function request(method, path, body, headers) {
    var options = { method: method, headers: headers || {} };
    if (body !== undefined) {
      options.headers["Content-Type"] = "application/json";
      options.body = JSON.stringify(body);
    }
    return fetch(path, options).then(function (response) {
      var type = response.headers.get("Content-Type") || "";
      if (type.indexOf("application/json") < 0) {
        if (!response.ok) throw new Error("the server returned " + response.status);
        return response.text();
      }
      return response.json().then(function (payload) {
        if (!response.ok) {
          var err = new Error((payload && payload.error) || ("the server returned " + response.status));
          err.status = response.status;
          throw err;
        }
        return payload;
      });
    });
  }

  var api = { el: el, clear: clear, byId: byId, money: money, pctToBP: pctToBP, bpToPct: bpToPct,
    minorFromText: minorFromText, minorToText: minorToText, statusChip: statusChip, dietMark: dietMark,
    DIET: DIET, METHOD: METHOD, STATUS: STATUS, request: request };

  if (typeof module !== "undefined" && module.exports) module.exports = api;
  if (typeof window !== "undefined") window.QR = api;
})();
