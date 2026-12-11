package evidence

import (
	"regexp"
	"testing"
)

func TestGapCodeCatalog(t *testing.T) {
	shape := regexp.MustCompile(`^[a-z][a-z0-9_]*$`)
	codes := KnownGapCodes()
	if len(codes) < 25 {
		t.Fatalf("catalog unexpectedly small: %v", codes)
	}
	for i, code := range codes {
		if !shape.MatchString(code) {
			t.Errorf("gap code %q must be snake_case", code)
		}
		if i > 0 && codes[i-1] >= code {
			t.Errorf("catalog must be sorted and unique: %q after %q", code, codes[i-1])
		}
	}
	if !IsKnownGapCode(GapLTSNotConfigured) || IsKnownGapCode("made_up_code") || IsKnownGapCode("") {
		t.Fatalf("lookup semantics broken")
	}
	if LimitationLTSNotConfigured != GapLTSNotConfigured {
		t.Fatalf("collector limitation and gap code must stay identical")
	}
}
