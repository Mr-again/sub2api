package admin

import (
	"errors"
	"strings"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/pkg/adminaccess"
	"github.com/Wei-Shaw/sub2api/internal/pkg/response"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
)

func (h *AccountHandler) SubscriptionValue(c *gin.Context) {
	ctx := c.Request.Context()
	if adminaccess.RestrictedFromContext(ctx) != nil {
		response.Error(c, 403, "Full admin access required")
		return
	}
	v := h.accountTestService.SubscriptionValue()
	if v == nil {
		response.Error(c, 503, "测算服务未启动")
		return
	}
	var out any
	var err error
	switch {
	case strings.HasSuffix(c.FullPath(), "/dashboard/subscription-api-value"):
		cfg, e := v.Config(ctx)
		err = e
		if e == nil {
			loc, _ := time.LoadLocation(cfg.Zone)
			date, e := time.ParseInLocation(time.DateOnly, c.DefaultQuery("end_date", time.Now().In(loc).Format(time.DateOnly)), loc)
			if e != nil {
				response.BadRequest(c, "日期无效")
				return
			}
			out, err = v.Report(ctx, cfg, date)
		}
	case c.Request.Method == "PUT":
		var cfg service.ValueConfig
		if c.ShouldBindJSON(&cfg) != nil {
			response.BadRequest(c, "请检查数字和配置格式")
			return
		}
		if e := cfg.Validate(); e != nil {
			response.BadRequest(c, e.Error())
			return
		}
		err = v.Save(ctx, cfg)
	case c.Request.Method == "POST":
		err = v.Action(ctx, strings.HasSuffix(c.FullPath(), "/run"))
	}
	if err == nil && out == nil {
		out, err = v.Board(ctx)
	}
	if errors.Is(err, service.ErrValueConflict) {
		response.Error(c, 409, err.Error())
		return
	}
	if err != nil {
		_ = c.Error(err)
		response.InternalError(c, "测算服务操作失败")
		return
	}
	response.Success(c, out)
}
