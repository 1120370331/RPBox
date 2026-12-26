package api

import (
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/rpbox/server/internal/database"
	"github.com/rpbox/server/internal/model"
	"github.com/rpbox/server/internal/service"
	"github.com/rpbox/server/internal/trp3"
	"github.com/rpbox/server/pkg/validator"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

func buildItemPreviewURL(item model.Item, hasPreview bool) string {
	if !hasPreview {
		return ""
	}
	preview := strings.TrimSpace(item.PreviewImage)
	if preview != "" && isImageURL(preview) {
		return preview
	}
	version := item.UpdatedAt.UnixMicro()
	if item.PreviewImageUpdatedAt != nil {
		version = item.PreviewImageUpdatedAt.UnixMicro()
	}
	return fmt.Sprintf("/api/v1/images/item-preview/%d?w=400&q=80&v=%d", item.ID, version)
}

func (s *Server) loadItemDirectPreviewURLMap(itemIDs []uint) map[uint]string {
	previewURLMap := make(map[uint]string)
	if len(itemIDs) == 0 {
		return previewURLMap
	}

	var rows []struct {
		ID           uint
		PreviewImage string
	}
	database.DB.Model(&model.Item{}).
		Select("id, preview_image").
		Where("id IN ?", itemIDs).
		Where("(preview_image LIKE ? OR preview_image LIKE ? OR preview_image LIKE ? OR preview_image LIKE ?)",
			"http://%", "https://%", "/uploads/%", "uploads/%").
		Find(&rows)

	for _, row := range rows {
		preview := strings.TrimSpace(row.PreviewImage)
		if preview != "" && isImageURL(preview) {
			previewURLMap[row.ID] = buildAPIURL(s.cfg.Server.ApiHost, preview)
		}
	}

	return previewURLMap
}

// listItems 获取道具列表
func (s *Server) listItems(c *gin.Context) {
	userID := c.GetUint("userID")
	var items []model.Item
	query := database.DB.Model(&model.Item{})

	// 类型筛选
	if itemType := c.Query("type"); itemType != "" {
		query = query.Where("type = ?", itemType)
	}

	// 作者筛选
	authorID := c.Query("author_id")

	// 权限控制：查看自己的道具 vs 查看他人的道具
	isSelfView := authorID != "" && authorID == strconv.Itoa(int(userID))
	if isSelfView {
		// 查看自己的道具：可以看到所有状态
		query = query.Where("author_id = ?", authorID)
		// 如果指定了状态，则过滤
		if status := c.Query("status"); status != "" && status != "all" {
			query = query.Where("status = ?", status)
		}
	} else {
		// 查看他人道具：只能看到已发布且审核通过且公开的
		query = query.Where("status = ?", "published")
		query = query.Where("review_status = ?", "approved")
		query = query.Where("is_public = ?", true)
		if authorID != "" {
			query = query.Where("author_id = ?", authorID)
		}
	}
	if userID != 0 && !isSelfView {
		blockedIDs, err := getBlockedUserIDs(userID)
		if err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"error": "加载道具失败"})
			return
		}
		if len(blockedIDs) > 0 {
			query = query.Where("items.author_id NOT IN ?", blockedIDs)
		}
	}
	if userID != 0 {
		hiddenItemIDs, err := hiddenContentIDs(userID, reportTargetItem)
		if err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"error": "加载道具失败"})
			return
		}
		if len(hiddenItemIDs) > 0 {
			query = query.Where("items.id NOT IN ?", hiddenItemIDs)
		}
	}

	// 按作者名称筛选
	if authorName := c.Query("author_name"); authorName != "" {
		query = query.Joins("JOIN users ON users.id = items.author_id").
			Where("users.username LIKE ?", "%"+authorName+"%")
	}

	// 搜索（名称、简介、正文详情）
	if search := c.Query("search"); search != "" {
		like := "%" + search + "%"
		query = query.Where(
			"name LIKE ? OR description LIKE ? OR detail_content LIKE ?",
			like, like, like,
		)
	}

	// 标签筛选
	if tagID := c.Query("tag_id"); tagID != "" {
		query = query.Joins("JOIN item_tags ON item_tags.item_id = items.id").
			Where("item_tags.tag_id = ?", tagID)
	}

	// 排序
	sortBy := c.DefaultQuery("sort", "created_at")
	order := c.DefaultQuery("order", "desc")
	switch sortBy {
	case "downloads":
		// 最热：2 * 评论数 + 1 * 下载量
		query = query.Order("(COALESCE((SELECT COUNT(*) FROM item_comments WHERE item_comments.item_id = items.id), 0) * 2 + items.downloads) " + order)
	case "rating":
		query = query.Order("items.rating " + order)
	case "created_at":
		query = query.Order("items.created_at " + order)
	default:
		query = query.Order("items.created_at desc")
	}

	// 分页
	page, _ := strconv.Atoi(c.DefaultQuery("page", "1"))
	pageSize, _ := strconv.Atoi(c.DefaultQuery("page_size", "20"))
	offset := (page - 1) * pageSize

	var total int64
	query.Count(&total)

	// 列表查询排除大字段（import_code, raw_data, detail_content, preview_image）以提高性能
	// preview_image 通过独立的图片 API 访问
	if err := query.Select("items.id, items.author_id, items.name, items.type, items.icon, items.description, items.downloads, items.rating, items.rating_count, items.like_count, items.favorite_count, items.requires_permission, items.status, items.review_status, items.preview_image_updated_at, items.created_at, items.updated_at").Offset(offset).Limit(pageSize).Find(&items).Error; err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}

	// 获取有预览图的 item ID 列表
	var itemIDs []uint
	for _, item := range items {
		itemIDs = append(itemIDs, item.ID)
	}
	var itemsWithPreview []uint
	if len(itemIDs) > 0 {
		database.DB.Model(&model.Item{}).
			Select("id").
			Where("id IN ? AND preview_image IS NOT NULL AND preview_image != ''", itemIDs).
			Pluck("id", &itemsWithPreview)
	}
	hasPreviewMap := make(map[uint]bool)
	for _, id := range itemsWithPreview {
		hasPreviewMap[id] = true
	}
	directPreviewURLMap := s.loadItemDirectPreviewURLMap(itemIDs)

	// 批量获取作者信息
	var authorIDs []uint
	for _, item := range items {
		authorIDs = append(authorIDs, item.AuthorID)
	}

	var authors []model.User
	if len(authorIDs) > 0 {
		// Include the review timestamp and its fallback for legacy avatars.
		database.DB.Select("id", "username", "avatar", "avatar_review_status", "avatar_reviewed_at", "role", "is_sponsor", "sponsor_level", "sponsor_color", "sponsor_bold", "name_style_preference", "activity_experience", "updated_at").Where("id IN ?", authorIDs).Find(&authors)
	}

	// 创建作者ID到用户信息的映射
	authorMap := make(map[uint]model.User)
	for _, author := range authors {
		authorMap[author.ID] = author
	}

	// 构建包含作者信息的响应
	type ItemWithAuthor struct {
		model.Item
		AuthorUsername        string `json:"author_username"`
		AuthorAvatar          string `json:"author_avatar"`
		AuthorRole            string `json:"author_role"`
		AuthorNameColor       string `json:"author_name_color"`
		AuthorNameBold        bool   `json:"author_name_bold"`
		AuthorForumLevel      int    `json:"author_forum_level"`
		AuthorForumLevelName  string `json:"author_forum_level_name"`
		AuthorForumLevelColor string `json:"author_forum_level_color"`
		AuthorForumLevelBold  bool   `json:"author_forum_level_bold"`
		PreviewImageURL       string `json:"preview_image_url"`
	}

	var result []ItemWithAuthor
	for _, item := range items {
		author := authorMap[item.AuthorID]
		nameColor, nameBold := userDisplayStyle(author)
		levelInfo := resolveForumLevelInfo(author.ActivityExperience)
		previewURL := ""
		if hasPreviewMap[item.ID] {
			if directURL := directPreviewURLMap[item.ID]; directURL != "" {
				previewURL = directURL
			} else {
				ensureItemPreviewUpdatedAt(&item)
				previewURL = buildItemPreviewURL(item, true)
			}
		}
		result = append(result, ItemWithAuthor{
			Item:                  item,
			AuthorUsername:        author.Username,
			AuthorAvatar:          userAvatarURL("", author),
			AuthorRole:            author.Role,
			AuthorNameColor:       nameColor,
			AuthorNameBold:        nameBold,
			AuthorForumLevel:      levelInfo.Level,
			AuthorForumLevelName:  levelInfo.Name,
			AuthorForumLevelColor: levelInfo.Color,
			AuthorForumLevelBold:  levelInfo.Bold,
			PreviewImageURL:       previewURL,
		})
	}

	c.JSON(http.StatusOK, gin.H{
		"code": 0,
		"data": gin.H{
			"items": result,
			"total": total,
			"page":  page,
		},
	})
}

