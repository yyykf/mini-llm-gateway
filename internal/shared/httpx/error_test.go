package httpx

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestWriteOAIError(t *testing.T) {
	w := httptest.NewRecorder()
	WriteOAIError(w, http.StatusUnauthorized, "invalid_api_key", "无效的 API key")

	if w.Code != http.StatusUnauthorized {
		t.Errorf("status = %d, want 401", w.Code)
	}

	ct := w.Header().Get("Content-Type")
	if ct != "application/json" {
		t.Errorf("content-type = %q, want application/json", ct)
	}

	var resp struct {
		Error struct {
			Message string `json:"message"`
			Type    string `json:"type"`
			Code    string `json:"code"`
		} `json:"error"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &resp); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	if resp.Error.Code != "invalid_api_key" {
		t.Errorf("code = %q, want invalid_api_key", resp.Error.Code)
	}
	if resp.Error.Message != "无效的 API key" {
		t.Errorf("message = %q", resp.Error.Message)
	}
}
