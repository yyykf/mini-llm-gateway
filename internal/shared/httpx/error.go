package httpx

import (
	"encoding/json"
	"net/http"
)

type oaiErrorResponse struct {
	Error oaiErrorDetail `json:"error"`
}

type oaiErrorDetail struct {
	Message string `json:"message"`
	Type    string `json:"type"`
	Code    string `json:"code"`
}

// WriteOAIError 以 OpenAI 风格错误结构写入 HTTP 响应。
func WriteOAIError(w http.ResponseWriter, statusCode int, code, message string) {
	resp := oaiErrorResponse{
		Error: oaiErrorDetail{
			Message: message,
			Type:    "error",
			Code:    code,
		},
	}
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(statusCode)
	_ = json.NewEncoder(w).Encode(resp)
}
