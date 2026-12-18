package user

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"hitkeep/config"
	json "hitkeep/jsonapi"
	"hitkeep/server/shared"
)

func TestGetCurrentIP(t *testing.T) {
	t.Parallel()
	h := &handler{ctx: &shared.Context{Config: &config.Config{}}}
	for _, tc := range []struct{ remote, ip, cidr string }{
		{"203.0.113.44:12345", "203.0.113.44", "203.0.113.44/32"},
		{"[2001:db8::44]:12345", "2001:db8::44", "2001:db8::44/128"},
		{"[::ffff:203.0.113.44]:12345", "203.0.113.44", "203.0.113.44/32"},
	} {
		req := httptest.NewRequest(http.MethodGet, "/api/user/current-ip", nil)
		req.RemoteAddr = tc.remote
		req.Header.Set("X-Forwarded-For", "8.8.8.8")
		req.Header.Set("CF-Connecting-IP", "8.8.8.8")
		w := httptest.NewRecorder()
		h.handleGetCurrentIP().ServeHTTP(w, req)
		if w.Code != http.StatusOK {
			t.Fatalf("%s: status %d: %s", tc.remote, w.Code, w.Body)
		}

		var got struct {
			IP   string `json:"ip"`
			CIDR string `json:"cidr"`
		}
		if err := json.UnmarshalRead(w.Body, &got); err != nil {
			t.Fatalf("%s: decode response: %v", tc.remote, err)
		}
		if got.IP != tc.ip || got.CIDR != tc.cidr {
			t.Errorf("%s: got %+v, want %s and %s", tc.remote, got, tc.ip, tc.cidr)
		}
	}
}
