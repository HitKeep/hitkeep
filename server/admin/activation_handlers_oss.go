//go:build !billing

package admin

import "net/http"

func (h *handler) writeCloudSetupReport(w http.ResponseWriter, r *http.Request) {
	http.NotFound(w, r)
}