func (s *Server) listUserItemsByRelation(c *gin.Context, joinTable, orderColumn string) {
	userID := c.GetUint("userID")
	var items []model.Item

	query := database.DB.Model(&model.Item{}).
		Joins("JOIN "+joinTable+" ON "+joinTable+".item_id = items.id").
		Where(joinTable+".user_id = ?", userID).
		Order(joinTable + "." + orderColumn + " DESC")
	blockedIDs, err := getBlockedUserIDs(userID)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "查询失败"})
		return
	}
	if len(blockedIDs) > 0 {
		query = query.Where("items.author_id NOT IN ?", blockedIDs)
	}
	hiddenItemIDs, err := hiddenContentIDs(userID, reportTargetItem)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "查询失败"})
		return
	}
	if len(hiddenItemIDs) > 0 {
		query = query.Where("items.id NOT IN ?", hiddenItemIDs)
	}

	if err := query.Select("items.id, items.author_id, items.name, items.type, items.icon, items.description, items.downloads, items.rating, items.rating_count, items.like_count, items.favorite_count, items.requires_permission, items.status, items.review_status, items.preview_image_updated_at, items.created_at, items.updated_at").Find(&items).Error; err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}

	// 权限过滤：作者可见所有状态，其他人只看已发布且审核通过
	filtered := make([]model.Item, 0, len(items))
	for _, item := range items {
		if item.AuthorID == userID || (item.Status == "published" && item.ReviewStatus == "approved") {
			filtered = append(filtered, item)
		}
	}

	// 获取有预览图的 item ID 列表
	var itemIDs []uint
	for _, item := range filtered {
		itemIDs = append(itemIDs, item.ID)
	}
	var itemsWithPreview []uint
	if len(itemIDs) > 0 {
		database.DB.Model(&model.Item{}).
			Select("id").
			Where("id IN ? AND preview_image IS NOT NULL AND preview_image != ''", itemIDs).
			Pluck("id", &itemsWithPreview)
	}
	hasPreviewMap := make(map[uint]bool)
	for _, id := range itemsWithPreview {
		hasPreviewMap[id] = true
	}
	directPreviewURLMap := s.loadItemDirectPreviewURLMap(itemIDs)

	// 批量获取作者信息
	var authorIDs []uint
	for _, item := range filtered {
		authorIDs = append(authorIDs, item.AuthorID)
	}

	var authors []model.User
	if len(authorIDs) > 0 {
		database.DB.Select("id", "username", "avatar", "avatar_review_status", "avatar_reviewed_at", "role", "is_sponsor", "sponsor_level", "sponsor_color", "sponsor_bold", "name_style_preference", "activity_experience", "updated_at").Where("id IN ?", authorIDs).Find(&authors)
	}

	authorMap := make(map[uint]model.User)
	for _, author := range authors {
		authorMap[author.ID] = author
	}

	type ItemWithAuthor struct {
		model.Item
		AuthorUsername        string `json:"author_username"`
		AuthorAvatar          string `json:"author_avatar"`
		AuthorRole            string `json:"author_role"`
		AuthorNameColor       string `json:"author_name_color"`
		AuthorNameBold        bool   `json:"author_name_bold"`
		AuthorForumLevel      int    `json:"author_forum_level"`
		AuthorForumLevelName  string `json:"author_forum_level_name"`
		AuthorForumLevelColor string `json:"author_forum_level_color"`
		AuthorForumLevelBold  bool   `json:"author_forum_level_bold"`
		PreviewImageURL       string `json:"preview_image_url"`
	}

	result := make([]ItemWithAuthor, 0, len(filtered))
	for _, item := range filtered {
		author := authorMap[item.AuthorID]
		nameColor, nameBold := userDisplayStyle(author)
		levelInfo := resolveForumLevelInfo(author.ActivityExperience)
		previewURL := ""
		if hasPreviewMap[item.ID] {
			if directURL := directPreviewURLMap[item.ID]; directURL != "" {
				previewURL = directURL
			} else {
				ensureItemPreviewUpdatedAt(&item)
				previewURL = buildItemPreviewURL(item, true)
			}
		}
		result = append(result, ItemWithAuthor{
			Item:                  item,
			AuthorUsername:        author.Username,
			AuthorAvatar:          userAvatarURL("", author),
			AuthorRole:            author.Role,
			AuthorNameColor:       nameColor,
			AuthorNameBold:        nameBold,
			AuthorForumLevel:      levelInfo.Level,
			AuthorForumLevelName:  levelInfo.Name,
			AuthorForumLevelColor: levelInfo.Color,
			AuthorForumLevelBold:  levelInfo.Bold,
			PreviewImageURL:       previewURL,
		})
	}

	c.JSON(http.StatusOK, gin.H{
		"code": 0,
		"data": gin.H{
			"items": result,
			"total": len(result),
		},
	})
}

// listMyItemFavorites 获取我收藏的道具
func (s *Server) listMyItemFavorites(c *gin.Context) {
	s.listUserItemsByRelation(c, "item_favorites", "created_at")
}

// listMyItemLikes 获取我点赞的道具
func (s *Server) listMyItemLikes(c *gin.Context) {
	s.listUserItemsByRelation(c, "item_likes", "created_at")
}

// listMyItemViews 获取我浏览的道具
func (s *Server) listMyItemViews(c *gin.Context) {
	s.listUserItemsByRelation(c, "item_views", "updated_at")
}

