package auth

import (
	"errors"
	"fmt"
)

// ErrorKind 鉴权错误分类。
type ErrorKind int

const (
	ErrUnauthorized   ErrorKind = iota // 401
	ErrModelForbidden                  // 403
)

// AuthError 携带分类信息的鉴权错误。
type AuthError struct {
	Kind    ErrorKind
	Message string
}

func (e *AuthError) Error() string {
	return fmt.Sprintf("auth: %s", e.Message)
}

// AsAuthError 尝试将 err 转为 AuthError。
func AsAuthError(err error, target **AuthError) bool {
	return errors.As(err, target)
}

// Key 是一个网关密钥的运行时表示。
type Key struct {
	ID            string
	Value         string
	AllowedModels map[string]struct{}
}

// Caller 是通过鉴权后识别出的调用方。
type Caller struct {
	KeyID         string
	AllowedModels map[string]struct{}
}

// CanAccess 检查调用方是否可以访问指定模型。
func (c *Caller) CanAccess(model string) bool {
	_, ok := c.AllowedModels[model]
	return ok
}
