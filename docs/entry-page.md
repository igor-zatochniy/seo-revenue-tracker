# The entry page in the CRM

A lead form knows on which page it was sent, but not where the visit began. [`script/entry-page.js`](../script/entry-page.js) remembers the first page and the channel of the visit and puts them into hidden fields of the form. From there they reach the CRM together with the lead. The script has no dependencies and sends nothing anywhere.

A shop does not need it: GA4 already names the entry page of every order.

## Install it

1. Put the file on your own site and load it on every page, as early as possible:

   ```html
   <script src="/js/entry-page.js" data-consent="granted"></script>
   ```

2. Add hidden fields to the forms. The script fills only the fields that are there:

   ```html
   <input type="hidden" name="entry_status">
   <input type="hidden" name="entry_page">
   <input type="hidden" name="entry_source">
   <input type="hidden" name="entry_medium">
   ```

   If the form builder gives fields other names, mark them instead: `<input type="hidden" name="field_17" data-entry="entry_page">`.

3. Create the same fields in the CRM, for the lead.
4. In the export, `entry_page` becomes `landing_url`, `entry_source` becomes `source`, and `entry_medium` becomes `medium`. See [Files from the CRM](crm-files.md).

## Consent

The script writes one cookie, `entry_page`, for 90 days. In many countries this needs consent, so without `data-consent="granted"` it writes nothing and the field `entry_status` says `no_consent`. Call it from your cookie banner:

```js
window.entryPage.allow(); // the visitor agreed
window.entryPage.deny();  // the visitor refused: the cookie is deleted
```

If the visitor agrees on a later page, the beginning of the visit is unknown and the script says so instead of naming a wrong page.

If the visitor withdraws consent, the script clears the visit fields in the form and sets `entry_status` to `no_consent`. It clears them again on submit in case the browser restored old values. If the browser blocks cookies, a visit with consent can still fill a form on the current page.

## Subdomains

If the forms are on another subdomain, add `data-domain="example.com"` to the script on all of them. The cookie is then shared.

## What goes into the fields

| Fields | Which visit |
|---|---|
| `entry_page`, `entry_source`, `entry_medium`, `entry_at` | the last one that did not come directly. GA4 counts the same way, so use these |
| `entry_first_…` | the first one in 90 days |
| `entry_session_…` | the present one |
| `entry_status` | `ok` or `no_consent` |

- Pages are kept without parameters, so that nothing private gets into the CRM by accident.
- `utm_source` and `utm_medium` come first. Then marks of ads (`gclid`, `msclkid`, and others), because a click on an ad also comes from google.com. Then the referrer.
- A visit ends after 30 minutes without a page view. An internal link after that pause starts a new direct visit. The last search or campaign stays in `entry_source` and `entry_medium`.

## Try it before you trust it

Send five test leads and look at them in the CRM:

| How you came | `entry_source` / `entry_medium` |
|---|---|
| from a Google search to an inner page, then to the form | `google` / `organic`, and the inner page |
| with `?utm_source=google&utm_medium=cpc` | `google` / `cpc` |
| typed the address in a private window | `(direct)` / `(none)` |
| typed the address a day after the search | `google` / `organic`, and the page of the search |
| refused cookies | `entry_status` is `no_consent` |

The rules are covered by tests: `node --test script/entry-page.test.js`.