// createItem 创建道具
func (s *Server) createItem(c *gin.Context) {
	userID := c.GetUint("user_id")

	var req struct {
		Name               string             `json:"name" binding:"required"`
		Type               string             `json:"type" binding:"required"`
		Icon               string             `json:"icon"`
		PreviewImage       string             `json:"preview_image"`
		Description        string             `json:"description"`
		DetailContent      string             `json:"detail_content"`
		ImportCode         string             `json:"import_code"`
		RawData            string             `json:"raw_data"`
		AutoUpdate         *itemUpdateOptions `json:"auto_update"`
		RequiresPermission bool               `json:"requires_permission"`
		EnableWatermark    bool               `json:"enable_watermark"`
		TagIDs             []uint             `json:"tag_ids"`
		Status             string             `json:"status"`
		IsPublic           *bool              `json:"is_public"`
	}

	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": validator.TranslateError(err)})
		return
	}

	// 验证 ImportCode 大小（最大 10MB）
	if len(req.ImportCode) > 10<<20 {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Import code too large, max 10MB"})
		return
	}

	// 验证类型：item（道具）、document（书籍）、campaign（剧本）、game（游戏）、artwork（画作）
	validTypes := map[string]bool{"item": true, "document": true, "campaign": true, "game": true, "artwork": true}
	if !validTypes[req.Type] {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Invalid item type"})
		return
	}

	// 对于非画作类型，import_code是必填的
	if req.Type != "artwork" && req.ImportCode == "" {
		c.JSON(http.StatusBadRequest, gin.H{"error": "导入代码是必填项"})
		return
	}

	source, err := prepareItemSource(req.AutoUpdate, req.Type, req.ImportCode)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	if req.Status == "" {
		req.Status = "draft"
	}
	if req.PreviewImage != "" {
		normalizedPreview, err := s.normalizeAndStoreImageValue(c, req.PreviewImage, fmt.Sprintf("items/%d/preview", userID))
		if err != nil {
			c.JSON(http.StatusBadRequest, gin.H{"error": "预览图格式无效"})
			return
		}
		req.PreviewImage = normalizedPreview
	}
	if req.DetailContent != "" {
		req.DetailContent = s.normalizeAndStoreContentImages(c, req.DetailContent, fmt.Sprintf("items/%d/detail", userID))
	}

	item := model.Item{
		AuthorID:           userID,
		Name:               req.Name,
		Type:               req.Type,
		Icon:               req.Icon,
		PreviewImage:       req.PreviewImage,
		Description:        req.Description,
		DetailContent:      req.DetailContent,
		ImportCode:         req.ImportCode,
		RawData:            req.RawData,
		RequiresPermission: req.RequiresPermission,
		EnableWatermark:    req.EnableWatermark,
		Status:             req.Status,
		IsPublic:           true, // 默认公开
	}
	if req.IsPublic != nil {
		item.IsPublic = *req.IsPublic
	}
	if req.PreviewImage != "" {
		now := time.Now()
		item.PreviewImageUpdatedAt = &now
	}

	// 设置审核状态：版主/管理员自动通过，普通用户需要审核
	report := scanPlayerCode(item.Type, item.ImportCode, "")
	item.GuardReport = report.Stored()
	// 草稿状态不需要审核
	isModerator := checkModerator(userID) && (report == nil || report.Status == "pass")
	if req.Status == "published" {
		if isModerator {
			item.Status = "published"
			item.ReviewStatus = "approved"
		} else {
			item.Status = "pending"
			item.ReviewStatus = "pending"
		}
	} else {
		// 草稿状态，不需要审核
		item.ReviewStatus = ""
	}

	if err := database.DB.Transaction(func(tx *gorm.DB) error {
		if err := tx.Create(&item).Error; err != nil {
			return err
		}
		if err := saveItemSource(tx, item.ID, req.AutoUpdate, source); err != nil {
			return err
		}

		for _, tagID := range req.TagIDs {
			itemTag := model.ItemTag{
				ItemID:  item.ID,
				TagID:   tagID,
				AddedBy: userID,
			}
			if err := tx.Create(&itemTag).Error; err != nil {
				return err
			}
		}

		if item.Status == "published" && item.ReviewStatus == "approved" {
			if _, err := service.AwardActivityReward(tx, userID, "item_publish", fmt.Sprintf("item:%d", item.ID), 0, service.ItemPublishExperience); err != nil {
				return err
			}
		}
		return nil
	}); err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}
	ensureItemPreviewUpdatedAt(&item)
	item.PreviewImage = buildItemPreviewURL(item, strings.TrimSpace(item.PreviewImage) != "")

	if req.AutoUpdate != nil && req.AutoUpdate.Enabled && item.Status == "published" {
		s.wakeItemUpdates(item.ID)
	}
	if item.Status != "draft" {
		mentionMessage := "在作品《" + item.Name + "》中提到了你"
		service.CreateMentionNotifications(userID, "item", item.ID, mentionMessage, item.DetailContent, item.Description)
	}

	c.JSON(http.StatusCreated, gin.H{
		"code": 0,
		"data": item,
	})
}

// getItem 获取道具详情
func (s *Server) getItem(c *gin.Context) {
	userID := c.GetUint("userID")
	id := c.Param("id")
	var item model.Item

	if err := database.DB.First(&item, id).Error; err != nil {
		c.JSON(http.StatusNotFound, gin.H{"error": "道具不存在"})
		return
	}
	if normalizedContent := s.normalizeAndStoreContentImages(c, item.DetailContent, fmt.Sprintf("items/%d/detail", item.AuthorID)); normalizedContent != item.DetailContent {
		item.DetailContent = normalizedContent
		_ = database.DB.Model(&model.Item{}).Where("id = ?", item.ID).Update("detail_content", normalizedContent).Error
	}
	if isContentHidden(userID, reportTargetItem, item.ID) {
		c.JSON(http.StatusNotFound, gin.H{"error": "道具不存在"})
		return
	}
	if item.AuthorID != userID && isUserBlocked(userID, item.AuthorID) {
		c.JSON(http.StatusNotFound, gin.H{"error": "道具不存在"})
		return
	}
	ensureItemPreviewUpdatedAt(&item)
	item.PreviewImage = buildItemPreviewURL(item, strings.TrimSpace(item.PreviewImage) != "")

	// 获取作者信息
	var author model.User
	database.DB.Select("id", "username", "role", "is_sponsor", "sponsor_level", "sponsor_color", "sponsor_bold", "name_style_preference", "activity_experience").First(&author, item.AuthorID)
	nameColor, nameBold := userDisplayStyle(author)
	levelInfo := resolveForumLevelInfo(author.ActivityExperience)
	type AuthorInfo struct {
		ID              uint   `json:"id"`
		Username        string `json:"username"`
		NameColor       string `json:"name_color"`
		NameBold        bool   `json:"name_bold"`
		ForumLevel      int    `json:"forum_level"`
		ForumLevelName  string `json:"forum_level_name"`
		ForumLevelColor string `json:"forum_level_color"`
		ForumLevelBold  bool   `json:"forum_level_bold"`
	}
	authorInfo := AuthorInfo{
		ID:              author.ID,
		Username:        author.Username,
		NameColor:       nameColor,
		NameBold:        nameBold,
		ForumLevel:      levelInfo.Level,
		ForumLevelName:  levelInfo.Name,
		ForumLevelColor: levelInfo.Color,
		ForumLevelBold:  levelInfo.Bold,
	}

	// 获取标签
	var tags []model.Tag
	database.DB.Joins("JOIN item_tags ON item_tags.tag_id = tags.id").
		Where("item_tags.item_id = ?", item.ID).
		Find(&tags)

	// 记录浏览历史
	if userID != 0 {
		view := model.ItemView{
			ItemID: item.ID,
			UserID: userID,
		}
		database.DB.Clauses(clause.OnConflict{
			Columns:   []clause.Column{{Name: "item_id"}, {Name: "user_id"}},
			DoUpdates: clause.AssignmentColumns([]string{"updated_at"}),
		}).Create(&view)
	}

	// 检查当前用户是否点赞和收藏
	var liked, favorited, followed bool
	var existingLike model.ItemLike
	if err := database.DB.Where("item_id = ? AND user_id = ?", item.ID, userID).First(&existingLike).Error; err == nil {
		liked = true
	}
	var existingFavorite model.ItemFavorite
	if err := database.DB.Where("item_id = ? AND user_id = ?", item.ID, userID).First(&existingFavorite).Error; err == nil {
		favorited = true
	}
	var existingFollow model.ItemFollow
	if err := database.DB.Where("item_id = ? AND user_id = ?", item.ID, userID).First(&existingFollow).Error; err == nil {
		followed = true
	}

	response := gin.H{
		"item":      item,
		"author":    authorInfo,
		"tags":      tags,
		"liked":     liked,
		"favorited": favorited,
		"followed":  followed,
	}

	// 如果是画作类型，获取图片列表
	if item.Type == "artwork" {
		var images []model.ItemImage
		database.DB.Where("item_id = ?", item.ID).Order("sort_order asc").Find(&images)

		type ImageResponse struct {
			ID        uint   `json:"id"`
			ImageURL  string `json:"image_url"`
			SortOrder int    `json:"sort_order"`
		}

		var imageList []ImageResponse
		for _, img := range images {
			imageList = append(imageList, ImageResponse{
				ID:        img.ID,
				ImageURL:  itemImageURL(c, img),
				SortOrder: img.SortOrder,
			})
		}
		response["images"] = imageList
	}

	// 如果是作者，返回待审核编辑信息
	if item.AuthorID == userID {
		if item.Type == "item" || item.Type == "game" {
			var enrolled int64
			if err := database.DB.Model(&model.ItemUpdateSource{}).Where("item_id = ?", item.ID).Count(&enrolled).Error; err == nil {
				response["auto_update_enabled"] = enrolled > 0
				if enrolled > 0 {
					var latest model.ItemUpdateProposal
					err := database.DB.Select("item_update_proposals.id").Joins("JOIN item_update_sources src ON src.id = item_update_proposals.source_id").
						Where("src.item_id = ? AND base_hash = ? AND submitted_at IS NULL", item.ID, codeHash(item.ImportCode)).Order("item_update_proposals.id DESC").Take(&latest).Error
					if err == nil {
						response["auto_update_proposal_id"] = latest.ID
					}
				}
			}
		}
		var pendingEdit model.ItemPendingEdit
		if err := database.DB.Where("item_id = ?", item.ID).First(&pendingEdit).Error; err == nil {
			response["pending_edit"] = pendingEdit
		}
	}

	c.JSON(http.StatusOK, gin.H{
		"code": 0,
		"data": response,
	})
}

