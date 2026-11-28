package web

import (
	"embed"
	"errors"
	"net/http"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"go.uber.org/zap"

	"vrec/internal/account"
	"vrec/internal/repository"
)

//go:embed index.html app.js style.css fonts/*
var assets embed.FS

// RegisterAppearance makes the workbench stylesheet and font available to another local interface.
func RegisterAppearance(mux *http.ServeMux) {
	files := http.FileServerFS(assets)
	mux.Handle("GET /style.css", files)
	mux.Handle("GET /fonts/noto-serif-sc-heading.woff2", files)
}

const cookieName = "vrec_session"

type Routes struct {
	accounts     *account.Store
	orders       *repository.OrderRepository
	log          *zap.Logger
	secureCookie bool
	loginSlots   chan struct{}
	UploadOrigin string
}

func New(accounts *account.Store, orders *repository.OrderRepository, log *zap.Logger, secureCookie bool) *Routes {
	return &Routes{accounts: accounts, orders: orders, log: log, secureCookie: secureCookie, loginSlots: make(chan struct{}, 4)}
}

func (r *Routes) Register(router *gin.Engine) {
	for _, entry := range []struct{ url, file, contentType string }{
		{"/", "index.html", "text/html; charset=utf-8"},
		{"/app.js", "app.js", "text/javascript; charset=utf-8"},
		{"/style.css", "style.css", "text/css; charset=utf-8"},
		{"/fonts/noto-serif-sc-heading.woff2", "fonts/noto-serif-sc-heading.woff2", "font/woff2"},
		{"/fonts/OFL-NotoSerifSC.txt", "fonts/OFL-NotoSerifSC.txt", "text/plain; charset=utf-8"},
	} {
		router.GET(entry.url, func(c *gin.Context) {
			body, err := assets.ReadFile(entry.file)
			if err != nil {
				c.Status(http.StatusInternalServerError)
				return
			}
			policy := "default-src 'self'; base-uri 'none'; frame-ancestors 'none'; form-action 'self'"
			if r.UploadOrigin != "" {
				policy += "; connect-src 'self' " + r.UploadOrigin
			}
			c.Header("Content-Security-Policy", policy)
			c.Header("X-Content-Type-Options", "nosniff")
			c.Header("Cache-Control", "no-cache")
			c.Data(http.StatusOK, entry.contentType, body)
		})
	}
	router.POST("/auth/login", r.login)
}

func (r *Routes) RegisterPrivate(group *gin.RouterGroup) {
	group.GET("/auth/session", func(c *gin.Context) {
		c.JSON(http.StatusOK, gin.H{"user": currentUser(c)})
	})
	group.POST("/auth/logout", func(c *gin.Context) {
		token, _ := c.Cookie(cookieName)
		if err := r.accounts.Logout(c.Request.Context(), token); err != nil {
			r.fail(c, err)
			return
		}
		r.setCookie(c, "", -1)
		c.Status(http.StatusNoContent)
	})
}

func (r *Routes) login(c *gin.Context) {
	c.Header("Cache-Control", "no-store")
	if c.ContentType() != "application/json" {
		c.AbortWithStatus(http.StatusUnsupportedMediaType)
		return
	}
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, 4096)
	var credentials struct {
		Username string `json:"username"`
		Password string `json:"password"`
	}
	if err := c.ShouldBindJSON(&credentials); err != nil {
		c.AbortWithStatus(http.StatusBadRequest)
		return
	}
	select {
	case r.loginSlots <- struct{}{}:
		defer func() { <-r.loginSlots }()
	default:
		c.AbortWithStatus(http.StatusTooManyRequests)
		return
	}
	token, err := r.accounts.Login(c.Request.Context(), credentials.Username, credentials.Password)
	if errors.Is(err, account.ErrInvalidLogin) {
		c.AbortWithStatus(http.StatusUnauthorized)
		return
	}
	if err != nil {
		r.fail(c, err)
		return
	}
	if previous, err := c.Cookie(cookieName); err == nil {
		if err := r.accounts.Logout(c.Request.Context(), previous); err != nil {
			r.log.Warn("revoke previous session", zap.Error(err))
		}
	}
	r.setCookie(c, token, int(account.Lifetime.Seconds()))
	c.Status(http.StatusNoContent)
}

func (r *Routes) setCookie(c *gin.Context, value string, maxAge int) {
	http.SetCookie(c.Writer, &http.Cookie{
		Name: cookieName, Value: value, MaxAge: maxAge, Path: "/",
		HttpOnly: true, Secure: r.secureCookie || c.Request.TLS != nil, SameSite: http.SameSiteStrictMode,
	})
}

func (r *Routes) RequireSession(c *gin.Context) {
	c.Header("Cache-Control", "no-store")
	token, err := c.Cookie(cookieName)
	if err != nil {
		c.AbortWithStatus(http.StatusUnauthorized)
		return
	}
	user, err := r.accounts.Session(c.Request.Context(), token)
	if errors.Is(err, account.ErrInvalidLogin) {
		if c.Request.Method == http.MethodGet && c.FullPath() == "/auth/session" {
			r.setCookie(c, "", -1)
		}
		c.AbortWithStatus(http.StatusUnauthorized)
		return
	}
	if err != nil {
		r.fail(c, err)
		return
	}
	c.Set("vrec.account", user)
	c.Next()
}

func currentUser(c *gin.Context) account.User {
	user, _ := c.Get("vrec.account")
	return user.(account.User)
}

func UserID(c *gin.Context) int64 { return currentUser(c).ID }

func (r *Routes) RequireOrder(c *gin.Context) {
	orderNo, err := uuid.Parse(c.Param("order_no"))
	if err != nil {
		c.AbortWithStatus(http.StatusNotFound)
		return
	}
	owned, err := r.orders.IsOwnedBy(c.Request.Context(), orderNo.String(), UserID(c))
	if err != nil {
		r.fail(c, err)
		return
	}
	if !owned {
		c.AbortWithStatus(http.StatusNotFound)
		return
	}
	c.Next()
}

func (r *Routes) fail(c *gin.Context, err error) {
	r.log.Error("web request failed", zap.Error(err))
	c.AbortWithStatus(http.StatusInternalServerError)
}
