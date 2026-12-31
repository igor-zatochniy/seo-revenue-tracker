"use strict";
// Runs with "node --test script/entry-page.test.js" and needs no packages.
const {test} = require("node:test");
const assert = require("node:assert/strict");
const fs = require("node:fs");
const path = require("node:path");
const vm = require("node:vm");

const code = fs.readFileSync(path.join(__dirname, "entry-page.js"), "utf8");
const names = ["entry_status", ...["entry_", "entry_first_", "entry_session_"].flatMap(prefix =>
  ["page", "source", "medium", "at"].map(key => prefix + key))];

// Browser keeps cookies between pages, as a real one does, and lets the clock run.
class Browser {
  constructor(consent, domain) { this.jar = ""; this.time = Date.parse("2026-09-01T10:00:00Z"); this.set = {...(consent && {consent: "granted"}), ...(domain && {domain})}; }
  wait(minutes) { this.time += minutes * 60000; return this; }
  open(address, referrer = "") {
    const browser = this, url = new URL(address), listeners = {};
    this.fields = Object.fromEntries(names.map(name => [name, {value: ""}]));
    const root = {querySelectorAll: selector => { const field = browser.fields[selector.match(/name="(\w+)"/)[1]]; return field ? [field] : []; }};
    const document = {...root, referrer, readyState: "complete", currentScript: {dataset: this.set},
      addEventListener: (name, act) => { listeners[name] = act; },
      get cookie() { if (browser.blocked) throw new Error("cookies blocked"); return browser.jar; },
      set cookie(text) { if (browser.blocked) throw new Error("cookies blocked"); browser.jar = /max-age=0/.test(text) ? "" : text.split(";")[0]; }};
    class Clock extends Date { constructor(...args) { super(...(args.length ? args : [browser.time])); } static now() { return browser.time; } }
    const window = {};
    vm.runInNewContext(code, {window, document, location: url, URL, URLSearchParams, Date: Clock});
    this.window = window;
    this.submit = () => listeners.submit({target: root});
    return this;
  }
  get lead() { return Object.fromEntries(names.map(name => [name, this.fields[name].value])); }
}
const site = "https://www.demo.example", google = "https://www.google.com/";
const last = lead => [lead.entry_source, lead.entry_medium, lead.entry_page];

test("a visit from search", () => {
  const b = new Browser(true).open(site + "/erp/?q=1", google);
  assert.deepEqual(last(b.lead), ["google", "organic", site + "/erp/"]);
  b.wait(3).open(site + "/contact/", site + "/erp/");
  assert.deepEqual(last(b.lead), ["google", "organic", site + "/erp/"], "the contact page is not the entry");
  assert.equal(b.lead.entry_status, "ok");
});

test("advertising counts more than the referrer", () => {
  assert.deepEqual(last(new Browser(true).open(site + "/erp/?gclid=abc", google).lead), ["google", "cpc", site + "/erp/"]);
  assert.deepEqual(last(new Browser(true).open(site + "/erp/?gbraid=abc", google).lead), ["google", "cpc", site + "/erp/"]);
  assert.deepEqual(last(new Browser(true).open(site + "/erp/?utm_source=News&utm_medium=Email", google).lead), ["news", "email", site + "/erp/"]);
});

test("a direct visit", () => {
  assert.deepEqual(last(new Browser(true).open(site + "/crm/").lead), ["(direct)", "(none)", site + "/crm/"]);
});

test("a direct visit after a search keeps the search", () => {
  const b = new Browser(true).open(site + "/erp/", google).wait(60 * 24 * 5).open(site + "/contact/");
  assert.deepEqual(last(b.lead), ["google", "organic", site + "/erp/"]);
  assert.deepEqual([b.lead.entry_session_source, b.lead.entry_session_page], ["(direct)", site + "/contact/"], "and the visit itself is kept, too");
  b.wait(60 * 24).open(site + "/crm/", google);
  assert.deepEqual(last(b.lead), ["google", "organic", site + "/crm/"], "a new search takes its place");
  assert.equal(b.lead.entry_first_page, site + "/erp/");
});

