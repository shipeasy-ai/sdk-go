package shipeasy

import (
	"math"
	"testing"
	"time"
)

// Formatter vectors follow sdk-ts's i18n-format.test.ts (what Intl renders for
// the same locale on the defaults) wherever the compact built-in table covers
// the case.

var fmtDay = time.Date(2026, 12, 11, 12, 0, 0, 0, time.UTC)

func eq(t *testing.T, what, got, want string) {
	t.Helper()
	if got != want {
		t.Errorf("%s: got %q want %q", what, got, want)
	}
}

func TestI18nFormatDateAndTime(t *testing.T) {
	ru := I18nFormatter{Locale: "ru"}
	eq(t, "ru date", ru.Date(fmtDay), "11.12.2026")
	eq(t, "ru time", ru.Time(fmtDay), "12:00")
	eq(t, "en date", I18nFormatter{Locale: "en"}.Date(fmtDay), "12/11/2026")
	eq(t, "en-GB date", I18nFormatter{Locale: "en-GB"}.Date(fmtDay), "11/12/2026")
	eq(t, "de date", I18nFormatter{Locale: "de"}.Date(time.Date(2026, 2, 1, 0, 0, 0, 0, time.UTC)), "1.2.2026")
	eq(t, "ja date", I18nFormatter{Locale: "ja"}.Date(fmtDay), "2026/12/11")
	eq(t, "zero-value formatter is English", I18nFormatter{}.Date(fmtDay), "12/11/2026")
	eq(t, "en time", I18nFormatter{Locale: "en"}.Time(fmtDay.Add(3*time.Hour+4*time.Minute)), "3:04 PM")
	eq(t, "en midnight", I18nFormatter{Locale: "en"}.Time(time.Date(2026, 1, 1, 0, 5, 0, 0, time.UTC)), "12:05 AM")
	eq(t, "de morning", I18nFormatter{Locale: "de"}.Time(time.Date(2026, 1, 1, 9, 5, 0, 0, time.UTC)), "09:05")

	tokyo := time.FixedZone("JST", 9*3600)
	eq(t, "In(location)", ru.In(tokyo).Time(fmtDay), "21:00")
	eq(t, "In(location) rolls the date", ru.In(tokyo).Date(time.Date(2026, 12, 11, 20, 0, 0, 0, time.UTC)), "12.12.2026")
}

func TestI18nFormatNumbersAndCurrency(t *testing.T) {
	ru := I18nFormatter{Locale: "ru"}
	eq(t, "ru number", ru.Number(1234567.5), "1 234 567,5")
	eq(t, "ru currency", ru.Currency(10, "EUR"), "10,00 €")
	eq(t, "ru rub", ru.Currency(1500, "RUB"), "1 500,00 ₽")
	en := I18nFormatter{Locale: "en"}
	eq(t, "en number", en.Number(1234567.5), "1,234,567.5")
	eq(t, "en rounding", en.Number(1.23456), "1.235")
	eq(t, "en negative", en.Number(-1234), "-1,234")
	eq(t, "en options", en.Number(2, I18nNumberOptions{MinimumFractionDigits: 2}), "2.00")
	eq(t, "en currency", en.Currency(10, "EUR"), "€10.00")
	eq(t, "en usd negative", en.Currency(-1234.5, "usd"), "-$1,234.50")
	eq(t, "en jpy", en.Currency(1234, "JPY"), "¥1,234")
	eq(t, "en unknown code", en.Currency(10, "XYZ"), "XYZ 10.00")
	eq(t, "en empty code", en.Currency(10, ""), "10.00")
	eq(t, "de number", I18nFormatter{Locale: "de"}.Number(1234.5), "1.234,5")
	eq(t, "de currency", I18nFormatter{Locale: "de"}.Currency(1234.5, "EUR"), "1.234,50 €")
	eq(t, "es min grouping", I18nFormatter{Locale: "es"}.Number(1234), "1234")
	eq(t, "es grouped", I18nFormatter{Locale: "es"}.Number(12345), "12.345")
	eq(t, "pt-BR currency", I18nFormatter{Locale: "pt-BR"}.Currency(10, "BRL"), "R$ 10,00")
	eq(t, "NaN", en.Number(math.NaN()), "NaN")
	eq(t, "Inf", en.Number(math.Inf(-1)), "-∞")
}

