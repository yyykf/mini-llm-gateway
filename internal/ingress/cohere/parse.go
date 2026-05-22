package cohere

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strings"
)

// ErrBodyTooLarge 表示请求体超过大小限制。
var ErrBodyTooLarge = errors.New("body too large")

// ErrInvalidModel 表示请求体缺失 model 字段或类型/取值非法。
var ErrInvalidModel = errors.New("invalid model")

// ParsedRerankRequest 从 rerank 请求体中提取的关键字段。
// 仅消费 model；query / documents / top_n / return_documents 等业务字段全部透传。
type ParsedRerankRequest struct {
	Model   string
	RawBody []byte
}

// ParseRerankBody 读取并解析 rerank 请求 body，仅提取 model。
// model 缺失 / 空 / 非 string 类型均返回 ErrInvalidModel；其余字段不做白名单校验。
func ParseRerankBody(r io.Reader, maxSize int64) (*ParsedRerankRequest, error) {
	data, err := readBody(r, maxSize)
	if err != nil {
		return nil, err
	}

	var partial struct {
		Model json.RawMessage `json:"model"`
	}
	if err := json.Unmarshal(data, &partial); err != nil {
		return nil, fmt.Errorf("解析请求体 JSON: %w", err)
	}
	if len(partial.Model) == 0 {
		return nil, fmt.Errorf("%w: 请求体缺少 model 字段", ErrInvalidModel)
	}
	var model string
	if err := json.Unmarshal(partial.Model, &model); err != nil {
		return nil, fmt.Errorf("%w: model 字段必须是字符串", ErrInvalidModel)
	}
	if model == "" {
		return nil, fmt.Errorf("%w: model 字段为空", ErrInvalidModel)
	}

	return &ParsedRerankRequest{Model: model, RawBody: data}, nil
}

// readBody 读取并校验请求体大小上限。
func readBody(r io.Reader, maxSize int64) ([]byte, error) {
	limited := io.LimitReader(r, maxSize+1)
	data, err := io.ReadAll(limited)
	if err != nil {
		return nil, fmt.Errorf("读取请求体: %w", err)
	}
	if int64(len(data)) > maxSize {
		return nil, fmt.Errorf("%w: 请求体超过 %d 字节限制", ErrBodyTooLarge, maxSize)
	}
	return data, nil
}

// ValidateContentType 校验 Content-Type 是否为 application/json。
// 空值兼容（部分客户端不显式设置）；非 JSON 类型返回错误。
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