func pendingFromItem(item model.Item) model.ItemPendingEdit {
	return model.ItemPendingEdit{
		ItemID:             item.ID,
		AuthorID:           item.AuthorID,
		Name:               item.Name,
		Icon:               item.Icon,
		PreviewImage:       item.PreviewImage,
		Description:        item.Description,
		DetailContent:      item.DetailContent,
		ImportCode:         item.ImportCode,
		RawData:            item.RawData,
		RequiresPermission: item.RequiresPermission,
		EnableWatermark:    item.EnableWatermark,
		IsPublic:           item.IsPublic,
		ReviewStatus:       "pending",
	}
}

func persistItemEdit(tx *gorm.DB, edit *model.ItemPendingEdit, kind string) error {
	edit.GuardReport = scanPlayerCode(kind, edit.ImportCode, edit.GuardReport).Stored()
	if edit.ID != 0 {
		return tx.Save(edit).Error
	}
	// GORM applies true defaults on insert, even for an explicitly private item.
	public, watermark := edit.IsPublic, edit.EnableWatermark
	if err := tx.Create(edit).Error; err != nil {
		return err
	}
	if public == edit.IsPublic && watermark == edit.EnableWatermark {
		return nil
	}
	edit.IsPublic, edit.EnableWatermark = public, watermark
	return tx.Model(edit).Select("is_public", "enable_watermark").Updates(edit).Error
}

