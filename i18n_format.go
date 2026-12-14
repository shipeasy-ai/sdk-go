package shipeasy

import (
	"math"
	"strconv"
	"strings"
	"time"
)

// Locale-bound formatters — the Go counterpart of sdk-ts's `i18n.format`
// (shipeasy #743): copy rendered in Russian must come with Russian dates,
// numbers and lists, not the server's.
//
// Go's stdlib has no CLDR locale data and this module deliberately takes no
// dependencies (golang.org/x/text would be the only real option, and it is a
// heavy one for a flags SDK), so the data below is a COMPACT built-in table
// covering the languages of the plural-rule table: decimal + group separators,
// the short numeric date, list conjunctions, and — for the most common
// languages — relative-time phrasing including yesterday/today/tomorrow. Any
// other locale formats in English. The output is designed to match what
// `Intl` renders for the same locale on the defaults; when you need full CLDR
// fidelity (month names, non-Latin digits, calendars) pair the locale from
// I18nLocale with a dedicated library.
//
// Nothing here ever panics: a zero time renders as "Invalid Date" (what sdk-ts
// renders for an unparseable date), an unknown locale as English, an unknown
// currency code as the code itself, and an unknown relative unit as plain
// "<n> <unit>".

// InvalidDate is what the date/time/relative formatters return for a zero
// time.Time — the same string sdk-ts returns for an unparseable date.
const InvalidDate = "Invalid Date"

// I18nFormatter formats values for one locale. Build one with I18nFormat()
// (bound to the active profile's locale) or directly:
// shipeasy.I18nFormatter{Locale: "ru"}. The zero value formats in English.
type I18nFormatter struct {
	// Locale is the BCP 47 locale ("ru", "pt-BR"). Only the language subtag —
	// plus the region for English date order — selects data.
	Locale string
	// Location, when set, is the time zone Date/Time render in. Unset, a
	// time.Time renders in its own location.
	Location *time.Location
}

// In returns a copy of f rendering dates and times in loc.
func (f I18nFormatter) In(loc *time.Location) I18nFormatter {
	f.Location = loc
	return f
}

// I18nNumberOptions tunes Number and Currency. Zero fields mean "the default":
// up to 3 fraction digits for Number (like Intl), the currency's minor units
// for Currency.
type I18nNumberOptions struct {
	// MinimumFractionDigits pads with trailing zeros up to this many digits.
	MinimumFractionDigits int
	// MaximumFractionDigits rounds to at most this many digits (0 = default).
	MaximumFractionDigits int
}

// I18nRelativeOptions tunes Relative and RelativeAmount.
type I18nRelativeOptions struct {
	// Now is the reference instant for Relative (default: time.Now()).
	Now time.Time
	// Numeric is "auto" (default — a day back reads "yesterday") or "always"
	// ("1 day ago").
	Numeric string
}

// ---------------------------------------------------------------- locale data

type numberData struct {
	decimal, group string
	// minGroup is CLDR minimumGroupingDigits: es/pl write 1234 but 12 345.
	minGroup int
}

const (
	nbsp       = " "
	narrowNbsp = " "
)

var (
	numDotComma   = numberData{".", ",", 1}  // 1,234.5
	numCommaDot   = numberData{",", ".", 1}  // 1.234,5
	numCommaSpace = numberData{",", nbsp, 1} // 1 234,5
)

var numberTable = map[string]numberData{
	"en": numDotComma, "he": numDotComma, "ja": numDotComma, "zh": numDotComma,
	"ko": numDotComma, "th": numDotComma, "ms": numDotComma, "ar": numDotComma,
	"de": numCommaDot, "nl": numCommaDot, "it": numCommaDot, "da": numCommaDot,
	"ca": numCommaDot, "el": numCommaDot, "tr": numCommaDot, "id": numCommaDot,
	"vi": numCommaDot, "pt": numCommaDot,
	"es": {",", ".", 2},
	"fr": {",", narrowNbsp, 1},
	"ru": numCommaSpace, "uk": numCommaSpace, "be": numCommaSpace, "cs": numCommaSpace,
	"sk": numCommaSpace, "sv": numCommaSpace, "nb": numCommaSpace, "no": numCommaSpace,
	"fi": numCommaSpace, "et": numCommaSpace, "bg": numCommaSpace, "hu": numCommaSpace,
	"pl": {",", nbsp, 2},
}