test("without consent, nothing is stored", () => {
  const b = new Browser(false).open(site + "/erp/", google);
  assert.equal(b.jar, "");
  assert.equal(b.lead.entry_status, "no_consent");
  assert.equal(b.lead.entry_page, "");
  b.window.entryPage.allow();
  assert.deepEqual(last(b.lead), ["google", "organic", site + "/erp/"], "consent on the same page saves the visit");
  b.window.entryPage.deny();
  assert.equal(b.jar, "");
  assert.equal(b.lead.entry_status, "no_consent");
});

test("consent on a later page does not invent a source", () => {
  const b = new Browser(false).open(site + "/erp/", google).wait(1).open(site + "/contact/", site + "/erp/");
  b.window.entryPage.allow();
  assert.deepEqual(last(b.lead), ["", "", ""]);
});

test("withdrawing consent clears every field, including fields restored before submit", () => {
  const b = new Browser(true).open(site + "/erp/", google);
  const previous = b.lead;
  b.window.entryPage.deny();
  const empty = Object.fromEntries(names.map(key => [key, key === "entry_status" ? "no_consent" : ""]));
  assert.deepEqual(b.lead, empty);
  for (const name of names) b.fields[name].value = previous[name];
  b.submit();
  assert.deepEqual(b.lead, empty);
  assert.deepEqual(Object.keys(b.window.entryPage.values()), ["entry_status"]);
});

test("blocked cookies do not break the form or prevent withdrawal", () => {
  const b = new Browser(true);
  b.blocked = true;
  b.open(site + "/erp/", google);
  assert.deepEqual(last(b.lead), ["google", "organic", site + "/erp/"]);
  b.window.entryPage.deny();
  assert.equal(b.lead.entry_status, "no_consent");
  assert.equal(b.lead.entry_source, "");
});

test("after thirty idle minutes an internal click starts a new session", () => {
  const b = new Browser(true).open(site + "/erp/", google);
  b.wait(29).open(site + "/pricing/", site + "/erp/");
  assert.equal(b.lead.entry_session_page, site + "/erp/");
  b.wait(30).open(site + "/contact/", site + "/pricing/");
  assert.equal(b.lead.entry_session_page, site + "/contact/");
  assert.equal(b.lead.entry_session_source, "(direct)");
  assert.deepEqual(last(b.lead), ["google", "organic", site + "/erp/"]);
});

test("other sites and other engines", () => {
  assert.deepEqual(last(new Browser(true).open(site + "/a", "https://www.partner.example/list").lead), ["partner.example", "referral", site + "/a"]);
  assert.deepEqual(last(new Browser(true).open(site + "/a", "https://www.google.com.ua/").lead), ["google", "organic", site + "/a"]);
  assert.deepEqual(last(new Browser(true).open(site + "/a", "https://duckduckgo.com/").lead), ["duckduckgo", "organic", site + "/a"]);
  assert.equal(new Browser(true).open(site + "/a", "https://mail.google.com/").lead.entry_medium, "referral", "a letter is not a search");
  assert.equal(new Browser(true).open(site + "/a", "https://notgoogle.com/").lead.entry_medium, "referral");
  assert.equal(new Browser(true).open(site + "/a", "android-app://com.google.android.gm/").lead.entry_source, "(direct)");
});

test("subdomains are one site when the domain is set", () => {
  const b = new Browser(true, "demo.example").open("https://blog.demo.example/post", google).wait(2).open(site + "/contact/", "https://blog.demo.example/");
  assert.deepEqual(last(b.lead), ["google", "organic", "https://blog.demo.example/post"]);
  assert.equal(new Browser(true, "demo.example").open(site + "/a", "https://notdemo.example/").lead.entry_medium, "referral");
});

test("a form that appears later gets values when it is sent", () => {
  const b = new Browser(true).open(site + "/erp/", google);
  for (const name of names) b.fields[name].value = "";
  b.submit();
  assert.deepEqual(last(b.lead), ["google", "organic", site + "/erp/"]);
});

test("a broken cookie does not break the page", () => {
  for (const value of ["{broken", "null", "false", "123", "[]"]) {
    const b = new Browser(true);
    b.jar = "entry_page=" + encodeURIComponent(value);
    b.open(site + "/erp/", google).open(site + "/contact/", site + "/erp/");
    assert.deepEqual(last(b.lead), ["google", "organic", site + "/erp/"]);
  }
});