// updateItem 更新道具
func (s *Server) updateItem(c *gin.Context) {
	userID := c.GetUint("user_id")
	id := c.Param("id")

	var item model.Item
	if err := database.DB.First(&item, id).Error; err != nil {
		c.JSON(http.StatusNotFound, gin.H{"error": "道具不存在"})
		return
	}
	wasPublished := item.Status == "published" && item.ReviewStatus == "approved"
	isModerator := checkModerator(userID)

	// 作者、版主或管理员可以编辑道具。
	if item.AuthorID != userID && !isModerator {
		c.JSON(http.StatusForbidden, gin.H{"error": "无权编辑此道具"})
		return
	}

	var req struct {
		Name               string             `json:"name"`
		Description        string             `json:"description"`
		DetailContent      string             `json:"detail_content"`
		Icon               string             `json:"icon"`
		PreviewImage       *string            `json:"preview_image"`
		ImportCode         string             `json:"import_code"`
		RawData            string             `json:"raw_data"`
		AutoUpdate         *itemUpdateOptions `json:"auto_update"`
		RequiresPermission *bool              `json:"requires_permission"`
		EnableWatermark    *bool              `json:"enable_watermark"`
		TagIDs             []uint             `json:"tag_ids"`
		Status             string             `json:"status"`
		IsPublic           *bool              `json:"is_public"`
	}

	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": validator.TranslateError(err)})
		return
	}
	if req.PreviewImage != nil {
		previewImage := strings.TrimSpace(*req.PreviewImage)
		currentPreviewURL := buildItemPreviewURL(item, strings.TrimSpace(item.PreviewImage) != "")
		currentPreviewAbsoluteURL := buildAPIURL(s.cfg.Server.ApiHost, currentPreviewURL)
		if previewImage == currentPreviewURL || previewImage == currentPreviewAbsoluteURL {
			previewImage = item.PreviewImage
		} else if previewImage != "" {
			normalizedPreview, err := s.normalizeAndStoreImageValue(c, previewImage, fmt.Sprintf("items/%d/preview", userID))
			if err != nil {
				c.JSON(http.StatusBadRequest, gin.H{"error": "预览图格式无效"})
				return
			}
			previewImage = normalizedPreview
		}
		req.PreviewImage = &previewImage
	}
	if req.DetailContent != "" {
		req.DetailContent = s.normalizeAndStoreContentImages(c, req.DetailContent, fmt.Sprintf("items/%d/detail", userID))
	}

	// 验证 ImportCode 大小（最大 10MB）
	if len(req.ImportCode) > 10<<20 {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Import code too large, max 10MB"})
		return
	}

	// 如果道具已发布且审核通过，普通用户编辑需要创建待审核记录
	if req.AutoUpdate != nil && item.AuthorID != userID {
		c.JSON(http.StatusForbidden, gin.H{"error": "只有作者可以设置自动更新"})
		return
	}
	code := req.ImportCode
	if code == "" {
		code = item.ImportCode
	}
	source, err := prepareItemSource(req.AutoUpdate, item.Type, code)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	if req.AutoUpdate == nil && req.ImportCode != "" && req.ImportCode != item.ImportCode && (item.Type == "item" || item.Type == "game") {
		var source model.ItemUpdateSource
		result := database.DB.Select("root", "creator").Where("item_id = ?", item.ID).Limit(1).Find(&source)
		if result.Error != nil {
			c.JSON(500, gin.H{"error": "读取自动更新设置失败"})
			return
		}
		if result.RowsAffected != 0 {
			player, err := trp3.ParseExport(req.ImportCode)
			if err != nil || player.Root != source.Root || player.Creator != source.Creator {
				c.JSON(400, gin.H{"error": "玩家字串与已保存的完整代码不匹配。请上传对应的完整代码，或关闭自动更新。"})
				return
			}
		}
	}
	report := scanPlayerCode(item.Type, code, item.GuardReport)
	if report != nil && report.Status != "pass" && (!wasPublished || code != item.ImportCode) {
		isModerator = false
	}
	if item.Status == "published" && item.ReviewStatus == "approved" && !isModerator {
		// 创建或更新待审核编辑记录
		var pendingEdit model.ItemPendingEdit
		err := database.DB.Transaction(func(tx *gorm.DB) error {
			if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).First(&item, item.ID).Error; err != nil {
				return err
			}
			if err := saveItemSource(tx, item.ID, req.AutoUpdate, source); err != nil {
				return err
			}
			err := tx.Where("item_id = ?", item.ID).First(&pendingEdit).Error
			if errors.Is(err, gorm.ErrRecordNotFound) {
				pendingEdit = pendingFromItem(item)
			} else if err != nil {
				return err
			}
			before := pendingEdit

			// 更新待审核编辑的字段
			if req.Name != "" {
				pendingEdit.Name = req.Name
			}
			if req.Description != "" {
				pendingEdit.Description = req.Description
			}
			if req.Icon != "" {
				pendingEdit.Icon = req.Icon
			}
			if req.PreviewImage != nil {
				pendingEdit.PreviewImage = *req.PreviewImage
			}
			if req.DetailContent != "" {
				pendingEdit.DetailContent = req.DetailContent
			}
			if req.ImportCode != "" {
				pendingEdit.ImportCode = req.ImportCode
			}
			if req.RawData != "" {
				pendingEdit.RawData = req.RawData
			}
			if req.RequiresPermission != nil {
				pendingEdit.RequiresPermission = *req.RequiresPermission
			}
			if req.EnableWatermark != nil {
				pendingEdit.EnableWatermark = *req.EnableWatermark
			}
			if req.IsPublic != nil {
				pendingEdit.IsPublic = *req.IsPublic
			}
			if req.AutoUpdate != nil && before == pendingEdit {
				return nil
			}
			if before != pendingEdit {
				pendingEdit.AutoUpdateBaseHash = ""
			}
			pendingEdit.ReviewStatus = "pending"
			pendingEdit.ReviewerID = nil
			pendingEdit.ReviewComment = ""
			pendingEdit.ReviewedAt = nil

			if pendingEdit.ImportCode == code {
				pendingEdit.GuardReport = report.Stored()
			}
			return persistItemEdit(tx, &pendingEdit, item.Type)
		})
		if err != nil {
			c.JSON(500, gin.H{"error": "保存道具更新失败"})
			return
		}
		if req.AutoUpdate != nil && req.AutoUpdate.Enabled {
			s.wakeItemUpdates(item.ID)
		}
		if req.AutoUpdate != nil && pendingEdit.ID == 0 {
			c.JSON(200, gin.H{"code": 0, "message": "自动更新设置已保存", "settings_only": true})
			return
		}

		c.JSON(http.StatusOK, gin.H{
			"code":    0,
			"message": "编辑已提交审核，原道具保持不变",
			"data": func() model.Item {
				cloned := item
				ensureItemPreviewUpdatedAt(&cloned)
				cloned.PreviewImage = buildItemPreviewURL(cloned, strings.TrimSpace(cloned.PreviewImage) != "")
				return cloned
			}(),
			"pending": pendingEdit,
		})
		return
	}

	// 版主/管理员或未发布道具：直接修改
	item.GuardReport = report.Stored()
	if req.Name != "" {
		item.Name = req.Name
	}
	if req.Description != "" {
		item.Description = req.Description
	}
	if req.DetailContent != "" {
		item.DetailContent = req.DetailContent
	}
	if req.Icon != "" {
		item.Icon = req.Icon
	}
	if req.PreviewImage != nil {
		if item.PreviewImage != *req.PreviewImage {
			now := time.Now()
			item.PreviewImageUpdatedAt = &now
		}
		item.PreviewImage = *req.PreviewImage
	}
	if req.ImportCode != "" {
		item.ImportCode = req.ImportCode
	}
	if req.RawData != "" {
		item.RawData = req.RawData
	}
	if req.RequiresPermission != nil {
		item.RequiresPermission = *req.RequiresPermission
	}
	if req.EnableWatermark != nil {
		item.EnableWatermark = *req.EnableWatermark
	}
	if req.IsPublic != nil {
		item.IsPublic = *req.IsPublic
	}

	// 处理标签更新
	if req.TagIDs != nil {
		// 删除旧标签
		database.DB.Where("item_id = ?", item.ID).Delete(&model.ItemTag{})
		// 添加新标签
		for _, tagID := range req.TagIDs {
			itemTag := model.ItemTag{
				ItemID:  item.ID,
				TagID:   tagID,
				AddedBy: userID,
			}
			database.DB.Create(&itemTag)
		}
	}

	// 处理状态变更
	if req.Status == "published" {
		if isModerator {
			item.Status = "published"
			item.ReviewStatus = "approved"
		} else {
			item.Status = "pending"
			item.ReviewStatus = "pending"
		}
	} else if req.Status == "draft" {
		item.Status = "draft"
		item.ReviewStatus = ""
	}

	if err := database.DB.Transaction(func(tx *gorm.DB) error {
		if err := tx.Save(&item).Error; err != nil {
			return err
		}
		if err := saveItemSource(tx, item.ID, req.AutoUpdate, source); err != nil {
			return err
		}
		if item.Status == "published" && item.ReviewStatus == "approved" {
			if _, err := service.AwardActivityReward(tx, userID, "item_publish", fmt.Sprintf("item:%d", item.ID), 0, service.ItemPublishExperience); err != nil {
				return err
			}
		}
		return nil
	}); err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}
	ensureItemPreviewUpdatedAt(&item)
	item.PreviewImage = buildItemPreviewURL(item, strings.TrimSpace(item.PreviewImage) != "")

	if item.Status != "draft" {
		mentionMessage := "在作品《" + item.Name + "》中提到了你"
		service.CreateMentionNotifications(userID, "item", item.ID, mentionMessage, item.DetailContent, item.Description)
	}
	if wasPublished && item.Status == "published" && item.ReviewStatus == "approved" {
		if req.AutoUpdate != nil && req.AutoUpdate.Enabled {
			s.wakeItemUpdates(item.ID)
		}
		notifyItemFollowers(item)
	}

	c.JSON(http.StatusOK, gin.H{
		"code": 0,
		"data": item,
	})
}

// deleteItem 删除道具
func (s *Server) deleteItem(c *gin.Context) {
	userID := c.GetUint("user_id")
	id := c.Param("id")

	var item model.Item
	if err := database.DB.First(&item, id).Error; err != nil {
		c.JSON(http.StatusNotFound, gin.H{"error": "道具不存在"})
		return
	}

	// 验证权限：只有作者可以删除
	if item.AuthorID != userID {
		c.JSON(http.StatusForbidden, gin.H{"error": "无权删除此道具"})
		return
	}
	commentImageURLs, err := loadCommentImageURLs(database.DB, &model.ItemComment{}, "item_id = ?", item.ID)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "读取评论配图失败"})
		return
	}

	// 删除关联数据
	database.DB.Where("item_id = ?", id).Delete(&model.ItemTag{})
	database.DB.Where("item_id = ?", id).Delete(&model.ItemComment{})
	database.DB.Where("item_id = ?", id).Delete(&model.ItemLike{})
	database.DB.Where("item_id = ?", id).Delete(&model.ItemFavorite{})
	database.DB.Where("item_id = ?", id).Delete(&model.ItemFollow{})
	database.DB.Where("item_id = ?", id).Delete(&model.ItemRating{})

	var itemImages []model.ItemImage
	database.DB.Where("item_id = ?", id).Find(&itemImages)
	s.cleanupItemImages(c, item, itemImages)
	database.DB.Where("item_id = ?", id).Delete(&model.ItemImage{})

	// 删除道具
	if err := database.DB.Delete(&item).Error; err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}
	s.cleanupCommentImageURLs(c, commentImageURLs...)

	c.JSON(http.StatusOK, gin.H{
		"code":    0,
		"message": "删除成功",
	})
}

