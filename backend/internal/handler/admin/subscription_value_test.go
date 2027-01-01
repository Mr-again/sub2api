//go:build unit

package admin

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/Wei-Shaw/sub2api/internal/pkg/adminaccess"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

func TestSubscriptionValueScope(t *testing.T) {
	h := new(AccountHandler)
	for _, method := range []string{http.MethodGet, http.MethodPut, http.MethodPost} {
		w := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(w)
		req := httptest.NewRequest(method, "/", nil)
		c.Request = req.WithContext(adminaccess.WithPrincipal(req.Context(), &adminaccess.Principal{}))
		h.SubscriptionValue(c)
		require.Equal(t, http.StatusForbidden, w.Code)
	}
}
