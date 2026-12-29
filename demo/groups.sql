-- The report by groups of leads for a B2B site | PostgreSQL 15+ | made-up data only
-- Run it as one script on a test database: psql -X -v ON_ERROR_STOP=1 -f demo/groups.sql
-- One site, USD, America/Los_Angeles. All objects are temporary.
BEGIN;
SET LOCAL search_path = pg_temp, pg_catalog;
SET LOCAL TIME ZONE 'America/Los_Angeles';

CREATE TEMP TABLE cohorts (
    cohort text PRIMARY KEY,
    starts date NOT NULL, ends_excl date NOT NULL
);
INSERT INTO cohorts VALUES
    ('A', '2026-08-03', '2026-08-31'), ('B', '2026-08-31', '2026-09-28');
CREATE TEMP TABLE horizons (days integer PRIMARY KEY);
INSERT INTO horizons VALUES (30), (60);
CREATE TEMP TABLE snapshot AS SELECT '2026-12-01 00:00:00-08'::timestamptz AS as_of;

-- Compact fixture generator. Each page is treated as an exact, already resolved URL.
-- Counts on each row are independent source inputs, not a click-to-person join.
CREATE TEMP TABLE fixture (
    cohort text REFERENCES cohorts, path text,
    clicks integer, brand integer, generic integer, sessions integer,
    leads integer, qualified integer, early integer, late integer, price integer,
    PRIMARY KEY (cohort, path)
);
INSERT INTO fixture VALUES
    ('A','/erp/', 1600,300,1150,1440,40,20,4,4,1500),
    ('A','/crm/',  800,180, 540, 710,20,10,4,0,1200),
    ('A','/blog/',10000,300,8700,8750,6,2,1,0,500),
    ('B','/erp/', 1200,300, 760,1080,32,16,2,4,1500),
    ('B','/crm/',  840,190, 570, 750,21,11,4,0,1200),
    ('B','/blog/',12500,350,10900,10900,7,2,1,0,500);

CREATE TEMP TABLE gsc_pages AS SELECT cohort,path,clicks FROM fixture;
CREATE TEMP TABLE gsc_queries AS
    SELECT cohort,path,'brand' AS kind,brand AS clicks FROM fixture
    UNION ALL SELECT cohort,path,'nonbrand',generic FROM fixture;
CREATE TEMP TABLE ga4 AS SELECT cohort,path,sessions FROM fixture;

-- Lead creation session is the attribution anchor. Real ingestion must exclude spam
-- and deduplicate by stable CRM keys before this stage. No personal data is used.
CREATE TEMP TABLE lead_seed AS
    SELECT f.cohort, f.path, i, i<=f.qualified AS qualified,
           CASE WHEN i<=f.early THEN 12 WHEN i<=f.early+f.late THEN 43 END AS pay_day,
           f.price, 'google'::text AS source, 'organic'::text AS medium
    FROM fixture f CROSS JOIN LATERAL generate_series(1,f.leads) t(i)
    UNION ALL
    SELECT c.cohort,NULL,i,i=1,CASE WHEN i=1 THEN 15 END,1200,'google','organic'
    FROM cohorts c CROSS JOIN generate_series(1,4) t(i)
    UNION ALL SELECT 'B','/erp/',101,true,9,2500,'google','cpc'
    UNION ALL SELECT 'B','/erp/',102,true,9,700,NULL,NULL;

CREATE TEMP TABLE leads AS
    SELECT row_number() OVER (ORDER BY s.cohort,s.path,s.i) AS lead_id,
           (c.starts + ((s.i-1)%28) + time '12:00')::timestamptz AS created_at,
           s.source,s.medium,s.path,s.qualified,s.pay_day,s.price
    FROM lead_seed s JOIN cohorts c USING(cohort);
ALTER TABLE leads ADD PRIMARY KEY (lead_id);
CREATE TEMP TABLE deals AS
    SELECT 1000+lead_id AS deal_id,lead_id FROM leads WHERE pay_day IS NOT NULL;
ALTER TABLE deals ADD PRIMARY KEY (deal_id);
ALTER TABLE deals ADD FOREIGN KEY (lead_id) REFERENCES leads;
CREATE TEMP TABLE payments (
    event_id text PRIMARY KEY, deal_id bigint REFERENCES deals NOT NULL,
    posted_at timestamptz NOT NULL, signed_usd_cents bigint NOT NULL
);
INSERT INTO payments
    SELECT 'P'||deal_id, deal_id, created_at+pay_day*interval '24 hours',
           100*(price+CASE WHEN path='/blog/' THEN 200 ELSE 0 END)
    FROM deals JOIN leads USING(lead_id)
    UNION ALL
    SELECT 'R'||deal_id,deal_id,created_at+interval '480 hours',-20000
    FROM deals JOIN leads USING(lead_id) WHERE path='/blog/';
-- Replayed payment events must not duplicate amounts.
INSERT INTO payments SELECT * FROM payments ON CONFLICT (event_id) DO NOTHING;

-- For the demo, all cohorts have matured. Hide an entire immature cohort rather
-- than keeping only its oldest leads. Use half-open intervals throughout.
CREATE TEMP VIEW eligible AS
    SELECT c.cohort,h.days,l.lead_id,l.path,l.created_at,l.qualified,
           l.created_at+h.days*interval '24 hours' AS cutoff
    FROM leads l JOIN cohorts c ON l.created_at>=c.starts::timestamptz
                              AND l.created_at<c.ends_excl::timestamptz
    CROSS JOIN horizons h CROSS JOIN snapshot s
    WHERE l.source='google' AND l.medium='organic'
      AND c.ends_excl::timestamptz+h.days*interval '24 hours'<=s.as_of;

