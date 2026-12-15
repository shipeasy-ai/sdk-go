package rules

import (
	"testing"
	"time"
)

const fxDev = "eyJnYXRlcyI6eyJsb2JieV9ob2xkIjp0cnVlLCJvbGRfbmF2IjpmYWxzZX0sImNvbmZpZ3MiOnsiYmFubmVyIjp7InRleHQiOiJoaSJ9fSwiZXhwcyI6eyJjaGVja291dF9leHAiOiJ0cmVhdG1lbnQifX0"

// Cross-impl fixture (shared with every Shipeasy SDK; copied from core).
const (
	fxKey     = "AQIDBAUGBwgJCgsMDQ4PEBESExQVFhcYGRobHB0eHyA"
	fxKeyID   = "k1"
	fxCookie  = "eyJ2IjoxLCJwaWQiOiJwcm9qX2ZpeHR1cmUiLCJrZXlJZCI6ImsxIiwibm9uY2UiOiJmaXh0dXJlLW5vbmNlIiwiZXhwIjo0MTAyNDQ0ODAwLCJvdiI6eyJnYXRlcyI6eyJsb2JieV9ob2xkIjp0cnVlLCJvbGRfbmF2IjpmYWxzZX0sImNvbmZpZ3MiOnsiYmFubmVyIjp7InRleHQiOiJoaSJ9fSwiZXhwcyI6eyJjaGVja291dF9leHAiOiJ0cmVhdG1lbnQifX19.8qd-pHu1e96Th-jcu4BZOhLmZjwhKrgn-uI8IWBr5Og"
	fxExpired = "eyJ2IjoxLCJwaWQiOiJwcm9qX2ZpeHR1cmUiLCJrZXlJZCI6ImsxIiwibm9uY2UiOiJmaXh0dXJlLW5vbmNlIiwiZXhwIjoxMDAwLCJvdiI6eyJnYXRlcyI6eyJsb2JieV9ob2xkIjp0cnVlLCJvbGRfbmF2IjpmYWxzZX0sImNvbmZpZ3MiOnsiYmFubmVyIjp7InRleHQiOiJoaSJ9fSwiZXhwcyI6eyJjaGVja291dF9leHAiOiJ0cmVhdG1lbnQifX19.fZEp7eGjZSdi5EvTB-5NZLbZpVXbcWbIaEYRmPvPbd8"
	fxTamper  = "eyJ2IjoxLCJwaWQiOiJwcm9qX2ZpeHR1cmUiLCJrZXlJZCI6ImsxIiwibm9uY2UiOiJmaXh0dXJlLW5vbmNlIiwiZXhwIjo0MTAyNDQ0ODAwLCJvdiI6eyJnYXRlcyI6eyJsb2JieV9ob2xkIjp0cnVlLCJvbGRfbmF2IjpmYWxzZX0sImNvbmZpZ3MiOnsiYmFubmVyIjp7InRleHQiOiJoaSJ9fSwiZXhwcyI6eyJjaGVja291dF9leHAiOiJ0cmVhdG1lbnQifX19.8qd-pHu1e96Th-jcu4BZOhLmZjwhKrgn-uI8IWBr5AA"
)

func TestVerifyOverrideCookieFixture(t *testing.T) {
	ov, err := verifyOverrideCookie(fxCookie, fxKey, fxKeyID, time.Now())
	if err != nil {
		t.Fatalf("fixture should verify: %v", err)
	}
	if !ov.gates["lobby_hold"] || ov.gates["old_nav"] {
		t.Fatalf("gates: %v", ov.gates)
	}
	if m, _ := ov.configs["banner"].(map[string]any); m["text"] != "hi" {
		t.Fatalf("configs: %v", ov.configs)
	}
	if ov.exps["checkout_exp"] != "treatment" {
		t.Fatalf("exps: %v", ov.exps)
	}
}

func TestVerifyOverrideCookieRejects(t *testing.T) {
	now := time.Now()
	cases := map[string][3]string{
		"expired":     {fxExpired, fxKey, fxKeyID},
		"tampered":    {fxTamper, fxKey, fxKeyID},
		"wrong keyId": {fxCookie, fxKey, "k2"},
		"wrong key":   {fxCookie, "AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA", fxKeyID},
		"no dot":      {"abc", fxKey, fxKeyID},
		"two dots":    {fxCookie + ".x", fxKey, fxKeyID},
		"leading dot": {"." + fxCookie, fxKey, fxKeyID},
	}
	for name, c := range cases {
		if _, err := verifyOverrideCookie(c[0], c[1], c[2], now); err == nil {
			t.Errorf("%s: expected rejection", name)
		}
	}
}

func TestExtractOverrideCookie(t *testing.T) {
	if got := extractOverrideCookie(fxCookie); got != fxCookie {
		t.Fatal("bare value")
	}
	if got := extractOverrideCookie("a=1; se_ov=" + fxCookie + "; b=2"); got != fxCookie {
		t.Fatalf("header: %q", got)
	}
	if got := extractOverrideCookie("a=1; se_ov=x%2Ey; b=2"); got != "x.y" {
		t.Fatalf("url-decode: %q", got)
	}
	for _, in := range []string{"", "a=1; b=2", "nodots"} {
		if got := extractOverrideCookie(in); got != "" {
			t.Fatalf("%q => %q, want empty", in, got)
		}
	}
}

func TestDevOverrideDecode(t *testing.T) {
	ov := decodeDevOverrideCookie(extractDevOverrideCookie("a=1; se_ov_dev=" + fxDev + "; b=2"))
	if ov == nil || !ov.gates["lobby_hold"] || ov.gates["old_nav"] || ov.exps["checkout_exp"] != "treatment" {
		t.Fatalf("decode: %+v", ov)
	}
	if decodeDevOverrideCookie(extractDevOverrideCookie("se_ov_dev=!!!;")) != nil {
		t.Fatal("malformed must be ignored")
	}
	if decodeDevOverrideCookie(extractDevOverrideCookie(fxDev)) == nil {
		t.Fatal("bare value")
	}
}

func TestExtractUnrelatedSingleCookieIsNotBare(t *testing.T) {
	if got := extractOverrideCookie("theme=a.b"); got != "" {
		t.Fatalf("unrelated cookie treated as bare se_ov: %q", got)
	}
}

func TestExtractDevUnrelatedSingleCookieIsNotBare(t *testing.T) {
	if got := extractDevOverrideCookie("theme=a.b"); got != "" {
		t.Fatalf("unrelated cookie treated as bare se_ov_dev: %q", got)
	}
	if got := extractDevOverrideCookie("theme=a; se_ov_dev=" + fxDev); got != fxDev {
		t.Fatalf("header parse: %q", got)
	}
}
