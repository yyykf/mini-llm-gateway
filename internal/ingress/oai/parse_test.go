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

func TestParseEmbeddingsBody(t *testing.T) {
	body := `{"model":"text-embedding-ada-002","input":"hello"}`
	parsed, err := ParseEmbeddingsBody(strings.NewReader(body), 10*1024*1024)
	if err != nil {
		t.Fatalf("ParseEmbeddingsBody: %v", err)
	}
	if parsed.Model != "text-embedding-ada-002" {
		t.Errorf("model = %q, want text-embedding-ada-002", parsed.Model)
	}
	if string(parsed.RawBody) != body {
		t.Errorf("RawBody = %q, want %q", string(parsed.RawBody), body)
	}
}

func TestParseEmbeddingsBodyArrayInput(t *testing.T) {
	body := `{"model":"text-embedding-ada-002","input":["a","b","c"]}`
	parsed, err := ParseEmbeddingsBody(strings.NewReader(body), 10*1024*1024)
	if err != nil {
		t.Fatalf("ParseEmbeddingsBody: %v", err)
	}
	if parsed.Model != "text-embedding-ada-002" {
		t.Errorf("model = %q", parsed.Model)
	}
}

func TestParseEmbeddingsBodyMissingModel(t *testing.T) {
	body := `{"input":"hi"}`
	_, err := ParseEmbeddingsBody(strings.NewReader(body), 10*1024*1024)
	if err == nil {
		t.Error("expected error for missing model")
	}
}

func TestParseEmbeddingsBodyEmptyModel(t *testing.T) {
	body := `{"model":"","input":"hi"}`
	_, err := ParseEmbeddingsBody(strings.NewReader(body), 10*1024*1024)
	if err == nil {
		t.Error("expected error for empty model")
	}
}

func TestParseEmbeddingsBodyExceedsMaxSize(t *testing.T) {
	body := strings.Repeat("x", 100)
	_, err := ParseEmbeddingsBody(strings.NewReader(body), 50)
	if err == nil {
		t.Error("expected error for body exceeding max size")
	}
}

func TestParseEmbeddingsBodyInvalidJSON(t *testing.T) {
	body := `{not json`
	_, err := ParseEmbeddingsBody(strings.NewReader(body), 10*1024*1024)
	if err == nil {
		t.Error("expected error for invalid JSON")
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
