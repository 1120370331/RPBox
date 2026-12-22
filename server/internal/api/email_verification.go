package api

import (
	"errors"
	"math"
	"net/http"
	"strconv"

	"github.com/gin-gonic/gin"
	"github.com/rpbox/server/internal/database"
	"github.com/rpbox/server/internal/middleware"
	"github.com/rpbox/server/internal/model"
	"github.com/rpbox/server/internal/service"
	"github.com/rpbox/server/pkg/email"
	"github.com/rpbox/server/pkg/validator"
	"gorm.io/gorm"
)

type verificationMailer interface {
	SendVerificationCode(to, code string) error
}

// SendCodeRequest is shared by registration, email binding and password recovery.
type SendCodeRequest struct {
	Email         string `json:"email" binding:"required,max=254,email"`
	CaptchaID     string `json:"captcha_id"`
	CaptchaAnswer string `json:"captcha_answer"`
}

func (s *Server) emailCaptcha(c *gin.Context) {
	c.Header("Cache-Control", "no-store")
	if !s.cfg.MailGuard.CaptchaRequired {
		c.JSON(http.StatusOK, service.EmailChallenge{})
		return
	}
	var req struct {
		Email   string `json:"email" binding:"required,max=254,email"`
		Purpose string `json:"purpose" binding:"required,oneof=verify reset"`
		Format  string `json:"format" binding:"omitempty,oneof=image audio"`
		Lang    string `json:"lang" binding:"omitempty,oneof=zh en"`
	}
	if err := c.ShouldBindJSON(&req); err != nil || !email.ValidateEmail(req.Email) {
		c.JSON(http.StatusBadRequest, gin.H{"error": "请检查邮箱及验证参数"})
		return
	}
	ip := middleware.CanonicalIP(c.ClientIP())
	if ip == "" {
		c.AbortWithStatus(http.StatusBadRequest)
		return
	}
	challenge, err := s.verificationService.NewEmailChallenge(c.Request.Context(), req.Email, req.Purpose, ip, req.Format, req.Lang)
	if err != nil {
		c.JSON(http.StatusServiceUnavailable, gin.H{"error": "人机验证暂不可用，请稍后再试"})
		return
	}
	c.JSON(http.StatusOK, challenge)
}

func (s *Server) sendVerificationCode(c *gin.Context) { s.sendEmailCode(c, service.CaptchaVerify) }
func (s *Server) forgotPassword(c *gin.Context)       { s.sendEmailCode(c, service.CaptchaReset) }

func (s *Server) sendEmailCode(c *gin.Context, purpose string) {
	c.Header("Cache-Control", "no-store")
	var req SendCodeRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": validator.TranslateError(err)})
		return
	}
	if !email.ValidateEmail(req.Email) {
		c.JSON(http.StatusBadRequest, gin.H{"error": "邮箱格式不正确"})
		return
	}
	ctx := c.Request.Context()
	ip := middleware.CanonicalIP(c.ClientIP())
	if ip == "" {
		c.AbortWithStatus(http.StatusBadRequest)
		return
	}
	if s.cfg.MailGuard.CaptchaRequired {
		if req.CaptchaID == "" {
			c.JSON(http.StatusPreconditionRequired, gin.H{"error": "请先完成人机验证，如未出现验证窗口请更新客户端"})
			return
		}
		ok, err := s.verificationService.ConsumeEmailChallenge(ctx, req.CaptchaID, req.Email, purpose, ip, req.CaptchaAnswer)
		if err != nil {
			c.JSON(http.StatusServiceUnavailable, gin.H{"error": "人机验证暂不可用，请稍后再试"})
			return
		}
		if !ok {
			c.JSON(http.StatusUnprocessableEntity, gin.H{"error": "人机验证错误或已过期，请重新验证"})
			return
		}
	}

	// Do not look up account existence or consume any SMTP quota before verification.
	var user model.User
	err := database.DB.WithContext(ctx).Select("id", "email_verified").Where("email = ?", req.Email).First(&user).Error
	if err != nil && !errors.Is(err, gorm.ErrRecordNotFound) {
		c.JSON(http.StatusServiceUnavailable, gin.H{"error": "暂时无法验证邮箱，请稍后再试"})
		return
	}
	if purpose == service.CaptchaReset && err != nil {
		c.JSON(http.StatusNotFound, gin.H{"error": "该邮箱未注册"})
		return
	}
	if purpose == service.CaptchaVerify && user.EmailVerified {
		c.JSON(http.StatusConflict, gin.H{"error": "该邮箱已被注册"})
		return
	}
	wait, err := s.verificationService.ReserveEmailSend(ctx, req.Email, ip, purpose, s.cfg.MailGuard)
	if err != nil {
		c.JSON(http.StatusServiceUnavailable, gin.H{"error": "检查发送频率失败，请稍后再试"})
		return
	}
	if wait > 0 {
		c.Header("Retry-After", strconv.Itoa(wait))
		minutes := int(math.Ceil(float64(wait) / 60))
		c.JSON(http.StatusTooManyRequests, gin.H{"error": "验证码发送频繁，请在 " + strconv.Itoa(minutes) + " 分钟后再试"})
		return
	}
	code, err := s.verificationService.GenerateCode()
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "生成验证码失败"})
		return
	}
	if err = s.verificationService.SaveCode(ctx, req.Email, code); err != nil {
		c.JSON(http.StatusServiceUnavailable, gin.H{"error": "保存验证码失败"})
		return
	}
	if err = s.emailClient.SendVerificationCode(req.Email, code); err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "发送邮件失败"})
		return
	}
	message := "验证码已发送到您的邮箱"
	if purpose == service.CaptchaReset {
		message = "重置密码验证码已发送到您的邮箱"
	}
	c.JSON(http.StatusOK, gin.H{"message": message})
}
