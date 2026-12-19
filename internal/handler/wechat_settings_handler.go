package handler

import (
	"context"
	"net/http"
	"strings"
	"time"

	"messagefeed/internal/domain"
	"messagefeed/internal/service"

	"github.com/gin-gonic/gin"
)

func registerWeChatSettingsRoutes(router *gin.RouterGroup, settings *service.WeChatSettingsService) {
	if settings == nil {
		return
	}

	admin := router.Group("/admin/config/wechat", func(c *gin.Context) {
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
		result, err := settings.UserStatus(c.Request.Context(), auth.User.ID)
		if err != nil {
			RenderError(c, err, "load WeChat iLink settings failed")
			return
		}
		Success(c, result)
	})

	admin.POST("/login/start", func(c *gin.Context) {
		auth := currentAuth(c)
		ctx, cancel := context.WithTimeout(c.Request.Context(), 20*time.Second)
		defer cancel()
		result, err := settings.StartLogin(ctx, auth.User.ID)
		if err != nil {
			RenderError(c, err, "start WeChat login failed")
			return
		}
		Success(c, result)
	})

	admin.GET("/login/status", func(c *gin.Context) {
		auth := currentAuth(c)
		ctx, cancel := context.WithTimeout(c.Request.Context(), 15*time.Second)
		defer cancel()
		result, err := settings.PollLoginStatus(ctx, auth.User.ID, strings.TrimSpace(c.Query("verify_code")))
		if err != nil {
			RenderError(c, err, "poll WeChat login status failed")
			return
		}
		Success(c, result)
	})

	admin.POST("/bind/open", func(c *gin.Context) {
		auth := currentAuth(c)
		result, err := settings.OpenBindWindow(c.Request.Context(), auth.User.ID)
		if err != nil {
			RenderError(c, err, "open WeChat bind window failed")
			return
		}
		Success(c, result)
	})

	admin.POST("/toggle", func(c *gin.Context) {
		auth := currentAuth(c)
		var input struct {
			Enabled bool `json:"enabled"`
		}
		if !bindWeChatAdminJSON(c, &input) {
			return
		}
		result, err := settings.SetEnabled(c.Request.Context(), auth.User.ID, input.Enabled)
		if err != nil {
			RenderError(c, err, "toggle WeChat channel failed")
			return
		}
		Success(c, result)
	})

	admin.POST("/contacts/approve", func(c *gin.Context) {
		auth := currentAuth(c)
		var input struct {
			ExternalUserID string `json:"external_user_id"`
			UserID         int64  `json:"user_id"`
		}
		if !bindWeChatAdminJSON(c, &input) {
			return
		}
		targetUserID := input.UserID
		if targetUserID < 1 {
			targetUserID = auth.User.ID
		}
		result, err := settings.ApproveContact(c.Request.Context(), input.ExternalUserID, targetUserID)
		if err != nil {
			RenderError(c, err, "approve WeChat contact failed")
			return
		}
		Success(c, result)
	})

	admin.POST("/contacts/revoke", func(c *gin.Context) {
		var input struct {
			ExternalUserID string `json:"external_user_id"`
		}
		if !bindWeChatAdminJSON(c, &input) {
			return
		}
		result, err := settings.RevokeContact(c.Request.Context(), input.ExternalUserID)
		if err != nil {
			RenderError(c, err, "revoke WeChat contact failed")
			return
		}
		Success(c, result)
	})

	admin.POST("/unbind", func(c *gin.Context) {
		auth := currentAuth(c)
		result, err := settings.UnbindUser(c.Request.Context(), auth.User.ID)
		if err != nil {
			RenderError(c, err, "unbind WeChat owner failed")
			return
		}
		Success(c, result)
	})

	admin.POST("/clear", func(c *gin.Context) {
		auth := currentAuth(c)
		result, err := settings.ClearLogin(c.Request.Context(), auth.User.ID)
		if err != nil {
			RenderError(c, err, "clear WeChat login failed")
			return
		}
		Success(c, result)
	})

	admin.POST("/test-push", func(c *gin.Context) {
		auth := currentAuth(c)
		var input struct {
			Message string `json:"message"`
		}
		if !bindWeChatAdminJSON(c, &input) {
			return
		}
		ctx, cancel := context.WithTimeout(c.Request.Context(), 20*time.Second)
		defer cancel()
		if err := settings.SendTestPush(ctx, auth.User.ID, input.Message); err != nil {
			RenderError(c, err, "send WeChat test push failed")
			return
		}
		Success(c, gin.H{"sent": true})
	})

	user := router.Group("/wechat", func(c *gin.Context) {
		c.Header("Cache-Control", "no-store")
		c.Next()
	})

	user.GET("/me", func(c *gin.Context) {
		auth := currentAuth(c)
		result, err := settings.UserStatus(c.Request.Context(), auth.User.ID)
		if err != nil {
			RenderError(c, err, "load WeChat user status failed")
			return
		}
		Success(c, result)
	})

	user.POST("/login/start", func(c *gin.Context) {
		auth := currentAuth(c)
		ctx, cancel := context.WithTimeout(c.Request.Context(), 20*time.Second)
		defer cancel()
		result, err := settings.StartLogin(ctx, auth.User.ID)
		if err != nil {
			RenderError(c, err, "start WeChat login failed")
			return
		}
		Success(c, result)
	})

	user.GET("/login/status", func(c *gin.Context) {
		auth := currentAuth(c)
		ctx, cancel := context.WithTimeout(c.Request.Context(), 15*time.Second)
		defer cancel()
		result, err := settings.PollLoginStatus(ctx, auth.User.ID, strings.TrimSpace(c.Query("verify_code")))
		if err != nil {
			RenderError(c, err, "poll WeChat login status failed")
			return
		}
		Success(c, result)
	})

	user.POST("/toggle", func(c *gin.Context) {
		auth := currentAuth(c)
		var input struct {
			Enabled bool `json:"enabled"`
		}
		if !bindWeChatAdminJSON(c, &input) {
			return
		}
		result, err := settings.SetEnabled(c.Request.Context(), auth.User.ID, input.Enabled)
		if err != nil {
			RenderError(c, err, "toggle WeChat channel failed")
			return
		}
		Success(c, result)
	})

	user.POST("/bind/open", func(c *gin.Context) {
		auth := currentAuth(c)
		result, err := settings.OpenBindWindow(c.Request.Context(), auth.User.ID)
		if err != nil {
			RenderError(c, err, "open WeChat bind window failed")
			return
		}
		Success(c, result)
	})

	user.POST("/unbind", func(c *gin.Context) {
		auth := currentAuth(c)
		result, err := settings.UnbindUser(c.Request.Context(), auth.User.ID)
		if err != nil {
			RenderError(c, err, "unbind WeChat failed")
			return
		}
		Success(c, result)
	})

	user.POST("/clear", func(c *gin.Context) {
		auth := currentAuth(c)
		result, err := settings.ClearLogin(c.Request.Context(), auth.User.ID)
		if err != nil {
			RenderError(c, err, "clear WeChat login failed")
			return
		}
		Success(c, result)
	})

	user.POST("/test-push", func(c *gin.Context) {
		auth := currentAuth(c)
		var input struct {
			Message string `json:"message"`
		}
		if !bindWeChatAdminJSON(c, &input) {
			return
		}
		ctx, cancel := context.WithTimeout(c.Request.Context(), 20*time.Second)
		defer cancel()
		if err := settings.SendTestPush(ctx, auth.User.ID, input.Message); err != nil {
			RenderError(c, err, "send WeChat user test push failed")
			return
		}
		Success(c, gin.H{"sent": true})
	})
}

func bindWeChatAdminJSON(c *gin.Context, dst any) bool {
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
