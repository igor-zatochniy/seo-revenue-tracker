package crm

import (
	"errors"
	"os"
	"strings"
	"testing"
	"time"
)

func read(t *testing.T, text string) *File {
	t.Helper()
	zone, err := time.LoadLocation("Europe/Warsaw")
	if err != nil {
		t.Fatal(err)
	}
	f, err := Read(strings.NewReader(text), zone)
	if err != nil {
		t.Fatal(err)
	}
	return f
}

func TestReadsTheThreeFiles(t *testing.T) {
	leads := read(t, "lead_key,created_at,source,medium,landing_url,form_path,qualified_at,updated_at\n"+
		"L42,2026-09-01T10:00:00Z,Google,Organic,https://demo.example/erp/,/contact/,2026-09-03T12:00:00Z,2026-09-03T12:00:00Z\n"+
		"L43,2026-09-02T10:00:00+02:00,,,,,,2026-09-02T10:00:00+02:00\n")
	if leads.Kind != Leads || len(leads.Leads) != 2 || len(leads.Rejected) != 0 {
		t.Fatalf("%+v", leads)
	}
	first, second := leads.Leads[0], leads.Leads[1]
	if first.Source != "google" || first.Medium != "organic" || first.Qualified == nil || first.Landing != "https://demo.example/erp/" {
		t.Errorf("%+v", first)
	}
	if second.Source != "" || second.Landing != "" || second.Qualified != nil || second.Created.Hour() != 8 {
		t.Errorf("%+v", second)
	}
	deals := read(t, "deal_key,lead_key,status,won_at,amount_minor,currency,updated_at\nD9,L42,won,2026-09-10T09:00:00Z,150000,USD,2026-09-10T09:00:00Z\nD10,L43,open,,,,2026-09-10T09:00:00Z\n")
	if deals.Kind != Deals || len(deals.Deals) != 2 || *deals.Deals[0].Cents != 150000 || deals.Deals[1].Cents != nil {
		t.Fatalf("%+v", deals)
	}
	payments := read(t, "event_key,deal_key,kind,posted_at,amount_minor,currency\nE1,D9,payment,2026-09-12T12:00:00Z,60000,USD\nE3,D9,refund,2026-09-25T12:00:00Z,10000,usd\n")
	if payments.Kind != Payments || len(payments.Payments) != 2 || payments.Payments[0].Cents != 60000 || payments.Payments[1].Cents != -10000 || payments.Payments[1].Currency != "USD" {
		t.Fatalf("%+v", payments)
	}
}

func TestInvalidPaymentTimes(t *testing.T) {
	f := read(t, "event_key,deal_key,kind,posted_at,amount_minor,currency\n"+
		"E1,D9,payment,2026-03-29T02:30,100,USD\n"+
		"E2,D9,payment,2026-03-29T03:30:00+02:60,100,USD\n"+
		"E3,D9,payment,2026-03-29T03:30:00+2400,100,USD\n"+
		"E4,D9,payment,2026-03-29T3:30:00.125,100,USD\n"+
		"E5,D9,payment,2026-03-29T02:30:00+01:00,100,USD\n")
	if len(f.Payments) != 2 || len(f.Rejected) != 3 || f.NoZone != 1 {
		t.Fatalf("invalid clock times accepted: %+v", f)
	}
	for i, row := range f.Rejected {
		if row.Line != i+2 || row.Reason != ReasonDate || row.Column != "posted_at" {
			t.Errorf("unexpected rejection: %+v", row)
		}
	}
	if f.Payments[0].Posted.Format(time.RFC3339Nano) != "2026-03-29T01:30:00.125Z" || f.Payments[1].Posted.Format(time.RFC3339) != "2026-03-29T01:30:00Z" {
		t.Errorf("wrong UTC times: %+v", f.Payments)
	}
}

func TestTabSeparatedEmptyCells(t *testing.T) {
	f := read(t, "lead_key\tcreated_at\tsource\tmedium\tlanding_url\tupdated_at\n"+
		"L1\t2026-09-01\t\t\t\t2026-09-02\n"+
		"L2\t2026-09-01\tgoogle\torganic\t\t2026-09-03\n")
	if len(f.Leads) != 2 || len(f.Rejected) != 0 || f.Leads[0].Source != "" || f.Leads[1].Medium != "organic" || f.Leads[1].Landing != "" {
		t.Fatalf("empty columns were lost: %+v", f)
	}
}

func TestBadTextDoesNotStopOtherLeads(t *testing.T) {
	f := read(t, "lead_key,created_at,source,medium,landing_url,updated_at,notes\n"+
		"L1,2026-09-01,google,organic,/one\x00,2026-09-02,\n"+
		"L2,2026-09-01,google,organic,/two,2026-09-03,ignored\x00\n")
	if len(f.Leads) != 1 || f.Leads[0].Key != "L2" || len(f.Rejected) != 1 || f.Rejected[0].Line != 2 || f.Rejected[0].Column != "landing_url" {
		t.Fatalf("expected only the row with a NUL in a saved column to be rejected: %+v", f)
	}
}

