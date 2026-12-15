package seewire

import "testing"

func TestSanitizeExtrasCapsKeysAndValueLength(t *testing.T) {
	big := map[string]any{}
	for i := 0; i < 30; i++ {
		big["k"+string(rune('a'+i%26))+string(rune('0'+i/26))] = i
	}
	longVal := make([]byte, 500)
	for i := range longVal {
		longVal[i] = 'x'
	}
	big["long"] = string(longVal)

	out := SanitizeExtras(big)
	if len(out) > seeMaxExtraKeys {
		t.Errorf("len = %d, want <= %d", len(out), seeMaxExtraKeys)
	}
	if v, ok := out["long"].(string); ok && len(v) > seeMaxExtraValue {
		t.Errorf("long value not truncated: %d", len(v))
	}
}
