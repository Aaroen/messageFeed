package handler

import (
	"context"
	"net/http"
	"time"

	"messagefeed/internal/service"

	"github.com/gin-gonic/gin"
)

func registerKeenableSettingsRoutes(router *gin.RouterGroup, settings *service.KeenableService) {
	if settings == nil {
		return
	}
	group := router.Group("/keenable/settings", func(c *gin.Context) {
		c.Header("Cache-Control", "no-store")
		c.Next()
	})
	group.GET("", func(c *gin.Context) {
		auth := currentAuth(c)
		if auth.User.ID < 1 {
			Error(c, http.StatusUnauthorized, http.StatusUnauthorized, "authentication required")
			return
		}
		result, err := settings.GetSettings(c.Request.Context(), auth.User.ID)
		if err != nil {
			RenderError(c, err, "load Keenable settings failed")
			return
		}
		Success(c, result)
	})
	group.PUT("", func(c *gin.Context) {
		auth := currentAuth(c)
		if auth.User.ID < 1 {
			Error(c, http.StatusUnauthorized, http.StatusUnauthorized, "authentication required")
			return
		}
		var input service.UpdateKeenableSettingsInput
		if !bindKeenableSettingsJSON(c, &input) {
			return
		}
		ctx, cancel := context.WithTimeout(c.Request.Context(), 20*time.Second)
		defer cancel()
		result, err := settings.UpdateSettings(ctx, auth.User.ID, input)
		if err != nil {
			RenderError(c, err, "save Keenable settings failed")
			return
		}
		Success(c, result)
	})
}

func bindKeenableSettingsJSON(c *gin.Context, dst any) bool {
	if c.ContentType() != "application/json" {
		Error(c, http.StatusUnsupportedMediaType, http.StatusUnsupportedMediaType, "application/json required")
		return false
	}
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, 16384)
	if err := c.ShouldBindJSON(dst); err != nil {
		Error(c, http.StatusBadRequest, http.StatusBadRequest, "invalid request body")
		return false
	}
	return true
}