// Short numeric date patterns (Intl's default `{year, month, day: numeric}`):
// y = 4-digit year, M/d = unpadded, MM/dd = zero-padded.
var datePatterns = map[string]string{
	"en": "M/d/y", "en-gb": "dd/MM/y", "en-au": "dd/MM/y", "en-nz": "dd/MM/y",
	"en-ie": "d/M/y", "en-in": "d/M/y", "en-za": "y/MM/dd", "en-ca": "y-MM-dd",
	"de": "d.M.y", "fr": "dd/MM/y", "es": "d/M/y", "it": "d/M/y", "pt": "dd/MM/y",
	"nl": "d-M-y", "ru": "dd.MM.y", "uk": "dd.MM.y", "be": "dd.MM.y", "pl": "d.MM.y",
	"cs": "d. M. y", "sk": "d. M. y", "sv": "y-MM-dd", "da": "d.M.y", "nb": "d.M.y",
	"no": "d.M.y", "fi": "d.M.y", "et": "d.M.y", "ca": "d/M/y", "el": "d/M/y",
	"hu": "y. MM. dd.", "tr": "dd.MM.y", "bg": "d.MM.y г.", "he": "d.M.y",
	"ar": "d/M/y", "ja": "y/M/d", "zh": "y/M/d", "ko": "y. M. d.", "vi": "d/M/y",
	"th": "d/M/y", "id": "d/M/y", "ms": "d/M/y",
}

// Languages whose default clock is 12-hour; the rest render H:mm / HH:mm.
var (
	time12h        = map[string][2]string{"en": {"AM", "PM"}, "ko": {"오전", "오후"}, "ar": {"ص", "م"}}
	timeUnpaddedH  = map[string]bool{"es": true, "ja": true, "ca": true, "el": true, "fi": true, "et": true, "hu": true}
	timeDotMinutes = map[string]bool{"fi": true, "da": true}
)

type listData struct {
	and, or string
	// serial is the Oxford comma ("a, b, and c").
	serial bool
	// sep joins all but the last pair.
	sep string
	// noSpace joins the last pair without spaces around the word (zh "a、b和c").
	noSpace bool
}

var listTable = map[string]listData{
	"en": {"and", "or", true, ", ", false},
	"de": {"und", "oder", false, ", ", false}, "fr": {"et", "ou", false, ", ", false},
	"es": {"y", "o", false, ", ", false}, "it": {"e", "o", false, ", ", false},
	"pt": {"e", "ou", false, ", ", false}, "nl": {"en", "of", false, ", ", false},
	"ru": {"и", "или", false, ", ", false}, "uk": {"і", "або", false, ", ", false},
	"be": {"і", "ці", false, ", ", false}, "pl": {"i", "lub", false, ", ", false},
	"cs": {"a", "nebo", false, ", ", false}, "sk": {"a", "alebo", false, ", ", false},
	"sv": {"och", "eller", false, ", ", false}, "da": {"og", "eller", false, ", ", false},
	"nb": {"og", "eller", false, ", ", false}, "no": {"og", "eller", false, ", ", false},
	"fi": {"ja", "tai", false, ", ", false}, "et": {"ja", "või", false, ", ", false},
	"ca": {"i", "o", false, ", ", false}, "el": {"και", "ή", false, ", ", false},
	"hu": {"és", "vagy", false, ", ", false}, "tr": {"ve", "veya", false, ", ", false},
	"bg": {"и", "или", false, ", ", false}, "he": {"ו", "או", false, ", ", false},
	"ar": {"و", "أو", false, "، ", false}, "vi": {"và", "hoặc", false, ", ", false},
	"th": {"และ", "หรือ", false, ", ", false}, "id": {"dan", "atau", true, ", ", false},
	"ms": {"dan", "atau", false, ", ", false}, "ko": {"및", "또는", false, ", ", false},
	"ja": {"、", "または", false, "、", true}, "zh": {"和", "或", false, "、", true},
}

type relData struct {
	past, future string                       // "%s" → "<number><unit word>"
	units        map[string]map[string]string // unit → plural category → word
	auto         map[string]map[int]string    // unit → offset → phrase (numeric "auto")
}

// units builds a unit table from the one/other (and optional few/many) forms.
func relUnits(rows map[string][]string) map[string]map[string]string {
	cats := []string{"one", "other", "few", "many"}
	out := make(map[string]map[string]string, len(rows))
	for unit, forms := range rows {
		m := map[string]string{}
		for i, w := range forms {
			if i < len(cats) {
				m[cats[i]] = w
			}
		}
		out[unit] = m
	}
	return out
}

// lastThisNext fills the year/month/week -1/0/+1 phrases.
func lastThisNext(y, m, w [3]string) map[string]map[int]string {
	return map[string]map[int]string{
		"year":  {-1: y[0], 0: y[1], 1: y[2]},
		"month": {-1: m[0], 0: m[1], 1: m[2]},
		"week":  {-1: w[0], 0: w[1], 1: w[2]},
	}
}

func withAuto(base map[string]map[int]string, unit string, phrases map[int]string) map[string]map[int]string {
	base[unit] = phrases
	return base
}

