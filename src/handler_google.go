package proxy

import (
	"net/http"
	"net/url"
	"strings"
)

const googleVertexPrefix = "/user/v5/llm/google/v1/vertex/v1/projects/placeholder/locations/placeholder/publishers/google/models"

// HandleGoogle handles POST /v1beta/models/{model}:generateContent
// and  POST /v1beta/models/{model}:streamGenerateContent.
//
// The model id is taken from the URL path (Google's convention), not the body.
// {project} and {region} placeholders are filled with literal "placeholder" — the
// upstream ignores them and uses Grazie's own routing.
func HandleGoogle(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		WriteError(w, VendorGoogle, http.StatusMethodNotAllowed, "", "Method not allowed", "", "")
		return
	}

	// Path is "/v1beta/models/<model>:<action>". Strip prefix, split on ':'.
	path := strings.TrimPrefix(r.URL.Path, "/v1beta/models/")
	colon := strings.LastIndex(path, ":")
	if colon < 0 {
		WriteError(w, VendorGoogle, http.StatusNotFound, "", "Path must end with :generateContent or :streamGenerateContent", "", "")
		return
	}
	rawModel, action := path[:colon], path[colon+1:]
	model, err := url.PathUnescape(rawModel)
	if err != nil || model == "" {
		WriteError(w, VendorGoogle, http.StatusBadRequest, "", "Invalid model in URL path.", "", "")
		return
	}
	if action != "generateContent" && action != "streamGenerateContent" {
		WriteError(w, VendorGoogle, http.StatusNotFound, "", "Unsupported action ':"+action+"'", "", "")
		return
	}

	if !IsGoogleAllowed(model) {
		WriteError(w, VendorGoogle, http.StatusBadRequest, "",
			"Unsupported model '"+model+"' for Google generateContent.", "", "")
		return
	}

	body, err := readBody(r)
	if err != nil {
		WriteError(w, VendorGoogle, http.StatusBadRequest, "",
			"Failed to read request body: "+err.Error(), "", "")
		return
	}

	upstreamPath := googleVertexPrefix + "/" + url.PathEscape(model) + ":" + action
	Forward(w, r, ForwardOptions{
		UpstreamPath: upstreamPath,
		Vendor:       VendorGoogle,
	}, body)
}