// downloadItem 记录下载
func (s *Server) downloadItem(c *gin.Context) {
	userID := c.GetUint("user_id")
	id := c.Param("id")
	var item model.Item

	if err := database.DB.First(&item, id).Error; err != nil {
		c.JSON(http.StatusNotFound, gin.H{"error": "Item not found"})
		return
	}

	if userID != item.AuthorID && (item.Status != "published" || item.ReviewStatus != "approved" ||
		!item.IsPublic || isContentHidden(userID, reportTargetItem, item.ID) || isUserBlocked(userID, item.AuthorID)) {
		c.JSON(404, gin.H{"error": "道具不存在"})
		return
	}
	var req struct {
		Pairing string `json:"pairing"`
	}
	if c.Request.ContentLength != 0 && (c.Request.ContentLength > 2048 || c.ShouldBindJSON(&req) != nil) {
		c.JSON(400, gin.H{"error": "领取参数无效"})
		return
	}
	// 检查用户是否已经下载过（每用户每道具最多贡献1次下载量）
	var existingDownload model.ItemDownload
	err := database.DB.Where("item_id = ? AND user_id = ?", item.ID, userID).First(&existingDownload).Error

	if err != nil {
		if err := database.DB.Transaction(func(tx *gorm.DB) error {
			download := model.ItemDownload{
				ItemID: item.ID,
				UserID: userID,
			}
			if err := tx.Create(&download).Error; err != nil {
				return err
			}
			if err := tx.Model(&item).Update("downloads", item.Downloads+1).Error; err != nil {
				return err
			}
			if item.AuthorID != userID {
				if _, err := service.AwardActivityReward(tx, item.AuthorID, "item_download_received", fmt.Sprintf("item:%d:downloader:%d", item.ID, userID), 0, service.ItemDownloadRewardExperience); err != nil {
					return err
				}
			}
			return nil
		}); err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
			return
		}
	}
	// 如果已下载过，不增加下载次数，但仍返回导入代码

	c.JSON(http.StatusOK, gin.H{
		"code": 0,
		"data": gin.H{
			"import_code": s.itemDistributionCode(item, req.Pairing),
		},
	})
}

// rateItem 评分
func (s *Server) rateItem(c *gin.Context) {
	userID := c.GetUint("user_id")
	id := c.Param("id")

	var req struct {
		Rating int `json:"rating" binding:"required,min=1,max=5"`
	}

	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": validator.TranslateError(err)})
		return
	}

	// 检查道具是否存在
	var item model.Item
	if err := database.DB.First(&item, id).Error; err != nil {
		c.JSON(http.StatusNotFound, gin.H{"error": "Item not found"})
		return
	}

	// 创建或更新评分
	var rating model.ItemRating
	result := database.DB.Where("item_id = ? AND user_id = ?", id, userID).First(&rating)

	if result.Error != nil {
		// 创建新评分
		rating = model.ItemRating{
			ItemID: item.ID,
			UserID: userID,
			Rating: req.Rating,
		}
		database.DB.Create(&rating)
	} else {
		// 更新评分
		database.DB.Model(&rating).Update("rating", req.Rating)
	}

	// 重新计算平均评分
	var avgRating float64
	var count int64
	database.DB.Model(&model.ItemRating{}).Where("item_id = ?", id).Count(&count)
	database.DB.Model(&model.ItemRating{}).Where("item_id = ?", id).Select("AVG(rating)").Scan(&avgRating)

	database.DB.Model(&item).Updates(map[string]interface{}{
		"rating":       avgRating,
		"rating_count": count,
	})

	c.JSON(http.StatusOK, gin.H{
		"code": 0,
		"data": gin.H{
			"rating":       avgRating,
			"rating_count": count,
		},
	})
}

// getItemComments 获取道具评论
func (s *Server) getItemComments(c *gin.Context) {
	id := c.Param("id")
	userID := c.GetUint("userID")
	itemID, _ := strconv.ParseUint(id, 10, 32)
	if isContentHidden(userID, reportTargetItem, uint(itemID)) {
		c.JSON(http.StatusNotFound, gin.H{"error": "道具不存在"})
		return
	}
	var comments []model.ItemComment

	if err := visibleCommentImages(database.DB.Where("item_id = ?", id)).Order("created_at ASC").Find(&comments).Error; err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}
	if userID != 0 {
		blockedIDs, err := getBlockedUserIDs(userID)
		if err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"error": "加载评论失败"})
			return
		}
		if len(blockedIDs) > 0 {
			filtered := make([]model.ItemComment, 0, len(comments))
			blockedMap := make(map[uint]struct{}, len(blockedIDs))
			for _, blockedID := range blockedIDs {
				blockedMap[blockedID] = struct{}{}
			}
			for _, comment := range comments {
				if _, blocked := blockedMap[comment.UserID]; blocked {
					continue
				}
				filtered = append(filtered, comment)
			}
			comments = filtered
		}

		hiddenCommentIDs, err := hiddenContentIDs(userID, reportTargetItemComment)
		if err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"error": "加载评论失败"})
			return
		}
		if len(hiddenCommentIDs) > 0 {
			hiddenMap := make(map[uint]struct{}, len(hiddenCommentIDs))
			for _, hiddenID := range hiddenCommentIDs {
				hiddenMap[hiddenID] = struct{}{}
			}
			filtered := make([]model.ItemComment, 0, len(comments))
			for _, comment := range comments {
				if _, hidden := hiddenMap[comment.ID]; hidden {
					continue
				}
				filtered = append(filtered, comment)
			}
			comments = filtered
		}
	}

	// 获取评论者信息
	type CommentWithUser struct {
		model.ItemComment
		Username        string `json:"username"`
		Avatar          string `json:"avatar"`
		NameColor       string `json:"name_color"`
		NameBold        bool   `json:"name_bold"`
		ForumLevel      int    `json:"forum_level"`
		ForumLevelName  string `json:"forum_level_name"`
		ForumLevelColor string `json:"forum_level_color"`
		ForumLevelBold  bool   `json:"forum_level_bold"`
	}

	var result []CommentWithUser
	for _, comment := range comments {
		comment.Content = compatibleCommentContent(comment.Content, comment.ImageURL, comment.ImageReviewStatus)
		var user model.User
		database.DB.Select("id", "username", "avatar", "avatar_review_status", "avatar_reviewed_at", "role", "is_sponsor", "sponsor_level", "sponsor_color", "sponsor_bold", "name_style_preference", "activity_experience", "updated_at").First(&user, comment.UserID)
		nameColor, nameBold := userDisplayStyle(user)
		levelInfo := resolveForumLevelInfo(user.ActivityExperience)
		result = append(result, CommentWithUser{
			ItemComment:     comment,
			Username:        user.Username,
			Avatar:          userAvatarURL(s.cfg.Server.ApiHost, user),
			NameColor:       nameColor,
			NameBold:        nameBold,
			ForumLevel:      levelInfo.Level,
			ForumLevelName:  levelInfo.Name,
			ForumLevelColor: levelInfo.Color,
			ForumLevelBold:  levelInfo.Bold,
		})
	}

	c.JSON(http.StatusOK, gin.H{
		"code": 0,
		"data": result,
	})
}