var relativeTable = func() map[string]relData {
	t := map[string]relData{}

	en := lastThisNext([3]string{"last year", "this year", "next year"},
		[3]string{"last month", "this month", "next month"},
		[3]string{"last week", "this week", "next week"})
	en["day"] = map[int]string{-1: "yesterday", 0: "today", 1: "tomorrow"}
	en["hour"] = map[int]string{0: "this hour"}
	en["minute"] = map[int]string{0: "this minute"}
	en["second"] = map[int]string{0: "now"}
	t["en"] = relData{"%s ago", "in %s", relUnits(map[string][]string{
		"year": {" year", " years"}, "month": {" month", " months"}, "week": {" week", " weeks"},
		"day": {" day", " days"}, "hour": {" hour", " hours"}, "minute": {" minute", " minutes"},
		"second": {" second", " seconds"},
	}), en}

	de := lastThisNext([3]string{"letztes Jahr", "dieses Jahr", "nächstes Jahr"},
		[3]string{"letzten Monat", "diesen Monat", "nächsten Monat"},
		[3]string{"letzte Woche", "diese Woche", "nächste Woche"})
	de["day"] = map[int]string{-2: "vorgestern", -1: "gestern", 0: "heute", 1: "morgen", 2: "übermorgen"}
	de["hour"] = map[int]string{0: "in dieser Stunde"}
	de["minute"] = map[int]string{0: "in dieser Minute"}
	de["second"] = map[int]string{0: "jetzt"}
	t["de"] = relData{"vor %s", "in %s", relUnits(map[string][]string{
		"year": {" Jahr", " Jahren"}, "month": {" Monat", " Monaten"}, "week": {" Woche", " Wochen"},
		"day": {" Tag", " Tagen"}, "hour": {" Stunde", " Stunden"}, "minute": {" Minute", " Minuten"},
		"second": {" Sekunde", " Sekunden"},
	}), de}

	fr := lastThisNext([3]string{"l’année dernière", "cette année", "l’année prochaine"},
		[3]string{"le mois dernier", "ce mois-ci", "le mois prochain"},
		[3]string{"la semaine dernière", "cette semaine", "la semaine prochaine"})
	fr["day"] = map[int]string{-2: "avant-hier", -1: "hier", 0: "aujourd’hui", 1: "demain", 2: "après-demain"}
	fr["hour"] = map[int]string{0: "cette heure-ci"}
	fr["minute"] = map[int]string{0: "cette minute-ci"}
	fr["second"] = map[int]string{0: "maintenant"}
	t["fr"] = relData{"il y a %s", "dans %s", relUnits(map[string][]string{
		"year": {" an", " ans"}, "month": {" mois", " mois"}, "week": {" semaine", " semaines"},
		"day": {" jour", " jours"}, "hour": {" heure", " heures"}, "minute": {" minute", " minutes"},
		"second": {" seconde", " secondes"},
	}), fr}

	es := lastThisNext([3]string{"el año pasado", "este año", "el próximo año"},
		[3]string{"el mes pasado", "este mes", "el próximo mes"},
		[3]string{"la semana pasada", "esta semana", "la próxima semana"})
	es["day"] = map[int]string{-2: "anteayer", -1: "ayer", 0: "hoy", 1: "mañana", 2: "pasado mañana"}
	es["hour"] = map[int]string{0: "esta hora"}
	es["minute"] = map[int]string{0: "este minuto"}
	es["second"] = map[int]string{0: "ahora"}
	t["es"] = relData{"hace %s", "dentro de %s", relUnits(map[string][]string{
		"year": {" año", " años"}, "month": {" mes", " meses"}, "week": {" semana", " semanas"},
		"day": {" día", " días"}, "hour": {" hora", " horas"}, "minute": {" minuto", " minutos"},
		"second": {" segundo", " segundos"},
	}), es}

	it := lastThisNext([3]string{"anno scorso", "quest’anno", "anno prossimo"},
		[3]string{"mese scorso", "questo mese", "mese prossimo"},
		[3]string{"settimana scorsa", "questa settimana", "settimana prossima"})
	it["day"] = map[int]string{-2: "l’altro ieri", -1: "ieri", 0: "oggi", 1: "domani", 2: "dopodomani"}
	it["second"] = map[int]string{0: "ora"}
	t["it"] = relData{"%s fa", "tra %s", relUnits(map[string][]string{
		"year": {" anno", " anni"}, "month": {" mese", " mesi"}, "week": {" settimana", " settimane"},
		"day": {" giorno", " giorni"}, "hour": {" ora", " ore"}, "minute": {" minuto", " minuti"},
		"second": {" secondo", " secondi"},
	}), it}

	pt := lastThisNext([3]string{"ano passado", "este ano", "próximo ano"},
		[3]string{"mês passado", "este mês", "próximo mês"},
		[3]string{"semana passada", "esta semana", "próxima semana"})
	pt["day"] = map[int]string{-2: "anteontem", -1: "ontem", 0: "hoje", 1: "amanhã", 2: "depois de amanhã"}
	pt["second"] = map[int]string{0: "agora"}
	t["pt"] = relData{"há %s", "em %s", relUnits(map[string][]string{
		"year": {" ano", " anos"}, "month": {" mês", " meses"}, "week": {" semana", " semanas"},
		"day": {" dia", " dias"}, "hour": {" hora", " horas"}, "minute": {" minuto", " minutos"},
		"second": {" segundo", " segundos"},
	}), pt}

	nl := lastThisNext([3]string{"vorig jaar", "dit jaar", "volgend jaar"},
		[3]string{"vorige maand", "deze maand", "volgende maand"},
		[3]string{"vorige week", "deze week", "volgende week"})
	nl["day"] = map[int]string{-2: "eergisteren", -1: "gisteren", 0: "vandaag", 1: "morgen", 2: "overmorgen"}
	nl["second"] = map[int]string{0: "nu"}
	t["nl"] = relData{"%s geleden", "over %s", relUnits(map[string][]string{
		"year": {" jaar", " jaar"}, "month": {" maand", " maanden"}, "week": {" week", " weken"},
		"day": {" dag", " dagen"}, "hour": {" uur", " uur"}, "minute": {" minuut", " minuten"},
		"second": {" seconde", " seconden"},
	}), nl}

	ru := lastThisNext([3]string{"в прошлом году", "в этом году", "в следующем году"},
		[3]string{"в прошлом месяце", "в этом месяце", "в следующем месяце"},
		[3]string{"на прошлой неделе", "на этой неделе", "на следующей неделе"})
	ru["day"] = map[int]string{-2: "позавчера", -1: "вчера", 0: "сегодня", 1: "завтра", 2: "послезавтра"}
	ru["hour"] = map[int]string{0: "в этот час"}
	ru["minute"] = map[int]string{0: "в эту минуту"}
	ru["second"] = map[int]string{0: "сейчас"}
	// one, other, few, many
	t["ru"] = relData{"%s назад", "через %s", relUnits(map[string][]string{
		"year":   {" год", " года", " года", " лет"},
		"month":  {" месяц", " месяца", " месяца", " месяцев"},
		"week":   {" неделю", " недели", " недели", " недель"},
		"day":    {" день", " дня", " дня", " дней"},
		"hour":   {" час", " часа", " часа", " часов"},
		"minute": {" минуту", " минуты", " минуты", " минут"},
		"second": {" секунду", " секунды", " секунды", " секунд"},
	}), ru}

	uk := lastThisNext([3]string{"торік", "цього року", "наступного року"},
		[3]string{"минулого місяця", "цього місяця", "наступного місяця"},
		[3]string{"минулого тижня", "цього тижня", "наступного тижня"})
	uk["day"] = map[int]string{-2: "позавчора", -1: "учора", 0: "сьогодні", 1: "завтра", 2: "післязавтра"}
	uk["second"] = map[int]string{0: "зараз"}
	t["uk"] = relData{"%s тому", "через %s", relUnits(map[string][]string{
		"year":   {" рік", " року", " роки", " років"},
		"month":  {" місяць", " місяця", " місяці", " місяців"},
		"week":   {" тиждень", " тижня", " тижні", " тижнів"},
		"day":    {" день", " дня", " дні", " днів"},
		"hour":   {" годину", " години", " години", " годин"},
		"minute": {" хвилину", " хвилини", " хвилини", " хвилин"},
		"second": {" секунду", " секунди", " секунди", " секунд"},
	}), uk}

	pl := lastThisNext([3]string{"w zeszłym roku", "w tym roku", "w przyszłym roku"},
		[3]string{"w zeszłym miesiącu", "w tym miesiącu", "w przyszłym miesiącu"},
		[3]string{"w zeszłym tygodniu", "w tym tygodniu", "w przyszłym tygodniu"})
	pl["day"] = map[int]string{-2: "przedwczoraj", -1: "wczoraj", 0: "dzisiaj", 1: "jutro", 2: "pojutrze"}
	pl["second"] = map[int]string{0: "teraz"}
	t["pl"] = relData{"%s temu", "za %s", relUnits(map[string][]string{
		"year":   {" rok", " roku", " lata", " lat"},
		"month":  {" miesiąc", " miesiąca", " miesiące", " miesięcy"},
		"week":   {" tydzień", " tygodnia", " tygodnie", " tygodni"},
		"day":    {" dzień", " dnia", " dni", " dni"},
		"hour":   {" godzinę", " godziny", " godziny", " godzin"},
		"minute": {" minutę", " minuty", " minuty", " minut"},
		"second": {" sekundę", " sekundy", " sekundy", " sekund"},
	}), pl}

	tr := lastThisNext([3]string{"geçen yıl", "bu yıl", "gelecek yıl"},
		[3]string{"geçen ay", "bu ay", "gelecek ay"},
		[3]string{"geçen hafta", "bu hafta", "gelecek hafta"})
	tr["day"] = map[int]string{-2: "evvelsi gün", -1: "dün", 0: "bugün", 1: "yarın", 2: "öbür gün"}
	tr["second"] = map[int]string{0: "şimdi"}
	t["tr"] = relData{"%s önce", "%s sonra", relUnits(map[string][]string{
		"year": {" yıl", " yıl"}, "month": {" ay", " ay"}, "week": {" hafta", " hafta"},
		"day": {" gün", " gün"}, "hour": {" saat", " saat"}, "minute": {" dakika", " dakika"},
		"second": {" saniye", " saniye"},
	}), tr}

	ja := withAuto(lastThisNext([3]string{"昨年", "今年", "来年"},
		[3]string{"先月", "今月", "来月"}, [3]string{"先週", "今週", "来週"}),
		"day", map[int]string{-2: "一昨日", -1: "昨日", 0: "今日", 1: "明日", 2: "明後日"})
	ja["second"] = map[int]string{0: "今"}
	t["ja"] = relData{"%s前", "%s後", relUnits(map[string][]string{
		"year": {" 年", " 年"}, "month": {" か月", " か月"}, "week": {" 週間", " 週間"},
		"day": {" 日", " 日"}, "hour": {" 時間", " 時間"}, "minute": {" 分", " 分"},
		"second": {" 秒", " 秒"},
	}), ja}

	zh := withAuto(lastThisNext([3]string{"去年", "今年", "明年"},
		[3]string{"上个月", "本月", "下个月"}, [3]string{"上周", "本周", "下周"}),
		"day", map[int]string{-2: "前天", -1: "昨天", 0: "今天", 1: "明天", 2: "后天"})
	zh["second"] = map[int]string{0: "现在"}
	t["zh"] = relData{"%s前", "%s后", relUnits(map[string][]string{
		"year": {"年", "年"}, "month": {"个月", "个月"}, "week": {"周", "周"},
		"day": {"天", "天"}, "hour": {"小时", "小时"}, "minute": {"分钟", "分钟"},
		"second": {"秒钟", "秒钟"},
	}), zh}

	ko := withAuto(lastThisNext([3]string{"작년", "올해", "내년"},
		[3]string{"지난달", "이번 달", "다음 달"}, [3]string{"지난주", "이번 주", "다음 주"}),
		"day", map[int]string{-2: "그저께", -1: "어제", 0: "오늘", 1: "내일", 2: "모레"})
	ko["second"] = map[int]string{0: "지금"}
	t["ko"] = relData{"%s 전", "%s 후", relUnits(map[string][]string{
		"year": {"년", "년"}, "month": {"개월", "개월"}, "week": {"주", "주"},
		"day": {"일", "일"}, "hour": {"시간", "시간"}, "minute": {"분", "분"},
		"second": {"초", "초"},
	}), ko}

	return t
}()