func TestDuplicatePaymentColumn(t *testing.T) {
	text := "event_key,deal_key,kind,posted_at,amount_minor,currency, Amount_Minor\nE1,D1,payment,2026-09-12,100,USD,999\n"
	if _, err := Read(strings.NewReader(text), time.UTC); !errors.Is(err, ErrDuplicateColumn) {
		t.Fatalf("expected a duplicate column error, got %v", err)
	}
}

func TestBlankLineBeforeTabSeparatedHeader(t *testing.T) {
	f := read(t, "\ufeff\r\ndeal_key\tlead_key\tupdated_at\r\nD1\tL1\t2026-09-13\r\n")
	if len(f.Deals) != 1 || f.Deals[0].Key != "D1" {
		t.Fatalf("unexpected deals: %+v", f)
	}
}

func TestExcelFile(t *testing.T) {
	f := read(t, "\ufeffEvent_Key;Deal_Key;Kind;Posted_At;Amount_Minor;Currency;Client phone\r\nE1;D9;payment;2026-09-12 12:00;60000;PLN;+48 123\r\n\r\n")
	if len(f.Payments) != 1 || f.Payments[0].Posted.Hour() != 10 || f.NoZone != 1 {
		t.Errorf("%+v", f)
	}
	// Personal data never gets past this point.
	if len(f.Ignored) != 1 || f.Ignored[0] != "client phone" {
		t.Errorf("ignored columns %q", f.Ignored)
	}
}

func TestRowsThatNeedALook(t *testing.T) {
	f := read(t, `event_key,deal_key,kind,posted_at,amount_minor,currency
E1,D9,payment,2026-09-12T12:00:00Z,60000,USD
E1,D9,payment,2026-09-12T12:00:00Z,60000,USD
E1,D9,payment,2026-09-12T12:00:00Z,70000,USD
E2,,payment,2026-09-12T12:00:00Z,60000,USD
E3,D9,payment,12.09.2026,60000,USD
E4,D9,payment,2026-09-12T12:00:00Z,600.00,USD
E5,D9,payment,2026-09-12T12:00:00Z,-600,USD
E6,D9,chargeback,2026-09-12T12:00:00Z,600,USD
E7,D9,payment,2026-09-12T12:00:00Z,600,dollars
E8,D9,payment
`)
	if len(f.Payments) != 1 || f.Repeated != 1 {
		t.Errorf("%d payments, %d repeats", len(f.Payments), f.Repeated)
	}
	want := []Rejected{{4, "event_key", ReasonTwice, "E1"}, {5, "deal_key", ReasonEmpty, ""}, {6, "posted_at", ReasonDate, "12.09.2026"}, {7, "amount_minor", ReasonAmount, "600.00"},
		{8, "amount_minor", ReasonAmount, "-600"}, {9, "kind", ReasonKind, "chargeback"}, {10, "currency", ReasonCurrency, "dollars"}, {11, "", ReasonRow, "3"}}
	if len(f.Rejected) != len(want) {
		t.Fatalf("%+v", f.Rejected)
	}
	for i := range want {
		if f.Rejected[i] != want[i] {
			t.Errorf("%+v, want %+v", f.Rejected[i], want[i])
		}
	}
}

func TestNewerRowOfTheSameFileWins(t *testing.T) {
	const header = "lead_key,created_at,source,medium,landing_url,updated_at\n"
	older, newer := "L1,2026-09-01T10:00:00Z,,,,2026-09-01T10:00:00Z\n", "L1,2026-09-01T10:00:00Z,google,organic,/erp/,2026-09-02T10:00:00Z\n"
	for _, text := range []string{header + older + newer, header + newer + older} {
		if f := read(t, text); len(f.Leads) != 1 || f.Leads[0].Source != "google" || f.Repeated != 1 {
			t.Errorf("%+v", f)
		}
	}
}

func TestOtherFiles(t *testing.T) {
	for text, want := range map[string]error{
		"":                        ErrUnknown,
		"name,phone\nAnna,123\n":  ErrUnknown,
		"lead_key\xff,created_at": ErrEncoding,
	} {
		if _, err := Read(strings.NewReader(text), time.UTC); !errors.Is(err, want) {
			t.Errorf("%q: %v", text, err)
		}
	}
}

// The examples in the guide must work as they are printed there.
func TestExamplesInTheGuide(t *testing.T) {
	guide, err := os.ReadFile("../../docs/crm-files.md")
	if err != nil {
		t.Fatal(err)
	}
	var leads, deals int
	var cents int64
	for _, part := range strings.Split(string(guide), "```csv\n")[1:] {
		example, _, _ := strings.Cut(part, "```")
		file, err := Read(strings.NewReader(example), time.UTC)
		if err != nil {
			t.Fatal(err)
		}
		if len(file.Rejected)+len(file.Ignored)+file.NoZone > 0 {
			t.Errorf("%s: %+v, %v", file.Kind, file.Rejected, file.Ignored)
		}
		leads, deals = leads+len(file.Leads), deals+len(file.Deals)
		for _, p := range file.Payments {
			cents += p.Cents
		}
	}
	if leads != 2 || deals != 1 || cents != 140000 {
		t.Errorf("%d leads, %d deals, %d cents", leads, deals, cents)
	}
	for kind, names := range columns {
		for _, name := range names {
			if !strings.Contains(string(guide), "`"+name+"`") {
				t.Errorf("the guide does not explain %s of %s", name, kind)
			}
		}
	}
}
