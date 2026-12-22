package api

import (
	"net/http"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/rpbox/server/internal/middleware"
)

func (s *Server) trafficReport(c *gin.Context) {
	c.Header("Cache-Control", "no-store")
	c.JSON(http.StatusOK, s.trafficGuard.Report())
}

func (s *Server) blockTrafficIP(c *gin.Context) {
	ip := middleware.CanonicalIP(c.Param("ip"))
	if ip == "" || ip == middleware.CanonicalIP(c.ClientIP()) {
		c.JSON(http.StatusBadRequest, gin.H{"error": "不能封禁当前地址或无效地址"})
		return
	}
	var req struct {
		Minutes int `json:"minutes" binding:"required,min=1,max=43200"`
	}
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "封禁时间必须在 1 到 43200 分钟之间"})
		return
	}
	s.changeTrafficBlock(c, ip, req.Minutes)
}

func (s *Server) unblockTrafficIP(c *gin.Context) {
	ip := middleware.CanonicalIP(c.Param("ip"))
	if ip == "" {
		c.JSON(http.StatusBadRequest, gin.H{"error": "无效的 IP 地址"})
		return
	}
	s.changeTrafficBlock(c, ip, 0)
}

func (s *Server) changeTrafficBlock(c *gin.Context, ip string, minutes int) {
	action := "traffic_block"
	if minutes == 0 {
		action = "traffic_unblock"
	}
	err := s.trafficGuard.SetBlock(ip, time.Duration(minutes)*time.Minute)
	logAdminAction(c, action, "ip", 0, ip, map[string]any{"minutes": minutes, "saved": err == nil})
	if err != nil {
		c.JSON(http.StatusServiceUnavailable, gin.H{"error": "未能保存设置，请核对当前黑名单"})
		return
	}
	c.JSON(http.StatusOK, gin.H{"ip": ip, "minutes": minutes, "blocked": minutes > 0})
}