// Largest unit first; a date is shown in the first unit it reaches one of
// (same table as sdk-ts).
var relativeUnits = []struct {
	unit string
	d    time.Duration
}{
	{"year", 365 * 24 * time.Hour},
	{"month", 30 * 24 * time.Hour},
	{"week", 7 * 24 * time.Hour},
	{"day", 24 * time.Hour},
	{"hour", time.Hour},
	{"minute", time.Minute},
	{"second", time.Second},
}

// currencySymbols maps ISO 4217 codes to the symbol CLDR's root/en data uses
// (unknown codes render as the code itself, like Intl).
var currencySymbols = map[string]string{
	"USD": "$", "EUR": "€", "GBP": "£", "JPY": "¥", "INR": "₹", "KRW": "₩",
	"ILS": "₪", "VND": "₫", "BRL": "R$", "CAD": "CA$", "AUD": "A$", "NZD": "NZ$",
	"MXN": "MX$", "HKD": "HK$", "CNY": "CN¥", "TWD": "NT$", "PHP": "₱",
}

// Local symbols where the locale's own currency drops the disambiguating prefix
// (ru → ₽, pl → zł …).
var localCurrencySymbols = map[string]map[string]string{
	"ru": {"RUB": "₽"}, "uk": {"UAH": "₴"}, "pl": {"PLN": "zł"}, "cs": {"CZK": "Kč"},
	"tr": {"TRY": "₺"}, "zh": {"CNY": "¥"}, "ja": {"JPY": "￥"}, "sv": {"SEK": "kr"},
	"da": {"DKK": "kr."}, "nb": {"NOK": "kr"}, "no": {"NOK": "kr"}, "hu": {"HUF": "Ft"},
	"th": {"THB": "฿"}, "id": {"IDR": "Rp"}, "ms": {"MYR": "RM"}, "bg": {"BGN": "лв."},
}

