package auth

import (
	"context"
	"testing"
)

func testValidator() *KeyValidator {
	keys := []Key{
		{
			ID:            "app-a",
			Value:         "key-aaa",
			AllowedModels: map[string]struct{}{"gpt-4o": {}},
		},
		{
			ID:            "app-b",
			Value:         "key-bbb",
			AllowedModels: map[string]struct{}{"gpt-4o": {}, "gpt-4.1-nano": {}},
		},
	}
	return NewKeyValidator(keys)
}

func TestValidateSuccess(t *testing.T) {
	v := testValidator()
	caller, err := v.Validate(context.Background(), "Bearer key-aaa")
	if err != nil {
		t.Fatalf("Validate: %v", err)
	}
	if caller.KeyID != "app-a" {
		t.Errorf("KeyID = %q, want app-a", caller.KeyID)
	}
}

func TestValidateMissingHeader(t *testing.T) {
	v := testValidator()
	_, err := v.Validate(context.Background(), "")
	if err == nil {
		t.Error("expected error for empty auth, got nil")
	}
	var ae *AuthError
	if !AsAuthError(err, &ae) || ae.Kind != ErrUnauthorized {
		t.Errorf("expected ErrUnauthorized, got %v", err)
	}
}

func TestValidateInvalidKey(t *testing.T) {
	v := testValidator()
	_, err := v.Validate(context.Background(), "Bearer wrong-key")
	if err == nil {
		t.Error("expected error for invalid key, got nil")
	}
	var ae *AuthError
	if !AsAuthError(err, &ae) || ae.Kind != ErrUnauthorized {
		t.Errorf("expected ErrUnauthorized, got %v", err)
	}
}

func TestValidateMalformedBearer(t *testing.T) {
	v := testValidator()
	_, err := v.Validate(context.Background(), "Basic key-aaa")
	if err == nil {
		t.Error("expected error for non-Bearer scheme, got nil")
	}
}

func TestCallerCanAccessModel(t *testing.T) {
	v := testValidator()
	caller, _ := v.Validate(context.Background(), "Bearer key-aaa")

	if !caller.CanAccess("gpt-4o") {
		t.Error("expected app-a can access gpt-4o")
	}
	if caller.CanAccess("gpt-4.1-nano") {
		t.Error("expected app-a cannot access gpt-4.1-nano")
	}
}
