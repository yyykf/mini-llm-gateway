package oai

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strings"
)

// ErrBodyTooLarge 表示请求体超过大小限制。
var ErrBodyTooLarge = errors.New("body too large")

// ParsedRequest 从请求 body 中提取出的关键字段。
type ParsedRequest struct {
	Model   string
	Stream  bool
	RawBody []byte // 缓存的原始 body，用于重试
}

// ParseRequestBody 读取并解析请求 body，提取 model 和 stream。
// maxSize 限制 body 最大字节数。
func ParseRequestBody(r io.Reader, maxSize int64) (*ParsedRequest, error) {
	limited := io.LimitReader(r, maxSize+1)
	data, err := io.ReadAll(limited)
	if err != nil {
		return nil, fmt.Errorf("读取请求体: %w", err)
	}
	if int64(len(data)) > maxSize {
		return nil, fmt.Errorf("%w: 请求体超过 %d 字节限制", ErrBodyTooLarge, maxSize)
	}

	var partial struct {
		Model  string `json:"model"`
		Stream *bool  `json:"stream"`
	}
	if err := json.Unmarshal(data, &partial); err != nil {
		return nil, fmt.Errorf("解析请求体 JSON: %w", err)
	}
	if partial.Model == "" {
		return nil, fmt.Errorf("model_required: 请求体缺少 model 字段")
	}

	stream := false
	if partial.Stream != nil {
		stream = *partial.Stream
	}

	return &ParsedRequest{
		Model:   partial.Model,
		Stream:  stream,
		RawBody: data,
	}, nil
}

// ValidateContentType 校验 Content-Type。
// 空值兼容，非 application/json 返回错误。
func ValidateContentType(ct string) error {
	if ct == "" {
		return nil
	}
	mediaType := strings.SplitN(ct, ";", 2)[0]
	mediaType = strings.TrimSpace(mediaType)
	if !strings.EqualFold(mediaType, "application/json") {
		return fmt.Errorf("unsupported_content_type: 需要 application/json，收到 %q", ct)
	}
	return nil
}