var zeroDecimalCurrencies = map[string]bool{
	"JPY": true, "KRW": true, "VND": true, "CLP": true, "ISK": true, "PYG": true,
	"UGX": true, "XAF": true, "XOF": true,
}

// currencyBefore: languages that put the symbol before the amount, and the
// gap between them ("" for $1.00, nbsp for "R$ 1,00").
var currencyBefore = map[string]string{
	"en": "", "ja": "", "zh": "", "ko": "", "th": "", "ms": "", "tr": "", "he": "",
	"id": "", "nl": nbsp, "pt": nbsp,
}

// ------------------------------------------------------------------- helpers

func (f I18nFormatter) lang() string { return localeLang(f.Locale) }

// region-aware key for the English date-order table ("en-gb").
func (f I18nFormatter) langRegion() string {
	l := strings.ToLower(strings.ReplaceAll(f.Locale, "_", "-"))
	parts := strings.Split(l, "-")
	if len(parts) >= 2 && len(parts[len(parts)-1]) == 2 {
		return parts[0] + "-" + parts[len(parts)-1]
	}
	return parts[0]
}

func (f I18nFormatter) numbers() numberData {
	if d, ok := numberTable[f.lang()]; ok {
		return d
	}
	return numDotComma
}

// guard turns a panic in a formatter (a bug in this file) into fallback, so a
// bad value in one cell can never take a whole render down.
func guardFormat(out *string, fallback string) {
	if r := recover(); r != nil {
		*out = fallback
	}
}

