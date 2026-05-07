package proxy

import (
	"encoding/json"
	"net/http"
	"strings"
)

// HandleAnthropicMessages handles POST /v1/messages and POST /v1/messages/count_tokens.
func HandleAnthropicMessages(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		WriteError(w, VendorAnthropic, http.StatusMethodNotAllowed, AnthErrInvalidRequest, "Method not allowed", "", "")
		return
	}

	body, err := readBody(r)
	if err != nil {
		WriteError(w, VendorAnthropic, http.StatusBadRequest, AnthErrInvalidRequest,
			"Failed to read request body: "+err.Error(), "", "")
		return
	}

	var probe struct {
		Model string `json:"model"`
	}
	if err := json.Unmarshal(body, &probe); err != nil {
		WriteError(w, VendorAnthropic, http.StatusBadRequest, AnthErrInvalidRequest, "Invalid JSON body.", "", "")
		return
	}
	if probe.Model == "" {
		WriteError(w, VendorAnthropic, http.StatusBadRequest, AnthErrInvalidRequest,
			"Missing required field 'model'.", "", "")
		return
	}
	if !IsAnthropicAllowed(probe.Model) {
		WriteError(w, VendorAnthropic, http.StatusBadRequest, AnthErrInvalidRequest,
			"Unsupported model '"+probe.Model+"'. Use a Claude model on /v1/messages.", "", "")
		return
	}

	upstreamPath := "/user/v5/llm/anthropic/v1/messages"
	if strings.HasSuffix(r.URL.Path, "/count_tokens") {
		upstreamPath = "/user/v5/llm/anthropic/v1/messages/count_tokens"
	}

	Forward(w, r, ForwardOptions{
		UpstreamPath: upstreamPath,
		Vendor:       VendorAnthropic,
	}, body)
}
