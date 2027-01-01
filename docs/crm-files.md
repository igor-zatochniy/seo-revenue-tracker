# Files from the CRM

A site that sells after a conversation has no orders in GA4. Its money is in the CRM, so the program reads three tables from there: leads, deals, and payments. Export them as CSV on a schedule or by hand, and choose the files on the screen **Leads and deals**. Nothing is saved before you look at the result.

Do not export names, phones, or emails. The program does not need them and leaves out every column that is not in the lists below.

## All files

- UTF-8, one row for the names of the columns, then one row for each record. The order of the columns does not matter. Give each imported column a unique name. For example, two `amount_minor` columns make the payment amount ambiguous and the file is rejected.
- Commas, semicolons, or tabs between the cells. The program finds out itself.
- Dates like `2026-09-01T10:00:00Z` or `2026-09-01T13:00:00+03:00`. A date without a time zone counts in the zone of the site. The preview flags invalid offsets and local times skipped when clocks move forward. Include the UTC offset to distinguish the two occurrences of a time when clocks move back.
- Money in the smallest unit of the currency, as a whole number: `149900` is 1,499.00.
- A key is the ID of the record in the CRM. It must stay the same in every export: that is how the program knows that it has seen the record.

The same file can be loaded many times. It adds nothing twice. If a field contains a zero byte, the preview identifies the row and column so you can correct the export. Other valid rows can still be imported.

## leads.csv

| Column | Needed | What it holds |
|---|---|---|
| `lead_key` | yes | ID of the lead |
| `created_at` | yes | when the lead came |
| `source`, `medium` | yes, can be empty | where the visitor came from: `google` and `organic` |
| `landing_url` | yes, can be empty | the page where the visit began |
| `form_path` | no | the page with the form |
| `qualified_at` | no | when sales confirmed that the lead is a good one |
| `updated_at` | yes | when the lead was last changed |

`source`, `medium`, and `landing_url` come from the [script for the site](entry-page.md). Leads with an empty source stay visible under "Channel unknown", and leads without a page stay in a row of their own.

## deals.csv

| Column | Needed | What it holds |
|---|---|---|
| `deal_key` | yes | ID of the deal |
| `lead_key` | yes | the lead that the deal began with |
| `status` | no | any word: `open`, `won`, `lost` |
| `won_at` | no | when the deal was won |
| `amount_minor`, `currency` | no | the amount of the contract. Reports count payments, not contracts |
| `updated_at` | yes | when the deal was last changed |

One lead can have several deals.

## payments.csv

| Column | Needed | What it holds |
|---|---|---|
| `event_key` | yes | ID of the payment |
| `deal_key` | yes | the deal that was paid |
| `kind` | yes | `payment` or `refund` |
| `posted_at` | yes | when the money moved |
| `amount_minor` | yes | always positive, also for a refund |
| `currency` | yes | `USD`, `UAH`, `EUR`, … |

Payments in another currency than that of the site are kept, but reports do not count them: the program does not guess the rate.

## What happens on a repeated load

- **A lead or a deal** is replaced only by a row with a later `updated_at`. An old export cannot undo a new one.
- **A payment** never changes by itself. If the file has another amount for a known payment, the program shows both and asks.
- **A payment without its deal, or a deal without its lead,** is kept and shown on the screen **Check the numbers**. When the missing record comes, everything falls into place.

If another import changes a payment under review, the program discards the entire pending batch. Choose the files again to review the current amounts. The same applies if you change the site's time zone after previewing dates that have no UTC offset.

## Example

```csv
lead_key,created_at,source,medium,landing_url,form_path,qualified_at,updated_at
1001,2026-08-03T09:12:00Z,google,organic,https://example.com/erp/,/contacts/,2026-08-04T08:00:00Z,2026-08-04T08:00:00Z
1002,2026-08-03T11:40:00Z,google,cpc,https://example.com/crm/,/crm/,,2026-08-03T11:40:00Z
```

```csv
deal_key,lead_key,status,won_at,amount_minor,currency,updated_at
501,1001,won,2026-08-15T10:00:00Z,150000,USD,2026-08-15T10:00:00Z
```

```csv
event_key,deal_key,kind,posted_at,amount_minor,currency
9001,501,payment,2026-08-15T12:00:00Z,150000,USD
9002,501,refund,2026-08-23T12:00:00Z,10000,USD
```

The deal has brought $1,400: the payment minus the refund.

## How groups are compared

A lead of last week has had no time to pay, so comparing it with a lead of last spring says nothing about SEO. The program takes leads of four weeks, gives each of them the same time to pay (30, 60, or 90 days from its own creation), and compares them with the four weeks before. A group appears only when its last lead has had its time.

![Two groups of leads, each with 60 days to pay](leads.png)

For that, the program has to know up to which day the payments are complete. Say it after every load, under **Payments are complete up to**.

The register uses the site's local dates. Each day in the payment window lasts 24 hours. When clocks move forward, a late evening lead can therefore need one more calendar date in the register.
