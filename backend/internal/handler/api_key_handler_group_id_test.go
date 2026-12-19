package handler

import (
	"bytes"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/Wei-Shaw/sub2api/internal/server/middleware"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

func TestAPIKeyHandlerRejectsNonPositiveGroupID(t *testing.T) {
	gin.SetMode(gin.TestMode)
	h := NewAPIKeyHandler(nil)
	router := gin.New()
	authMW := func(c *gin.Context) {
		c.Set(string(middleware.ContextKeyUser), middleware.AuthSubject{UserID: 7})
		c.Next()
	}
	router.POST("/keys", authMW, h.Create)
	router.PUT("/keys/:id", authMW, h.Update)

	for _, tc := range []struct {
		name   string
		method string
		path   string
		body   string
	}{
		{"create zero", http.MethodPost, "/keys", `{"name":"k","group_id":0}`},
		{"create negative", http.MethodPost, "/keys", `{"name":"k","group_id":-1}`},
		{"update zero", http.MethodPut, "/keys/123", `{"group_id":0}`},
		{"update negative", http.MethodPut, "/keys/123", `{"group_id":-5}`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			w := httptest.NewRecorder()
			req := httptest.NewRequest(tc.method, tc.path, bytes.NewBufferString(tc.body))
			req.Header.Set("Content-Type", "application/json")
			router.ServeHTTP(w, req)
			require.Equal(t, http.StatusBadRequest, w.Code, "body=%s resp=%s", tc.body, w.Body.String())
			require.Contains(t, w.Body.String(), "API_KEY_GROUP_ID_INVALID")
		})
	}
}
