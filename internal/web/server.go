// Package web serves the embedded management console and its authenticated API.
package web

import (
	"bytes"
	"context"
	"embed"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net"
	"net/http"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/rs/zerolog"

	"github.com/AyakuraYuki/balancescope/internal/config"
	"github.com/AyakuraYuki/balancescope/internal/secrets"
	"github.com/AyakuraYuki/balancescope/internal/settings"
	"github.com/AyakuraYuki/balancescope/internal/store"
)

//go:embed static/*
var assets embed.FS

type console struct {
	cfg      config.Config
	db       *store.Store
	cipher   *secrets.Cipher
	settings *settings.Manager
}

func newRouter(cfg config.Config, db *store.Store, cipher *secrets.Cipher, runtimeSettings *settings.Manager) (*gin.Engine, error) {
	auth, err := NewAuth(cfg.Web)
	if err != nil {
		return nil, err
	}
	router := gin.New()
	if err := router.SetTrustedProxies(nil); err != nil {
		return nil, err
	}
	router.Use(gin.CustomRecoveryWithWriter(io.Discard, func(c *gin.Context, _ any) {
		c.AbortWithStatusJSON(http.StatusInternalServerError, gin.H{"error": "服务暂时不可用"})
	}))
	auth.Register(router)

	// Vite 构建产物：index.html 位于根目录，带哈希的脚本与样式位于 chunks/ 子目录，
	// 因此整棵目录树通过 /assets/ 提供，而不是逐个注册顶层文件。
	files, err := fs.Sub(assets, "static")
	if err != nil {
		return nil, err
	}
	router.StaticFS("/assets", http.FS(files))
	index, err := fs.ReadFile(files, "index.html")
	if err != nil {
		return nil, err
	}
	serveIndex := func(c *gin.Context) {
		// FileServer 会把 /index.html 规范化到 ./；根路径不能经过这一重定向。
		http.ServeContent(c.Writer, c.Request, "index.html", time.Time{}, bytes.NewReader(index))
	}
	router.GET("/", serveIndex)
	router.HEAD("/", serveIndex)
	api := router.Group("/api", auth.Require(), func(c *gin.Context) {
		ctx, cancel := context.WithTimeout(c.Request.Context(), 25*time.Second)
		defer cancel()
		c.Request = c.Request.WithContext(ctx)
		c.Next()
	})
	app := &console{
		cfg:      cfg,
		db:       db,
		cipher:   cipher,
		settings: runtimeSettings,
	}
	api.GET("/overview", app.overview)
	api.POST("/accounts", app.addAccount)
	api.PATCH("/accounts/:id", app.updateAccount)
	api.PUT("/accounts/:id/monitoring", app.changeAccountMonitoring)
	api.DELETE("/accounts/:id", app.archiveAccount)
	api.POST("/accounts/:id/merge", app.mergeAccount)
	api.POST("/accounts/:id/keys", app.addKey)
	api.PATCH("/keys/:id", app.changeKeyRemark)
	api.PUT("/keys/:id/enabled", app.changeKeyMonitoring)
	api.POST("/keys/:id/move", app.moveKey)
	api.DELETE("/keys/:id", app.archiveKey)
	api.GET("/consumption", app.consumption)
	api.GET("/consumption.csv", app.consumption)
	api.GET("/settings/monitor", app.monitorSettings)
	api.PUT("/settings/monitor", app.saveMonitorSettings)
	api.DELETE("/settings/monitor", app.clearMonitorSettings)
	api.GET("/settings/webhook", app.webhook)
	api.PUT("/settings/webhook", app.setWebhook)
	api.DELETE("/settings/webhook", app.clearWebhook)
	return router, nil
}

// Run shares the monitor's database and lifetime; public TLS is terminated by the reverse proxy.
func Run(ctx context.Context, cfg config.Config, db *store.Store, cipher *secrets.Cipher, runtimeSettings *settings.Manager, logger *zerolog.Logger) error {
	gin.SetMode(gin.ReleaseMode)
	router, err := newRouter(cfg, db, cipher, runtimeSettings)
	if err != nil {
		return err
	}
	listener, err := (&net.ListenConfig{}).Listen(ctx, "tcp", cfg.Web.Listen)
	if err != nil {
		return fmt.Errorf("管理界面监听失败: %w", err)
	}
	server := &http.Server{
		Handler:           router,
		ReadHeaderTimeout: 5 * time.Second,
		ReadTimeout:       15 * time.Second,
		WriteTimeout:      35 * time.Second,
		IdleTimeout:       75 * time.Second,
		MaxHeaderBytes:    32 << 10,
		BaseContext:       func(net.Listener) context.Context { return ctx },
	}
	done := make(chan struct{})
	stopShutdown := context.AfterFunc(ctx, func() {
		defer close(done)
		shutdown, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		if err := server.Shutdown(shutdown); err != nil {
			_ = server.Close()
		}
	})
	logger.Info().Str("listen", listener.Addr().String()).Msg("管理界面已启动")
	err = server.Serve(listener)
	if !stopShutdown() {
		<-done
	}
	if !errors.Is(err, http.ErrServerClosed) {
		return err
	}
	return nil
}
