package apperror

import (
	"errors"
	"fmt"
	"testing"
)

func TestErrorKindsSurviveWrappingAndMapToStableCodes(t *testing.T) {
	cases := []struct {
		kind error
		code string
	}{{ErrUnauthorized, "unauthorized"}, {ErrForbidden, "forbidden"}, {ErrNotFound, "not_found"}, {ErrConflict, "conflict"}, {ErrInvalid, "invalid_request"}, {ErrUnavailable, "unavailable"}}
	for _, tc := range cases {
		err := Wrap(tc.kind, "operation failed", fmt.Errorf("database detail"))
		if !errors.Is(err, tc.kind) {
			t.Errorf("kind %v was not preserved: %v", tc.kind, err)
		}
		if Code(err) != tc.code {
			t.Errorf("code(%v)=%q want %q", err, Code(err), tc.code)
		}
		if err.Error() != "operation failed: database detail" {
			t.Errorf("message=%q", err.Error())
		}
	}
}

func TestErrorWithoutCauseStillUnwrapsKind(t *testing.T) {
	err := New(ErrConflict, "version changed")
	if !errors.Is(err, ErrConflict) {
		t.Fatal("conflict sentinel was lost")
	}
	if err.Error() != "version changed" {
		t.Fatalf("message=%q", err.Error())
	}
	if Code(err) != "conflict" {
		t.Fatalf("code=%q", Code(err))
	}
}

func TestErrorCodeTraversesStandardWrapping(t *testing.T) {
	err := fmt.Errorf("repository: %w", New(ErrNotFound, "missing dataset"))
	if !errors.Is(err, ErrNotFound) {
		t.Fatal("standard wrapping lost sentinel")
	}
	if Code(err) != "not_found" {
		t.Fatalf("wrapped code=%q", Code(err))
	}
	unknown := errors.New("unexpected")
	if Code(unknown) != "internal_error" {
		t.Fatalf("unknown code=%q", Code(unknown))
	}
}

func TestErrorUnwrapContainsCauseAndKind(t *testing.T) {
	cause := errors.New("locked")
	err := Wrap(ErrConflict, "write conflict", cause)
	children := err.(*Error).Unwrap()
	if len(children) != 2 || children[0] != ErrConflict || children[1] != cause {
		t.Fatalf("unwrap children=%#v", children)
	}
	if !errors.Is(err, cause) {
		t.Fatal("cause was not discoverable")
	}
}