func (f I18nFormatter) in(t time.Time) time.Time {
	if f.Location != nil {
		return t.In(f.Location)
	}
	return t
}

// ---------------------------------------------------------------- formatters

// Date renders t as the locale's short numeric date (Intl's default):
// "12/11/2026" in en, "11.12.2026" in ru, "2026/12/11" in ja. A zero time
// renders as InvalidDate.
func (f I18nFormatter) Date(t time.Time) (out string) {
	defer guardFormat(&out, InvalidDate)
	if t.IsZero() {
		return InvalidDate
	}
	t = f.in(t)
	pattern, ok := datePatterns[f.langRegion()]
	if !ok {
		if pattern, ok = datePatterns[f.lang()]; !ok {
			pattern = datePatterns["en"]
		}
	}
	var b strings.Builder
	for i := 0; i < len(pattern); {
		switch {
		case strings.HasPrefix(pattern[i:], "MM"):
			b.WriteString(pad2(int(t.Month())))
			i += 2
		case strings.HasPrefix(pattern[i:], "dd"):
			b.WriteString(pad2(t.Day()))
			i += 2
		case pattern[i] == 'M':
			b.WriteString(strconv.Itoa(int(t.Month())))
			i++
		case pattern[i] == 'd':
			b.WriteString(strconv.Itoa(t.Day()))
			i++
		case pattern[i] == 'y':
			b.WriteString(strconv.Itoa(t.Year()))
			i++
		default:
			b.WriteByte(pattern[i])
			i++
		}
	}
	return b.String()
}

// Time renders t's time of day (hour + minute, Intl's `{hour: "numeric",
// minute: "2-digit"}`): "3:04 PM" in en, "15:04" in ru. A zero time renders as
// InvalidDate.
func (f I18nFormatter) Time(t time.Time) (out string) {
	defer guardFormat(&out, InvalidDate)
	if t.IsZero() {
		return InvalidDate
	}
	t = f.in(t)
	lang := f.lang()
	if _, known := numberTable[lang]; !known {
		lang = "en"
	}
	sep := ":"
	if timeDotMinutes[lang] {
		sep = "."
	}
	h, m := t.Hour(), pad2(t.Minute())
	if ampm, ok := time12h[lang]; ok {
		marker := ampm[0]
		if h >= 12 {
			marker = ampm[1]
		}
		h12 := h % 12
		if h12 == 0 {
			h12 = 12
		}
		if lang == "ko" {
			return marker + " " + strconv.Itoa(h12) + sep + m
		}
		return strconv.Itoa(h12) + sep + m + " " + marker
	}
	if timeUnpaddedH[lang] {
		return strconv.Itoa(h) + sep + m
	}
	return pad2(h) + sep + m
}

// Number renders v with the locale's decimal and group separators:
// 1234567.5 → "1,234,567.5" (en), "1 234 567,5" (ru), "1.234.567,5" (de).
// Up to 3 fraction digits unless opts say otherwise.
func (f I18nFormatter) Number(v float64, opts ...I18nNumberOptions) (out string) {
	defer guardFormat(&out, strconv.FormatFloat(v, 'f', -1, 64))
	o := I18nNumberOptions{}
	if len(opts) > 0 {
		o = opts[0]
	}
	maxFrac := o.MaximumFractionDigits
	if maxFrac <= 0 {
		maxFrac = 3
	}
	return f.formatNumber(v, o.MinimumFractionDigits, maxFrac)
}

// percentAffixes places the percent sign (Intl `style: "percent"`): most
// languages write "25%", these write it apart or in front. Unlisted → "25%".
var percentAffixes = map[string][2]string{
	"de": {"", nbsp + "%"}, "sv": {"", nbsp + "%"}, "da": {"", nbsp + "%"},
	"nb": {"", nbsp + "%"}, "no": {"", nbsp + "%"}, "fi": {"", nbsp + "%"},
	"es": {"", nbsp + "%"}, "ca": {"", nbsp + "%"}, "fr": {"", nbsp + "%"},
	"ru": {"", nbsp + "%"}, "be": {"", nbsp + "%"}, "cs": {"", nbsp + "%"},
	"sk": {"", nbsp + "%"},
	"tr": {"%", ""},
	"ar": {"", "‎%‎"},
}

