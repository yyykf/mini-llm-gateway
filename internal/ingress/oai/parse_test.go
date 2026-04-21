package oai

import (
	"strings"
	"testing"
)

func TestParseRequestBody(t *testing.T) {
	body := `{"model":"gpt-4o","stream":true,"messages":[{"role":"user","content":"hi"}]}`
	parsed, err := ParseRequestBody(strings.NewReader(body), 10*1024*1024)
	if err != nil {
		t.Fatalf("ParseRequestBody: %v", err)
	}
	if parsed.Model != "gpt-4o" {
		t.Errorf("model = %q, want gpt-4o", parsed.Model)
	}
	if !parsed.Stream {
		t.Error("stream = false, want true")
	}
	if len(parsed.RawBody) == 0 {
		t.Error("RawBody is empty")
	}
}

func TestParseRequestBodyDefaultStreamFalse(t *testing.T) {
	body := `{"model":"gpt-4o","messages":[{"role":"user","content":"hi"}]}`
	parsed, err := ParseRequestBody(strings.NewReader(body), 10*1024*1024)
	if err != nil {
		t.Fatalf("ParseRequestBody: %v", err)
	}
	if parsed.Stream {
		t.Error("stream = true, want false when omitted")
	}
}

func TestParseRequestBodyMissingModel(t *testing.T) {
	body := `{"messages":[{"role":"user","content":"hi"}]}`
	_, err := ParseRequestBody(strings.NewReader(body), 10*1024*1024)
	if err == nil {
		t.Error("expected error for missing model")
	}
}

func TestParseRequestBodyExceedsMaxSize(t *testing.T) {
	body := strings.Repeat("x", 100)
	_, err := ParseRequestBody(strings.NewReader(body), 50)
	if err == nil {
		t.Error("expected error for body exceeding max size")
	}
}

func TestValidateContentTypeValid(t *testing.T) {
	tests := []string{
		"application/json",
		"application/json; charset=utf-8",
		"", // 空值兼容
	}
	for _, ct := range tests {
		if err := ValidateContentType(ct); err != nil {
			t.Errorf("ValidateContentType(%q) = %v, want nil", ct, err)
		}
	}
}

func TestValidateContentTypeInvalid(t *testing.T) {
	tests := []string{
		"text/plain",
		"application/xml",
		"multipart/form-data",
	}
	for _, ct := range tests {
		if err := ValidateContentType(ct); err == nil {
			t.Errorf("ValidateContentType(%q) = nil, want error", ct)
		}
	}
}
