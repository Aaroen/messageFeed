package handler

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/gin-gonic/gin"
)

func TestRequireBrowserFetchOriginBlocksCrossSiteWrite(t *testing.T) {
	gin.SetMode(gin.TestMode)
	allowed := []string{"https://aroen.eu.cc"}

	router := gin.New()
	router.Use(requireBrowserFetchOrigin(allowed))
	router.POST("/api/v1/sources", func(c *gin.Context) {
		c.JSON(http.StatusOK, gin.H{"status": "ok"})
	})

	cases := []struct {
		name   string
		site   string
		origin string
		want   int
	}{
		{name: "cross-site untrusted origin", site: "cross-site", origin: "https://evil.example", want: http.StatusForbidden},
		{name: "cross-site allowed origin", site: "cross-site", origin: "https://aroen.eu.cc", want: http.StatusOK},
		{name: "no fetch metadata", want: http.StatusOK},
		{name: "same-origin without origin", site: "same-origin", want: http.StatusOK},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			recorder := httptest.NewRecorder()
			request := httptest.NewRequest(http.MethodPost, "https://api.aroen.eu.cc/api/v1/sources", nil)
			request.Host = "api.aroen.eu.cc"
			if tc.site != "" {
				request.Header.Set("Sec-Fetch-Site", tc.site)
			}
			if tc.origin != "" {
				request.Header.Set("Origin", tc.origin)
			}
			router.ServeHTTP(recorder, request)
			if recorder.Code != tc.want {
				t.Fatalf("status code = %d, want %d", recorder.Code, tc.want)
			}
		})
	}
}

func TestIsAllowedBrowserFetch(t *testing.T) {
	gin.SetMode(gin.TestMode)
	allowed := []string{"https://aroen.eu.cc", "http://localhost:5173"}

	cases := []struct {
		name   string
		host   string
		site   string
		origin string
		want   bool
	}{
		{name: "same-origin without origin", host: "api.aroen.eu.cc", site: "same-origin", want: true},
		{name: "same-site with trusted origin", host: "api.aroen.eu.cc", site: "same-site", origin: "https://aroen.eu.cc", want: true},
		{name: "same-site with untrusted origin", host: "api.aroen.eu.cc", site: "same-site", origin: "https://evil.example", want: false},
		{name: "same-site without origin", host: "api.aroen.eu.cc", site: "same-site", want: false},
		{name: "cross-site with untrusted origin", host: "api.aroen.eu.cc", site: "cross-site", origin: "https://evil.example", want: false},
		{name: "cross-site with localhost dev origin", host: "localhost:60001", site: "cross-site", origin: "http://localhost:5173", want: true},
		{name: "same host origin", host: "api.aroen.eu.cc", site: "same-origin", origin: "https://api.aroen.eu.cc", want: true},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			rec := httptest.NewRecorder()
			c, _ := gin.CreateTestContext(rec)
			req := httptest.NewRequest(http.MethodGet, "https://"+tc.host+"/api/v1/community/wechat", nil)
			req.Host = tc.host
			if tc.site != "" {
				req.Header.Set("Sec-Fetch-Site", tc.site)
			}
			if tc.origin != "" {
				req.Header.Set("Origin", tc.origin)
			}
			c.Request = req
			if got := isAllowedBrowserFetch(c, allowed); got != tc.want {
				t.Fatalf("isAllowedBrowserFetch() = %v, want %v", got, tc.want)
			}
		})
	}
}
