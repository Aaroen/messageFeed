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

	user := router.Group("/settings/slack", func(c *gin.Context) {
		c.Header("Cache-Control", "no-store")
		c.Next()
	})
	user.GET("", func(c *gin.Context) {
		userID, ok := currentSlackSettingsUserID(c)
		if !ok {
			return
		}
		result, err := settings.StatusForUser(c.Request.Context(), userID)
		if err != nil {
			RenderError(c, err, "load Slack settings failed")
			return
		}
		Success(c, result)
	})
	user.PUT("", func(c *gin.Context) {
		userID, ok := currentSlackSettingsUserID(c)
		if !ok {
			return
		}
		var input service.SlackSettingsInput
		if !bindSlackSettingsJSON(c, &input) {
			return
		}
		ctx, cancel := context.WithTimeout(c.Request.Context(), 20*time.Second)
		defer cancel()
		result, err := settings.SaveForUser(ctx, userID, input)
		if err != nil {
			RenderError(c, err, "save Slack settings failed")
			return
		}
		Success(c, result)
	})
	user.DELETE("", func(c *gin.Context) {
		userID, ok := currentSlackSettingsUserID(c)
		if !ok {
			return
		}
		if err := settings.DeleteForUser(c.Request.Context(), userID); err != nil {
			RenderError(c, err, "delete Slack settings failed")
			return
		}
		result, err := settings.StatusForUser(c.Request.Context(), userID)
		if err != nil {
			RenderError(c, err, "load Slack settings failed")
			return
		}
		Success(c, result)
	})
	user.POST("/test", func(c *gin.Context) {
		userID, ok := currentSlackSettingsUserID(c)
		if !ok {
			return
		}
		ctx, cancel := context.WithTimeout(c.Request.Context(), 20*time.Second)
		defer cancel()
		result, err := settings.TestForUser(ctx, userID)
		if err != nil {
			RenderError(c, err, "test Slack connection failed")
			return
		}
		Success(c, result)
	})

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
		auth := currentAuth(c)
		result, err := settings.StatusForUser(c.Request.Context(), auth.User.ID)
		if err != nil {
			RenderError(c, err, "load Slack settings failed")
			return
		}
		Success(c, result)
	})
	admin.POST("", func(c *gin.Context) {
		auth := currentAuth(c)
		var input service.SlackSettingsInput
		if !bindSlackSettingsJSON(c, &input) {
			return
		}
		ctx, cancel := context.WithTimeout(c.Request.Context(), 20*time.Second)
		defer cancel()
		result, err := settings.SaveForUser(ctx, auth.User.ID, input)
		if err != nil {
			RenderError(c, err, "save Slack settings failed")
			return
		}
		Success(c, result)
	})
}

func currentSlackSettingsUserID(c *gin.Context) (int64, bool) {
	auth := currentAuth(c)
	if auth.User.ID < 1 {
		Error(c, http.StatusUnauthorized, http.StatusUnauthorized, "authentication required")
		return 0, false
	}
	return auth.User.ID, true
}

func bindSlackSettingsJSON(c *gin.Context, dst any) bool {
	if c.ContentType() != "application/json" {
		Error(c, http.StatusUnsupportedMediaType, http.StatusUnsupportedMediaType, "application/json required")
		return false
	}
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, 4096)
	if err := c.ShouldBindJSON(dst); err != nil {
		Error(c, http.StatusBadRequest, http.StatusBadRequest, "invalid request body")
		return false
	}
	return true
}