func TestI18nFormatLists(t *testing.T) {
	ru := I18nFormatter{Locale: "ru"}
	eq(t, "ru list", ru.List([]string{"портале пациента", "email"}), "портале пациента и email")
	eq(t, "ru or", ru.ListOr([]string{"a", "b"}), "a или b")
	eq(t, "ru three", ru.List([]string{"a", "b", "c"}), "a, b и c")
	en := I18nFormatter{Locale: "en"}
	eq(t, "en three", en.List([]string{"a", "b", "c"}), "a, b, and c")
	eq(t, "en two", en.List([]string{"a", "b"}), "a and b")
	eq(t, "en-GB three", I18nFormatter{Locale: "en-GB"}.List([]string{"a", "b", "c"}), "a, b and c")
	eq(t, "en or", en.ListOr([]string{"a", "b", "c"}), "a, b, or c")
	eq(t, "zh", I18nFormatter{Locale: "zh"}.List([]string{"a", "b", "c"}), "a、b和c")
	eq(t, "ja", I18nFormatter{Locale: "ja"}.List([]string{"a", "b", "c"}), "a、b、c")
	eq(t, "one", en.List([]string{"a"}), "a")
	eq(t, "none", en.List(nil), "")
}

func TestI18nFormatRelative(t *testing.T) {
	ru := I18nFormatter{Locale: "ru"}
	now := I18nRelativeOptions{Now: fmtDay}
	day := 24 * time.Hour
	eq(t, "ru last month", ru.Relative(fmtDay.Add(-31*day), now), "в прошлом месяце")
	eq(t, "ru 3 days ago", ru.Relative(fmtDay.Add(-3*day), now), "3 дня назад")
	eq(t, "ru in 2 hours", ru.Relative(fmtDay.Add(2*time.Hour), now), "через 2 часа")
	eq(t, "ru now", ru.Relative(fmtDay, now), "сейчас")
	eq(t, "ru yesterday", ru.RelativeAmount(-1, "day"), "вчера")
	eq(t, "ru always", ru.RelativeAmount(-1, "day", I18nRelativeOptions{Numeric: "always"}), "1 день назад")
	eq(t, "ru 5 minutes", ru.RelativeAmount(-5, "minutes"), "5 минут назад")

	en := I18nFormatter{Locale: "en"}
	eq(t, "en 3 days ago", en.RelativeAmount(-3, "day"), "3 days ago")
	eq(t, "en yesterday", en.Relative(fmtDay.Add(-day), now), "yesterday")
	eq(t, "en today", en.RelativeAmount(0, "day"), "today")
	eq(t, "en tomorrow", en.RelativeAmount(1, "day"), "tomorrow")
	eq(t, "en in 1 hour", en.RelativeAmount(1, "hour"), "in 1 hour")
	eq(t, "en 1.5 days", en.RelativeAmount(-1.5, "day"), "1.5 days ago")
	eq(t, "en in 2 weeks", en.Relative(fmtDay.Add(15*day), now), "in 2 weeks")
	eq(t, "de vorgestern", I18nFormatter{Locale: "de"}.RelativeAmount(-2, "day"), "vorgestern")
	eq(t, "de vor 3 Tagen", I18nFormatter{Locale: "de"}.RelativeAmount(-3, "day"), "vor 3 Tagen")
	eq(t, "unknown lang → English", I18nFormatter{Locale: "sw"}.RelativeAmount(-2, "hour"), "2 hours ago")
	eq(t, "unknown unit", en.RelativeAmount(3, "fortnight"), "3 fortnight")
}

func TestI18nFormatNeverPanics(t *testing.T) {
	var zero time.Time
	for _, loc := range []string{"", "not_a_locale!", "ru", "xx-YY-zz", ":::"} {
		f := I18nFormatter{Locale: loc}
		eq(t, "zero date "+loc, f.Date(zero), InvalidDate)
		eq(t, "zero time "+loc, f.Time(zero), InvalidDate)
		eq(t, "zero relative "+loc, f.Relative(zero), InvalidDate)
		_ = f.Number(1)
		_ = f.Number(1e300)
		_ = f.Currency(1, "??")
		_ = f.List([]string{"a", "b"})
		_ = f.RelativeAmount(math.NaN(), "day")
		_ = f.RelativeAmount(math.Inf(1), "day")
		_ = f.Relative(time.Now().AddDate(-1000, 0, 0))
	}
	eq(t, "unknown locale number", I18nFormatter{Locale: "not_a_locale!"}.Number(1.5), "1.5")
}
