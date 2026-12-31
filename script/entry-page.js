/*! Entry page for lead forms. Part of SEO Revenue Tracker, MIT License.
 * Remembers which page and channel a visitor came from, and puts it into hidden
 * fields of a form, so that it reaches the CRM together with the lead.
 * How to install it: docs/entry-page.md */
(function (window, document) {
  "use strict";
  if (window.entryPage) return;

  var COOKIE = "entry_page", DAYS = 90, SESSION_MINUTES = 30, MAX = 300;
  var script = document.currentScript, set = script ? script.dataset : {};
  var consent = set.consent === "granted"; // the site has asked already, or does not have to
  var engines = [["google", /(^|\.)google\.[a-z.]{2,7}$/], ["bing", /(^|\.)bing\.com$/], ["duckduckgo", /(^|\.)duckduckgo\.com$/], ["yahoo", /(^|\.)search\.yahoo\.com$/],
    ["ecosia", /(^|\.)ecosia\.org$/], ["yandex", /(^|\.)yandex\.[a-z.]{2,7}$/], ["seznam", /(^|\.)seznam\.cz$/], ["baidu", /(^|\.)baidu\.com$/]];
  var paid = [["gclid", "google"], ["gbraid", "google"], ["wbraid", "google"], ["msclkid", "bing"], ["fbclid", "facebook"]];

  function cut(text) { return String(text || "").slice(0, MAX); }
  function site(host) { return host.toLowerCase().replace(/^www\./, ""); }
  // With data-domain="example.com", its subdomains are one site and share the cookie.
  function ours(host) {
    var home = site(set.domain || location.hostname); host = site(host);
    return host === home || !!set.domain && host.slice(-home.length - 1) === "." + home;
  }

  // Marks of advertising count more than the referrer: a click on an ad also
  // comes from google.com. A visit from the site itself is not a new one.
  function visit() {
    var query = new URLSearchParams(location.search), from = null, page = location.origin + location.pathname;
    try { from = new URL(document.referrer); } catch (e) { /* a direct visit */ }
    var inside = from && ours(from.hostname);
    var found = {page: cut(page), at: new Date().toISOString().replace(/\.\d+/, "")};
    if (query.get("utm_source") || query.get("utm_medium")) {
      found.source = cut(query.get("utm_source")).toLowerCase();
      found.medium = cut(query.get("utm_medium")).toLowerCase();
      return found;
    }
    for (var i = 0; i < paid.length; i++) {
      if (!query.get(paid[i][0])) continue;
      found.source = paid[i][1];
      // Facebook adds its mark to ordinary links, too.
      found.medium = paid[i][0] === "fbclid" ? "social" : "cpc";
      return found;
    }
    if (inside) return null;
    if (!from || !/^https?:$/.test(from.protocol)) {
      found.source = "(direct)"; found.medium = "(none)";
      return found;
    }
    for (var k = 0; k < engines.length; k++) {
      if (engines[k][1].test(from.hostname) && !/^(mail|accounts|docs|drive|calendar|meet)\./.test(from.hostname)) {
        found.source = engines[k][0]; found.medium = "organic";
        return found;
      }
    }
    found.source = cut(site(from.hostname)); found.medium = "referral";
    return found;
  }

  function read() {
    try {
      var match = document.cookie.match(new RegExp("(?:^|;\\s*)" + COOKIE + "=([^;]*)"));
      var saved = match && JSON.parse(decodeURIComponent(match[1]));
      return saved && typeof saved === "object" && !Array.isArray(saved) ? saved : {};
    } catch (e) { return {}; }
  }
  function write(state) {
    try {
      var value = state ? encodeURIComponent(JSON.stringify(state)) : "";
      document.cookie = COOKIE + "=" + value + "; path=/; max-age=" + (state ? DAYS * 86400 : 0) + "; samesite=lax" +
        (location.protocol === "https:" ? "; secure" : "") + (set.domain ? "; domain=" + set.domain : "");
    } catch (e) { /* With cookies blocked the visit stays on this page only. */ }
  }

  var now = visit(), state = {};

  // A direct visit never hides how the visitor had found the site: GA4 counts
  // the same way, so the channels agree.
  function remember() {
    state = read();
    var time = Date.now(), fresh = !state.seen || time - state.seen >= SESSION_MINUTES * 60000;
    var entry = now;
    if (!entry && fresh && state.session) {
      // An internal link after a long pause starts a visit without a new channel.
      entry = {page: cut(location.origin + location.pathname), at: new Date().toISOString().replace(/\.\d+/, ""), source: "(direct)", medium: "(none)"};
    }
    if (entry && (fresh || entry.source !== "(direct)")) {
      state.session = entry;
      if (!state.first) state.first = entry;
      if (entry.source !== "(direct)" || !state.last) state.last = entry;
    }
    if (!now && !state.session) { // consent came on a later page, so the beginning is unknown
      state.session = state.first = state.last = {page: "", at: new Date().toISOString().replace(/\.\d+/, ""), source: "", medium: ""};
    }
    state.seen = time;
    write(state);
  }

  function values() {
    var all = {entry_status: consent ? "ok" : "no_consent"}, names = {last: "entry_", first: "entry_first_", session: "entry_session_"};
    for (var kind in names) {
      var v = consent && state[kind] || {};
      all[names[kind] + "page"] = v.page || "";
      all[names[kind] + "source"] = v.source || "";
      all[names[kind] + "medium"] = v.medium || "";
      all[names[kind] + "at"] = v.at || "";
    }
    return all;
  }

  // Only fields that the form has already get values: nothing is added to a form
  // that does not ask for it.
  function fill(root) {
    // A form may still hold values filled before the visitor withdrew consent.
    var all = values();
    for (var name in all) {
      var fields = root.querySelectorAll('input[name="' + name + '"],input[data-entry="' + name + '"]');
      for (var i = 0; i < fields.length; i++) fields[i].value = all[name];
    }
  }

  function start() { if (consent) remember(); fill(document); }
  window.entryPage = {
    allow: function () { consent = true; start(); },
    deny: function () {
      consent = false; state = {};
      write(null);
      fill(document);
    },
    values: function () { return consent ? values() : {entry_status: "no_consent"}; }
  };
  // A form can appear later, for example in a window, so its fields get values
  // once more at the moment of sending, before anybody else reads them.
  document.addEventListener("submit", function (event) { if (event.target && event.target.querySelectorAll) fill(event.target); }, true);
  document.addEventListener("focusin", function (event) { var form = event.target && event.target.form; if (form) fill(form); });
  if (document.readyState === "loading") document.addEventListener("DOMContentLoaded", function () { fill(document); });
  start();
})(window, document);
