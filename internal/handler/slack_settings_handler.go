package handler

import (
	"context"
	"net/http"
	"time"

	"messagefeed/internal/domain"
	"messagefeed/internal/service"

	"github.com/gin-gonic/gin"
)

func registerSlackSettingsRoutes(router *gin.RouterGroup, settings *service.SlackSettingsService) {
	if settings == nil {
		return
	}
	admin := router.Group("/admin/config/slack", func(c *gin.Context) {
		auth := currentAuth(c)
		if auth.User.ID < 1 || auth.User.Role != domain.UserRoleOwner {
			Error(c, http.StatusForbidden, http.StatusForbidden, "owner role required")
			c.Abort()
			return
		}
		c.Header("Cache-Control", "no-store")
		c.Next()
	})
	admin.GET("", func(c *gin.Context) {
		result, err := settings.Status(c.Request.Context())
		if err != nil {
			RenderError(c, err, "load Slack settings failed")
			return
		}
		Success(c, result)
	})
	admin.POST("", func(c *gin.Context) {
		if c.ContentType() != "application/json" {
			Error(c, http.StatusUnsupportedMediaType, http.StatusUnsupportedMediaType, "application/json required")
			return
		}
		c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, 4096)
		var input service.SlackSettingsInput
		if err := c.ShouldBindJSON(&input); err != nil {
			Error(c, http.StatusBadRequest, http.StatusBadRequest, "invalid request body")
			return
		}
		ctx, cancel := context.WithTimeout(c.Request.Context(), 20*time.Second)
		defer cancel()
		result, err := settings.Save(ctx, input)
		if err != nil {
			RenderError(c, err, "save Slack settings failed")
			return
		}
		Success(c, result)
	})
}
