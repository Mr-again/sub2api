package admin

import (
	"github.com/Wei-Shaw/sub2api/internal/pkg/adminaccess"
	"github.com/Wei-Shaw/sub2api/internal/pkg/response"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
	"strings"
)

func (h *AccountHandler) Feishu(c *gin.Context) {
	ctx := c.Request.Context()
	if adminaccess.RestrictedFromContext(ctx) != nil {
		response.Error(c, 403, "Full admin access required")
		return
	}
	s := h.accountTestService.Feishu()
	if s == nil {
		response.Error(c, 503, "通知服务未就绪")
		return
	}
	var out any
	var err error
	switch {
	case strings.HasSuffix(c.FullPath(), "/preview"):
		var draft struct {
			OpenAIOAuth bool
			Weights     map[string]float64
		}
		if c.Request.ContentLength == 0 {
			out, err = s.Preview(ctx)
		} else {
			if c.ShouldBindJSON(&draft) != nil {
				response.BadRequest(c, "预览配置格式无效")
				return
			}
			cfg, e := s.Settings(ctx)
			if e != nil {
				response.InternalError(c, "配置读取失败")
				return
			}
			rule := cfg.Config
			rule.Enabled = false
			rule.OpenAIOAuth = draft.OpenAIOAuth
			rule.Weights = draft.Weights
			if e = rule.Validate(); e != nil {
				response.BadRequest(c, e.Error())
				return
			}
			report, e := s.Report(ctx, rule)
			out, err = report.Text(), e
		}
	case strings.HasSuffix(c.FullPath(), "/test"):
		if err = s.Test(ctx); err != nil {
			response.BadRequest(c, err.Error())
			return
		}
	default:
		if c.Request.Method == "PUT" {
			var req struct {
				Config      service.FeishuConfig
				ClearSecret bool
			}
			if c.ShouldBindJSON(&req) != nil {
				response.BadRequest(c, "设置格式无效")
				return
			}
			if err = s.Save(ctx, req.Config, req.ClearSecret); err != nil {
				response.BadRequest(c, err.Error())
				return
			}
		}
		out, err = s.Settings(ctx)
	}
	if err != nil {
		response.InternalError(c, "飞书通知操作失败")
		return
	}
	response.Success(c, out)
}
