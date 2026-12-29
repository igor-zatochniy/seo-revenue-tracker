-- +goose Up

CREATE TABLE sites (
    id             integer GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    name           text NOT NULL,
    origin         text NOT NULL,                  -- https://www.example.com, the host with the most clicks
    search_console text UNIQUE,                    -- sc-domain:example.com
    analytics      text,                           -- properties/123456
    analytics_name text,
    analytics_host text,                           -- set when the GA4 property also measures other sites
    query_pages    boolean NOT NULL DEFAULT false, -- pages differ only by parameters: /product?id=5
    brand_split    boolean NOT NULL DEFAULT false, -- Search Console tells brand clicks apart
    currency       text NOT NULL DEFAULT 'USD',
    time_zone      text NOT NULL DEFAULT 'UTC',
    money          text NOT NULL DEFAULT 'ga4' CHECK (money IN ('ga4', 'crm')),
    window_days    integer NOT NULL DEFAULT 60 CHECK (window_days IN (30, 60, 90)),
    payments_until date,                           -- the register of payments has every day up to this one
    created_at     timestamptz NOT NULL DEFAULT now()
);

CREATE TABLE pages (
    id      integer GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    site_id integer NOT NULL REFERENCES sites ON DELETE CASCADE,
    key     text NOT NULL,
    path    text NOT NULL,
    url     text NOT NULL,
    section text NOT NULL
);
-- Addresses can be longer than an index entry, so the index keeps a digest.
CREATE UNIQUE INDEX pages_key ON pages (site_id, md5(key));

-- Pages are never deleted one by one, only together with their site. So the
-- tables with millions of rows need no second index for a foreign key to pages.
CREATE TABLE search_days (
    site_id      integer NOT NULL REFERENCES sites ON DELETE CASCADE,
    day          date NOT NULL,
    page_id      integer NOT NULL,
    clicks       integer NOT NULL CHECK (clicks >= 0),
    impressions  integer NOT NULL CHECK (impressions >= 0),
    position     real NOT NULL,
    brand_clicks integer,                          -- NULL: Google did not tell
    PRIMARY KEY (site_id, day, page_id)
);

CREATE TABLE landing_days (
    site_id  integer NOT NULL REFERENCES sites ON DELETE CASCADE,
    day      date NOT NULL,
    page_id  integer,                              -- NULL: GA4 did not name the page
    sessions integer NOT NULL,
    orders   integer NOT NULL,
    cents    bigint NOT NULL
);
CREATE UNIQUE INDEX landing_days_key ON landing_days (site_id, day, page_id) NULLS NOT DISTINCT;

-- Totals of a day, asked without pages. A day that has them is loaded.
CREATE TABLE site_days (
    site_id      integer NOT NULL REFERENCES sites ON DELETE CASCADE,
    day          date NOT NULL,
    clicks       integer,
    impressions  integer,
    sessions     integer,                          -- from google / organic
    orders       integer,
    cents        bigint,
    all_sessions integer,                          -- from every channel
    all_orders   integer,
    all_cents    bigint,
    PRIMARY KEY (site_id, day)
);

-- What the shop itself says, typed in by a person to check GA4.
CREATE TABLE shop_months (
    site_id integer NOT NULL REFERENCES sites ON DELETE CASCADE,
    month   date NOT NULL CHECK (extract(day FROM month) = 1),
    orders  integer NOT NULL CHECK (orders >= 0),
    cents   bigint NOT NULL,
    PRIMARY KEY (site_id, month)
);

CREATE TABLE leads (
    site_id      integer NOT NULL REFERENCES sites ON DELETE CASCADE,
    lead_key     text NOT NULL,
    created_at   timestamptz NOT NULL,
    source       text,
    medium       text,
    landing_url  text,
    page_id      integer,                          -- NULL: the address is unknown or belongs to another site
    form_path    text,
    qualified_at timestamptz,
    updated_at   timestamptz NOT NULL,
    PRIMARY KEY (site_id, lead_key)
);
CREATE INDEX leads_created ON leads (site_id, created_at);

-- A deal can come before its lead, and a payment before its deal. They wait
-- here, and the check shows them until the missing part arrives.
CREATE TABLE deals (
    site_id    integer NOT NULL REFERENCES sites ON DELETE CASCADE,
    deal_key   text NOT NULL,
    lead_key   text NOT NULL,
    status     text,
    won_at     timestamptz,
    cents      bigint,
    currency   text,
    updated_at timestamptz NOT NULL,
    PRIMARY KEY (site_id, deal_key)
);
CREATE INDEX deals_lead ON deals (site_id, lead_key);

CREATE TABLE payments (
    site_id   integer NOT NULL REFERENCES sites ON DELETE CASCADE,
    event_key text NOT NULL,
    deal_key  text NOT NULL,
    posted_at timestamptz NOT NULL,
    cents     bigint NOT NULL,                     -- a refund is negative
    currency  text NOT NULL,
    PRIMARY KEY (site_id, event_key)
);
CREATE INDEX payments_deal ON payments (site_id, deal_key);

-- The latest audit of a site. SEO Auditor keeps the earlier ones.
CREATE TABLE audits (
    id          integer GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    site_id     integer NOT NULL UNIQUE REFERENCES sites ON DELETE CASCADE,
    audit_id    uuid NOT NULL,
    audited_at  timestamptz NOT NULL,
    loaded_at   timestamptz NOT NULL DEFAULT now(),
    score       real,
    pages       integer NOT NULL,
    clicks_sent integer NOT NULL DEFAULT 0
);

CREATE TABLE audit_issues (
    id         integer GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    audit_id   integer NOT NULL REFERENCES audits ON DELETE CASCADE,
    code       text NOT NULL,                      -- noindex or noindex-medium
    kind       text NOT NULL,                      -- noindex
    priority   text NOT NULL,
    title      text NOT NULL,
    action     text NOT NULL,
    reason     text NOT NULL,
    fix        text NOT NULL,
    weight     real NOT NULL,
    points     real NOT NULL,
    pages      integer NOT NULL,
    whole_site boolean NOT NULL,
    review     boolean NOT NULL,
    UNIQUE (audit_id, code)
);

CREATE TABLE audit_issue_pages (
    issue_id integer NOT NULL REFERENCES audit_issues ON DELETE CASCADE,
    key      text NOT NULL,
    url      text NOT NULL,
    details  text NOT NULL
);
CREATE INDEX audit_issue_pages_issue ON audit_issue_pages (issue_id);

CREATE TABLE import_runs (
    id          integer GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    site_id     integer NOT NULL REFERENCES sites ON DELETE CASCADE,
    source      text NOT NULL CHECK (source IN ('search_console', 'analytics', 'auditor', 'leads', 'deals', 'payments')),
    started_at  timestamptz NOT NULL DEFAULT now(),
    finished_at timestamptz,
    first_day   date,
    last_day    date,
    rows        integer NOT NULL DEFAULT 0,
    problem     text,                              -- access, disabled, quota, network, answer, or host
    details     text,
    notes       text[] NOT NULL DEFAULT '{}'       -- sampled, hidden, other, restricted, or truncated
);
CREATE INDEX import_runs_latest ON import_runs (site_id, source, id DESC);

-- +goose Down
DROP TABLE import_runs, audit_issue_pages, audit_issues, audits, payments, deals, leads, shop_months, site_days, landing_days, search_days, pages, sites;
