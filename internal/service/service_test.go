package service

import (
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/golang-jwt/jwt/v5"
	"renderpdf/internal/db"
)

func TestRenderOptions(t *testing.T) {
	gin.SetMode(gin.TestMode)
	for _, tc := range []struct {
		q                             string
		batch, async, upload, invalid bool
	}{
		{"", false, false, false, false},
		{"?output=url", false, false, true, false},
		{"?async=true", false, true, true, false},
		{"?sync=false", false, true, true, false},
		{"?sync=true&async=false", false, false, false, false},
		{"?sync=true&async=true", false, false, false, true},
		{"?async=true&output=binary", false, false, false, true},
		{"?output=other", false, false, false, true},
		{"", true, true, true, false},
		{"?async=false", true, false, false, true},
	} {
		c, _ := gin.CreateTestContext(httptest.NewRecorder())
		c.Request = httptest.NewRequest("POST", "/render"+tc.q, nil)
		async, upload, err := options(c, tc.batch)
		if tc.invalid != (err != nil) || !tc.invalid && (async != tc.async || upload != tc.upload) {
			t.Errorf("options %s: %v %v %v", tc.q, async, upload, err)
		}
	}
}

func TestQuotaMonthUTC(t *testing.T) {
	instant := time.Date(2026, time.January, 1, 1, 0, 0, 0, time.FixedZone("EET", 7200))
	start, end := month(instant)
	if start.Format("2006-01") != "2025-12" || end.Format("2006-01") != "2026-01" || end.Location() != time.UTC {
		t.Fatal(start, end)
	}
}

func TestDashboardJWT(t *testing.T) {
	gin.SetMode(gin.TestMode)
	a := App{jwtKey: []byte(strings.Repeat("k", 32))}
	s := gin.New()
	s.GET("/private", a.admin, func(c *gin.Context) { c.Status(204) })
	for _, tc := range []struct {
		subject string
		exp     time.Duration
		expect  int
	}{
		{db.AdminWorkspace.String(), time.Hour, 204},
		{db.AdminWorkspace.String(), -time.Hour, 401},
		{"other", time.Hour, 401},
	} {
		token, err := jwt.NewWithClaims(jwt.SigningMethodHS256, jwt.RegisteredClaims{Subject: tc.subject, Issuer: "renderpdf", ExpiresAt: jwt.NewNumericDate(time.Now().Add(tc.exp))}).SignedString(a.jwtKey)
		if err != nil {
			t.Fatal(err)
		}
		req := httptest.NewRequest("GET", "/private", nil)
		req.Header.Set("Authorization", "Bearer "+token)
		rec := httptest.NewRecorder()
		s.ServeHTTP(rec, req)
		if rec.Code != tc.expect {
			t.Errorf("got %d want %d", rec.Code, tc.expect)
		}
	}
}