CREATE TEMP VIEW per_deal AS
    SELECT e.cohort,e.days,e.lead_id,d.deal_id,
           coalesce(sum(p.signed_usd_cents),0) AS net_cents
    FROM eligible e JOIN deals d USING(lead_id)
    LEFT JOIN payments p ON p.deal_id=d.deal_id AND p.posted_at>=e.created_at
                        AND p.posted_at<e.cutoff
    GROUP BY 1,2,3,4;

CREATE TEMP VIEW per_lead AS
    SELECT e.cohort,e.days,e.lead_id,e.path,e.qualified,
           count(d.deal_id) FILTER (WHERE d.net_cents>0) AS sales,
           coalesce(sum(d.net_cents),0) AS net_cents
    FROM eligible e LEFT JOIN per_deal d USING(cohort,days,lead_id)
    GROUP BY 1,2,3,4,5;

CREATE TEMP VIEW by_landing AS
    SELECT cohort,days,path,count(*) AS leads,
           count(*) FILTER (WHERE qualified) AS qualified,
           sum(sales) AS sales,sum(net_cents) AS net_cents
    FROM per_lead GROUP BY 1,2,3;

-- Aggregate each source at its own grain BEFORE joining. Never attach revenue
-- to a query. Include pages present in just one source, with NULL for missing facts.
CREATE TEMP VIEW traffic AS
    WITH detail AS (
      SELECT cohort,path,sum(clicks) FILTER (WHERE kind='brand') AS branded,
             sum(clicks) FILTER (WHERE kind='nonbrand') AS nonbranded
      FROM gsc_queries GROUP BY 1,2
    )
    SELECT cohort,path,g.clicks,a.sessions,q.branded,q.nonbranded,
           CASE WHEN g.clicks>=q.branded+q.nonbranded
                THEN g.clicks-q.branded-q.nonbranded END AS unclassified
    FROM gsc_pages g FULL JOIN ga4 a USING (cohort,path)
    FULL JOIN detail q USING (cohort,path);
CREATE TEMP VIEW report AS
    WITH periods AS (SELECT DISTINCT cohort,days FROM eligible),
    page_traffic AS (SELECT * FROM traffic JOIN periods USING (cohort))
    SELECT cohort,days,path,t.clicks,t.sessions,t.branded,t.nonbranded,t.unclassified,
           r.leads,r.qualified,r.sales,round(r.net_cents/100,2) AS net_usd
    FROM page_traffic t FULL JOIN by_landing r USING (cohort,days,path);

-- 1. Landing page comparison. Unmapped CRM amounts stay on a separate row.
SELECT cohort,days,coalesce(path,'[no landing]') AS landing,clicks,sessions,
       leads,qualified,sales,net_usd,branded,nonbranded,unclassified
FROM report ORDER BY days,cohort,path;

-- 2. Reconcile the organic ledger; never add the two horizons together.
CREATE TEMP VIEW reconciliation AS
    SELECT cohort,days,sum(leads) AS organic_leads,
           sum(leads) FILTER (WHERE path IS NOT NULL) AS linked_leads,
           sum(net_usd) AS organic_usd,
           sum(net_usd) FILTER (WHERE path IS NOT NULL) AS linked_usd,
           sum(net_usd) FILTER (WHERE path IS NULL) AS unknown_landing_usd
    FROM report GROUP BY 1,2;
SELECT * FROM reconciliation ORDER BY days,cohort;

-- 3. Compare cohorts on the same time horizon. Click delta is contextual.
SELECT b.days,b.path,b.clicks-a.clicks AS click_delta,b.leads-a.leads AS lead_delta,
       b.net_usd-a.net_usd AS net_delta_usd
FROM report a JOIN report b ON a.path=b.path AND a.days=b.days
WHERE a.cohort='A' AND b.cohort='B' ORDER BY b.days,net_delta_usd,b.path;

DO $tests$
BEGIN
  IF (SELECT count(*) FROM report)<>16 OR
     (SELECT count(*) FROM reconciliation)<>4 OR
     EXISTS (
       (SELECT cohort,days,organic_leads,linked_leads,organic_usd,linked_usd,unknown_landing_usd
        FROM reconciliation)
       EXCEPT VALUES ('A',30,70,66,12500,11300,1200),('A',60,70,66,18500,17300,1200),
                     ('B',30,64,60,9500,8300,1200),('B',60,64,60,15500,14300,1200)
     ) THEN RAISE EXCEPTION 'Revenue reconciliation failed'; END IF;
  IF NOT EXISTS (SELECT 1 FROM report WHERE cohort='B' AND days=60 AND path='/erp/'
    AND sales=6 AND leads=32 AND net_usd=9000 AND unclassified=140)
    OR NOT EXISTS (SELECT 1 FROM report WHERE cohort='B' AND days=30 AND path='/erp/'
    AND sales=2 AND net_usd=3000) THEN RAISE EXCEPTION 'Horizon or source error'; END IF;
  IF EXISTS (SELECT 1 FROM report WHERE path='/blog/' AND
      (net_usd IS DISTINCT FROM 500 OR sales IS DISTINCT FROM 1))
    OR (SELECT sum(clicks) FROM report WHERE cohort='B' AND days=60) IS DISTINCT FROM 14540
    THEN RAISE EXCEPTION 'Fan-out or refund error'; END IF;
  UPDATE snapshot SET as_of='2026-11-10 00:00:00-08';
  IF EXISTS (SELECT 1 FROM report WHERE cohort='B' AND days=60)
    OR NOT EXISTS (SELECT 1 FROM report WHERE cohort='B' AND days=30)
    THEN RAISE EXCEPTION 'Maturity check failed'; END IF;
END
$tests$;
SELECT 'PASS | reconciliation, attribution, refunds, replay, maturity' AS test_result;
ROLLBACK;
