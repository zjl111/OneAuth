package router

import (
	"fmt"
	"net/http"
	"time"

	"github.com/gin-contrib/cors"
	"github.com/gin-gonic/gin"

	"sso-server/internal/config"
	"sso-server/internal/handler"
	"sso-server/internal/middleware"
	"sso-server/internal/oauth"
	"sso-server/internal/service"
)

type Handlers struct {
	OAuth           *handler.OAuthHandler
	Auth            *handler.AuthHandler
	User            *handler.UserHandler
	App             *handler.AppHandler
	Dashboard       *handler.DashboardHandler
	Portal          *handler.PortalHandler
	Department      *handler.DepartmentHandler
	Role            *handler.RoleHandler
	Log             *handler.LogHandler
	Config          *handler.ConfigHandler
	Access          *handler.AccessHandler
	Monitor         *handler.MonitorHandler
	Status          *handler.StatusHandler
	Site            *handler.SiteHandler
	Session         *handler.SessionHandler
	UserGroup       *handler.UserGroupHandler
	LoginRule       *handler.LoginRuleHandler
	WeCom           *handler.WeComHandler
	DirectorySync   *handler.DirectorySyncHandler
	CAS             *handler.CASHandler
	SAML            *handler.SAMLHandler
	AccountRecovery *handler.AccountRecoveryHandler
}

