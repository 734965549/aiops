package application

import (
	"context"
	"errors"
	"testing"

	"github.com/734965549/aiops/internal/incident/domain"
	apperr "github.com/734965549/aiops/pkg/errors"
)

// 批次 Y1：哨兵翻译层回归——not-found/非法参数/非法流转不得再归 500。
func TestMapError(t *testing.T) {
	cases := []struct {
		name string
		err  error
		code apperr.Code
	}{
		{"not found", domain.ErrNotFound, apperr.CodeNotFound},
		{"invalid transition", domain.ErrInvalidTransition, apperr.CodeFailedPrecondition},
		{"invalid argument", domain.ErrInvalidArgument, apperr.CodeInvalidArgument},
		{"invalid severity", domain.ErrInvalidSeverity, apperr.CodeInvalidArgument},
		{"invalid object type", domain.ErrInvalidObjectType, apperr.CodeInvalidArgument},
	}
	for _, tc := range cases {
		if got := apperr.CodeOf(mapError(tc.err)); got != tc.code {
			t.Errorf("%s: code = %s, want %s", tc.name, got, tc.code)
		}
	}
}

func TestMapErrorPassthrough(t *testing.T) {
	if got := mapError(nil); got != nil {
		t.Errorf("nil error should map to nil, got %v", got)
	}
	typed := apperr.New(apperr.CodeUnavailable, "service down")
	if got := apperr.CodeOf(mapError(typed)); got != apperr.CodeUnavailable {
		t.Errorf("typed error should pass through unchanged, got %s", got)
	}
	plain := errors.New("db connection reset")
	if got := mapError(plain); got != plain {
		t.Errorf("unrecognized error should pass through as-is")
	}
}

func TestGetNotFoundReturns404(t *testing.T) {
	svc := NewService(newMemRepo())
	_, err := svc.Get(context.Background(), "inc-missing")
	if apperr.CodeOf(err) != apperr.CodeNotFound {
		t.Fatalf("Get missing incident code = %s, want %s", apperr.CodeOf(err), apperr.CodeNotFound)
	}
}

func TestCreateInvalidSeverityReturns400(t *testing.T) {
	svc := NewService(newMemRepo())
	_, err := svc.Create(context.Background(), Actor{UserID: "u1"}, IncidentInput{
		Title: "x", Severity: "P9",
	})
	if apperr.CodeOf(err) != apperr.CodeInvalidArgument {
		t.Fatalf("Create invalid severity code = %s, want %s", apperr.CodeOf(err), apperr.CodeInvalidArgument)
	}
}
