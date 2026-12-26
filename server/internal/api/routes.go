package api

import (
	"net/http"

	"github.com/gin-gonic/gin"
	"github.com/rpbox/server/internal/middleware"
)

func (s *Server) setupRoutes() {
	// 浏览器开发环境会先发 OPTIONS 预检；这里显式兜底，确保 CORS 中间件有机会返回 204。
	s.router.OPTIONS("/*path", func(c *gin.Context) {
		c.Status(http.StatusNoContent)
	})

	s.router.GET("/health", s.healthCheck)

	// 更新包下载。稳定版公开，测试版文件在 handler 内做资格校验。
	s.router.GET("/releases/*filepath", s.getReleaseFile)
	s.router.HEAD("/releases/*filepath", s.getReleaseFile)
	// 上传对象访问（本地或 OSS），统一处理 ETag、Range 与长缓存。
	s.router.GET("/uploads/*filepath", s.getUploadObject)
	// 表情包静态资源
	s.router.GET("/emotes/*filepath", s.getEmoteFile)
	s.router.HEAD("/emotes/*filepath", s.getEmoteFile)

	v1 := s.router.Group("/api/v1")
	v1.Use(middleware.RateLimit(s.cfg.RateLimit.API.RPS, s.cfg.RateLimit.API.Burst))
	{
		// 公开接口
		// Refreshing an image must not consume the login / verification attempt bucket.
		v1.POST("/auth/captcha", middleware.StrictRateLimit(0.2, 5), middleware.BodyLimit(4096), s.emailCaptcha)
		authPublic := v1.Group("/auth")
		authPublic.Use(
			middleware.StrictRateLimit(s.cfg.RateLimit.Auth.RPS, s.cfg.RateLimit.Auth.Burst),
			middleware.BodyLimit(authPublicBodyLimitBytes),
		)
		{
			authPublic.POST("/send-code", s.sendVerificationCode)
			authPublic.POST("/register", s.register)
			authPublic.POST("/login", s.login)
			authPublic.POST("/switch", s.switchLogin)
			authPublic.POST("/forgot-password", s.forgotPassword) // 发送重置密码验证码
			authPublic.POST("/reset-password", s.resetPassword)   // 重置密码
		}

		// 插件版本管理（公开）
		v1.GET("/addon/manifest", s.getAddonManifest)
		v1.GET("/addon/latest", s.getAddonLatest)
		v1.GET("/addon/trp3/latest", s.getTRP3Latest)
		v1.GET("/addon/trp3/download/:id", s.downloadTRP3Addon)
		v1.GET("/addon/download/:version", s.downloadAddon)

		// 公开剧情（无需登录）
		v1.GET("/public/stories/:code", s.getPublicStory)
		v1.GET("/public/music/playlists", s.listPublicStoryMusicPlaylists)
		v1.GET("/public/music/playlists/:code", s.getPublicStoryMusicPlaylist)

		// 图标服务（公开）
		v1.GET("/icons/:name", s.getIcon)
		// 表情包（公开）
		v1.GET("/emotes", s.listEmotePacks)

		// 预设标签（公开）
		v1.GET("/tags/preset", s.getPresetTags)

		// 公开赞助鸣谢名单（不包含账号私密资料）
		v1.GET("/sponsors", s.listSponsors)

		// RP 数据库公开浏览
		v1.GET("/rpdb/works", s.listRPDBWorks)
		v1.GET("/rpdb/works/hot", s.listRPDBHotWorks)
		v1.GET("/rpdb/works/:id/preview", s.getRPDBWorkPreview)
		v1.GET("/rpdb/works/:id/recommendations", s.listRPDBWorkRecommendations)
		v1.GET("/rpdb/works/:id", s.getRPDBWork)
		v1.GET("/rpdb/works/:id/comments", s.listRPDBComments)

		// 客户端更新检查（公开）
		v1.GET("/updater/:target/:arch/:current_version", s.checkUpdate)
		v1.GET("/updater/latest", s.getDesktopLatest)
		v1.GET("/item-signing", s.itemSigningInfo)
		v1.GET("/mobile/:target/latest", s.getMobileLatest)
		v1.GET("/mobile/:target/latest/download", s.downloadMobileLatest)
		v1.GET("/mobile/ios/update-link", s.getIOSUpdateLink)

		// 公开公会列表（社区广场）
		v1.GET("/public/guilds", s.listPublicGuilds)

		// 开发测试端点不进入 release 路由表，并且仅允许管理员调用。
		if s.cfg.Server.Mode == gin.DebugMode {
			debugAdmin := v1.Group("/test")
			debugAdmin.Use(middleware.JWTAuth(), middleware.AdminAuth())
			debugAdmin.POST("/send-notification", s.testSendNotification)
		}

		// 画作图片公开访问
		v1.GET("/items/:id/images/:imageId", s.getItemImage)
		v1.GET("/items/:id/images/:imageId/download", s.downloadItemImage)

		// 通用图片服务（支持缩略图）
		v1.GET("/images/:type/:id", s.getImage)
		// RPBox 人物卡公开读取；handler 内部同时识别可选登录身份。
		v1.GET("/character-cards/:id", s.getCharacterCard)
		v1.GET("/character-cards/:id/share", s.getCharacterCardShare)
		v1.GET("/users/:id/character-cards", s.listPublicUserCharacterCards)

		// 需要认证的接口
		auth := v1.Group("")
		auth.Use(middleware.JWTAuth())
		{
			auth.GET("/home/featured", s.getHomeFeatured)
			auth.GET("/home/recommendations", s.getHomeRecommendations)
			auth.GET("/profiles", s.listProfiles)
			auth.POST("/profiles", s.createProfile)
			auth.GET("/profiles/:id", s.getProfile)
			auth.PUT("/profiles/:id", s.updateProfile)
			auth.DELETE("/profiles/:id", s.deleteProfile)
			auth.GET("/profiles/:id/versions", s.getProfileVersions)
			auth.POST("/profiles/:id/rollback", s.rollbackProfile)

			auth.GET("/stories", s.listStories)
			auth.POST("/stories", s.createStory)
			auth.POST("/stories/batch-delete", s.batchDeleteStories)
			auth.POST("/stories/batch-move", s.batchMoveStories)
			auth.POST("/stories/batch-background", s.batchUpdateBackgroundColor)
			auth.GET("/stories/:id", s.getStory)
			auth.PUT("/stories/:id", s.updateStory)
			auth.DELETE("/stories/:id", s.deleteStory)
			auth.GET("/stories/:id/music", s.getStoryMusic)
			auth.POST("/stories/:id/music/tracks", s.uploadStoryMusicTrack)
			auth.PUT("/stories/:id/music/tracks/:trackId", s.updateStoryMusicTrack)
			auth.DELETE("/stories/:id/music/tracks/:trackId", s.deleteStoryMusicTrack)
			auth.POST("/stories/:id/music/tracks/:trackId/attach", s.attachStoryMusicTrack)
			auth.DELETE("/stories/:id/music/tracks/:trackId/attach", s.detachStoryMusicTrack)
			auth.POST("/stories/:id/music/segments", s.createStoryMusicSegment)
			auth.PUT("/stories/:id/music/segments/:segmentId", s.updateStoryMusicSegment)
			auth.DELETE("/stories/:id/music/segments/:segmentId", s.deleteStoryMusicSegment)
			auth.POST("/stories/:id/music/playlists/:code/import", s.importPublicStoryMusicPlaylist)
			auth.GET("/music/playlists", s.listStoryMusicPlaylists)
			auth.POST("/music/playlists", s.createStoryMusicPlaylist)
			auth.PUT("/music/playlists/:playlistId", s.updateStoryMusicPlaylist)
			auth.DELETE("/music/playlists/:playlistId", s.deleteStoryMusicPlaylist)
			auth.POST("/music/playlists/:playlistId/share", s.shareStoryMusicPlaylist)
			auth.POST("/music/playlists/:playlistId/tracks/:trackId", s.addStoryMusicPlaylistTrack)
			auth.DELETE("/music/playlists/:playlistId/tracks/:trackId", s.removeStoryMusicPlaylistTrack)
			auth.POST("/stories/:id/entries", s.addStoryEntries)
			auth.POST("/stories/:id/entries/existing-source-ids", s.getExistingStoryEntrySourceIDs)
			auth.POST("/stories/:id/entries/batch-background", s.batchUpdateEntryBackgroundColor)
			auth.POST("/stories/:id/entries/batch-delete", s.batchDeleteEntries)
			auth.POST("/stories/:id/entries/archive", s.archiveEntriesToStory)
			auth.PUT("/stories/:id/entries/:entryId", s.updateStoryEntry)
			auth.DELETE("/stories/:id/entries/:entryId", s.deleteStoryEntry)
			auth.POST("/stories/:id/publish", s.publishStory)

			// 剧情书签
			auth.GET("/stories/:id/bookmarks", s.listBookmarks)
			auth.POST("/stories/:id/bookmarks", s.createBookmark)
			auth.PUT("/stories/:id/bookmarks/:bookmarkId", s.updateBookmark)
			auth.DELETE("/stories/:id/bookmarks/:bookmarkId", s.deleteBookmark)
			auth.PUT("/stories/:id/bookmarks/last-view", s.updateLastViewBookmark)

			// 角色管理
			auth.GET("/characters", s.listCharacters)
			auth.POST("/characters", s.createOrUpdateCharacter)
			auth.GET("/characters/:id", s.getCharacter)
			auth.PUT("/characters/:id", s.updateCharacter)
			auth.DELETE("/characters/:id", s.deleteCharacter)

			// RPBox 原生人物卡管理
			auth.GET("/character-card-sources", s.listCharacterCardSources)
			auth.GET("/character-cards", s.listMyCharacterCards)
			auth.POST("/character-cards", s.createCharacterCard)
			auth.PUT("/character-cards/:id", s.updateCharacterCard)
			auth.POST("/character-cards/:id/publish", s.publishCharacterCard)
			auth.DELETE("/character-cards/:id", s.deleteCharacterCard)
			auth.POST("/character-cards/:id/sync-from-trp3", s.syncCharacterCardFromTRP3)
			auth.GET("/character-cards/:id/trp3-lua", s.exportCharacterCardTRP3Lua)
			auth.POST("/character-cards/:id/write-back-trp3", s.writeBackCharacterCardTRP3)
			auth.PUT("/character-cards/:id/save-cloud", s.updateCharacterCard)
			auth.GET("/character-cards/:id/cloud-targets", s.getCharacterCardTargets)
			auth.POST("/account-backup-targets", s.ensureAccountBackup)
			auth.PUT("/account-backups/:account_id/game-flavor", s.labelLegacyAccountBackup)
			auth.POST("/character-cards/:id/portraits", s.addCharacterCardPortrait)
			auth.PUT("/character-cards/:id/portraits/order", s.reorderCharacterCardPortraits)
			auth.PUT("/character-cards/:id/portraits/:portraitId/cover", s.setCharacterCardPortraitCover)
			auth.DELETE("/character-cards/:id/portraits/:portraitId", s.deleteCharacterCardPortrait)

			// 道具市场
			auth.GET("/items", s.listItems)
			auth.POST("/items", s.createItem)
			auth.GET("/item-updates/:id", s.previewItemUpdate)
			auth.POST("/item-updates/:id/submit", s.submitItemUpdate)
			auth.GET("/items/:id", s.getItem)
			auth.PUT("/items/:id", s.updateItem)
			auth.DELETE("/items/:id", s.deleteItem)
			auth.POST("/items/:id/download", s.downloadItem)
			auth.POST("/items/:id/rate", s.rateItem)
			auth.GET("/items/:id/comments", s.getItemComments)
			auth.POST("/items/:id/comments", s.addItemComment)
			auth.GET("/items/:id/tags", s.getItemTags)
			auth.POST("/items/:id/tags", s.addItemTag)
			auth.DELETE("/items/:id/tags/:tagId", s.removeItemTag)
			auth.GET("/items/favorites", s.listMyItemFavorites)
			auth.GET("/items/follows", s.listMyItemFollows)
			auth.GET("/items/likes", s.listMyItemLikes)
			auth.GET("/items/views", s.listMyItemViews)
			auth.POST("/items/:id/like", s.likeItem)
			auth.DELETE("/items/:id/like", s.unlikeItem)
			auth.POST("/items/:id/favorite", s.favoriteItem)
			auth.DELETE("/items/:id/favorite", s.unfavoriteItem)
			auth.POST("/items/:id/follow", s.followItem)
			auth.DELETE("/items/:id/follow", s.unfollowItem)

			// 画作图片管理
			auth.POST("/items/:id/images", s.uploadItemImages)
			auth.GET("/items/:id/images", s.listItemImages)
			auth.DELETE("/items/:id/images/:imageId", s.deleteItemImage)

			// 账号备份（以账号为单位）
			auth.GET("/account-backups", s.listAccountBackups)
			auth.GET("/account-backups/:account_id", s.getAccountBackup)
			auth.POST("/account-backups", s.upsertAccountBackup)
			auth.DELETE("/account-backups/:account_id", s.deleteAccountBackup)
			auth.GET("/account-backups/:account_id/versions", s.getAccountBackupVersions)
			auth.GET("/account-backups/:account_id/versions/:version_id", s.getAccountBackupVersion)
			auth.PUT("/account-backups/:account_id/versions/:version_id", s.renameAccountBackupVersion)
			auth.POST("/account-backups/:account_id/versions/:version_id/restore", s.restoreAccountBackupVersion)
			auth.DELETE("/account-backups/:account_id/versions/:version_id", s.deleteAccountBackupVersion)

			// 标签管理
			auth.GET("/tags", s.listTags)
			auth.POST("/tags", s.createTag)
			auth.PUT("/tags/:id", s.updateTag)
			auth.DELETE("/tags/:id", s.deleteTag)

			// 剧情标签管理
			auth.GET("/stories/:id/tags", s.getStoryTags)
			auth.POST("/stories/:id/tags", s.addStoryTag)
			auth.DELETE("/stories/:id/tags/:tagId", s.removeStoryTag)

			// 剧情归档的公会
			auth.GET("/stories/:id/guilds", s.getStoryGuilds)

			// 公会管理
			auth.GET("/guilds", s.listGuilds)
			auth.POST("/guilds", middleware.StrictRateLimit(0.2, 2), s.createGuild)
			auth.GET("/guilds/:id", s.getGuild)
			auth.PUT("/guilds/:id", s.updateGuild)
			auth.DELETE("/guilds/:id", s.deleteGuild)
			auth.POST("/guilds/join", s.joinGuild)
			auth.POST("/guilds/:id/leave", s.leaveGuild)
			auth.GET("/guilds/:id/members", s.listGuildMembers)
			auth.PUT("/guilds/:id/members/:uid", s.updateMemberRole)
			auth.DELETE("/guilds/:id/members/:uid", s.removeMember)
			auth.PUT("/guilds/:id/owner", s.transferGuildOwner)
			auth.POST("/guilds/:id/banner", s.uploadGuildBanner)
			auth.POST("/guilds/:id/avatar", s.uploadGuildAvatar)

			// 公会申请系统
			auth.POST("/guilds/:id/apply", s.applyGuild)
			auth.GET("/guilds/:id/applications", s.listGuildApplications)
			auth.POST("/guilds/:id/applications/:appId/review", s.reviewGuildApplication)
			auth.DELETE("/guilds/:id/applications/:appId", s.cancelApplication)
			auth.GET("/user/guild-applications", s.listMyApplications)

			// 公会标签
			auth.GET("/guilds/:id/tags", s.listGuildTags)
			auth.POST("/guilds/:id/tags", s.createGuildTag)
			auth.DELETE("/guilds/:id/tags/:tagId", s.deleteGuildTag)

			// 公会剧情归档
			auth.GET("/guilds/:id/stories", s.listGuildStories)
			auth.POST("/guilds/:id/stories/:storyId", s.archiveStoryToGuild)
			auth.DELETE("/guilds/:id/stories/:storyId", s.removeStoryFromGuild)

			// 社区帖子
			auth.GET("/posts", s.listPosts)
			auth.POST("/posts", s.createPost)
			auth.GET("/posts/favorites", s.listMyFavorites)
			auth.GET("/posts/follows", s.listMyPostFollows)
			auth.GET("/posts/likes", s.listMyPostLikes)
			auth.GET("/posts/views", s.listMyPostViews)
			auth.GET("/posts/events", s.listEvents) // 活动日历
			auth.GET("/posts/drafts", s.listMyPostDrafts)
			auth.GET("/posts/:id", s.getPost)
			auth.PUT("/posts/:id", s.updatePost)
			auth.PUT("/posts/:id/draft", s.savePostDraft)
			auth.DELETE("/posts/:id", s.deletePost)
			auth.POST("/posts/:id/like", s.likePost)
			auth.DELETE("/posts/:id/like", s.unlikePost)
			auth.POST("/posts/:id/favorite", s.favoritePost)
			auth.DELETE("/posts/:id/favorite", s.unfavoritePost)
			auth.POST("/posts/:id/follow", s.followPost)
			auth.DELETE("/posts/:id/follow", s.unfollowPost)
			auth.GET("/posts/:id/tags", s.getPostTags)
			auth.POST("/posts/:id/tags", s.addPostTag)
			auth.DELETE("/posts/:id/tags/:tagId", s.removePostTag)

			// 帖子评论
			auth.GET("/posts/:id/comments", s.listComments)
			auth.POST("/posts/:id/comments", s.createComment)
			auth.DELETE("/posts/:id/comments/:commentId", s.deleteComment)
			auth.POST("/comments/:commentId/like", s.likeComment)
			auth.DELETE("/comments/:commentId/like", s.unlikeComment)

			// 用户管理
			auth.GET("/user/info", s.getUserInfo)
			auth.PUT("/user/info", s.updateUserInfo)
			auth.DELETE("/user/account", s.deleteAccount)
			auth.GET("/user/blocks", s.listUserBlocks)
			auth.POST("/user/blocks", s.createUserBlock)
			auth.DELETE("/user/blocks/:blockedUserId", s.deleteUserBlock)
			auth.POST("/user/sign-in", s.signInDaily)
			auth.POST("/user/avatar", s.updateAvatar)
			auth.POST("/user/bind-email", s.bindEmail)
			auth.POST("/sponsor-codes/redeem", s.redeemSponsorCode)
			auth.POST("/reports", s.createContentReport)
			auth.GET("/users/search", s.searchUsers)
			auth.GET("/users/:id", s.getUserProfile)
			auth.GET("/users/:id/guilds", s.getUserGuilds)
			auth.GET("/users/:id/contributions", s.listUserContributions)

			// 通知中心
			auth.GET("/notifications", s.listNotifications)
			auth.PUT("/notifications/:id/read", s.markNotificationAsRead)
			auth.PUT("/notifications/read-all", s.markAllNotificationsAsRead)
			auth.GET("/notifications/unread-count", s.getUnreadCount)
			auth.DELETE("/notifications/:id", s.deleteNotification)
			auth.DELETE("/notifications/all", s.deleteAllNotifications)

			// WebSocket 实时通知
			auth.GET("/ws/notifications", s.handleWebSocket)

			// 通用图片上传
			auth.POST("/upload/attachment", s.uploadAttachment)
			auth.POST("/upload/image", s.uploadImage)
			auth.POST("/upload/character-card-portrait", s.uploadCharacterCardPortrait)
			auth.POST("/upload/character-card-impression-image", s.uploadCharacterCardImpressionImage)
			auth.POST("/upload/comment-image", s.uploadCommentImage)

			// 合集管理
			auth.GET("/collections", s.listCollections)
			auth.POST("/collections", s.createCollection)
			auth.GET("/collections/:id", s.getCollection)
			auth.PUT("/collections/:id", s.updateCollection)
			auth.DELETE("/collections/:id", s.deleteCollection)
			auth.GET("/collections/:id/posts", s.getCollectionPosts)
			auth.POST("/collections/:id/posts", s.addPostToCollection)
			auth.DELETE("/collections/:id/posts/:postId", s.removePostFromCollection)
			auth.GET("/collections/:id/items", s.getCollectionItems)
			auth.POST("/collections/:id/items", s.addItemToCollection)
			auth.DELETE("/collections/:id/items/:itemId", s.removeItemFromCollection)
			auth.PUT("/collections/:id/posts/reorder", s.reorderCollectionPosts)
			auth.PUT("/collections/:id/items/reorder", s.reorderCollectionItems)
			auth.GET("/user/collections", s.listUserCollections)
			auth.GET("/posts/:id/collection", s.getPostCollection)
			auth.GET("/items/:id/collection", s.getItemCollection)
			// 合集收藏
			auth.POST("/collections/:id/favorite", s.favoriteCollection)
			auth.DELETE("/collections/:id/favorite", s.unfavoriteCollection)
			auth.GET("/user/favorite-collections", s.listMyCollectionFavorites)

			// RP 数据库投稿与个人内容
			auth.POST("/rpdb/works", s.createRPDBWork)
			auth.POST("/rpdb/uploads/musician-midi", s.uploadRPDBMusicianMIDI)
			auth.PUT("/rpdb/works/:id", s.updateRPDBWork)
			auth.DELETE("/rpdb/works/:id", s.deleteRPDBWork)
			auth.GET("/rpdb/my/works", s.listMyRPDBWorks)
			auth.GET("/rpdb/drafts", s.listRPDBDrafts)
			auth.POST("/rpdb/drafts", s.createRPDBDraft)
			auth.GET("/rpdb/drafts/:id", s.getRPDBDraft)
			auth.PUT("/rpdb/drafts/:id", s.updateRPDBDraft)
			auth.DELETE("/rpdb/drafts/:id", s.deleteRPDBDraft)
			auth.POST("/rpdb/drafts/:id/publish", s.publishRPDBDraft)
			auth.PUT("/rpdb/works/:id/visibility", s.updateRPDBWorkVisibility)
			auth.POST("/rpdb/works/:id/like", s.likeRPDBWork)
			auth.DELETE("/rpdb/works/:id/like", s.unlikeRPDBWork)
			auth.POST("/rpdb/works/:id/favorite", s.favoriteRPDBWork)
			auth.DELETE("/rpdb/works/:id/favorite", s.unfavoriteRPDBWork)
			auth.GET("/rpdb/my/favorites", s.listMyRPDBFavorites)
			auth.POST("/rpdb/works/:id/comments", s.createRPDBComment)
			auth.DELETE("/rpdb/comments/:commentId", s.deleteRPDBComment)
			auth.POST("/rpdb/comments/:commentId/like", s.likeRPDBComment)
			auth.DELETE("/rpdb/comments/:commentId/like", s.unlikeRPDBComment)
			auth.POST("/rpdb/works/:id/verify", s.verifyRPDBWork)
			auth.POST("/rpdb/works/:id/list", s.addRPDBWorkToDefaultList)
			auth.GET("/rpdb/lists", s.listRPDBLists)
			auth.POST("/rpdb/lists", s.createRPDBList)
			auth.PUT("/rpdb/lists/:listId/works/:workId", s.updateRPDBListEntry)
			auth.DELETE("/rpdb/lists/:listId/works/:workId", s.removeRPDBListEntry)
			auth.GET("/rpdb/lists/:listId/export", s.exportRPDBList)

			// 版主中心（需要版主权限）
			mod := auth.Group("/moderator")
			mod.Use(middleware.ModeratorAuth())
			{
				// 统计数据
				mod.GET("/stats", s.getModeratorStats)

				// 审核中心 - 帖子
				mod.GET("/review/posts", s.listPendingPosts)
				mod.POST("/review/posts/:id", s.reviewPost)

				// 审核中心 - 帖子编辑
				mod.GET("/review/post-edits", s.listPendingEdits)
				mod.POST("/review/post-edits/:id", s.reviewPostEdit)
				mod.GET("/review/character-cards", s.listPendingCharacterCards)
				mod.POST("/review/character-cards/:id", s.reviewCharacterCard)

				// 审核中心 - 评论图片
				mod.GET("/review/post-comment-images", s.listPendingPostCommentImages)
				mod.POST("/review/post-comment-images/:id", s.reviewPostCommentImage)
				mod.GET("/review/item-comment-images", s.listPendingItemCommentImages)
				mod.POST("/review/item-comment-images/:id", s.reviewItemCommentImage)
				mod.GET("/review/rpdb-comment-images", s.listPendingRPDBCommentImages)
				mod.POST("/review/rpdb-comment-images/:id", s.reviewRPDBCommentImage)
				mod.GET("/review/user-avatars", s.listPendingUserAvatars)
				mod.POST("/review/user-avatars/:id", s.reviewUserAvatar)

				// 审核中心 - 道具
				mod.GET("/review/items", s.listPendingItems)
				mod.POST("/review/items/:id", s.reviewItem)

				// 审核中心 - 道具编辑
				mod.GET("/review/item-edits", s.listPendingItemEdits)
				mod.POST("/review/item-edits/:id", s.reviewItemEdit)
				mod.GET("/review/rpdb/works", s.listPendingRPDBWorks)
				mod.POST("/review/rpdb/works/:id", s.reviewRPDBWork)
				mod.GET("/review/rpdb/media", s.listPendingRPDBMedia)
				mod.POST("/review/rpdb/media/:id", s.reviewRPDBMedia)
				mod.GET("/review/rpdb/revisions", s.listPendingRPDBRevisions)
				mod.POST("/review/rpdb/revisions/:id", s.reviewRPDBRevision)
				mod.GET("/reports", s.listContentReports)
				mod.POST("/reports/:id/review", s.reviewContentReport)

				// 管理中心 - 帖子
				mod.GET("/manage/posts", s.listAllPosts)
				mod.DELETE("/manage/posts/:id", s.deletePostByMod)
				mod.POST("/manage/posts/:id/hide", s.hidePostByMod)
				mod.POST("/manage/posts/:id/pin", s.pinPost)
				mod.POST("/manage/posts/:id/feature", s.featurePost)

				// 管理中心 - 道具
				mod.GET("/manage/items", s.listAllItems)
				mod.DELETE("/manage/items/:id", s.deleteItemByMod)
				mod.POST("/manage/items/:id/hide", s.hideItemByMod)
				mod.DELETE("/manage/rpdb/works/:id", s.deleteRPDBWorkByMod)
				mod.POST("/manage/rpdb/works/:id/hide", s.hideRPDBWorkByMod)

				// 公会管理
				mod.GET("/review/guilds", s.listPendingGuilds)
				mod.POST("/review/guilds/:id", s.reviewGuild)
				mod.GET("/manage/guilds", s.listAllGuilds)
				mod.PUT("/manage/guilds/:id/owner", s.changeGuildOwner)
				mod.DELETE("/manage/guilds/:id", s.deleteGuildByMod)

				// 用户管理
				mod.GET("/users", s.listUsers)
				mod.POST("/users/:id/mute", s.muteUser)
				mod.DELETE("/users/:id/mute", s.unmuteUser)
				mod.POST("/users/:id/ban", s.banUser)
				mod.DELETE("/users/:id/ban", s.unbanUser)
				mod.POST("/users/:id/posts/disable", s.disableUserPosts)
				mod.DELETE("/users/:id/posts", s.deleteUserPosts)

				// 赞助者兑换码
				mod.GET("/sponsor-codes", s.listSponsorRedeemCodes)
				mod.POST("/sponsor-codes", s.createSponsorRedeemCodes)

				// 插件镜像分发
				mod.GET("/addons/trp3/mirror", s.listTRP3MirrorAddons)
				mod.POST("/addons/trp3/mirror", s.uploadTRP3MirrorAddon)

				// 操作日志
				mod.GET("/action-logs", s.listActionLogs)

				// 数据统计
				mod.GET("/metrics/history", middleware.AdminAuth(), s.getMetricsHistory)
				mod.GET("/metrics/summary", middleware.AdminAuth(), s.getMetricsSummary)
				mod.GET("/metrics/basic", middleware.AdminAuth(), s.getMetricsBasic)
				mod.GET("/metrics/basic/history", middleware.AdminAuth(), s.getMetricsBasicHistory)
			}

			// 管理员中心（需要管理员权限）
			admin := auth.Group("/admin")
			admin.Use(middleware.AdminAuth())
			{
				if s.trafficGuard != nil {
					admin.GET("/traffic", s.trafficReport)
					admin.PUT("/traffic/blocks/:ip", s.blockTrafficIP)
					admin.DELETE("/traffic/blocks/:ip", s.unblockTrafficIP)
				}
				admin.GET("/users", s.listUsers)
				admin.PUT("/users/:id/role", s.setUserRole)
				admin.PUT("/users/:id/sponsor", s.setUserSponsor)
				admin.PUT("/users/:id/points", s.setUserPoints)
				admin.PUT("/users/:id/experience", s.setUserExperience)
				admin.GET("/sponsor-codes", s.listSponsorRedeemCodes)
				admin.POST("/sponsor-codes", s.createSponsorRedeemCodes)
				admin.POST("/notifications/broadcast", s.broadcastSystemNotification)
			}
		}
	}
}
