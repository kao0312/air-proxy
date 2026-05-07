package proxy

import (
	"encoding/json"
	"net/http"
)

// Vendor styles for error responses.
type ErrVendor int

const (
	VendorAnthropic ErrVendor = iota
	VendorOpenAI
	VendorGoogle
)

// Anthropic error type strings.
const (
	AnthErrInvalidRequest = "invalid_request_error"
	AnthErrAuthentication = "authentication_error"
	AnthErrPermission     = "permission_error"
	AnthErrNotFound       = "not_found_error"
	AnthErrRateLimit      = "rate_limit_error"
	AnthErrAPI            = "api_error"
	AnthErrOverloaded     = "overloaded_error"
)

// OpenAI error type strings.
const (
	OAIErrInvalidRequest = "invalid_request_error"
	OAIErrAuthentication = "authentication_error"
	OAIErrPermission     = "permission_error"
	OAIErrNotFound       = "not_found_error"
	OAIErrRateLimit      = "rate_limit_error"
	OAIErrAPI            = "api_error"
)

var httpToGoogleStatus = map[int]string{
	400: "INVALID_ARGUMENT",
	401: "UNAUTHENTICATED",
	403: "PERMISSION_DENIED",
	404: "NOT_FOUND",
	429: "RESOURCE_EXHAUSTED",
	451: "PERMISSION_DENIED",
	500: "INTERNAL",
	502: "INTERNAL",
	503: "UNAVAILABLE",
	504: "DEADLINE_EXCEEDED",
}

// WriteError writes a vendor-styled JSON error to w.
//
// errType is interpreted per vendor (use the constants above).
// param/code are optional and only used by the OpenAI schema.
func WriteError(w http.ResponseWriter, vendor ErrVendor, status int, errType, message string, param, code string) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)

	switch vendor {
	case VendorAnthropic:
		_ = json.NewEncoder(w).Encode(map[string]interface{}{
			"type": "error",
			"error": map[string]interface{}{
				"type":    errType,
				"message": message,
			},
		})

	case VendorOpenAI:
		body := map[string]interface{}{
			"message": message,
			"type":    errType,
		}
		if param != "" {
			body["param"] = param
		}
		if code != "" {
			body["code"] = code
		}
		_ = json.NewEncoder(w).Encode(map[string]interface{}{"error": body})

	case VendorGoogle:
		gs, ok := httpToGoogleStatus[status]
		if !ok {
			gs = "INTERNAL"
		}
		_ = json.NewEncoder(w).Encode(map[string]interface{}{
			"error": map[string]interface{}{
				"code":    status,
				"message": message,
				"status":  gs,
			},
		})
	}
}