// percent renders the ratio v as a whole percentage in the locale (Intl's
// `{style: "percent"}`): 0.25 → "25%" (en), "25 %" (de, ru), "%25" (tr). The
// ×100 shifts the decimal exponent rather than multiplying, so 0.075 is 7.5
// (→ "8%"), not 7.499….
func (f I18nFormatter) percent(v float64) (out string) {
	defer guardFormat(&out, strconv.FormatFloat(v*100, 'f', -1, 64)+"%")
	scaled := v * 100
	if !math.IsNaN(v) && !math.IsInf(v, 0) {
		s := strconv.FormatFloat(v, 'e', -1, 64)
		if e := strings.IndexByte(s, 'e'); e >= 0 {
			if exp, err := strconv.Atoi(s[e+1:]); err == nil {
				if p, err := strconv.ParseFloat(s[:e]+"e"+strconv.Itoa(exp+2), 64); err == nil {
					scaled = p
				}
			}
		}
	}
	num := f.formatNumber(scaled, 0, 0)
	sign := ""
	if strings.HasPrefix(num, "-") {
		sign, num = "-", num[1:]
	}
	aff, ok := percentAffixes[f.lang()]
	if !ok {
		aff = [2]string{"", "%"}
	}
	return sign + aff[0] + num + aff[1]
}

// Currency renders an amount of the ISO 4217 currency code in the locale:
// Currency(10, "EUR") → "€10.00" (en), "10,00 €" (ru, de, fr). Fraction digits
// default to the currency's minor units (0 for JPY/KRW, else 2). An unknown
// code renders as the code ("XYZ 10.00"); an empty one as the plain number.
func (f I18nFormatter) Currency(v float64, code string, opts ...I18nNumberOptions) (out string) {
	defer guardFormat(&out, strconv.FormatFloat(v, 'f', -1, 64)+" "+code)
	code = strings.ToUpper(strings.TrimSpace(code))
	minor := 2
	if zeroDecimalCurrencies[code] {
		minor = 0
	}
	o := I18nNumberOptions{MinimumFractionDigits: minor, MaximumFractionDigits: minor}
	if len(opts) > 0 {
		if opts[0].MinimumFractionDigits > 0 || opts[0].MaximumFractionDigits > 0 {
			o = opts[0]
			if o.MaximumFractionDigits < o.MinimumFractionDigits {
				o.MaximumFractionDigits = o.MinimumFractionDigits
			}
		}
	}
	neg := v < 0 && !math.IsNaN(v)
	num := f.formatNumber(math.Abs(v), o.MinimumFractionDigits, o.MaximumFractionDigits)
	if code == "" {
		if neg {
			return "-" + num
		}
		return num
	}
	lang := f.lang()
	sym := code
	if s, ok := localCurrencySymbols[lang][code]; ok {
		sym = s
	} else if s, ok := currencySymbols[code]; ok {
		sym = s
	}
	sign := ""
	if neg {
		sign = "-"
	}
	_, knownLang := numberTable[lang]
	gap, before := currencyBefore[lang]
	if !knownLang {
		gap, before = "", true
	}
	if before {
		if sym == code && gap == "" {
			gap = nbsp // "XYZ 10.00", as Intl renders an alphabetic code
		}
		return sign + sym + gap + num
	}
	return sign + num + nbsp + sym
}

// List joins items as a conjunction in the locale: "a, b, and c" (en),
// "a, b и c" (ru), "a、b和c" (zh).
func (f I18nFormatter) List(items []string) (out string) {
	defer guardFormat(&out, strings.Join(items, ", "))
	return f.joinList(items, false)
}

// ListOr joins items as a disjunction: "a, b, or c" (en), "a или b" (ru).
func (f I18nFormatter) ListOr(items []string) (out string) {
	defer guardFormat(&out, strings.Join(items, ", "))
	return f.joinList(items, true)
}

func (f I18nFormatter) joinList(items []string, or bool) string {
	d, ok := listTable[f.lang()]
	if !ok {
		d = listTable["en"]
	}
	// en-GB and friends drop the Oxford comma; only US English keeps it.
	if f.lang() == "en" {
		if r := f.langRegion(); r != "en" && r != "en-us" {
			d.serial = false
		}
	}
	word := d.and
	if or {
		word = d.or
	}
	switch len(items) {
	case 0:
		return ""
	case 1:
		return items[0]
	}
	head := strings.Join(items[:len(items)-1], d.sep)
	last := items[len(items)-1]
	switch {
	case d.noSpace && word == d.sep: // ja conjunction: a、b、c
		return head + d.sep + last
	case d.noSpace:
		return head + word + last
	case f.lang() == "he" && !or: // Hebrew prefixes the conjunction: "a ו-b"
		return head + " " + word + "-" + last
	case f.lang() == "ar" && !or:
		return head + " " + word + last
	}
	if d.serial && len(items) > 2 {
		return head + "," + " " + word + " " + last
	}
	return head + " " + word + " " + last
}

