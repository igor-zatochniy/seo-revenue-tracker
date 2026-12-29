-- The two formulas that decide what to fix first | PostgreSQL 15+ | made-up data only
--   1. value of a page = smoothed money per click x clicks of a usual month
--   2. points by money = weight of the issue x share of money (SEO Auditor uses the share of pages)
-- Run it as one script on a test database: psql -X -v ON_ERROR_STOP=1 -f demo/page-value.sql
-- One shop, one currency, Google organic only. All objects are temporary.
BEGIN;
SET LOCAL search_path = pg_temp, pg_catalog;

-- How many average orders of its section a page gets on top of its own data.
-- With 3, a page needs about as many clicks as three orders take before its
-- own numbers outweigh the section.
CREATE TEMP TABLE settings AS SELECT 3::numeric AS prior_orders, date '2026-12-01' AS month_now;

CREATE TEMP TABLE pages (page_id int PRIMARY KEY, path text NOT NULL UNIQUE, section text NOT NULL);
INSERT INTO pages
SELECT i, section || 'p' || i || '/', section
FROM generate_series(1, 500) i CROSS JOIN LATERAL (SELECT CASE WHEN i <= 100 THEN '/shoes/' WHEN i <= 300 THEN '/bags/'
    WHEN i <= 480 THEN '/blog/' ELSE '/help/' END AS section) s;

-- Search Console clicks by page and month, 12 months.
-- Page 1 sells best and got noindex two months ago, so its clicks are zero now.
CREATE TEMP TABLE page_months (
    page_id int REFERENCES pages, month date, clicks int NOT NULL CHECK (clicks >= 0),
    PRIMARY KEY (page_id, month)
);
INSERT INTO page_months
SELECT p.page_id, m::date,
       CASE WHEN p.page_id = 1 AND m >= date '2026-10-01' THEN 0
            WHEN p.page_id = 1 THEN 900
            WHEN p.section = '/shoes/' THEN 20 + 600 / p.page_id
            WHEN p.section = '/bags/' THEN 10 + p.page_id % 20
            ELSE 15 + p.page_id % 40 END
FROM pages p CROSS JOIN generate_series(date '2025-12-01', date '2026-11-01', interval '1 month') m;

-- Orders by landing page: GA4 purchaseRevenue, order meta or CRM, one row per order.
-- Page 250 has a single lucky order on very few clicks.
CREATE TEMP TABLE orders (order_id text PRIMARY KEY, page_id int REFERENCES pages, cents bigint NOT NULL);
INSERT INTO orders
SELECT 'A' || p.page_id || '-' || n, p.page_id, 3500
FROM pages p JOIN LATERAL (SELECT sum(clicks) AS clicks FROM page_months WHERE page_id = p.page_id) c ON true
CROSS JOIN LATERAL generate_series(1, CASE WHEN p.page_id = 1 THEN 180
    WHEN p.section = '/shoes/' THEN (c.clicks / 90)::int WHEN p.section = '/bags/' THEN (c.clicks / 250)::int
    WHEN p.section = '/blog/' AND p.page_id % 50 = 0 THEN 1 ELSE 0 END) n;   -- /help/ never sold anything
UPDATE page_months SET clicks = 1 WHERE page_id = 250;
INSERT INTO orders VALUES ('LUCKY', 250, 90000), ('NO-LANDING-1', NULL, 4200), ('NO-LANDING-2', NULL, 3100);
-- A replayed import must not add money.
INSERT INTO orders SELECT * FROM orders ON CONFLICT (order_id) DO NOTHING;

-- Findings of SEO Auditor: GET /api/audits/{id}/overview, issues[].targets + sections[].pages.
CREATE TEMP TABLE issues (issue_id text PRIMARY KEY, title text NOT NULL, weight numeric NOT NULL);
INSERT INTO issues VALUES ('noindex','Page is closed for Google',50),
    ('description_missing','No meta description',5), ('h1_missing','No H1',5), ('slow_response','Slow server response',5);
CREATE TEMP TABLE issue_pages (issue_id text REFERENCES issues, path text, PRIMARY KEY (issue_id, path));
INSERT INTO issue_pages
    SELECT 'noindex', path FROM pages WHERE page_id = 1
    UNION ALL SELECT 'description_missing', path FROM pages WHERE section IN ('/blog/', '/help/')
    UNION ALL SELECT 'h1_missing', path FROM pages WHERE page_id BETWEEN 261 AND 300
    UNION ALL SELECT 'slow_response', path FROM pages WHERE page_id BETWEEN 2 AND 26
    UNION ALL SELECT 'slow_response', '/shoes/new-page/';   -- crawled, but no traffic data yet

-- Each source is summed at its own grain before the join.
CREATE TEMP VIEW page_totals AS
    SELECT p.page_id, p.path, p.section, m.clicks, m.usual_month, coalesce(o.orders, 0) AS orders, coalesce(o.cents, 0) AS cents
    FROM pages p
    JOIN (SELECT page_id, sum(clicks) AS clicks,
                 -- A closed or deleted page keeps the value it had before it broke.
                 greatest(sum(clicks) FILTER (WHERE month = s.month_now - interval '1 month'), avg(clicks)) AS usual_month
          FROM page_months CROSS JOIN settings s GROUP BY page_id) m USING (page_id)
    LEFT JOIN (SELECT page_id, count(*) AS orders, sum(cents) AS cents FROM orders GROUP BY page_id) o USING (page_id);