func recalculateVisibleItemCommentRating(tx *gorm.DB, itemID uint) error {
	var avgRating float64
	var count int64
	if err := visibleCommentImages(tx.Model(&model.ItemComment{})).
		Where("item_id = ? AND rating > 0 AND parent_id IS NULL", itemID).
		Count(&count).Error; err != nil {
		return err
	}
	if count > 0 {
		if err := visibleCommentImages(tx.Model(&model.ItemComment{})).
			Where("item_id = ? AND rating > 0 AND parent_id IS NULL", itemID).
			Select("COALESCE(AVG(rating), 0)").Scan(&avgRating).Error; err != nil {
			return err
		}
	}
	return tx.Model(&model.Item{}).Where("id = ?", itemID).Updates(map[string]interface{}{
		"rating":       avgRating,
		"rating_count": count,
	}).Error
}

func awardItemCommentPublication(tx *gorm.DB, comment model.ItemComment, item model.Item) (bool, error) {
	commentOwnerID := item.AuthorID
	if comment.ParentID != nil {
		var parent model.ItemComment
		if err := tx.Select("user_id").First(&parent, *comment.ParentID).Error; err == nil {
			commentOwnerID = parent.UserID
		} else if !errors.Is(err, gorm.ErrRecordNotFound) {
			return false, err
		}
	}

	if err := recalculateVisibleItemCommentRating(tx, item.ID); err != nil {
		return false, err
	}
	commentReward, err := service.AwardActivityReward(tx, comment.UserID, "item_comment_create", fmt.Sprintf("item-comment:%d", comment.ID), 0, service.CommentCreateExperience)
	if err != nil {
		return false, err
	}
	if commentOwnerID != comment.UserID {
		rewardReference := fmt.Sprintf("item:%d:comment:%d", item.ID, comment.ID)
		if comment.ParentID != nil {
			rewardReference = fmt.Sprintf("item-comment:%d:owner:%d", comment.ID, commentOwnerID)
		}
		if _, err := service.AwardActivityReward(tx, commentOwnerID, "item_comment_received", rewardReference, 0, service.CommentReceivedExperience); err != nil {
			return false, err
		}
	}
	return commentReward.Granted, nil
}

func notifyItemCommentPublication(comment model.ItemComment, item model.Item) {
	notificationPreview := buildCommentNotificationPreview(comment.Content)
	if comment.ParentID != nil {
		var parent model.ItemComment
		parentFound := true
		if err := database.DB.Select("user_id").First(&parent, *comment.ParentID).Error; err != nil {
			if !errors.Is(err, gorm.ErrRecordNotFound) {
				return
			}
			parentFound = false
		}
		if parentFound && parent.UserID != comment.UserID {
			_ = service.CreateNotification(&model.Notification{
				UserID: parent.UserID, Type: "item_comment", ActorID: &comment.UserID,
				TargetType: "item_comment", TargetID: comment.ID,
				Content: "在作品《" + item.Name + "》中回复了你的评论：" + notificationPreview,
			})
		}
		if item.AuthorID != comment.UserID && (!parentFound || item.AuthorID != parent.UserID) {
			_ = service.CreateNotification(&model.Notification{
				UserID: item.AuthorID, Type: "item_comment", ActorID: &comment.UserID,
				TargetType: "item_comment", TargetID: comment.ID,
				Content: "在你的作品《" + item.Name + "》中回复了评论：" + notificationPreview,
			})
		}
	} else if item.AuthorID != comment.UserID {
		_ = service.CreateNotification(&model.Notification{
			UserID: item.AuthorID, Type: "item_comment", ActorID: &comment.UserID,
			TargetType: "item", TargetID: item.ID,
			Content: "评论了你的作品《" + item.Name + "》：" + notificationPreview,
		})
	}

	if comment.Content != "" {
		mentionPreview := service.NormalizeMentionPreview(comment.Content)
		if len([]rune(mentionPreview)) > 50 {
			mentionPreview = string([]rune(mentionPreview)[:50]) + "..."
		}
		mentionMessage := "在作品《" + item.Name + "》的评论中提到了你：" + mentionPreview
		service.CreateMentionNotifications(comment.UserID, "item_comment", comment.ID, mentionMessage, comment.Content)
	}
}

// addItemComment 添加评论（带评分）
func (s *Server) addItemComment(c *gin.Context) {
	userID := c.GetUint("userID")
	id := c.Param("id")

	var req struct {
		Rating   int    `json:"rating" binding:"min=0,max=5"`
		Content  string `json:"content"`
		ImageURL string `json:"image_url"`
		ParentID *uint  `json:"parent_id"`
	}

	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": validator.TranslateError(err)})
		return
	}
	req.Content = strings.TrimSpace(req.Content)
	req.ImageURL = strings.TrimSpace(req.ImageURL)
	if req.Content == "" && req.ImageURL == "" {
		c.JSON(http.StatusBadRequest, gin.H{"error": "评论内容和图片不能同时为空"})
		return
	}
	if !s.requireValidCommentImageReference(c, req.ImageURL) {
		return
	}
	if s.enforcePostCommentHardRules(c, userID, "item_comment", nil, req.Content) {
		return
	}
	if req.ImageURL != "" {
		pendingCount, err := pendingCommentReviewRequestCount(userID)
		if err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"error": "检查待审核评论数量失败"})
			return
		}
		if pendingCount >= maxPendingCommentReviewRequests {
			c.JSON(http.StatusBadRequest, gin.H{"error": "你最多只能同时有5条待审核评论申请"})
			return
		}
	}

	// 验证评论长度：带评分时至少10字
	if req.Rating > 0 && len([]rune(req.Content)) < 10 {
		c.JSON(http.StatusBadRequest, gin.H{"error": "带评分的评价至少需要10个字符"})
		return
	}

	// 检查道具是否存在
	var item model.Item
	if err := database.DB.First(&item, id).Error; err != nil {
		c.JSON(http.StatusNotFound, gin.H{"error": "Item not found"})
		return
	}

	var parent model.ItemComment
	if req.ParentID != nil {
		if req.Rating > 0 {
			c.JSON(http.StatusBadRequest, gin.H{"error": "回复不能携带评分"})
			return
		}
		if err := database.DB.First(&parent, *req.ParentID).Error; err != nil {
			c.JSON(http.StatusNotFound, gin.H{"error": "父评论不存在"})
			return
		}
		if parent.ItemID != item.ID {
			c.JSON(http.StatusBadRequest, gin.H{"error": "父评论不属于该作品"})
			return
		}
		if !isCommentImageVisible(parent.ImageURL, parent.ImageReviewStatus) {
			c.JSON(http.StatusBadRequest, gin.H{"error": "回复目标尚未通过审核"})
			return
		}
	}

	// 检查用户是否已发表过评分评论（只在提交评分时检查）
	if req.Rating > 0 && req.ParentID == nil {
		var existingRatingComment model.ItemComment
		if err := database.DB.
			Where("item_id = ? AND user_id = ? AND rating > 0 AND parent_id IS NULL", id, userID).
			Where("NOT (COALESCE(TRIM(image_url), '') <> '' AND image_review_status = ?)", commentImageReviewRejected).
			First(&existingRatingComment).Error; err == nil {
			c.JSON(http.StatusBadRequest, gin.H{"error": "您已经对此道具发表过评分评价，每个用户只能发表一次评分"})
			return
		}
	}

	itemID, _ := strconv.ParseUint(id, 10, 32)
	comment := model.ItemComment{
		ItemID:            uint(itemID),
		UserID:            userID,
		Rating:            req.Rating,
		Content:           req.Content,
		ImageURL:          req.ImageURL,
		ImageReviewStatus: commentImageReviewNone,
		ParentID:          req.ParentID,
	}
	if req.ImageURL != "" {
		comment.ImageReviewStatus = commentImageReviewPending
	}

	publishImmediately := req.ImageURL == ""
	shouldNotify := false
	if err := database.DB.Transaction(func(tx *gorm.DB) error {
		if err := tx.Create(&comment).Error; err != nil {
			return err
		}
		if publishImmediately {
			var err error
			shouldNotify, err = awardItemCommentPublication(tx, comment, item)
			return err
		}
		return nil
	}); err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}

	if publishImmediately && shouldNotify {
		notifyItemCommentPublication(comment, item)
	}

	c.JSON(http.StatusCreated, gin.H{
		"code": 0,
		"data": comment,
	})
}