// Relative renders t relative to now (opts.Now, default time.Now()) in the
// largest unit it reaches one of: "3 days ago", "in 2 hours", and with the
// default Numeric "auto", "yesterday" / "last month" / "now". A zero time
// renders as InvalidDate.
func (f I18nFormatter) Relative(t time.Time, opts ...I18nRelativeOptions) (out string) {
	defer guardFormat(&out, InvalidDate)
	o := I18nRelativeOptions{}
	if len(opts) > 0 {
		o = opts[0]
	}
	if t.IsZero() {
		return InvalidDate
	}
	now := o.Now
	if now.IsZero() {
		now = time.Now()
	}
	diff := t.Sub(now)
	abs := diff
	if abs < 0 {
		abs = -abs
	}
	for _, u := range relativeUnits {
		if abs >= u.d || u.unit == "second" {
			// Math.round semantics (half toward +∞), as sdk-ts does.
			amount := math.Floor(float64(diff)/float64(u.d) + 0.5)
			return f.relative(amount, u.unit, o.Numeric != "always")
		}
	}
	return f.relative(0, "second", o.Numeric != "always")
}

// RelativeAmount renders an amount of unit — year, month, week, day, hour,
// minute or second (plural forms accepted): RelativeAmount(-3, "day") →
// "3 days ago", RelativeAmount(-1, "day") → "yesterday" (numeric "auto").
func (f I18nFormatter) RelativeAmount(amount float64, unit string, opts ...I18nRelativeOptions) (out string) {
	defer guardFormat(&out, strconv.FormatFloat(amount, 'f', -1, 64)+" "+unit)
	auto := len(opts) == 0 || opts[0].Numeric != "always"
	u := strings.TrimSuffix(strings.ToLower(strings.TrimSpace(unit)), "s")
	return f.relative(amount, u, auto)
}

func (f I18nFormatter) relative(amount float64, unit string, auto bool) string {
	d, ok := relativeTable[f.lang()]
	loc := f
	if !ok {
		d = relativeTable["en"]
		loc = I18nFormatter{Locale: "en"}
	}
	words, known := d.units[unit]
	if !known {
		return f.Number(amount) + " " + unit
	}
	if math.IsNaN(amount) || math.IsInf(amount, 0) {
		return f.Number(amount) + " " + unit
	}
	if auto && amount == math.Trunc(amount) {
		if phrase, ok := d.auto[unit][int(amount)]; ok {
			return phrase
		}
	}
	abs := math.Abs(amount)
	word, ok := words[pluralCategory(loc.Locale, abs)]
	if !ok {
		word = words["other"]
	}
	phrase := loc.Number(abs) + word
	if amount < 0 {
		return strings.Replace(d.past, "%s", phrase, 1)
	}
	return strings.Replace(d.future, "%s", phrase, 1)
}

// formatNumber renders v with minFrac..maxFrac fraction digits and the
// locale's separators. NaN / ±Inf render as Intl does ("NaN", "∞", "-∞").
func (f I18nFormatter) formatNumber(v float64, minFrac, maxFrac int) string {
	switch {
	case math.IsNaN(v):
		return "NaN"
	case math.IsInf(v, 1):
		return "∞"
	case math.IsInf(v, -1):
		return "-∞"
	}
	if minFrac < 0 {
		minFrac = 0
	}
	if maxFrac > 20 {
		maxFrac = 20
	}
	if maxFrac < minFrac {
		maxFrac = minFrac
	}
	neg := v < 0
	// Round half away from zero (Intl's default), not strconv's half-even.
	scale := math.Pow(10, float64(maxFrac))
	abs := math.Abs(v)
	if r := math.Round(abs*scale) / scale; !math.IsInf(r, 0) && abs < 1e15 {
		abs = r
	}
	s := strconv.FormatFloat(abs, 'f', maxFrac, 64)
	intPart, frac := s, ""
	if dot := strings.IndexByte(s, '.'); dot >= 0 {
		intPart, frac = s[:dot], s[dot+1:]
	}
	for len(frac) > minFrac && strings.HasSuffix(frac, "0") {
		frac = frac[:len(frac)-1]
	}
	nd := f.numbers()
	intPart = groupDigits(intPart, nd.group, nd.minGroup)
	if frac != "" {
		intPart += nd.decimal + frac
	}
	if neg && strings.Trim(intPart, "0.,"+nbsp+narrowNbsp) != "" {
		return "-" + intPart
	}
	return intPart
}

// groupDigits inserts sep every 3 digits from the right, once the integer has
// at least 3+minGroup digits (CLDR minimumGroupingDigits).
func groupDigits(digits, sep string, minGroup int) string {
	if len(digits) < 3+minGroup {
		return digits
	}
	var b strings.Builder
	lead := len(digits) % 3
	if lead > 0 {
		b.WriteString(digits[:lead])
	}
	for i := lead; i < len(digits); i += 3 {
		if b.Len() > 0 {
			b.WriteString(sep)
		}
		b.WriteString(digits[i : i+3])
	}
	return b.String()
}

func pad2(n int) string {
	if n < 10 {
		return "0" + strconv.Itoa(n)
	}
	return strconv.Itoa(n)
}
