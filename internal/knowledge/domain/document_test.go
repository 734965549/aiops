package domain

import "testing"

func TestStatusTransitions(t *testing.T) {
	cases := []struct {
		from, to Status
		want     bool
	}{
		{StatusDraft, StatusPublished, true},
		{StatusDraft, StatusArchived, false},
		{StatusPublished, StatusArchived, true},
		{StatusPublished, StatusDraft, true},
		{StatusArchived, StatusDraft, true},
		{StatusArchived, StatusPublished, false},
		{StatusDraft, StatusDraft, false},
	}
	for _, c := range cases {
		if got := c.from.CanTransitionTo(c.to); got != c.want {
			t.Errorf("%s->%s: want %v got %v", c.from, c.to, c.want, got)
		}
	}
}

func TestDocumentValidate(t *testing.T) {
	doc := &Document{Title: "x", Status: StatusDraft, Tags: []string{"a"},
		Entities: []EntityRef{{Type: "service", ID: "svc-1"}}}
	if err := doc.Validate(); err != nil {
		t.Fatalf("valid doc: %v", err)
	}
	bad := &Document{Title: "", Status: StatusDraft}
	if bad.Validate() != ErrInvalidArgument {
		t.Fatal("empty title must fail")
	}
	badEnt := &Document{Title: "x", Status: StatusDraft, Entities: []EntityRef{{Type: "host", ID: "h-1"}}}
	if badEnt.Validate() != ErrInvalidArgument {
		t.Fatal("unknown entity type must fail")
	}
}

func TestValidateForPublishRequiresContent(t *testing.T) {
	doc := &Document{Title: "x", Status: StatusDraft}
	if err := doc.ValidateForPublish(); err != ErrFailedPrecondition {
		t.Fatalf("empty content must fail publish, got %v", err)
	}
	doc.ContentMD = "# 操作手册"
	if err := doc.ValidateForPublish(); err != nil {
		t.Fatalf("content present: %v", err)
	}
}
