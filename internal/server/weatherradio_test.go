package server

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestWeatherRadioUsesBundledData(t *testing.T) {
	h := newTestServer(t)
	for _, tc := range []struct{ path, want string }{
		{"/api/weather-radio", `"code":"008013","name":"Boulder","state":"CO"`},
		{"/api/guides", `"available":true,"link":"#/radio?kind=weather\u0026same=1"`},
		{"/", `<script src="/weatherradio.js"></script>`},
		{"/weatherradio.js", "function mountRadioWeather"},
	} {
		w := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodGet, "http://127.0.0.1"+tc.path, nil)
		req.RemoteAddr = "127.0.0.1:5000"
		h.ServeHTTP(w, req)
		if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), tc.want) {
			t.Errorf("%s returned %d or is missing %q", tc.path, w.Code, tc.want)
		}
	}
}
