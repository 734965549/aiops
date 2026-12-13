package evidence

import "testing"

func TestSanitizeDirectObjectName(t *testing.T) {
	tests := []struct {
		name        string
		input       string
		wantSafe    string
		whitelisted bool
	}{
		{name: "plain identifier", input: "orders", wantSafe: "orders", whitelisted: true},
		{name: "schema qualified", input: "public.orders", wantSafe: "public.orders", whitelisted: true},
		{name: "underscore dash digits", input: "idx_orders-user_2024", wantSafe: "idx_orders-user_2024", whitelisted: true},
		{name: "empty is safe", input: "", wantSafe: "", whitelisted: true},
		{name: "whitespace trimmed empty", input: "   ", wantSafe: "", whitelisted: true},
		{name: "quoted identifier rejected", input: `"user"."orders"`, whitelisted: false},
		{name: "space inside rejected", input: "my table", whitelisted: false},
		{name: "semicolon rejected", input: "orders;DROP", whitelisted: false},
		{name: "control char rejected", input: "ord\x00ers", whitelisted: false},
		{name: "unicode rejected", input: "订单表", whitelisted: false},
		{name: "overlong rejected", input: string(make([]byte, 200)), whitelisted: false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			safe, whitelisted := SanitizeDirectObjectName(tt.input)
			if whitelisted != tt.whitelisted {
				t.Fatalf("whitelisted = %v, want %v", whitelisted, tt.whitelisted)
			}
			if whitelisted && safe != tt.wantSafe {
				t.Fatalf("safe = %q, want %q", safe, tt.wantSafe)
			}
			if !whitelisted && safe != "" {
				t.Fatalf("non-whitelisted input must yield empty safe string, got %q", safe)
			}
		})
	}
}

func TestSanitizeDirectObjectNameBoundaryLength(t *testing.T) {
	at96 := ""
	for i := 0; i < 96; i++ {
		at96 += "a"
	}
	if _, ok := SanitizeDirectObjectName(at96); !ok {
		t.Fatalf("96-char identifier should be whitelisted")
	}
	if _, ok := SanitizeDirectObjectName(at96 + "a"); ok {
		t.Fatalf("97-char identifier must be rejected")
	}
}
