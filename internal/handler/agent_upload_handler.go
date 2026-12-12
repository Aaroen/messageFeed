package handler

import (
	"context"
	"net/http"

	"messagefeed/internal/service"

	"github.com/gin-gonic/gin"
)

type agentUploadService interface {
	OpenAgentUpload(ctx context.Context, auth service.CurrentAuth, filename string) ([]byte, string, error)
}

type agentUploadHandler struct {
	service agentUploadService
}

func registerAgentUploadRoutes(router *gin.RouterGroup, uploadService agentUploadService) {
	handler := agentUploadHandler{service: uploadService}
	agent := router.Group("/agent")
	agent.GET("/uploads/:filename", handler.read)
}

func (h agentUploadHandler) read(c *gin.Context) {
	if h.service == nil {
		Error(c, http.StatusServiceUnavailable, http.StatusServiceUnavailable, "agent upload service unavailable")
		return
	}
	payload, mimeType, err := h.service.OpenAgentUpload(c.Request.Context(), currentAuth(c), c.Param("filename"))
	if err != nil {
		RenderError(c, err, "read agent upload failed")
		return
	}
	c.Header("Cache-Control", "private, max-age=86400")
	c.Data(http.StatusOK, mimeType, payload)
}