// getItemTags 获取道具标签
func (s *Server) getItemTags(c *gin.Context) {
	id := c.Param("id")
	var tags []model.Tag

	if err := database.DB.Joins("JOIN item_tags ON item_tags.tag_id = tags.id").
		Where("item_tags.item_id = ?", id).
		Find(&tags).Error; err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}

	c.JSON(http.StatusOK, gin.H{
		"code": 0,
		"data": tags,
	})
}

// addItemTag 添加道具标签
func (s *Server) addItemTag(c *gin.Context) {
	userID := c.GetUint("user_id")
	id := c.Param("id")

	var req struct {
		TagID uint `json:"tag_id" binding:"required"`
	}

	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": validator.TranslateError(err)})
		return
	}

	// 检查道具是否存在
	var item model.Item
	if err := database.DB.First(&item, id).Error; err != nil {
		c.JSON(http.StatusNotFound, gin.H{"error": "Item not found"})
		return
	}

	// 检查是否已存在
	var existing model.ItemTag
	if err := database.DB.Where("item_id = ? AND tag_id = ?", id, req.TagID).First(&existing).Error; err == nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Tag already exists"})
		return
	}

	itemID, _ := strconv.ParseUint(id, 10, 32)
	itemTag := model.ItemTag{
		ItemID:  uint(itemID),
		TagID:   req.TagID,
		AddedBy: userID,
	}

	if err := database.DB.Create(&itemTag).Error; err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}

	c.JSON(http.StatusCreated, gin.H{
		"code": 0,
		"data": itemTag,
	})
}

// removeItemTag 移除道具标签
func (s *Server) removeItemTag(c *gin.Context) {
	id := c.Param("id")
	tagID := c.Param("tagId")

	if err := database.DB.Where("item_id = ? AND tag_id = ?", id, tagID).Delete(&model.ItemTag{}).Error; err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}

	c.JSON(http.StatusOK, gin.H{
		"code":    0,
		"message": "Tag removed",
	})
}

// likeItem 点赞道具
func (s *Server) likeItem(c *gin.Context) {
	userID := c.GetUint("user_id")
	id := c.Param("id")

	// 检查道具是否存在
	var item model.Item
	if err := database.DB.First(&item, id).Error; err != nil {
		c.JSON(http.StatusNotFound, gin.H{"error": "Item not found"})
		return
	}

	// 检查是否已点赞
	var existing model.ItemLike
	if err := database.DB.Where("item_id = ? AND user_id = ?", id, userID).First(&existing).Error; err == nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Already liked"})
		return
	}

	itemID, _ := strconv.ParseUint(id, 10, 32)
	if err := database.DB.Transaction(func(tx *gorm.DB) error {
		like := model.ItemLike{
			ItemID: uint(itemID),
			UserID: userID,
		}

		if err := tx.Create(&like).Error; err != nil {
			return err
		}

		if err := tx.Model(&item).Update("like_count", item.LikeCount+1).Error; err != nil {
			return err
		}
		if _, err := service.ApplyDailyFirstLikeBonus(tx, userID, time.Now()); err != nil {
			return err
		}
		if item.AuthorID != userID {
			if _, err := service.AwardActivityReward(tx, item.AuthorID, "item_like_received", fmt.Sprintf("item:%d:liker:%d", item.ID, userID), service.ItemLikeRewardPoints, service.ItemLikeRewardExperience); err != nil {
				return err
			}
		}
		return nil
	}); err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}

	// 创建通知（不给自己发通知）
	if item.AuthorID != userID {
		content := "点赞了你的道具《" + item.Name + "》"

		notification := model.Notification{
			UserID:     item.AuthorID,
			Type:       "item_like",
			ActorID:    &userID,
			TargetType: "item",
			TargetID:   uint(itemID),
			Content:    content,
		}
		service.CreateNotification(&notification)
	}

	c.JSON(http.StatusOK, gin.H{
		"code": 0,
		"data": gin.H{"like_count": item.LikeCount + 1},
	})
}

// unlikeItem 取消点赞
func (s *Server) unlikeItem(c *gin.Context) {
	userID := c.GetUint("user_id")
	id := c.Param("id")

	// 检查道具是否存在
	var item model.Item
	if err := database.DB.First(&item, id).Error; err != nil {
		c.JSON(http.StatusNotFound, gin.H{"error": "Item not found"})
		return
	}

	result := database.DB.Where("item_id = ? AND user_id = ?", id, userID).Delete(&model.ItemLike{})
	if result.RowsAffected == 0 {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Not liked yet"})
		return
	}

	// 更新点赞数
	newCount := item.LikeCount - 1
	if newCount < 0 {
		newCount = 0
	}
	database.DB.Model(&item).Update("like_count", newCount)

	c.JSON(http.StatusOK, gin.H{
		"code": 0,
		"data": gin.H{"like_count": newCount},
	})
}

// favoriteItem 收藏道具
func (s *Server) favoriteItem(c *gin.Context) {
	userID := c.GetUint("user_id")
	id := c.Param("id")

	var item model.Item
	if err := database.DB.First(&item, id).Error; err != nil {
		c.JSON(http.StatusNotFound, gin.H{"error": "Item not found"})
		return
	}

	var existing model.ItemFavorite
	if err := database.DB.Where("item_id = ? AND user_id = ?", id, userID).First(&existing).Error; err == nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Already favorited"})
		return
	}

	itemID, _ := strconv.ParseUint(id, 10, 32)
	fav := model.ItemFavorite{
		ItemID: uint(itemID),
		UserID: userID,
	}

	if err := database.DB.Create(&fav).Error; err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}

	database.DB.Model(&item).Update("favorite_count", item.FavoriteCount+1)

	c.JSON(http.StatusOK, gin.H{
		"code": 0,
		"data": gin.H{"favorite_count": item.FavoriteCount + 1},
	})
}

// unfavoriteItem 取消收藏
func (s *Server) unfavoriteItem(c *gin.Context) {
	userID := c.GetUint("user_id")
	id := c.Param("id")

	var item model.Item
	if err := database.DB.First(&item, id).Error; err != nil {
		c.JSON(http.StatusNotFound, gin.H{"error": "Item not found"})
		return
	}

	result := database.DB.Where("item_id = ? AND user_id = ?", id, userID).Delete(&model.ItemFavorite{})
	if result.RowsAffected == 0 {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Not favorited yet"})
		return
	}

	newCount := item.FavoriteCount - 1
	if newCount < 0 {
		newCount = 0
	}
	database.DB.Model(&item).Update("favorite_count", newCount)

	c.JSON(http.StatusOK, gin.H{
		"code": 0,
		"data": gin.H{"favorite_count": newCount},
	})
}
