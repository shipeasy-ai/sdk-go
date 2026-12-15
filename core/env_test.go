package core

import "testing"

// TestIsProductionEnvPrecedence exercises the native-env-var precedence and the
// fall-back to the SDK's own configured Env. t.Setenv restores the (production)
// value TestMain set once the test returns.
func TestIsProductionEnvPrecedence(t *testing.T) {
	// Clear every native var for the pure fall-back cases.
	clearNative := func(t *testing.T) {
		for _, name := range nativeEnvVars {
			t.Setenv(name, "")
		}
	}

	t.Run("SHIPEASY_ENV production wins", func(t *testing.T) {
		clearNative(t)
		t.Setenv("SHIPEASY_ENV", "production")
		if !isProductionEnv("dev") {
			t.Fatal("SHIPEASY_ENV=production should be production even with configuredEnv=dev")
		}
	})

	t.Run("SHIPEASY_ENV prod (short) wins", func(t *testing.T) {
		clearNative(t)
		t.Setenv("SHIPEASY_ENV", "PROD")
		if !isProductionEnv("dev") {
			t.Fatal("SHIPEASY_ENV=PROD (case-insensitive) should be production")
		}
	})

	t.Run("SHIPEASY_ENV non-prod value is not production", func(t *testing.T) {
		clearNative(t)
		t.Setenv("SHIPEASY_ENV", "staging")
		if isProductionEnv("prod") {
			t.Fatal("SHIPEASY_ENV=staging should NOT be production, even with configuredEnv=prod")
		}
	})

	t.Run("precedence order: SHIPEASY_ENV over APP_ENV/GO_ENV/ENV", func(t *testing.T) {
		clearNative(t)
		t.Setenv("SHIPEASY_ENV", "production")
		t.Setenv("APP_ENV", "development")
		t.Setenv("GO_ENV", "development")
		t.Setenv("ENV", "development")
		if !isProductionEnv("dev") {
			t.Fatal("SHIPEASY_ENV must win over APP_ENV/GO_ENV/ENV")
		}
	})

	t.Run("falls through to APP_ENV then GO_ENV then ENV", func(t *testing.T) {
		clearNative(t)
		t.Setenv("APP_ENV", "production")
		if !isProductionEnv("dev") {
			t.Fatal("APP_ENV=production should be production when SHIPEASY_ENV unset")
		}
		t.Setenv("APP_ENV", "")
		t.Setenv("GO_ENV", "production")
		if !isProductionEnv("dev") {
			t.Fatal("GO_ENV=production should be production when SHIPEASY_ENV/APP_ENV unset")
		}
		t.Setenv("GO_ENV", "")
		t.Setenv("ENV", "prod")
		if !isProductionEnv("dev") {
			t.Fatal("ENV=prod should be production when the higher-precedence vars are unset")
		}
	})

	t.Run("no native var: fall back to configured Env", func(t *testing.T) {
		clearNative(t)
		if !isProductionEnv("prod") {
			t.Fatal("no native var + configuredEnv=prod should be production")
		}
		if isProductionEnv("dev") {
			t.Fatal("no native var + configuredEnv=dev should NOT be production")
		}
	})

	t.Run("no native var and empty configured Env defaults to prod", func(t *testing.T) {
		clearNative(t)
		if !isProductionEnv("") {
			t.Fatal("no native var + empty configuredEnv should default to production")
		}
	})
}
