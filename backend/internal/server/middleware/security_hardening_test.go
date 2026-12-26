package middleware

import (
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
	"github.com/golang-jwt/jwt/v5"
	"github.com/stretchr/testify/require"
)

func TestJWTAuthRejectsMissingOrInvalidIssuedAt(t *testing.T) {
	gin.SetMode(gin.TestMode)
	secret := "test-jwt-secret-must-be-at-least-32-bytes-long!"
	cfg := &config.Config{
		JWT: config.JWTConfig{
			Secret:     secret,
			ExpireHour: 24,
		},
	}
	authSvc := service.NewAuthService(nil, nil, nil, nil, cfg, nil, nil, nil, nil, nil, nil, nil, nil)

	sign := func(iat *jwt.NumericDate) string {
		claims := &service.JWTClaims{
			UserID:       1,
			Email:        "user@example.com",
			Role:         service.RoleUser,
			TokenVersion: 1,
			RegisteredClaims: jwt.RegisteredClaims{
				IssuedAt:  iat,
				ExpiresAt: jwt.NewNumericDate(time.Now().Add(time.Hour)),
			},
		}
		tok := jwt.NewWithClaims(jwt.SigningMethodHS256, claims)
		signed, err := tok.SignedString([]byte(secret))
		require.NoError(t, err)
		return signed
	}

	cases := map[string]*jwt.NumericDate{
		"nil_iat":      nil,
		"zero_iat":     jwt.NewNumericDate(time.Unix(0, 0)),
		"negative_iat": jwt.NewNumericDate(time.Unix(-10, 0)),
	}

	mw := jwtAuth(authSvc, nil, nil, nil, nil)
	for name, iat := range cases {
		t.Run(name, func(t *testing.T) {
			w := httptest.NewRecorder()
			c, _ := gin.CreateTestContext(w)
			c.Request = httptest.NewRequest(http.MethodGet, "/api/v1/user/profile", nil)
			c.Request.Header.Set("Authorization", "Bearer "+sign(iat))

			mw(c)
			require.True(t, c.IsAborted())
			require.Equal(t, http.StatusUnauthorized, w.Code)
			require.Contains(t, w.Body.String(), "INVALID_TOKEN")
		})
	}
}

func TestAdminAuthRejectsMissingIssuedAt(t *testing.T) {
	gin.SetMode(gin.TestMode)
	secret := "test-jwt-secret-must-be-at-least-32-bytes-long!"
	cfg := &config.Config{
		JWT: config.JWTConfig{
			Secret:     secret,
			ExpireHour: 24,
		},
	}
	authSvc := service.NewAuthService(nil, nil, nil, nil, cfg, nil, nil, nil, nil, nil, nil, nil, nil)

	claims := &service.JWTClaims{
		UserID: 1,
		Email:  "admin@example.com",
		Role:   service.RoleAdmin,
		RegisteredClaims: jwt.RegisteredClaims{
			ExpiresAt: jwt.NewNumericDate(time.Now().Add(time.Hour)),
		},
	}
	signed, err := jwt.NewWithClaims(jwt.SigningMethodHS256, claims).SignedString([]byte(secret))
	require.NoError(t, err)

	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	c.Request = httptest.NewRequest(http.MethodGet, "/api/v1/admin/users", nil)

	ok := validateJWTForAdmin(c, signed, authSvc, nil, nil, nil)
	require.False(t, ok)
	require.Equal(t, http.StatusUnauthorized, w.Code)
	require.Contains(t, w.Body.String(), "INVALID_TOKEN")
}

func TestSecurityHeadersPanelAPICompactCSPAndFrameOriginAllowlist(t *testing.T) {
	t.Run("panel_api_emits_compact_csp_and_permissions_policy", func(t *testing.T) {
		mw := SecurityHeaders(config.CSPConfig{Enabled: true, Policy: "default-src 'self'"}, nil)
		w := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(w)
		c.Request = httptest.NewRequest(http.MethodGet, "/api/v1/user/profile", nil)

		mw(c)

		require.Equal(t, compactAPICSPHeader, w.Header().Get("Content-Security-Policy"))
		require.Equal(t, baselinePermissionsPolicy, w.Header().Get("Permissions-Policy"))
		require.Empty(t, GetNonceFromContext(c))
	})

	t.Run("csp_allowed_frame_origins_filters_and_blocks_none", func(t *testing.T) {
		t.Setenv(CSPAllowedFrameOriginsEnv, "https://allowed.example.com")
		mw := SecurityHeaders(
			config.CSPConfig{Enabled: true, Policy: "default-src 'self'"},
			func() []string { return []string{"https://allowed.example.com", "https://evil.example.com"} },
		)
		w := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(w)
		c.Request = httptest.NewRequest(http.MethodGet, "/", nil)
		mw(c)
		csp := w.Header().Get("Content-Security-Policy")
		require.Contains(t, csp, "https://allowed.example.com")
		require.NotContains(t, csp, "https://evil.example.com")

		t.Setenv(CSPAllowedFrameOriginsEnv, "none")
		mwNone := SecurityHeaders(
			config.CSPConfig{Enabled: true, Policy: "default-src 'self'"},
			func() []string { return []string{"https://allowed.example.com"} },
		)
		w2 := httptest.NewRecorder()
		c2, _ := gin.CreateTestContext(w2)
		c2.Request = httptest.NewRequest(http.MethodGet, "/", nil)
		mwNone(c2)
		require.NotContains(t, w2.Header().Get("Content-Security-Policy"), "https://allowed.example.com")
	})

	t.Run("strip_nonce_placeholder_never_emits_unsafe_inline", func(t *testing.T) {
		stripped := stripCSPNoncePlaceholder("default-src 'self'; script-src 'self' __CSP_NONCE__ https://example.com; style-src __CSP_NONCE__")
		require.NotContains(t, stripped, "'unsafe-inline'")
		require.NotContains(t, stripped, NonceTemplate)
		require.Contains(t, stripped, "script-src 'self' https://example.com")
		require.Contains(t, stripped, "style-src 'none'")
	})
}
