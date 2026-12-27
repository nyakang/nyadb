package connections

import "strings"

// NacosOptions contains endpoint and request settings. Passwords and access
// tokens are transient credentials supplied by the vault.
type NacosOptions struct {
	Version               int    `json:"version"`
	ContextPath           string `json:"context_path"`
	ConnectTimeoutSeconds int    `json:"connect_timeout_seconds"`
	RequestTimeoutSeconds int    `json:"request_timeout_seconds"`
	TLSSkipVerify         bool   `json:"tls_skip_verify,omitempty"`
	NamespaceID           string `json:"namespace_id,omitempty"`
}

func DefaultNacosOptions() NacosOptions {
	return NacosOptions{Version: 1, ContextPath: "/nacos", ConnectTimeoutSeconds: 10, RequestTimeoutSeconds: 30}
}

func NormalizeNacosOptions(o NacosOptions) (NacosOptions, error) {
	if o == (NacosOptions{}) {
		o = DefaultNacosOptions()
	}
	if o.Version != 1 || o.ConnectTimeoutSeconds < 1 || o.ConnectTimeoutSeconds > 300 || o.RequestTimeoutSeconds < 1 || o.RequestTimeoutSeconds > 600 {
		return o, ErrInvalid
	}
	if o.ContextPath == "" {
		o.ContextPath = "/nacos"
	}
	if !strings.HasPrefix(o.ContextPath, "/") || strings.ContainsAny(o.ContextPath, "?#\\\x00\r\n") || len(o.ContextPath) > 256 {
		return o, ErrInvalid
	}
	o.ContextPath = strings.TrimRight(o.ContextPath, "/")
	if o.ContextPath == "" {
		o.ContextPath = "/"
	}
	if !validEngineText(o.NamespaceID, 255) || strings.ContainsAny(o.NamespaceID, "*/?\\ ") {
		return o, ErrInvalid
	}
	return o, nil
}
