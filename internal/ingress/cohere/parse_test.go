package cohere

import (
	"errors"
	"strings"
	"testing"
)

func TestParseRerankBodyHappyPath(t *testing.T) {
	body := `{"model":"jina-reranker-v2","query":"q","documents":["a","b"],"top_n":2}`
	parsed, err := ParseRerankBody(strings.NewReader(body), 1024)
	if err != nil {
		t.Fatalf("ParseRerankBody: %v", err)
	}
	if parsed.Model != "jina-reranker-v2" {
		t.Errorf("model = %q, want jina-reranker-v2", parsed.Model)
	}
	if string(parsed.RawBody) != body {
		t.Errorf("RawBody not preserved: %q", parsed.RawBody)
	}
}

func TestParseRerankBodyMissingModel(t *testing.T) {
	_, err := ParseRerankBody(strings.NewReader(`{"query":"q","documents":["a"]}`), 1024)
	if err == nil {
		t.Fatal("expected error for missing model")
	}
	if !errors.Is(err, ErrInvalidModel) {
		t.Errorf("err = %v, want ErrInvalidModel", err)
	}
}

func TestParseRerankBodyEmptyModel(t *testing.T) {
	_, err := ParseRerankBody(strings.NewReader(`{"model":"","query":"q"}`), 1024)
	if err == nil {
		t.Fatal("expected error for empty model")
	}
	if !errors.Is(err, ErrInvalidModel) {
		t.Errorf("err = %v, want ErrInvalidModel", err)
	}
}

func TestParseRerankBodyNonStringModel(t *testing.T) {
	cases := []string{
		`{"model":123}`,
		`{"model":["a"]}`,
		`{"model":{"x":1}}`,
		`{"model":null}`,
	}
	for _, body := range cases {
		_, err := ParseRerankBody(strings.NewReader(body), 1024)
		if err == nil {
			t.Errorf("body=%q expected error, got nil", body)
		}
	}
}

func TestParseRerankBodyInvalidJSON(t *testing.T) {
	_, err := ParseRerankBody(strings.NewReader(`not-json`), 1024)
	if err == nil {
		t.Fatal("expected error for invalid JSON")
	}
}

func TestParseRerankBodyExceedsLimit(t *testing.T) {
	big := strings.Repeat("a", 200)
	body := `{"model":"m","extra":"` + big + `"}`
	_, err := ParseRerankBody(strings.NewReader(body), 50)
	if err == nil {
		t.Fatal("expected ErrBodyTooLarge")
	}
	if !errors.Is(err, ErrBodyTooLarge) {
		t.Errorf("err = %v, want ErrBodyTooLarge", err)
	}
}
