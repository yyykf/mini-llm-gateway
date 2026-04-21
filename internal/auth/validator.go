package auth

import (
	"context"
	"strings"
)

// KeyValidator 基于内存中的 key 列表做鉴权。
type KeyValidator struct {
	keys map[string]Key // value -> Key
}

// NewKeyValidator 构建 validator，key 列表从配置加载而来。
func NewKeyValidator(keys []Key) *KeyValidator {
	m := make(map[string]Key, len(keys))
	for _, k := range keys {
		m[k.Value] = k
	}
	return &KeyValidator{keys: m}
}

// Validate 校验 Authorization header，返回调用方信息。
func (v *KeyValidator) Validate(_ context.Context, authorization string) (*Caller, error) {
	if authorization == "" {
		return nil, &AuthError{Kind: ErrUnauthorized, Message: "缺少 Authorization header"}
	}

	token, ok := parseBearerToken(authorization)
	if !ok {
		return nil, &AuthError{Kind: ErrUnauthorized, Message: "Authorization 必须使用 Bearer 方式"}
	}

	key, exists := v.keys[token]
	if !exists {
		return nil, &AuthError{Kind: ErrUnauthorized, Message: "无效的 API key"}
	}

	return &Caller{
		KeyID:         key.ID,
		AllowedModels: key.AllowedModels,
	}, nil
}

func parseBearerToken(header string) (string, bool) {
	const prefix = "Bearer "
	if !strings.HasPrefix(header, prefix) {
		return "", false
	}
	token := strings.TrimSpace(header[len(prefix):])
	if token == "" {
		return "", false
	}
	return token, true
}
