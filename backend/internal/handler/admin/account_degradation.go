package admin

import (
	"errors"
	"net/http"
	"strconv"
	"strings"

	"github.com/Wei-Shaw/sub2api/internal/pkg/adminaccess"
	"github.com/Wei-Shaw/sub2api/internal/pkg/response"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
)

// These operations affect the entire account pool, not a single delegated scope.
func (h *AccountHandler) Degradation(c *gin.Context) {
	ctx := c.Request.Context()
	if adminaccess.RestrictedFromContext(ctx) != nil {
		response.Error(c, http.StatusForbidden, "Full admin access required")
		return
	}
	m := h.accountTestService.DegradationMonitor()
	if m == nil {
		response.Error(c, 503, "Monitor not initialized")
		return
	}
	var out any
	var err error
	switch path := c.FullPath(); {
	case strings.HasSuffix(path, "/settings"):
		if c.Request.Method == http.MethodPut {
			var cfg service.DegradationConfig
			if c.ShouldBindJSON(&cfg) != nil {
				response.BadRequest(c, "Invalid settings")
				return
			}
			if e := cfg.Validate(); e != nil {
				response.BadRequest(c, e.Error())
				return
			}
			err = m.Configure(ctx, cfg)
		}
		out = gin.H{"config": m.Config(), "defaults": service.DefaultDegradationConfig()}
	case strings.HasSuffix(path, "/board"):
		out, err = m.Board(ctx)
	default:
		id, e := strconv.ParseInt(c.Param("id"), 10, 64)
		if e != nil || id <= 0 {
			response.BadRequest(c, "Invalid account ID")
			return
		}
		if c.Request.Method == http.MethodGet {
			out, err = m.History(ctx, id)
		} else {
			err = m.Action(ctx, id, strings.HasSuffix(path, "/release"))
			out = gin.H{"success": err == nil}
		}
	}
	if errors.Is(err, service.ErrDegradationAction) {
		response.Error(c, 409, err.Error())
		return
	}
	if err != nil {
		_ = c.Error(err)
		response.InternalError(c, "Monitor operation failed")
		return
	}
	response.Success(c, out)
}
