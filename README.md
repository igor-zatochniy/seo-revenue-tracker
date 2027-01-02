# SEO Revenue Tracker

**[Open the live demo](https://igor-zatochniy.github.io/portfolio/seo-revenue-tracker/en/)** in the browser, nothing to install. Ukrainian: [відкрити демо](https://igor-zatochniy.github.io/portfolio/seo-revenue-tracker/).

[![CI](https://github.com/igor-zatochniy/seo-revenue-tracker/actions/workflows/ci.yml/badge.svg)](https://github.com/igor-zatochniy/seo-revenue-tracker/actions/workflows/ci.yml)

A site audit gives a list of a hundred mistakes and no answer to the first question: which one costs money? SEO Revenue Tracker takes clicks from Search Console and orders from GA4, counts what every page brings from Google in an ordinary month, and puts the findings of [SEO Auditor](https://github.com/igor-zatochniy/seo-auditor) in the order of that money.

![The summary of a shop. Revenue from Google runs down from $21,562 to $12,800. Below, every page is a beam of light as wide as the money it brings, and the pages that lost their visitors go dark](docs/summary.gif)

It runs on your own computer. The data goes from Google straight to a database beside the program and nowhere else.

## Try it without Google

**In the browser.** The [live demo](https://igor-zatochniy.github.io/portfolio/seo-revenue-tracker/en/) has all the screens of a made-up shop and a B2B company. Forms need the program itself.

**Windows.** Download `SEO-Revenue-Tracker-…-setup.exe` from the [latest release](https://github.com/igor-zatochniy/seo-revenue-tracker/releases/latest) and start it. It needs no rights of an administrator and brings everything along, PostgreSQL included. The demo is in the Start menu. The installer is not signed, so Windows may show "Windows protected your PC": press **More info**, then **Run anyway**.

The zip from the same page is for those who do not want to install anything: unpack it and start `Demo.cmd`.

**Linux and macOS.** You need Go 1.26 and PostgreSQL 15 or newer, installed but not configured:

```bash
go run ./cmd/tracker demo
```

The program starts a private copy of PostgreSQL in its own folder and does not touch other databases. Without PostgreSQL on the computer, `docker compose up -d` gives one, see [Settings](#settings).

The demo shows a shop and a B2B company with made-up numbers. It keeps its data apart from yours.

## What it shows

**Summary.** Revenue from Google for the last four weeks and whether a drop can be told from chance. Ten orders instead of fourteen mean nothing, and the program says so. It looks at every section on its own, because a fall in one of them hides easily behind the others.

Below that, every page is a beam of light. It is as wide as the money the page brings in an ordinary month, and as high as the part of the expected clicks that came this time. So a dark beam is a page that lost its visitors.

Orders of a single page are too few to notice that something broke, and clicks are not. So the summary also lists valuable pages that lost clicks: how many are missing, what they usually bring, and where to look first. That is a problem from the audit that closes the page or what Google itself shows: a worse position, fewer impressions, or fewer clicks from the same place. [How it decides](#when-a-fall-of-clicks-is-a-signal) is below.

**Pages.** Clicks, orders, revenue, and value of every page, with the count behind each number.

**Fixes.** The findings of the latest audit, by money:

![Fixes by money: a closed page is first, although it is number 10 by the share of pages](docs/fixes.png)

In this example one page of a shop got `noindex` by mistake. By the share of pages it is number 10, because it is one page of five hundred. By money it is number 1.

What does not touch the money stands apart, below the list. Google does not rank pages by security headers, so they have no place in that order, though they are worth adding.

**Client report.** One button on the summary makes a report for the owner of the site: what Google brings, up to ten fixes in the order of revenue with what to do and why, and the pages that lost visitors. A page with several problems is counted once, so the sums can be added up. Your name and contact are at the top and at the end. Another button saves it as a PDF.

![The first page of a client report: revenue from Google and the first two of nine fixes in the order of revenue](docs/report.png)

**Leads and deals.** For a site that sells after a conversation: leads, deals, and payments from the CRM. Groups of leads get the same time to pay, so a recent group does not look worse only because it is recent.

**Check the numbers.** Every sum next to its source: money on pages with and without clicks adds up to the total of GA4, and payments add up to the books. What GA4 hides, samples, or cannot assign to a page is there, too.

The interface is in English and Ukrainian.

## Connect a site

Start the program itself, not the demo, and follow the screen **Connection**:

1. **A key to Google.** Create a free project in Google Cloud, enable three APIs, and download the file of a client of the type *Desktop app*. The screen has the links. It takes about ten minutes, once.
2. **Sign in to Google.** The program asks for two permissions, both only for reading: Search Console and GA4.
3. **Choose a site.** The program finds the GA4 property that fits. The first load takes 16 months of clicks and a few minutes.
4. **SEO Auditor.** If it is installed on the same computer, the program finds it. Otherwise enter its address and access key. The two help each other: SEO Auditor learns which pages have visitors and finds those that are closed, and from schema version 57 on it can also show its own plan by money. Earlier versions work, too, without that.

New days load by themselves while the program runs. To do it by a scheduler, run `tracker sync` (on Windows, `"SEO Revenue Tracker.exe" sync`).

For a B2B site, see [Files from the CRM](docs/crm-files.md) and [The entry page in the CRM](docs/entry-page.md).

## How the value of a page is counted

```
value = (R + 3A) / (C + 3K) × M
```

- **R** and **C** are the revenue and the clicks of the page from Google, for up to a year.
- **A** is the average order of its section, and **K** is the number of clicks for one order there. A section without orders leans on the whole site.
- **M** is the clicks of an ordinary month: the last 30 days or the average of the period, whichever is more. So a page that broke last week keeps the value it had.

Three average orders of the section soften the effect of chance: a single lucky order on ten clicks does not lift a page to the top, and a page with a thousand clicks speaks for itself.

Points of a fix are the weight of the problem in SEO Auditor times the share of value on its pages. SEO Auditor itself takes the share of pages, and from version 1.5.0 on it counts the home page, a category, or a service as ten pages. Problems of the whole site keep the points of SEO Auditor.

Both formulas are also in plain SQL with checks, on made-up data: [`demo/page-value.sql`](demo/page-value.sql). The report by groups of leads is in [`demo/groups.sql`](demo/groups.sql). Any PostgreSQL from version 15 runs them:

```bash
psql -X -v ON_ERROR_STOP=1 -f demo/page-value.sql
```

## When a fall of clicks is a signal

Clicks change all the time, and a list of everything that went down would be useless. The program compares the last four weeks of a page with what was to be expected: the middle one of the three periods of four weeks before. It expects less if the rest of the site fell, too, or if clicks of this page fell a year ago in the same weeks. A page gets on the list when all of this is true:

- at least 50 clicks were expected, and at least 20% of them are missing;
- the fall is far larger than the usual changes of this very page, which the program measures over the past year;
- the missing clicks usually bring at least 0.25% of the value of the site.

If all pages together fell like that, the summary says so, because then the reason is probably common.

The limits come from a simulation of shops with 300 and 2,000 pages whose clicks usually change by 8–15%. There the rule raises a false alarm once in four months or less often. It finds nearly all valuable pages that lose 95% of clicks and three out of four or more that lose 60%. A loss of 40% it often misses: from one page out of five on a calm site to two out of three on a restless one. The test in [`internal/value/clicks_test.go`](internal/value/clicks_test.go) repeats a part of it.

A page that Google stops showing at all gets on the list in one to two weeks. After about three months the new level becomes the usual one, and the page leaves the list. A problem from the audit stays on the screen **Fixes** until it is gone.

## What the numbers do not say

- **Value is not a forecast.** "$2,400 a month on 1 page" is what the page brings, not what the fix adds.
- **Queries have no revenue.** Google does not say which search led to which order, so the program does not invent it.
- **GA4 does not see everything.** Some visitors refuse cookies or block it. The screen **Check the numbers** compares GA4 with the shop's own report.
- **Clicks and sessions are different things** and never agree exactly.
- Only Google is counted, in the currency of the site.

## Settings

Settings of a site are on its own screen. For the program itself there are environment variables, all optional:

| Variable | What it does |
|---|---|
| `TRACKER_HOME` | the folder for the data. Usually `%LocalAppData%\SEO Revenue Tracker` on Windows, `~/.local/share/SEO Revenue Tracker` on Linux, and `~/Library/Application Support/SEO Revenue Tracker` on macOS |
| `DATABASE_URL` | another PostgreSQL instead of the private one |
| `TRACKER_PGSQL` | the folder with `initdb` and `pg_ctl`, if the program does not find it |

With Docker:

```bash
docker compose up -d
export DATABASE_URL="postgres://tracker:tracker@127.0.0.1:55433/tracker?sslmode=disable"
go run ./cmd/tracker
```

A folder `data` beside the program makes it portable: everything stays there.

## Privacy and safety

- The interface answers only on `127.0.0.1` and only under that name, so neither the network nor a page in the browser reaches it.
- The key and the sign-in to Google are in a file that only your user can read. **Sign out** withdraws the permission at Google, too.
- From the CRM the program takes keys, dates, sources, pages, and amounts. Columns with names, phones, or emails are not stored.
- SEO Auditor on the same computer gets the clicks and the value of each page. A switch on the screen **Connection** turns that off.

## Build and test

```bash
go test ./...                                  # tests with a database are skipped
export TRACKER_TEST_DATABASE="postgres://…"    # an empty database for the rest of them
go test -race ./...
node --test script/entry-page.test.js
bash packaging/windows/build.sh                   # the Windows installer and zip, on Linux
```

| Folder | What is there |
|---|---|
| `internal/google`, `internal/collect` | requests to Google and the loader |
| `internal/auditor` | the audit from SEO Auditor |
| `internal/crm` | CSV files |
| `internal/value` | the formulas, without a database |
| `internal/store`, `internal/report` | PostgreSQL and the reports |
| `internal/web` | the interface: Go templates and a little JavaScript, no build step |
| `internal/local` | the data folder and the private PostgreSQL |
| `internal/desktop` | the window of the Windows app |

## License

[MIT](LICENSE)
