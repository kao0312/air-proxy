package proxy

import (
	"encoding/json"
	"net/http"
)

// HandleXAI handles POST /xai/v1/responses.
func HandleXAI(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		WriteError(w, VendorOpenAI, http.StatusMethodNotAllowed, OAIErrInvalidRequest, "Method not allowed", "", "")
		return
	}

	body, err := readBody(r)
	if err != nil {
		WriteError(w, VendorOpenAI, http.StatusBadRequest, OAIErrInvalidRequest,
			"Failed to read request body: "+err.Error(), "", "")
		return
	}

	var probe struct {
		Model string `json:"model"`
	}
	if err := json.Unmarshal(body, &probe); err != nil {
		WriteError(w, VendorOpenAI, http.StatusBadRequest, OAIErrInvalidRequest, "Invalid JSON body.", "", "")
		return
	}
	if probe.Model == "" {
		WriteError(w, VendorOpenAI, http.StatusBadRequest, OAIErrInvalidRequest,
			"Missing required parameter 'model'.", "model", "missing_required_parameter")
		return
	}
	if !IsXAIAllowed(probe.Model) {
		WriteError(w, VendorOpenAI, http.StatusBadRequest, OAIErrInvalidRequest,
			"Unsupported model '"+probe.Model+"' for /xai/v1/responses.", "model", "model_not_found")
		return
	}

	Forward(w, r, ForwardOptions{
		UpstreamPath: "/user/v5/llm/xai/v1/responses",
		Vendor:       VendorOpenAI,
	}, body)
}