-- A page leans on its section, a section leans on the whole site. So a section
-- without a single order still gets an estimate instead of NULL or zero.
CREATE TEMP VIEW page_value AS
    WITH site AS (
        SELECT sum(cents) / sum(orders) AS avg_order, sum(clicks) / sum(orders) AS clicks_per_order FROM page_totals),
    section AS (
        SELECT t.section, (sum(t.cents) + s.prior_orders * w.avg_order) / (sum(t.orders) + s.prior_orders) AS avg_order,
               (sum(t.clicks) + s.prior_orders * w.clicks_per_order) / (sum(t.orders) + s.prior_orders) AS clicks_per_order
        FROM page_totals t CROSS JOIN site w CROSS JOIN settings s GROUP BY t.section, s.prior_orders, w.avg_order, w.clicks_per_order)
    SELECT t.*, t.cents / nullif(t.clicks, 0) AS raw_per_click,
           (t.cents + s.prior_orders * c.avg_order) / (t.clicks + s.prior_orders * c.clicks_per_order) AS per_click,
           (t.cents + s.prior_orders * c.avg_order) / (t.clicks + s.prior_orders * c.clicks_per_order) * t.usual_month AS month_cents
    FROM page_totals t JOIN section c USING (section) CROSS JOIN settings s;

CREATE TEMP VIEW plan AS
    SELECT i.issue_id, i.title, count(*) AS pages, count(v.page_id) AS pages_with_data,
           round(sum(v.month_cents) / 100) AS usd_month,
           round(i.weight * count(*) / (SELECT count(*) FROM pages), 2) AS points_by_pages,
           round(i.weight * coalesce(sum(v.month_cents), 0) / (SELECT sum(month_cents) FROM page_value), 2) AS points_by_money
    FROM issues i JOIN issue_pages ip USING (issue_id) LEFT JOIN page_value v USING (path)
    GROUP BY i.issue_id, i.title, i.weight;

-- 1. The most valuable pages. Page 1 stays on top although it has no clicks now.
SELECT path, clicks, orders, round(cents / 100.0) AS usd_year, round(raw_per_click / 100, 2) AS raw_usd_per_click,
       round(per_click / 100, 2) AS usd_per_click, round(month_cents / 100) AS usd_month
FROM page_value ORDER BY month_cents DESC LIMIT 5;
-- 2. One lucky order does not make a page valuable.
SELECT path, clicks, orders, round(raw_per_click / 100, 2) AS raw_usd_per_click, round(per_click / 100, 2) AS usd_per_click,
       round(month_cents / 100, 2) AS usd_month FROM page_value WHERE page_id = 250;
-- 3. The same findings in two orders.
SELECT issue_id, pages, pages_with_data, usd_month, points_by_pages, points_by_money,
       rank() OVER (ORDER BY points_by_pages DESC) AS place_by_pages, rank() OVER (ORDER BY points_by_money DESC) AS place_by_money
FROM plan ORDER BY points_by_money DESC;
-- 4. Reconciliation: money with a page + money without a page = all orders.
SELECT round(sum(cents) FILTER (WHERE page_id IS NOT NULL) / 100.0, 2) AS linked_usd, round(sum(cents) FILTER (WHERE page_id IS NULL) / 100.0, 2) AS no_page_usd,
       round(sum(cents) / 100.0, 2) AS all_usd, round(100.0 * sum(cents) FILTER (WHERE page_id IS NOT NULL) / sum(cents), 1) AS coverage_pct FROM orders;

DO $tests$
DECLARE best int; lucky numeric; first_by_pages text; first_by_money text;
BEGIN
  SELECT page_id INTO best FROM page_value ORDER BY month_cents DESC LIMIT 1;
  IF best <> 1 THEN RAISE EXCEPTION 'A closed page lost its value'; END IF;
  SELECT per_click / raw_per_click INTO lucky FROM page_value WHERE page_id = 250;
  IF lucky > 0.1 THEN RAISE EXCEPTION 'One order outweighs the section'; END IF;
  SELECT issue_id INTO first_by_pages FROM plan ORDER BY points_by_pages DESC LIMIT 1;
  SELECT issue_id INTO first_by_money FROM plan ORDER BY points_by_money DESC LIMIT 1;
  IF first_by_pages <> 'description_missing' OR first_by_money <> 'noindex' THEN RAISE EXCEPTION 'Unexpected order of fixes'; END IF;
  IF (SELECT sum(cents) FROM page_totals) + (SELECT sum(cents) FROM orders WHERE page_id IS NULL) <> (SELECT sum(cents) FROM orders)
    THEN RAISE EXCEPTION 'Money was lost or counted twice'; END IF;
  IF (SELECT pages - pages_with_data FROM plan WHERE issue_id = 'slow_response') <> 1 THEN RAISE EXCEPTION 'A page without data must stay visible'; END IF;
  IF EXISTS (SELECT 1 FROM page_value WHERE per_click IS NULL OR per_click <= 0) THEN RAISE EXCEPTION 'A page has no estimate'; END IF;
  IF (SELECT max(per_click) FROM page_value WHERE section = '/help/') >= (SELECT min(per_click) FROM page_value WHERE section = '/shoes/')
    THEN RAISE EXCEPTION 'A section without orders looks valuable'; END IF;
END
$tests$;
SELECT 'PASS | closed page, lucky order, section without orders, order of fixes, reconciliation, replay' AS test_result;
ROLLBACK;