func Setup(cfg *config.Config, ts *oauth.TokenService, userSvc *service.UserService, h *Handlers) *gin.Engine {
	if cfg.App.Environment == "production" {
		gin.SetMode(gin.ReleaseMode)
	}
	r := gin.New()
	// 未配置可信代理时传入 nil，保持 gin 默认（信任所有代理），与引入该配置前的行为一致。
	// 注意：不能传空切片 []string{}——gin 会把"空切片"解释为不信任任何代理，
	// 导致 ClientIP() 退化为反向代理地址（所有登录 IP 变成 nginx 容器 IP）。
	if len(cfg.App.TrustedProxies) == 0 {
		_ = r.SetTrustedProxies(nil)
	} else if err := r.SetTrustedProxies(cfg.App.TrustedProxies); err != nil {
		panic(fmt.Sprintf("invalid app.trusted_proxies: %v", err))
	}
	r.Use(gin.Recovery())
	r.Use(gin.Logger())
	r.Use(middleware.RequestID())
	r.Use(middleware.SecurityHeaders())

	// CORS
	corsCfg := cors.Config{
		AllowOrigins:     cfg.CORS.AllowedOrigins,
		AllowMethods:     []string{"GET", "POST", "PUT", "DELETE", "PATCH", "OPTIONS"},
		AllowHeaders:     []string{"Origin", "Content-Type", "Accept", "Authorization", "X-Request-ID", "X-User-Action"},
		ExposeHeaders:    []string{"X-Request-ID"},
		AllowCredentials: cfg.CORS.AllowCredentials,
		MaxAge:           12 * time.Hour,
	}
	if len(corsCfg.AllowOrigins) == 0 {
		corsCfg.AllowAllOrigins = true
		corsCfg.AllowCredentials = false
	}
	r.Use(cors.New(corsCfg))

	// health
	r.GET("/api/v1/health", func(c *gin.Context) {
		c.JSON(http.StatusOK, gin.H{"status": "ok", "time": time.Now()})
	})

	// 静态资源（用户上传的 logo 等）
	r.Static("/uploads", "./data/uploads")

	// OIDC 公共端点
	r.GET("/.well-known/openid-configuration", h.OAuth.Discovery)
	r.GET("/oauth/jwks.json", h.OAuth.JWKS)

	// CAS 2.0/3.0 协议端点
	if h.CAS != nil {
		casGroup := r.Group("/cas")
		{
			casGroup.GET("/login", h.CAS.Login)
			casGroup.GET("/logout", h.CAS.Logout)
			casGroup.GET("/serviceValidate", h.CAS.ServiceValidate)
			casGroup.GET("/proxyValidate", h.CAS.ServiceValidate) // V2 别名
			casGroup.GET("/p3/serviceValidate", h.CAS.P3ServiceValidate)
			casGroup.GET("/p3/proxyValidate", h.CAS.P3ServiceValidate) // V3 别名
		}
		// Some CAS clients join endpoint paths to the configured server URL as
		// a URL reference. If that URL is "https://host/cas" (without a trailing
		// slash), joining "login" can drop the /cas path and request /login.
		// Keep root-level aliases for those clients while retaining /cas/* as
		// the canonical endpoints.
		r.GET("/login", h.CAS.Login)
		r.GET("/logout", h.CAS.Logout)
		r.GET("/serviceValidate", h.CAS.ServiceValidate)
		r.GET("/proxyValidate", h.CAS.ServiceValidate)
		r.GET("/p3/serviceValidate", h.CAS.P3ServiceValidate)
		r.GET("/p3/proxyValidate", h.CAS.P3ServiceValidate)
	}

	// SAML 2.0 IdP 协议端点
	if h.SAML != nil {
		samlGroup := r.Group("/saml")
		{
			samlGroup.GET("/metadata", h.SAML.Metadata)
			samlGroup.GET("/sso", h.SAML.SSO)
			samlGroup.POST("/sso", h.SAML.SSO)
			samlGroup.GET("/slo", h.SAML.SLO)
			samlGroup.POST("/slo", h.SAML.SLO)
		}
	}

	// OAuth2 端点
	oauthGroup := r.Group("/oauth")
	{
		oauthGroup.GET("/authorize", h.OAuth.Authorize)
		oauthGroup.POST("/authorize", h.OAuth.Authorize)
		oauthGroup.GET("/token", h.OAuth.Token)
		oauthGroup.POST("/token", h.OAuth.Token)
		oauthGroup.GET("/userinfo", h.OAuth.UserInfo)
		oauthGroup.POST("/userinfo", h.OAuth.UserInfo)
		oauthGroup.POST("/revoke", h.OAuth.Revoke)
		oauthGroup.GET("/end_session", h.OAuth.EndSession)
		oauthGroup.POST("/end_session", h.OAuth.EndSession)
		// 企业微信扫码登录入口（前端按钮点击 → 跳企微 → 回调）
		if h.WeCom != nil {
			oauthGroup.GET("/wecom/login", h.WeCom.Login)
			// 企业微信内置浏览器"点击应用 → 自动登录"入口（OAuth2 网页授权，与扫码独立，不影响扫码）
			oauthGroup.GET("/wecom/authorize", h.WeCom.Authorize)
			oauthGroup.GET("/wecom/callback", h.WeCom.Callback)
		}
	}

	api := r.Group("/api/v1")

	// 公开端点（登录、刷新、站点品牌）
	api.GET("/site", h.Site.Info)
	if h.WeCom != nil {
		api.GET("/auth/wecom/status", h.WeCom.Status)
		api.GET("/auth/wecom/qr-config", h.WeCom.QRConfig)
	}
	api.POST("/auth/login", h.Auth.Login)
	api.POST("/auth/sso-session", middleware.JWTAuth(ts, userSvc), h.Auth.SyncSSOSession)
	api.POST("/auth/logout", h.Auth.Logout)
	api.POST("/auth/refresh", h.Auth.Refresh)
	api.POST("/auth/forgot-password", h.Auth.ForgotPassword)
	api.GET("/auth/reset-password/verify", h.Auth.VerifyResetToken)
	api.POST("/auth/reset-password", h.Auth.ResetPassword)
	// 用户导入模板（无敏感数据，公开下载，避免前端 a 标签下载没法带 Authorization）
	api.GET("/users/import/template", h.User.ImportTemplate)
	// captcha 公共端点（登录前/登录中调用，无需鉴权）
	api.GET("/auth/captcha/challenge", h.Auth.CaptchaChallenge)
	api.POST("/auth/captcha/verify", h.Auth.CaptchaVerify)
	api.GET("/auth/captcha/status", h.Auth.CaptchaStatus)

	// 状态页公开 API
	statusGroup := r.Group("/api/status")
	{
		statusGroup.GET("/overview", h.Status.Overview)
		statusGroup.GET("/apps/:client_id/timeline", h.Status.Timeline)
		statusGroup.GET("/apps/:client_id/windows", h.Status.Windows)
	}

	// 需要登录
	authed := api.Group("")
	authed.Use(middleware.JWTAuth(ts, userSvc))
	authed.Use(middleware.TouchActivity(h.Auth.Store))
	authed.Use(middleware.Audit(h.Log.Repo))
	{
		authed.GET("/auth/profile", h.Auth.Profile)
		authed.POST("/auth/activity", h.Auth.Activity)
		authed.PUT("/auth/profile", h.Auth.UpdateProfile)
		authed.POST("/auth/avatar", h.Auth.UploadAvatar)
		authed.POST("/auth/change-password", h.Auth.ChangePassword)
		// 个人企业微信绑定（自服务：当前登录用户绑定/解绑自己的企微账号）
		authed.GET("/profile/wecom", h.WeCom.GetWeComBindingSelf)
		authed.PUT("/profile/wecom", h.WeCom.BindWeComSelf)

		// 普通用户门户
		authed.GET("/portal/apps", h.Portal.Apps)
	}

	// 管理后台 API
	admin := api.Group("")
	admin.Use(middleware.JWTAuth(ts, userSvc))
	admin.Use(middleware.RequireStaff())
	admin.Use(middleware.TouchActivity(h.Auth.Store))
	admin.Use(middleware.Audit(h.Log.Repo))
	{
		// 用户管理
		admin.GET("/users", h.User.List)
		admin.POST("/users", h.User.Create)
		admin.GET("/users/:id", h.User.Detail)
		admin.PUT("/users/:id", h.User.Update)
		admin.DELETE("/users/:id", h.User.Delete)
		admin.POST("/users/batch-delete", h.User.BatchDelete)
		admin.POST("/users/:id/reset-password", h.User.ResetPassword)
		admin.POST("/users/:id/lock", h.User.Lock)
		admin.PUT("/users/:id/roles", h.User.SetRoles)
		admin.PUT("/users/:id/groups", h.User.SetGroups)
		admin.POST("/users/:id/avatar", h.User.UploadAvatar)
		// 企微账号绑定/解绑（管理端手动绑定，userid 空=解绑）
		if h.WeCom != nil {
			admin.GET("/users/:id/wecom", h.WeCom.GetWeComBinding)
			admin.PUT("/users/:id/wecom", h.WeCom.BindWeCom)
			admin.POST("/wecom/verify", h.WeCom.Verify)
		}
		// 批量导入：上传 csv/xlsx
		admin.POST("/users/import", h.User.ImportUsers)
		admin.POST("/users/import/update-existing", h.User.ImportUpdateExisting)

		// 用户组
		admin.GET("/user-groups", h.UserGroup.List)
		admin.POST("/user-groups", h.UserGroup.Create)
		admin.PUT("/user-groups/:id", h.UserGroup.Update)
		admin.DELETE("/user-groups/:id", h.UserGroup.Delete)
		admin.GET("/user-groups/:id/members", h.UserGroup.Members)
		admin.PUT("/user-groups/:id/members", h.UserGroup.SetMembers)

		// 部门
		admin.GET("/departments/tree", h.Department.Tree)
		admin.GET("/departments", h.Department.List)
		admin.POST("/departments", h.Department.Create)
		admin.PUT("/departments/:id", h.Department.Update)
		admin.POST("/departments/:id/move", h.Department.Move)
		admin.DELETE("/departments/:id", h.Department.Delete)

		// 角色与权限
		admin.GET("/roles", h.Role.List)
		admin.POST("/roles", h.Role.Create)
		admin.PUT("/roles/:id", h.Role.Update)
		admin.DELETE("/roles/:id", h.Role.Delete)
		admin.PUT("/roles/:id/permissions", h.Role.SetPermissions)
		admin.GET("/permissions/tree", h.Role.PermissionTree)

		// 应用管理
		admin.GET("/apps", h.App.List)
		admin.GET("/apps/categories", h.App.Categories)
		admin.POST("/apps", h.App.Create)
		admin.GET("/apps/:id", h.App.Detail)
		admin.PUT("/apps/:id", h.App.Update)
		admin.POST("/apps/batch-update", h.App.BatchUpdate)
		admin.DELETE("/apps/:id", h.App.Delete)
		admin.POST("/apps/batch-delete", h.App.BatchDelete)
		admin.POST("/apps/:id/rotate-secret", h.App.RotateSecret)
		admin.POST("/apps/:id/toggle-status", h.App.ToggleStatus)
		admin.POST("/apps/sort", h.App.BatchSort)
		// SAML：粘贴/上传 SP metadata URL 或 XML，返回前端要回填的字段
		if h.SAML != nil {
			admin.POST("/apps/saml/parse-metadata", h.SAML.ParseMetadata)
		}

		// 仪表盘
		admin.GET("/dashboard/stats", h.Dashboard.Stats)
		admin.GET("/dashboard/login-trends", h.Dashboard.LoginTrends)
		admin.GET("/dashboard/app-distribution", h.Dashboard.AppDistribution)
		admin.GET("/dashboard/recent-operations", h.Dashboard.RecentOperations)
		admin.GET("/dashboard/login-methods", h.Dashboard.LoginMethods)
		admin.GET("/dashboard/region-top10", h.Dashboard.RegionTop10)
		admin.GET("/dashboard/hourly-trends", h.Dashboard.HourlyTrends)
		admin.GET("/dashboard/security-alerts", h.Dashboard.SecurityAlerts)
		admin.GET("/dashboard/top-users", h.Dashboard.TopLoginUsers)

		// 日志
		admin.GET("/logs/login", h.Log.Login)
		admin.GET("/logs/operation", h.Log.Operation)
		admin.GET("/logs/access", h.Log.Access)

		// 配置
		admin.GET("/configs", h.Config.List)
		admin.PUT("/configs", h.Config.Set)
		admin.POST("/configs/upload-logo", h.Config.UploadLogo)
		admin.POST("/configs/upload-image", h.Config.UploadImage)
		admin.POST("/configs/test-smtp", h.Config.TestSMTP)
		admin.POST("/configs/test-ldap", h.Config.TestLDAP)
		admin.GET("/configs/:category", h.Config.ByCategory)
		admin.GET("/dictionaries", h.Config.ListDict)
		admin.POST("/dictionaries", h.Config.CreateDict)
		admin.PUT("/dictionaries/:id", h.Config.UpdateDict)
		admin.DELETE("/dictionaries/:id", h.Config.DeleteDict)

		// 第三方通讯录同步
		if h.DirectorySync != nil {
			admin.GET("/directory-sync/config", h.DirectorySync.Config)
			admin.PUT("/directory-sync/config", h.DirectorySync.SaveConfig)
			admin.GET("/directory-sync/departments", h.DirectorySync.Departments)
			admin.POST("/directory-sync/preview", h.DirectorySync.Preview)
			admin.GET("/directory-sync/user-import-preview", h.DirectorySync.UserImportPreview)
			admin.POST("/directory-sync/run", h.DirectorySync.Run)
			admin.POST("/directory-sync/sync-users", h.DirectorySync.SyncUsers)
			admin.POST("/directory-sync/pull", h.DirectorySync.Pull)
			admin.POST("/directory-sync/import", h.DirectorySync.ImportUsers)
			admin.POST("/directory-sync/buffer/edit-field", h.DirectorySync.EditBufferField)
			admin.POST("/directory-sync/buffer/resolve-conflict", h.DirectorySync.ResolveBufferConflict)
			admin.POST("/directory-sync/reset-departments", h.DirectorySync.ResetDepartments)
			admin.GET("/directory-sync/logs", h.DirectorySync.Logs)
		}

		// 访问控制
		admin.GET("/access/ip", h.Access.List)
		admin.POST("/access/ip", h.Access.Create)
		admin.DELETE("/access/ip/:id", h.Access.Delete)
		// 用户登录控制规则
		admin.GET("/access/login-rules", h.LoginRule.List)
		admin.POST("/access/login-rules", h.LoginRule.Create)
		admin.PUT("/access/login-rules/:id", h.LoginRule.Update)
		admin.DELETE("/access/login-rules/:id", h.LoginRule.Delete)
		admin.POST("/access/login-rules/batch-delete", h.LoginRule.BatchDelete)
		admin.POST("/access/login-rules/:id/toggle", h.LoginRule.Toggle)

		// 监控
		admin.GET("/monitor/apps", h.Monitor.List)
		admin.GET("/monitor/apps/:client_id", h.Monitor.Get)
		admin.PUT("/monitor/apps/:client_id/config", h.Monitor.Update)
		admin.POST("/monitor/apps/:client_id/probe", h.Monitor.Probe)
		admin.POST("/monitor/apps/:client_id/maintenance", h.Monitor.SetMaintenance)
		admin.DELETE("/monitor/apps/:client_id", h.Monitor.Delete)
		admin.POST("/monitor/apps/batch-delete", h.Monitor.BatchDelete)
		admin.POST("/monitor/apps/sync", h.Monitor.Sync)
		admin.GET("/monitor/apps/:client_id/incidents", h.Monitor.Incidents)
		admin.GET("/monitor/global", h.Monitor.Global)

		// 在线会话
		admin.GET("/sessions", h.Session.List)
		admin.GET("/sessions/count", h.Session.Count)
		admin.DELETE("/sessions/:sid", h.Session.Kick)

		// 账号回收 - 规则 CRUD
		admin.GET("/account-recovery", h.AccountRecovery.List)
		admin.POST("/account-recovery", h.AccountRecovery.Create)
		admin.GET("/account-recovery/rules/:id", h.AccountRecovery.Get)
		admin.PUT("/account-recovery/rules/:id", h.AccountRecovery.Update)
		admin.DELETE("/account-recovery/rules/:id", h.AccountRecovery.Delete)
		admin.POST("/account-recovery/rules/:id/toggle", h.AccountRecovery.Toggle)
		admin.POST("/account-recovery/rules/:id/test", h.AccountRecovery.TestRun)
		// 账号回收 - 对账看板
		admin.GET("/account-recovery/reconciliation", h.AccountRecovery.ListReconciliation)
		admin.GET("/account-recovery/reconciliation/stats", h.AccountRecovery.ReconciliationStats)
		admin.POST("/account-recovery/reconciliation/run", h.AccountRecovery.RunReconciliation)
		admin.POST("/account-recovery/reconciliation/batch-cleanup", h.AccountRecovery.BatchCleanup)
		admin.POST("/account-recovery/reconciliation/batch-disable", h.AccountRecovery.BatchDisableUser)
		admin.POST("/account-recovery/reconciliation/batch-delete", h.AccountRecovery.BatchDeleteUser)
		// 账号回收 - 日志
		admin.GET("/account-recovery/logs", h.AccountRecovery.ListLogs)
		admin.GET("/account-recovery/logs/:id", h.AccountRecovery.GetLog)
		admin.GET("/account-recovery/logs/retention", h.AccountRecovery.GetRetentionConfig)
		admin.POST("/account-recovery/logs/retention", h.AccountRecovery.SetRetentionConfig)
		admin.POST("/account-recovery/logs/cleanup", h.AccountRecovery.CleanupLogs)
	}

	return r
}
