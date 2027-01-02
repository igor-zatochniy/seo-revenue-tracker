package web

import (
	"fmt"
	"math"
	"strconv"
	"strings"
	"time"

	"github.com/igor-zatochniy/seo-revenue-tracker/internal/store"
)

// Languages of the interface.
const (
	english = iota
	ukrainian
)

const nbsp = "\u00a0"

var languages = [2]string{"en", "uk"}

var monthNames = [2][12]string{
	{"Jan", "Feb", "Mar", "Apr", "May", "Jun", "Jul", "Aug", "Sep", "Oct", "Nov", "Dec"},
	{"січ.", "лют.", "бер.", "квіт.", "трав.", "черв.", "лип.", "серп.", "вер.", "жовт.", "лист.", "груд."},
}

var fullMonths = [2][12]string{
	{"January", "February", "March", "April", "May", "June", "July", "August", "September", "October", "November", "December"},
	{"січень", "лютий", "березень", "квітень", "травень", "червень", "липень", "серпень", "вересень", "жовтень", "листопад", "грудень"},
}

// number writes a whole number: 12,345 or 12 345.
func number(lang int, n int64) string {
	digits := strconv.FormatInt(n, 10)
	sign := ""
	if n < 0 {
		sign, digits = "−", digits[1:]
	}
	separator := ","
	if lang == ukrainian {
		separator = nbsp
		if len(digits) == 4 {
			separator = "" // four digits read well without a gap: 1234
		}
	}
	var groups []string
	for len(digits) > 3 {
		groups = append([]string{digits[len(digits)-3:]}, groups...)
		digits = digits[:len(digits)-3]
	}
	return sign + strings.Join(append([]string{digits}, groups...), separator)
}

func decimal(lang int, value float64, places int) string {
	text := strconv.FormatFloat(math.Abs(value), 'f', places, 64)
	whole, part, _ := strings.Cut(text, ".")
	n, _ := strconv.ParseInt(whole, 10, 64)
	point := "."
	if lang == ukrainian {
		point = ","
	}
	text = number(lang, n)
	if part != "" {
		text += point + part
	}
	if value < 0 && strings.Trim(text, "0.,") != "" {
		text = "−" + text
	}
	return text
}

var symbols = map[string]string{"USD": "$", "EUR": "€", "GBP": "£", "UAH": "₴", "PLN": "zł", "CZK": "Kč", "SEK": "kr", "NOK": "kr", "DKK": "kr", "HUF": "Ft", "RON": "lei"}

func money(lang int, currency string, cents float64, places int) string {
	return withCurrency(lang, currency, decimal(lang, cents/100, places))
}

// In keeps every cent in the import preview and payment register. Split
// before taking the absolute value so even the smallest int64 is safe.
func (v view) In(currency string, cents int64) string {
	units, part := cents/100, cents%100
	sign := ""
	if cents < 0 {
		sign, units, part = "−", -units, -part
	}
	text := sign + number(v.Lang, units)
	if part != 0 {
		point := "."
		if v.Lang == ukrainian {
			point = ","
		}
		text += fmt.Sprintf("%s%02d", point, part)
	}
	return withCurrency(v.Lang, currency, text)
}

func withCurrency(lang int, currency, text string) string {
	symbol := symbols[currency]
	if symbol == "" {
		symbol = currency
	}
	if lang == english && (currency == "USD" || currency == "EUR" || currency == "GBP") {
		if rest, negative := strings.CutPrefix(text, "−"); negative {
			return "−" + symbol + rest
		}
		return symbol + text
	}
	return text + nbsp + symbol
}

func percent(lang int, share float64) string {
	value := share * 100
	places := 0
	if a := math.Abs(value); a > 0 && a < 9.95 {
		places = 1
	}
	return decimal(lang, value, places) + "%"
}

func day(lang int, t time.Time, year bool) string {
	text := strconv.Itoa(t.Day()) + nbsp + monthNames[lang][t.Month()-1]
	if year {
		text += nbsp + strconv.Itoa(t.Year())
	}
	return text
}

func span(lang int, p store.Period) string {
	other := p.From.Year() != p.To.Year()
	return day(lang, p.From, other) + " – " + day(lang, p.To, other)
}

// forms of words that stand after a number: one, few, and many. English has
// only two of them.
var forms = map[string][2][3]string{
	"page":        {{"page", "pages"}, {"сторінка", "сторінки", "сторінок"}},
	"of pages":    {{"page", "pages"}, {"сторінці", "сторінках", "сторінках"}},
	"pages count": {{"page", "pages"}, {"сторінку", "сторінки", "сторінок"}},
	"click":       {{"click", "clicks"}, {"клік", "кліки", "кліків"}},
	"from clicks": {{"click", "clicks"}, {"кліка", "кліків", "кліків"}},
	"for pages":   {{"page", "pages"}, {"сторінки", "сторінок", "сторінок"}},
	"order":       {{"order", "orders"}, {"замовлення", "замовлення", "замовлень"}},
	"lead":        {{"lead", "leads"}, {"заявка", "заявки", "заявок"}},
	"deal":        {{"paid deal", "paid deals"}, {"оплачена угода", "оплачені угоди", "оплачених угод"}},
	"day":         {{"day", "days"}, {"день", "дні", "днів"}},
	"row":         {{"row", "rows"}, {"рядок", "рядки", "рядків"}},
	"payment":     {{"payment", "payments"}, {"платіж", "платежі", "платежів"}},
	"fix":         {{"fix", "fixes"}, {"правка", "правки", "правок"}},
	"problem":     {{"problem", "problems"}, {"проблема", "проблеми", "проблем"}},
}

func plural(lang int, n int64, word string) string {
	f, there := forms[word]
	if !there {
		return "?" + word
	}
	if n < 0 {
		n = -n
	}
	if lang == english {
		if n == 1 {
			return f[lang][0]
		}
		return f[lang][1]
	}
	switch {
	case n%10 == 1 && n%100 != 11:
		return f[lang][0]
	case n%10 >= 2 && n%10 <= 4 && (n%100 < 12 || n%100 > 14):
		return f[lang][1]
	}
	return f[lang][2]
}

func whole(value any) int64 {
	switch v := value.(type) {
	case int:
		return int64(v)
	case int32:
		return int64(v)
	case int64:
		return v
	case float64:
		return int64(math.Round(v))
	}
	panic(fmt.Sprintf("not a number: %T", value))
}
