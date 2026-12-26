package api

import (
	"encoding/json"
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

var (
	errCommentImageMissing         = errors.New("comment image missing")
	errCommentImageAlreadyReviewed = errors.New("comment image already reviewed")
)

// logAdminAction 记录管理员操作日志
func logAdminAction(c *gin.Context, actionType, targetType string, targetID uint, targetName string, details map[string]interface{}) {
	userID := c.GetUint("userID")

	var user model.User
	database.DB.Select("username, role").First(&user, userID)

	detailsJSON := ""
	if details != nil {
		if jsonBytes, err := json.Marshal(details); err == nil {
			detailsJSON = string(jsonBytes)
		}
	}

	log := model.AdminActionLog{
		OperatorID:   userID,
		OperatorName: user.Username,
		OperatorRole: user.Role,
		ActionType:   actionType,
		TargetType:   targetType,
		TargetID:     targetID,
		TargetName:   targetName,
		Details:      detailsJSON,
		IPAddress:    c.ClientIP(),
	}
	database.DB.Create(&log)
}

// ReviewRequest 审核请求
type ReviewRequest struct {
	ScanHash string `json:"scan_hash"`
	Action   string `json:"action" binding:"required"` // approve|reject
	Comment  string `json:"comment"`                   // 审核意见
}

var errStalePostEditReview = errors.New("stale post edit review")

func latestPendingPostEditIDsQuery(db *gorm.DB) *gorm.DB {
	return db.Model(&model.PostEditRequest{}).
		Joins("JOIN posts ON posts.id = post_edit_requests.post_id").
		Select("MAX(post_edit_requests.id)").
		Where("post_edit_requests.status = ?", "pending").
		Group("post_edit_requests.post_id")
}

func latestPendingPostEditQuery(db *gorm.DB) *gorm.DB {
	return db.Model(&model.PostEditRequest{}).
		Joins("JOIN posts ON posts.id = post_edit_requests.post_id").
		Where("post_edit_requests.status = ?", "pending").
		Where("post_edit_requests.id IN (?)", latestPendingPostEditIDsQuery(db))
}

func latestPendingPostEditID(db *gorm.DB, postID uint) (uint, error) {
	var latestID uint
	err := db.Model(&model.PostEditRequest{}).
		Joins("JOIN posts ON posts.id = post_edit_requests.post_id").
		Select("COALESCE(MAX(post_edit_requests.id), 0)").
		Where("post_edit_requests.post_id = ? AND post_edit_requests.status = ?", postID, "pending").
		Scan(&latestID).Error
	return latestID, err
}

func buildModerationNotification(subject, action, comment string) string {
	subject = strings.TrimSpace(subject)
	if subject == "" {
		subject = "内容"
	}

	if action == "reject" {
		message := "你的" + subject + "审核未通过。"
		if trimmed := strings.TrimSpace(comment); trimmed != "" {
			message += " 原因：" + trimmed
		}
		return message
	}

	return "你的" + subject + "审核已通过。"
}

func notifyModerationResult(userID uint, targetType string, targetID uint, subject, action, comment string) {
	_ = service.CreateNotification(&model.Notification{
		UserID:     userID,
		Type:       "system",
		TargetType: targetType,
		TargetID:   targetID,
		Content:    buildModerationNotification(subject, action, comment),
	})
}

// ========== 帖子审核 ==========

// listPendingPosts 获取待审核帖子列表
func (s *Server) listPendingPosts(c *gin.Context) {
	page, _ := strconv.Atoi(c.DefaultQuery("page", "1"))
	pageSize, _ := strconv.Atoi(c.DefaultQuery("page_size", "20"))
	category := c.Query("category")

	query := database.DB.Model(&model.Post{}).
		Where("review_status = ?", "pending")

	if category != "" {
		query = query.Where("category = ?", category)
	}

	var total int64
	query.Count(&total)

	offset := (page - 1) * pageSize
	var posts []model.Post
	query.Order("created_at ASC").Offset(offset).Limit(pageSize).Find(&posts)

	// 获取作者信息
	authorIDs := make([]uint, len(posts))
	for i, p := range posts {
		authorIDs[i] = p.AuthorID
	}

	var users []model.User
	if len(authorIDs) > 0 {
		database.DB.Where("id IN ?", authorIDs).Find(&users)
	}
	userMap := make(map[uint]model.User)
	for _, u := range users {
		userMap[u.ID] = u
	}

	type PostWithAuthor struct {
		model.Post
		AuthorName      string `json:"author_name"`
		AuthorNameColor string `json:"author_name_color"`
		AuthorNameBold  bool   `json:"author_name_bold"`
	}
	result := make([]PostWithAuthor, len(posts))
	for i, p := range posts {
		author := userMap[p.AuthorID]
		nameColor, nameBold := userDisplayStyle(author)
		ensurePostCoverUpdatedAt(&p)
		p.CoverImage = postCoverURL(p)
		result[i] = PostWithAuthor{
			Post:            p,
			AuthorName:      author.Username,
			AuthorNameColor: nameColor,
			AuthorNameBold:  nameBold,
		}
	}

	c.JSON(http.StatusOK, gin.H{"posts": result, "total": total})
}

// reviewPost 审核帖子
func (s *Server) reviewPost(c *gin.Context) {
	userID := c.GetUint("userID")
	id, _ := strconv.ParseUint(c.Param("id"), 10, 32)

	var post model.Post
	if err := database.DB.First(&post, id).Error; err != nil {
		c.JSON(http.StatusNotFound, gin.H{"error": "帖子不存在"})
		return
	}

	var req ReviewRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": validator.TranslateError(err)})
		return
	}

	now := time.Now()
	post.ReviewerID = &userID
	post.ReviewComment = req.Comment
	post.ReviewedAt = &now

	if req.Action == "approve" {
		post.ReviewStatus = "approved"
		post.Status = "published"
	} else if req.Action == "reject" {
		post.ReviewStatus = "rejected"
		post.Status = "draft"
	} else {
		c.JSON(http.StatusBadRequest, gin.H{"error": "无效的审核操作"})
		return
	}

	if err := database.DB.Transaction(func(tx *gorm.DB) error {
		if err := tx.Save(&post).Error; err != nil {
			return err
		}
		if req.Action == "approve" {
			if _, err := service.AwardActivityReward(tx, post.AuthorID, "post_publish", fmt.Sprintf("post:%d", post.ID), 0, service.PostPublishExperience); err != nil {
				return err
			}
		}
		return nil
	}); err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "审核失败"})
		return
	}
	s.bumpPostListCache(c.Request.Context())

	// 记录日志
	logAdminAction(c, "review_post", "post", uint(id), post.Title, map[string]interface{}{
		"action":  req.Action,
		"comment": req.Comment,
	})
	notifyModerationResult(post.AuthorID, "post", post.ID, "帖子《"+post.Title+"》", req.Action, req.Comment)

	ensurePostCoverUpdatedAt(&post)
	post.CoverImage = postCoverURL(post)
	c.JSON(http.StatusOK, gin.H{"message": "审核完成", "post": post})
}

// listPendingEdits 获取待审核的帖子编辑列表
func (s *Server) listPendingEdits(c *gin.Context) {
	page, _ := strconv.Atoi(c.DefaultQuery("page", "1"))
	pageSize, _ := strconv.Atoi(c.DefaultQuery("page_size", "20"))

	query := latestPendingPostEditQuery(database.DB)

	var total int64
	query.Count(&total)

	offset := (page - 1) * pageSize
	var edits []model.PostEditRequest
	query.Order("post_edit_requests.created_at ASC").Offset(offset).Limit(pageSize).Find(&edits)

	// 获取原帖子和作者信息
	type EditWithInfo struct {
		model.PostEditRequest
		AuthorName      string `json:"author_name"`
		AuthorNameColor string `json:"author_name_color"`
		AuthorNameBold  bool   `json:"author_name_bold"`
		OriginalTitle   string `json:"original_title"`
	}

	result := make([]EditWithInfo, len(edits))
	for i, edit := range edits {
		var user model.User
		database.DB.First(&user, edit.AuthorID)
		nameColor, nameBold := userDisplayStyle(user)
		var post model.Post
		database.DB.Select("title").First(&post, edit.PostID)
		result[i] = EditWithInfo{
			PostEditRequest: edit,
			AuthorName:      user.Username,
			AuthorNameColor: nameColor,
			AuthorNameBold:  nameBold,
			OriginalTitle:   post.Title,
		}
	}

	c.JSON(http.StatusOK, gin.H{"edits": result, "total": total})
}

// reviewPostEdit 审核帖子编辑
func (s *Server) reviewPostEdit(c *gin.Context) {
	userID := c.GetUint("userID")
	id, _ := strconv.ParseUint(c.Param("id"), 10, 32)

	var edit model.PostEditRequest
	if err := database.DB.First(&edit, id).Error; err != nil {
		c.JSON(http.StatusNotFound, gin.H{"error": "编辑记录不存在"})
		return
	}

	var req ReviewRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": validator.TranslateError(err)})
		return
	}
	if req.Action != "approve" && req.Action != "reject" {
		c.JSON(http.StatusBadRequest, gin.H{"error": "无效的审核操作"})
		return
	}
	if edit.Status != "pending" {
		c.JSON(http.StatusConflict, gin.H{"error": "该编辑审核已处理，请刷新列表"})
		return
	}

	now := time.Now()
	var reviewedPost *model.Post
	var orphanEditCleaned bool

	err := database.DB.Transaction(func(tx *gorm.DB) error {
		var post model.Post
		if err := tx.First(&post, edit.PostID).Error; err != nil {
			if errors.Is(err, gorm.ErrRecordNotFound) {
				orphanEditCleaned = true
				return tx.Where("post_id = ?", edit.PostID).Delete(&model.PostEditRequest{}).Error
			}
			return err
		}

		latestID, err := latestPendingPostEditID(tx, edit.PostID)
		if err != nil {
			return err
		}
		if latestID != edit.ID {
			return errStalePostEditReview
		}

		edit.ReviewerID = &userID
		edit.ReviewedAt = &now

		if req.Action == "approve" {
			// 审核通过：将最终一次编辑内容应用到原帖子。
			post.Title = edit.Title
			post.Content = edit.Content
			post.ContentType = edit.ContentType
			if post.CoverImage != edit.CoverImage {
				post.CoverImage = edit.CoverImage
				post.CoverImageUpdatedAt = &now
			}
			post.Category = edit.Category
			post.Region = edit.Region
			post.Address = edit.Address
			if edit.Category == "event" {
				post.EventType = edit.EventType
				post.EventStartTime = edit.EventStartTime
				post.EventEndTime = edit.EventEndTime
				post.EventColor = edit.EventColor
			} else {
				post.EventType = ""
				post.EventStartTime = nil
				post.EventEndTime = nil
				post.EventColor = ""
			}
			if err := tx.Save(&post).Error; err != nil {
				return err
			}
			reviewedPost = &post
		} else {
			edit.Status = "rejected"
		}

		return tx.Where("post_id = ?", edit.PostID).Delete(&model.PostEditRequest{}).Error
	})
	if err != nil {
		if errors.Is(err, errStalePostEditReview) {
			c.JSON(http.StatusConflict, gin.H{"error": "该帖子已有更新的编辑审核，请刷新后处理最终版本"})
			return
		}
		c.JSON(http.StatusInternalServerError, gin.H{"error": "审核失败"})
		return
	}
	if orphanEditCleaned {
		c.JSON(http.StatusOK, gin.H{"message": "原帖子不存在，已清理遗留编辑审核"})
		return
	}

	if req.Action == "approve" {
		s.bumpPostListCache(c.Request.Context())
		notifyPostFollowers(*reviewedPost)
		notifyModerationResult(edit.AuthorID, "post", reviewedPost.ID, "帖子《"+reviewedPost.Title+"》的编辑", "approve", req.Comment)

		ensurePostCoverUpdatedAt(reviewedPost)
		reviewedPost.CoverImage = postCoverURL(*reviewedPost)
		c.JSON(http.StatusOK, gin.H{"message": "编辑已通过并应用", "post": reviewedPost})
		return
	}

	c.JSON(http.StatusOK, gin.H{"message": "编辑已拒绝", "edit": edit})
}

// ========== 道具审核 ==========

// listPendingItems 获取待审核道具列表
func (s *Server) listPendingItems(c *gin.Context) {
	page, _ := strconv.Atoi(c.DefaultQuery("page", "1"))
	pageSize, _ := strconv.Atoi(c.DefaultQuery("page_size", "20"))
	itemType := c.Query("type")

	query := database.DB.Model(&model.Item{}).
		Where("review_status = ?", "pending")

	if itemType != "" {
		query = query.Where("type = ?", itemType)
	}

	var total int64
	query.Count(&total)

	offset := (page - 1) * pageSize
	var items []model.Item
	query.Order("created_at ASC").Offset(offset).Limit(pageSize).Find(&items)

	// 获取作者信息
	authorIDs := make([]uint, len(items))
	for i, item := range items {
		authorIDs[i] = item.AuthorID
	}

	var users []model.User
	if len(authorIDs) > 0 {
		database.DB.Where("id IN ?", authorIDs).Find(&users)
	}
	userMap := make(map[uint]model.User)
	for _, u := range users {
		userMap[u.ID] = u
	}

	type ItemWithAuthor struct {
		model.Item
		Guard           *trp3.Report `json:"guard,omitempty"`
		AuthorName      string       `json:"author_name"`
		AuthorNameColor string       `json:"author_name_color"`
		AuthorNameBold  bool         `json:"author_name_bold"`
	}
	result := make([]ItemWithAuthor, len(items))
	for i, item := range items {
		author := userMap[item.AuthorID]
		nameColor, nameBold := userDisplayStyle(author)
		ensureItemPreviewUpdatedAt(&item)
		item.PreviewImage = buildItemPreviewURL(item, strings.TrimSpace(item.PreviewImage) != "")
		result[i] = ItemWithAuthor{
			Item:            item,
			Guard:           s.scanPlayerCode(item.Type, item.ImportCode, item.GuardReport),
			AuthorName:      author.Username,
			AuthorNameColor: nameColor,
			AuthorNameBold:  nameBold,
		}
	}

	c.JSON(http.StatusOK, gin.H{"items": result, "total": total})
}

// reviewItem 审核道具
func (s *Server) reviewItem(c *gin.Context) {
	userID := c.GetUint("userID")
	id, _ := strconv.ParseUint(c.Param("id"), 10, 32)

	var item model.Item
	if err := database.DB.First(&item, id).Error; err != nil {
		c.JSON(http.StatusNotFound, gin.H{"error": "道具不存在"})
		return
	}

	var req ReviewRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": validator.TranslateError(err)})
		return
	}

	now := time.Now()
	report := s.scanPlayerCode(item.Type, item.ImportCode, item.GuardReport)
	if checkReview(report, req) != nil {
		c.JSON(409, gin.H{"error": errStaleGuard.Error()})
		return
	}
	item.GuardReport = report.Stored()
	item.ReviewerID = &userID
	item.ReviewComment = req.Comment
	item.ReviewedAt = &now

	if req.Action == "approve" {
		item.ReviewStatus = "approved"
		item.Status = "published"
	} else if req.Action == "reject" {
		item.ReviewStatus = "rejected"
		item.Status = "draft"
	} else {
		c.JSON(http.StatusBadRequest, gin.H{"error": "无效的审核操作"})
		return
	}

	if err := database.DB.Transaction(func(tx *gorm.DB) error {
		write := tx.Model(&item).Where("review_status = ? AND import_code = ?", "pending", item.ImportCode).
			Select("review_status", "status", "reviewer_id", "review_comment", "reviewed_at", "guard_report").Updates(&item)
		if write.Error != nil {
			return write.Error
		}
		if write.RowsAffected != 1 {
			return errStaleGuard
		}
		if req.Action == "approve" {
			if _, err := service.AwardActivityReward(tx, item.AuthorID, "item_publish", fmt.Sprintf("item:%d", item.ID), 0, service.ItemPublishExperience); err != nil {
				return err
			}
		}
		return nil
	}); err != nil {
		if errors.Is(err, errStaleGuard) {
			c.JSON(409, gin.H{"error": err.Error()})
			return
		}
		c.JSON(http.StatusInternalServerError, gin.H{"error": "审核失败"})
		return
	}

	// 记录日志
	logAdminAction(c, "review_item", "item", uint(id), item.Name, map[string]interface{}{
		"action":  req.Action,
		"comment": req.Comment,
	})
	notifyModerationResult(item.AuthorID, "item", item.ID, "道具《"+item.Name+"》", req.Action, req.Comment)
	if req.Action == "approve" {
		s.wakeItemUpdates(item.ID)
	}

	ensureItemPreviewUpdatedAt(&item)
	item.PreviewImage = buildItemPreviewURL(item, strings.TrimSpace(item.PreviewImage) != "")
	c.JSON(http.StatusOK, gin.H{"message": "审核完成", "item": item})
}

// listPendingPostCommentImages 获取待审核的帖子评论图片
func (s *Server) listPendingPostCommentImages(c *gin.Context) {
	page, _ := strconv.Atoi(c.DefaultQuery("page", "1"))
	pageSize, _ := strconv.Atoi(c.DefaultQuery("page_size", "20"))
	status := strings.TrimSpace(c.DefaultQuery("status", "pending"))
	if status != "pending" && status != "approved" && status != "rejected" {
		c.JSON(http.StatusBadRequest, gin.H{"error": "无效的status参数"})
		return
	}

	query := database.DB.Model(&model.Comment{}).
		Where("COALESCE(BTRIM(image_url), '') <> ''").
		Where("image_review_status = ?", status)

	var total int64
	query.Count(&total)

	offset := (page - 1) * pageSize
	var comments []model.Comment
	query.Order("created_at ASC").Offset(offset).Limit(pageSize).Find(&comments)

	authorIDs := make([]uint, 0, len(comments))
	postIDs := make([]uint, 0, len(comments))
	for _, comment := range comments {
		authorIDs = append(authorIDs, comment.AuthorID)
		postIDs = append(postIDs, comment.PostID)
	}

	var users []model.User
	if len(authorIDs) > 0 {
		database.DB.Where("id IN ?", authorIDs).Find(&users)
	}
	userMap := make(map[uint]model.User)
	for _, u := range users {
		userMap[u.ID] = u
	}

	var posts []model.Post
	if len(postIDs) > 0 {
		database.DB.Select("id, title").Where("id IN ?", postIDs).Find(&posts)
	}
	postMap := make(map[uint]model.Post)
	for _, p := range posts {
		postMap[p.ID] = p
	}

	type commentImageReviewItem struct {
		model.Comment
		AuthorName string `json:"author_name"`
		PostTitle  string `json:"post_title"`
	}
	result := make([]commentImageReviewItem, len(comments))
	for i, comment := range comments {
		result[i] = commentImageReviewItem{
			Comment:    comment,
			AuthorName: userMap[comment.AuthorID].Username,
			PostTitle:  postMap[comment.PostID].Title,
		}
	}

	c.JSON(http.StatusOK, gin.H{"comments": result, "total": total})
}

// reviewPostCommentImage 审核帖子评论图片
func (s *Server) reviewPostCommentImage(c *gin.Context) {
	userID := c.GetUint("userID")
	id, _ := strconv.ParseUint(c.Param("id"), 10, 32)

	var req ReviewRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": validator.TranslateError(err)})
		return
	}
	if req.Action != "approve" && req.Action != "reject" {
		c.JSON(http.StatusBadRequest, gin.H{"error": "无效的审核操作"})
		return
	}

	now := time.Now()
	reviewComment := strings.TrimSpace(req.Comment)
	nextStatus := commentImageReviewRejected
	if req.Action == "approve" {
		nextStatus = commentImageReviewApproved
	}
	var comment model.Comment
	var post model.Post
	shouldNotify := false
	if err := database.DB.Transaction(func(tx *gorm.DB) error {
		if err := tx.First(&comment, id).Error; err != nil {
			return err
		}
		if strings.TrimSpace(comment.ImageURL) == "" {
			return errCommentImageMissing
		}
		if comment.ImageReviewStatus != commentImageReviewPending {
			return errCommentImageAlreadyReviewed
		}

		result := tx.Model(&model.Comment{}).
			Where("id = ? AND image_review_status = ?", comment.ID, commentImageReviewPending).
			Updates(map[string]interface{}{
				"image_reviewer_id":    userID,
				"image_reviewed_at":    now,
				"image_review_comment": reviewComment,
				"image_review_status":  nextStatus,
			})
		if result.Error != nil {
			return result.Error
		}
		if result.RowsAffected != 1 {
			return errCommentImageAlreadyReviewed
		}
		comment.ImageReviewerID = &userID
		comment.ImageReviewedAt = &now
		comment.ImageReviewComment = reviewComment
		comment.ImageReviewStatus = nextStatus
		if req.Action != "approve" {
			return nil
		}
		if err := tx.First(&post, comment.PostID).Error; err != nil {
			return err
		}
		var err error
		shouldNotify, err = awardPostCommentPublication(tx, comment, post)
		return err
	}); err != nil {
		switch {
		case errors.Is(err, gorm.ErrRecordNotFound):
			c.JSON(http.StatusNotFound, gin.H{"error": "评论不存在"})
		case errors.Is(err, errCommentImageMissing):
			c.JSON(http.StatusBadRequest, gin.H{"error": "该评论没有图片"})
		case errors.Is(err, errCommentImageAlreadyReviewed):
			c.JSON(http.StatusConflict, gin.H{"error": "该评论图片已完成审核"})
		default:
			c.JSON(http.StatusInternalServerError, gin.H{"error": "保存审核结果失败"})
		}
		return
	}
	if req.Action == "approve" && shouldNotify {
		notifyPostCommentPublication(comment, post)
	}

	logAdminAction(c, "review_post_comment_image", "comment", comment.ID, strconv.FormatUint(uint64(comment.ID), 10), map[string]interface{}{
		"action":  req.Action,
		"comment": req.Comment,
	})

	c.JSON(http.StatusOK, gin.H{"message": "审核完成", "comment": comment})
}

// listPendingItemCommentImages 获取待审核的道具评论图片
func (s *Server) listPendingItemCommentImages(c *gin.Context) {
	page, _ := strconv.Atoi(c.DefaultQuery("page", "1"))
	pageSize, _ := strconv.Atoi(c.DefaultQuery("page_size", "20"))
	status := strings.TrimSpace(c.DefaultQuery("status", "pending"))
	if status != "pending" && status != "approved" && status != "rejected" {
		c.JSON(http.StatusBadRequest, gin.H{"error": "无效的status参数"})
		return
	}

	query := database.DB.Model(&model.ItemComment{}).
		Where("COALESCE(BTRIM(image_url), '') <> ''").
		Where("image_review_status = ?", status)

	var total int64
	query.Count(&total)

	offset := (page - 1) * pageSize
	var comments []model.ItemComment
	query.Order("created_at ASC").Offset(offset).Limit(pageSize).Find(&comments)

	userIDs := make([]uint, 0, len(comments))
	itemIDs := make([]uint, 0, len(comments))
	for _, comment := range comments {
		userIDs = append(userIDs, comment.UserID)
		itemIDs = append(itemIDs, comment.ItemID)
	}

	var users []model.User
	if len(userIDs) > 0 {
		database.DB.Where("id IN ?", userIDs).Find(&users)
	}
	userMap := make(map[uint]model.User)
	for _, u := range users {
		userMap[u.ID] = u
	}

	var items []model.Item
	if len(itemIDs) > 0 {
		database.DB.Select("id, name").Where("id IN ?", itemIDs).Find(&items)
	}
	itemMap := make(map[uint]model.Item)
	for _, item := range items {
		itemMap[item.ID] = item
	}

	type itemCommentImageReviewItem struct {
		model.ItemComment
		AuthorName string `json:"author_name"`
		ItemName   string `json:"item_name"`
	}
	result := make([]itemCommentImageReviewItem, len(comments))
	for i, comment := range comments {
		result[i] = itemCommentImageReviewItem{
			ItemComment: comment,
			AuthorName:  userMap[comment.UserID].Username,
			ItemName:    itemMap[comment.ItemID].Name,
		}
	}

	c.JSON(http.StatusOK, gin.H{"comments": result, "total": total})
}

// reviewItemCommentImage 审核道具评论图片
func (s *Server) reviewItemCommentImage(c *gin.Context) {
	userID := c.GetUint("userID")
	id, _ := strconv.ParseUint(c.Param("id"), 10, 32)

	var req ReviewRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": validator.TranslateError(err)})
		return
	}
	if req.Action != "approve" && req.Action != "reject" {
		c.JSON(http.StatusBadRequest, gin.H{"error": "无效的审核操作"})
		return
	}

	now := time.Now()
	reviewComment := strings.TrimSpace(req.Comment)
	nextStatus := commentImageReviewRejected
	if req.Action == "approve" {
		nextStatus = commentImageReviewApproved
	}
	var comment model.ItemComment
	var item model.Item
	shouldNotify := false
	if err := database.DB.Transaction(func(tx *gorm.DB) error {
		if err := tx.First(&comment, id).Error; err != nil {
			return err
		}
		if strings.TrimSpace(comment.ImageURL) == "" {
			return errCommentImageMissing
		}
		if comment.ImageReviewStatus != commentImageReviewPending {
			return errCommentImageAlreadyReviewed
		}

		result := tx.Model(&model.ItemComment{}).
			Where("id = ? AND image_review_status = ?", comment.ID, commentImageReviewPending).
			Updates(map[string]interface{}{
				"image_reviewer_id":    userID,
				"image_reviewed_at":    now,
				"image_review_comment": reviewComment,
				"image_review_status":  nextStatus,
			})
		if result.Error != nil {
			return result.Error
		}
		if result.RowsAffected != 1 {
			return errCommentImageAlreadyReviewed
		}
		comment.ImageReviewerID = &userID
		comment.ImageReviewedAt = &now
		comment.ImageReviewComment = reviewComment
		comment.ImageReviewStatus = nextStatus
		if req.Action != "approve" {
			return nil
		}
		if err := tx.First(&item, comment.ItemID).Error; err != nil {
			return err
		}
		var err error
		shouldNotify, err = awardItemCommentPublication(tx, comment, item)
		return err
	}); err != nil {
		switch {
		case errors.Is(err, gorm.ErrRecordNotFound):
			c.JSON(http.StatusNotFound, gin.H{"error": "评论不存在"})
		case errors.Is(err, errCommentImageMissing):
			c.JSON(http.StatusBadRequest, gin.H{"error": "该评论没有图片"})
		case errors.Is(err, errCommentImageAlreadyReviewed):
			c.JSON(http.StatusConflict, gin.H{"error": "该评论图片已完成审核"})
		default:
			c.JSON(http.StatusInternalServerError, gin.H{"error": "保存审核结果失败"})
		}
		return
	}
	if req.Action == "approve" && shouldNotify {
		notifyItemCommentPublication(comment, item)
	}

	logAdminAction(c, "review_item_comment_image", "item_comment", comment.ID, strconv.FormatUint(uint64(comment.ID), 10), map[string]interface{}{
		"action":  req.Action,
		"comment": req.Comment,
	})

	c.JSON(http.StatusOK, gin.H{"message": "审核完成", "comment": comment})
}

// listPendingRPDBCommentImages 获取 RP 数据库评论配图审核列表。
func (s *Server) listPendingRPDBCommentImages(c *gin.Context) {
	page, _ := strconv.Atoi(c.DefaultQuery("page", "1"))
	pageSize, _ := strconv.Atoi(c.DefaultQuery("page_size", "20"))
	status := strings.TrimSpace(c.DefaultQuery("status", commentImageReviewPending))
	if status != commentImageReviewPending && status != commentImageReviewApproved && status != commentImageReviewRejected {
		c.JSON(http.StatusBadRequest, gin.H{"error": "无效的status参数"})
		return
	}

	query := database.DB.Model(&model.RPDBComment{}).
		Where("COALESCE(TRIM(image_url), '') <> ''").
		Where("image_review_status = ?", status)

	var total int64
	query.Count(&total)

	var comments []model.RPDBComment
	query.Order("created_at ASC").Offset((page - 1) * pageSize).Limit(pageSize).Find(&comments)

	authorIDs := make([]uint, 0, len(comments))
	workIDs := make([]uint, 0, len(comments))
	for _, comment := range comments {
		authorIDs = append(authorIDs, comment.AuthorID)
		workIDs = append(workIDs, comment.WorkID)
	}

	var users []model.User
	if len(authorIDs) > 0 {
		database.DB.Select("id", "username").Where("id IN ?", authorIDs).Find(&users)
	}
	userMap := make(map[uint]model.User, len(users))
	for _, user := range users {
		userMap[user.ID] = user
	}

	var works []model.RPDBWork
	if len(workIDs) > 0 {
		database.DB.Select("id", "title").Where("id IN ?", workIDs).Find(&works)
	}
	workMap := make(map[uint]model.RPDBWork, len(works))
	for _, work := range works {
		workMap[work.ID] = work
	}

	type rpdbCommentImageReviewItem struct {
		model.RPDBComment
		AuthorName string `json:"author_name"`
		WorkTitle  string `json:"work_title"`
	}
	result := make([]rpdbCommentImageReviewItem, len(comments))
	for i, comment := range comments {
		result[i] = rpdbCommentImageReviewItem{
			RPDBComment: comment,
			AuthorName:  userMap[comment.AuthorID].Username,
			WorkTitle:   workMap[comment.WorkID].Title,
		}
	}

	c.JSON(http.StatusOK, gin.H{"comments": result, "total": total})
}

// reviewRPDBCommentImage 审核 RP 数据库评论配图，并在通过后发布整条评论。
func (s *Server) reviewRPDBCommentImage(c *gin.Context) {
	userID := c.GetUint("userID")
	id, _ := strconv.ParseUint(c.Param("id"), 10, 32)

	var req ReviewRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": validator.TranslateError(err)})
		return
	}
	if req.Action != "approve" && req.Action != "reject" {
		c.JSON(http.StatusBadRequest, gin.H{"error": "无效的审核操作"})
		return
	}

	var comment model.RPDBComment
	var work model.RPDBWork
	shouldNotify := false
	now := time.Now()
	reviewComment := strings.TrimSpace(req.Comment)
	nextStatus := commentImageReviewRejected
	if req.Action == "approve" {
		nextStatus = commentImageReviewApproved
	}
	if err := database.DB.Transaction(func(tx *gorm.DB) error {
		if err := tx.First(&comment, id).Error; err != nil {
			return err
		}
		if strings.TrimSpace(comment.ImageURL) == "" {
			return errCommentImageMissing
		}
		if comment.ImageReviewStatus != commentImageReviewPending {
			return errCommentImageAlreadyReviewed
		}

		result := tx.Model(&model.RPDBComment{}).
			Where("id = ? AND image_review_status = ?", comment.ID, commentImageReviewPending).
			Updates(map[string]interface{}{
				"image_reviewer_id":    userID,
				"image_reviewed_at":    now,
				"image_review_comment": reviewComment,
				"image_review_status":  nextStatus,
			})
		if result.Error != nil {
			return result.Error
		}
		if result.RowsAffected != 1 {
			return errCommentImageAlreadyReviewed
		}
		comment.ImageReviewerID = &userID
		comment.ImageReviewedAt = &now
		comment.ImageReviewComment = reviewComment
		comment.ImageReviewStatus = nextStatus
		if req.Action != "approve" {
			return nil
		}
		if err := tx.First(&work, comment.WorkID).Error; err != nil {
			return err
		}
		var err error
		shouldNotify, err = awardRPDBCommentPublication(tx, comment, work)
		return err
	}); err != nil {
		switch {
		case errors.Is(err, gorm.ErrRecordNotFound):
			c.JSON(http.StatusNotFound, gin.H{"error": "评论不存在"})
		case errors.Is(err, errCommentImageMissing):
			c.JSON(http.StatusBadRequest, gin.H{"error": "该评论没有图片"})
		case errors.Is(err, errCommentImageAlreadyReviewed):
			c.JSON(http.StatusConflict, gin.H{"error": "该评论图片已完成审核"})
		default:
			c.JSON(http.StatusInternalServerError, gin.H{"error": "保存审核结果失败"})
		}
		return
	}

	if req.Action == "approve" {
		s.bumpRPDBListCache(c.Request.Context())
		if shouldNotify {
			notifyRPDBCommentPublication(comment, work)
		}
	}
	logAdminAction(c, "review_rpdb_comment_image", "rpdb_comment", comment.ID, strconv.FormatUint(uint64(comment.ID), 10), map[string]interface{}{
		"action": req.Action, "comment": req.Comment,
	})
	c.JSON(http.StatusOK, gin.H{"message": "审核完成", "comment": comment})
}

// listPendingUserAvatars 获取待审核的用户头像
func (s *Server) listPendingUserAvatars(c *gin.Context) {
	page, _ := strconv.Atoi(c.DefaultQuery("page", "1"))
	pageSize, _ := strconv.Atoi(c.DefaultQuery("page_size", "20"))
	status := strings.TrimSpace(c.DefaultQuery("status", "pending"))
	if status != "pending" && status != "approved" && status != "rejected" {
		c.JSON(http.StatusBadRequest, gin.H{"error": "无效的status参数"})
		return
	}

	query := database.DB.Model(&model.User{}).
		Where("COALESCE(BTRIM(avatar), '') <> ''").
		Where("avatar_review_status = ?", status)

	var total int64
	query.Count(&total)

	offset := (page - 1) * pageSize
	var users []model.User
	query.Order("updated_at DESC").Offset(offset).Limit(pageSize).Find(&users)

	type userAvatarReviewItem struct {
		ID                  uint       `json:"id"`
		Username            string     `json:"username"`
		Role                string     `json:"role"`
		AvatarReviewStatus  string     `json:"avatar_review_status"`
		AvatarReviewComment string     `json:"avatar_review_comment"`
		AvatarReviewedAt    *time.Time `json:"avatar_reviewed_at"`
		AvatarURL           string     `json:"avatar_url"`
		CreatedAt           time.Time  `json:"created_at"`
		UpdatedAt           time.Time  `json:"updated_at"`
	}

	result := make([]userAvatarReviewItem, len(users))
	for i, user := range users {
		result[i] = userAvatarReviewItem{
			ID:                  user.ID,
			Username:            user.Username,
			Role:                user.Role,
			AvatarReviewStatus:  user.AvatarReviewStatus,
			AvatarReviewComment: user.AvatarReviewComment,
			AvatarReviewedAt:    user.AvatarReviewedAt,
			AvatarURL:           buildAPIURL(s.cfg.Server.ApiHost, user.Avatar),
			CreatedAt:           user.CreatedAt,
			UpdatedAt:           user.UpdatedAt,
		}
	}

	c.JSON(http.StatusOK, gin.H{"users": result, "total": total})
}

// reviewUserAvatar 审核用户头像
func (s *Server) reviewUserAvatar(c *gin.Context) {
	modID := c.GetUint("userID")
	id, _ := strconv.ParseUint(c.Param("id"), 10, 32)

	var user model.User
	if err := database.DB.First(&user, id).Error; err != nil {
		c.JSON(http.StatusNotFound, gin.H{"error": "用户不存在"})
		return
	}
	if strings.TrimSpace(user.Avatar) == "" {
		c.JSON(http.StatusBadRequest, gin.H{"error": "该用户没有待审核头像"})
		return
	}

	var req ReviewRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": validator.TranslateError(err)})
		return
	}
	if req.Action != "approve" && req.Action != "reject" {
		c.JSON(http.StatusBadRequest, gin.H{"error": "无效的审核操作"})
		return
	}

	now := time.Now()
	user.AvatarReviewerID = &modID
	user.AvatarReviewedAt = &now
	user.AvatarReviewComment = strings.TrimSpace(req.Comment)
	if req.Action == "approve" {
		user.AvatarReviewStatus = "approved"
	} else {
		user.AvatarReviewStatus = "rejected"
	}

	if err := database.DB.Save(&user).Error; err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "保存审核结果失败"})
		return
	}
	s.invalidateUserProfileCache(c.Request.Context(), user.ID)

	logAdminAction(c, "review_user_avatar", "user", user.ID, user.Username, map[string]interface{}{
		"action":  req.Action,
		"comment": req.Comment,
	})

	notifyMsg := "你的头像审核已通过。"
	if req.Action == "reject" {
		notifyMsg = "你的头像审核未通过。"
		if strings.TrimSpace(req.Comment) != "" {
			notifyMsg += " 原因：" + strings.TrimSpace(req.Comment)
		}
	}
	_ = service.CreateNotification(&model.Notification{
		UserID:     user.ID,
		Type:       "system",
		TargetType: "user",
		TargetID:   user.ID,
		Content:    notifyMsg,
	})

	c.JSON(http.StatusOK, gin.H{
		"message": "审核完成",
		"user": gin.H{
			"id":                    user.ID,
			"username":              user.Username,
			"avatar_review_status":  user.AvatarReviewStatus,
			"avatar_reviewed_at":    user.AvatarReviewedAt,
			"avatar_review_comment": user.AvatarReviewComment,
		},
	})
}

// listPendingItemEdits 获取待审核的道具编辑列表
func (s *Server) listPendingItemEdits(c *gin.Context) {
	page, _ := strconv.Atoi(c.DefaultQuery("page", "1"))
	pageSize, _ := strconv.Atoi(c.DefaultQuery("page_size", "20"))

	query := database.DB.Model(&model.ItemPendingEdit{}).
		Where("review_status = ?", "pending")

	var total int64
	query.Count(&total)

	offset := (page - 1) * pageSize
	var edits []model.ItemPendingEdit
	query.Order("created_at ASC").Offset(offset).Limit(pageSize).Find(&edits)

	// 获取原道具和作者信息
	type EditWithInfo struct {
		model.ItemPendingEdit
		Guard           *trp3.Report `json:"guard,omitempty"`
		AuthorName      string       `json:"author_name"`
		AuthorNameColor string       `json:"author_name_color"`
		AuthorNameBold  bool         `json:"author_name_bold"`
		OriginalName    string       `json:"original_name"`
	}

	result := make([]EditWithInfo, len(edits))
	for i, edit := range edits {
		var user model.User
		database.DB.First(&user, edit.AuthorID)
		nameColor, nameBold := userDisplayStyle(user)
		var item model.Item
		database.DB.Select("name", "type").First(&item, edit.ItemID)
		result[i] = EditWithInfo{
			ItemPendingEdit: edit,
			Guard:           s.scanPlayerCode(item.Type, edit.ImportCode, edit.GuardReport),
			AuthorName:      user.Username,
			AuthorNameColor: nameColor,
			AuthorNameBold:  nameBold,
			OriginalName:    item.Name,
		}
	}

	c.JSON(http.StatusOK, gin.H{"edits": result, "total": total})
}

// reviewItemEdit 审核道具编辑
func (s *Server) reviewItemEdit(c *gin.Context) {
	userID := c.GetUint("userID")
	id, _ := strconv.ParseUint(c.Param("id"), 10, 32)
	var req ReviewRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(400, gin.H{"error": validator.TranslateError(err)})
		return
	}
	if req.Action != "approve" && req.Action != "reject" {
		c.JSON(400, gin.H{"error": "无效的审核操作"})
		return
	}

	var edit model.ItemPendingEdit
	var item model.Item
	err := database.DB.Transaction(func(tx *gorm.DB) error {
		// All item edit writers acquire the item first, including manual reviews.
		var link model.ItemPendingEdit
		if err := tx.Select("item_id").First(&link, id).Error; err != nil {
			return err
		}
		if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).First(&item, link.ItemID).Error; err != nil {
			return err
		}
		if err := tx.First(&edit, id).Error; err != nil {
			return err
		}
		now := time.Now()
		if req.Action == "reject" {
			edit.ReviewerID = &userID
			edit.ReviewComment = req.Comment
			edit.ReviewedAt = &now
			edit.ReviewStatus = "rejected"
			return tx.Save(&edit).Error
		}
		report := s.scanPlayerCode(item.Type, edit.ImportCode, edit.GuardReport)
		if edit.ReviewStatus != "pending" || checkReview(report, req) != nil {
			return errStaleGuard
		}
		item.GuardReport = report.Stored()
		if edit.AutoUpdateBaseHash != "" {
			if item.Status != "published" || item.ReviewStatus != "approved" || codeHash(item.ImportCode) != edit.AutoUpdateBaseHash {
				return errUnavailable
			}
			item.ImportCode = edit.ImportCode
			if err := tx.Model(&item).Updates(map[string]any{"import_code": item.ImportCode, "guard_report": item.GuardReport}).Error; err != nil {
				return err
			}
		} else {
			item.Name = edit.Name
			item.Icon = edit.Icon
			if item.PreviewImage != edit.PreviewImage {
				item.PreviewImage = edit.PreviewImage
				item.PreviewImageUpdatedAt = &now
			}
			item.Description = edit.Description
			item.DetailContent = edit.DetailContent
			item.ImportCode = edit.ImportCode
			item.RawData = edit.RawData
			item.RequiresPermission = edit.RequiresPermission
			item.EnableWatermark = edit.EnableWatermark
			item.IsPublic = edit.IsPublic
			if err := tx.Save(&item).Error; err != nil {
				return err
			}
		}
		return tx.Delete(&edit).Error
	})
	switch {
	case errors.Is(err, errStaleGuard):
		c.JSON(409, gin.H{"error": err.Error()})
	case errors.Is(err, gorm.ErrRecordNotFound):
		c.JSON(404, gin.H{"error": "道具或编辑记录不存在"})
	case errors.Is(err, errUnavailable):
		c.JSON(409, gin.H{"error": "玩家字串或发布状态已变更，请驳回此更新"})
	case err != nil:
		c.JSON(500, gin.H{"error": "审核道具编辑失败"})
	case req.Action == "reject":
		c.JSON(200, gin.H{"message": "编辑已拒绝", "edit": edit})
	default:
		ensureItemPreviewUpdatedAt(&item)
		notifyItemFollowers(item)
		item.PreviewImage = buildItemPreviewURL(item, strings.TrimSpace(item.PreviewImage) != "")
		c.JSON(200, gin.H{"message": "编辑已通过并应用", "item": item})
	}
}

// ========== 管理中心 ==========

// listAllPosts 获取所有帖子（管理用）
func (s *Server) listAllPosts(c *gin.Context) {
	page, _ := strconv.Atoi(c.DefaultQuery("page", "1"))
	pageSize, _ := strconv.Atoi(c.DefaultQuery("page_size", "20"))
	status := c.Query("status")
	reviewStatus := c.Query("review_status")
	category := c.Query("category")
	keyword := c.Query("keyword")
	isPinned := c.Query("is_pinned")
	isFeatured := c.Query("is_featured")

	query := database.DB.Model(&model.Post{})

	if status != "" {
		query = query.Where("status = ?", status)
	}
	if reviewStatus != "" {
		query = query.Where("review_status = ?", reviewStatus)
	}
	if category != "" {
		query = query.Where("category = ?", category)
	}
	if keyword != "" {
		query = query.Where("title LIKE ?", "%"+keyword+"%")
	}
	if isPinned != "" {
		value, err := strconv.ParseBool(isPinned)
		if err != nil {
			c.JSON(http.StatusBadRequest, gin.H{"error": "无效的is_pinned参数"})
			return
		}
		query = query.Where("is_pinned = ?", value)
	}
	if isFeatured != "" {
		value, err := strconv.ParseBool(isFeatured)
		if err != nil {
			c.JSON(http.StatusBadRequest, gin.H{"error": "无效的is_featured参数"})
			return
		}
		query = query.Where("is_featured = ?", value)
	}

	var total int64
	query.Count(&total)

	offset := (page - 1) * pageSize
	var posts []model.Post
	query.Order("created_at DESC").Offset(offset).Limit(pageSize).Find(&posts)

	// 获取作者信息
	authorIDs := make([]uint, len(posts))
	for i, p := range posts {
		authorIDs[i] = p.AuthorID
	}

	var users []model.User
	if len(authorIDs) > 0 {
		database.DB.Where("id IN ?", authorIDs).Find(&users)
	}
	userMap := make(map[uint]model.User)
	for _, u := range users {
		userMap[u.ID] = u
	}

	type PostWithAuthor struct {
		model.Post
		AuthorName      string `json:"author_name"`
		AuthorNameColor string `json:"author_name_color"`
		AuthorNameBold  bool   `json:"author_name_bold"`
	}
	result := make([]PostWithAuthor, len(posts))
	for i, p := range posts {
		author := userMap[p.AuthorID]
		nameColor, nameBold := userDisplayStyle(author)
		ensurePostCoverUpdatedAt(&p)
		p.CoverImage = postCoverURL(p)
		result[i] = PostWithAuthor{
			Post:            p,
			AuthorName:      author.Username,
			AuthorNameColor: nameColor,
			AuthorNameBold:  nameBold,
		}
	}

	c.JSON(http.StatusOK, gin.H{"posts": result, "total": total})
}

// deletePostByMod 版主删除帖子
func (s *Server) deletePostByMod(c *gin.Context) {
	id, _ := strconv.ParseUint(c.Param("id"), 10, 32)

	var post model.Post
	if err := database.DB.First(&post, id).Error; err != nil {
		c.JSON(http.StatusNotFound, gin.H{"error": "帖子不存在"})
		return
	}

	postTitle := post.Title // 保存标题用于日志
	commentImageURLs, err := loadCommentImageURLs(database.DB, &model.Comment{}, "post_id = ?", post.ID)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "读取评论配图失败"})
		return
	}

	// 删除关联数据
	database.DB.Where("post_id = ?", id).Delete(&model.PostTag{})
	database.DB.Where("post_id = ?", id).Delete(&model.Comment{})
	database.DB.Where("post_id = ?", id).Delete(&model.PostLike{})
	database.DB.Where("post_id = ?", id).Delete(&model.PostFavorite{})

	s.cleanupPostImages(c, post)
	if err := database.DB.Delete(&post).Error; err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "删除失败"})
		return
	}
	s.cleanupCommentImageURLs(c, commentImageURLs...)
	s.bumpPostListCache(c.Request.Context())

	// 记录日志
	logAdminAction(c, "delete_post", "post", uint(id), postTitle, nil)

	c.JSON(http.StatusOK, gin.H{"message": "删除成功"})
}

// hidePostByMod 版主屏蔽帖子（打回待审核）
func (s *Server) hidePostByMod(c *gin.Context) {
	id, _ := strconv.ParseUint(c.Param("id"), 10, 32)

	var post model.Post
	if err := database.DB.First(&post, id).Error; err != nil {
		c.JSON(http.StatusNotFound, gin.H{"error": "帖子不存在"})
		return
	}

	post.ReviewStatus = "pending"
	post.Status = "pending"
	if err := database.DB.Save(&post).Error; err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "屏蔽帖子失败"})
		return
	}
	s.bumpPostListCache(c.Request.Context())

	// 记录日志
	logAdminAction(c, "hide_post", "post", uint(id), post.Title, nil)

	c.JSON(http.StatusOK, gin.H{"message": "已屏蔽，帖子已打回待审核"})
}

// pinPost 置顶/取消置顶帖子
func (s *Server) pinPost(c *gin.Context) {
	id, _ := strconv.ParseUint(c.Param("id"), 10, 32)

	var post model.Post
	if err := database.DB.First(&post, id).Error; err != nil {
		c.JSON(http.StatusNotFound, gin.H{"error": "帖子不存在"})
		return
	}

	post.IsPinned = !post.IsPinned
	if err := database.DB.Save(&post).Error; err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "更新置顶状态失败"})
		return
	}
	s.bumpPostListCache(c.Request.Context())

	// 记录日志
	logAdminAction(c, "pin_post", "post", uint(id), post.Title, map[string]interface{}{
		"is_pinned": post.IsPinned,
	})

	msg := "已置顶"
	if !post.IsPinned {
		msg = "已取消置顶"
	}
	c.JSON(http.StatusOK, gin.H{"message": msg, "is_pinned": post.IsPinned})
}

// featurePost 设为精华/取消精华
func (s *Server) featurePost(c *gin.Context) {
	id, _ := strconv.ParseUint(c.Param("id"), 10, 32)

	var post model.Post
	if err := database.DB.First(&post, id).Error; err != nil {
		c.JSON(http.StatusNotFound, gin.H{"error": "帖子不存在"})
		return
	}

	post.IsFeatured = !post.IsFeatured
	if err := database.DB.Save(&post).Error; err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "更新精华状态失败"})
		return
	}
	s.bumpPostListCache(c.Request.Context())

	// 记录日志
	logAdminAction(c, "feature_post", "post", uint(id), post.Title, map[string]interface{}{
		"is_featured": post.IsFeatured,
	})

	msg := "已设为精华"
	if !post.IsFeatured {
		msg = "已取消精华"
	}
	c.JSON(http.StatusOK, gin.H{"message": msg, "is_featured": post.IsFeatured})
}

// listAllItems 获取所有道具（管理用）
func (s *Server) listAllItems(c *gin.Context) {
	page, _ := strconv.Atoi(c.DefaultQuery("page", "1"))
	pageSize, _ := strconv.Atoi(c.DefaultQuery("page_size", "20"))
	status := c.Query("status")
	reviewStatus := c.Query("review_status")
	itemType := c.Query("type")
	keyword := c.Query("keyword")

	query := database.DB.Model(&model.Item{})

	if status != "" {
		query = query.Where("status = ?", status)
	}
	if reviewStatus != "" {
		query = query.Where("review_status = ?", reviewStatus)
	}
	if itemType != "" {
		query = query.Where("type = ?", itemType)
	}
	if keyword != "" {
		query = query.Where("name LIKE ?", "%"+keyword+"%")
	}

	var total int64
	query.Count(&total)

	offset := (page - 1) * pageSize
	var items []model.Item
	query.Order("created_at DESC").Offset(offset).Limit(pageSize).Find(&items)

	// 获取作者信息
	authorIDs := make([]uint, len(items))
	for i, item := range items {
		authorIDs[i] = item.AuthorID
	}

	var users []model.User
	if len(authorIDs) > 0 {
		database.DB.Where("id IN ?", authorIDs).Find(&users)
	}
	userMap := make(map[uint]model.User)
	for _, u := range users {
		userMap[u.ID] = u
	}

	type ItemWithAuthor struct {
		model.Item
		AuthorName      string `json:"author_name"`
		AuthorNameColor string `json:"author_name_color"`
		AuthorNameBold  bool   `json:"author_name_bold"`
	}
	result := make([]ItemWithAuthor, len(items))
	for i, item := range items {
		author := userMap[item.AuthorID]
		nameColor, nameBold := userDisplayStyle(author)
		ensureItemPreviewUpdatedAt(&item)
		item.PreviewImage = buildItemPreviewURL(item, strings.TrimSpace(item.PreviewImage) != "")
		result[i] = ItemWithAuthor{
			Item:            item,
			AuthorName:      author.Username,
			AuthorNameColor: nameColor,
			AuthorNameBold:  nameBold,
		}
	}

	c.JSON(http.StatusOK, gin.H{"items": result, "total": total})
}

// deleteItemByMod 版主删除道具
func (s *Server) deleteItemByMod(c *gin.Context) {
	id, _ := strconv.ParseUint(c.Param("id"), 10, 32)

	var item model.Item
	if err := database.DB.First(&item, id).Error; err != nil {
		c.JSON(http.StatusNotFound, gin.H{"error": "道具不存在"})
		return
	}

	itemName := item.Name // 保存名称用于日志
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
	database.DB.Where("item_id = ?", id).Delete(&model.ItemRating{})

	var itemImages []model.ItemImage
	database.DB.Where("item_id = ?", id).Find(&itemImages)
	s.cleanupItemImages(c, item, itemImages)
	database.DB.Where("item_id = ?", id).Delete(&model.ItemImage{})
	if err := database.DB.Delete(&item).Error; err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "删除失败"})
		return
	}
	s.cleanupCommentImageURLs(c, commentImageURLs...)

	// 记录日志
	logAdminAction(c, "delete_item", "item", uint(id), itemName, nil)

	c.JSON(http.StatusOK, gin.H{"message": "删除成功"})
}

// hideItemByMod 版主屏蔽道具（打回待审核）
func (s *Server) hideItemByMod(c *gin.Context) {
	id, _ := strconv.ParseUint(c.Param("id"), 10, 32)

	var item model.Item
	if err := database.DB.First(&item, id).Error; err != nil {
		c.JSON(http.StatusNotFound, gin.H{"error": "道具不存在"})
		return
	}

	item.ReviewStatus = "pending"
	item.Status = "pending"
	database.DB.Save(&item)

	// 记录日志
	logAdminAction(c, "hide_item", "item", uint(id), item.Name, nil)

	c.JSON(http.StatusOK, gin.H{"message": "已屏蔽，道具已打回待审核"})
}

// getModeratorStats 获取版主统计数据
func (s *Server) getModeratorStats(c *gin.Context) {
	var pendingPosts, pendingItems, pendingReports int64
	var pendingPostEdits, pendingItemEdits int64
	var pendingPostCommentImages, pendingItemCommentImages, pendingRPDBCommentImages, pendingUserAvatars int64
	var pendingRPDBWorks, pendingRPDBMedia, pendingRPDBRevisions int64
	var pendingCharacterCards int64
	var totalPosts, totalItems int64
	var todayPosts, todayItems int64
	var pendingGuilds, totalGuilds int64
	var totalUsers, todayUsers int64

	// 待审核数量
	database.DB.Model(&model.Post{}).Where("review_status = ?", "pending").Count(&pendingPosts)
	database.DB.Model(&model.Item{}).Where("review_status = ?", "pending").Count(&pendingItems)
	database.DB.Model(&model.Guild{}).Where("status = ?", "pending").Count(&pendingGuilds)
	database.DB.Model(&model.ContentReport{}).Where("status = ?", "pending").Count(&pendingReports)
	latestPendingPostEditQuery(database.DB).Count(&pendingPostEdits)
	database.DB.Model(&model.ItemPendingEdit{}).Where("review_status = ?", "pending").Count(&pendingItemEdits)
	database.DB.Model(&model.Comment{}).
		Where("COALESCE(BTRIM(image_url), '') <> ''").
		Where("image_review_status = ?", "pending").
		Count(&pendingPostCommentImages)
	database.DB.Model(&model.ItemComment{}).
		Where("COALESCE(BTRIM(image_url), '') <> ''").
		Where("image_review_status = ?", "pending").
		Count(&pendingItemCommentImages)
	database.DB.Model(&model.RPDBComment{}).
		Where("COALESCE(BTRIM(image_url), '') <> ''").
		Where("image_review_status = ?", commentImageReviewPending).
		Count(&pendingRPDBCommentImages)
	database.DB.Model(&model.User{}).
		Where("COALESCE(BTRIM(avatar), '') <> ''").
		Where("avatar_review_status = ?", "pending").
		Count(&pendingUserAvatars)
	database.DB.Model(&model.RPDBWork{}).Where("review_status = ?", model.RPDBReviewPending).Count(&pendingRPDBWorks)
	database.DB.Model(&model.RPDBMedia{}).Where("review_status = ?", model.RPDBReviewPending).Count(&pendingRPDBMedia)
	database.DB.Model(&model.RPDBRevision{}).Where("status = ?", model.RPDBReviewPending).Count(&pendingRPDBRevisions)
	database.DB.Model(&model.CharacterCard{}).Where("review_status = ?", model.CharacterCardReviewPending).Count(&pendingCharacterCards)

	// 总数量
	database.DB.Model(&model.Post{}).Count(&totalPosts)
	database.DB.Model(&model.Item{}).Count(&totalItems)
	database.DB.Model(&model.Guild{}).Where("status = ?", "approved").Count(&totalGuilds)
	database.DB.Model(&model.User{}).Count(&totalUsers)

	// 今日新增
	today := time.Now().Format("2006-01-02")
	database.DB.Model(&model.Post{}).Where("DATE(created_at) = ?", today).Count(&todayPosts)
	database.DB.Model(&model.Item{}).Where("DATE(created_at) = ?", today).Count(&todayItems)
	database.DB.Model(&model.User{}).Where("DATE(created_at) = ?", today).Count(&todayUsers)

	totalPendingReviews := pendingPosts + pendingItems + pendingGuilds + pendingReports + pendingPostEdits + pendingItemEdits + pendingPostCommentImages + pendingItemCommentImages + pendingRPDBCommentImages + pendingUserAvatars + pendingRPDBWorks + pendingRPDBMedia + pendingRPDBRevisions + pendingCharacterCards

	c.JSON(http.StatusOK, gin.H{
		"pending_posts":               pendingPosts,
		"pending_items":               pendingItems,
		"pending_guilds":              pendingGuilds,
		"pending_reports":             pendingReports,
		"pending_post_edits":          pendingPostEdits,
		"pending_item_edits":          pendingItemEdits,
		"pending_post_comment_images": pendingPostCommentImages,
		"pending_item_comment_images": pendingItemCommentImages,
		"pending_rpdb_comment_images": pendingRPDBCommentImages,
		"pending_user_avatars":        pendingUserAvatars,
		"pending_rpdb_works":          pendingRPDBWorks,
		"pending_rpdb_media":          pendingRPDBMedia,
		"pending_rpdb_revisions":      pendingRPDBRevisions,
		"pending_character_cards":     pendingCharacterCards,
		"total_pending_reviews":       totalPendingReviews,
		"total_posts":                 totalPosts,
		"total_items":                 totalItems,
		"total_guilds":                totalGuilds,
		"total_users":                 totalUsers,
		"today_posts":                 todayPosts,
		"today_items":                 todayItems,
		"today_users":                 todayUsers,
	})
}

// ========== 公会管理（版主可用） ==========

// listPendingGuilds 获取待审核公会列表
func (s *Server) listPendingGuilds(c *gin.Context) {
	page, _ := strconv.Atoi(c.DefaultQuery("page", "1"))
	pageSize, _ := strconv.Atoi(c.DefaultQuery("page_size", "20"))

	query := database.DB.Model(&model.Guild{}).Where("status = ?", "pending")

	var total int64
	query.Count(&total)

	offset := (page - 1) * pageSize
	var guilds []model.Guild
	query.Order("created_at ASC").Offset(offset).Limit(pageSize).Find(&guilds)

	// 获取创建者信息
	ownerIDs := make([]uint, len(guilds))
	for i, g := range guilds {
		ownerIDs[i] = g.OwnerID
	}

	var users []model.User
	if len(ownerIDs) > 0 {
		database.DB.Where("id IN ?", ownerIDs).Find(&users)
	}
	userMap := make(map[uint]model.User)
	for _, u := range users {
		userMap[u.ID] = u
	}

	type GuildWithOwner struct {
		model.Guild
		OwnerName      string `json:"owner_name"`
		OwnerNameColor string `json:"owner_name_color"`
		OwnerNameBold  bool   `json:"owner_name_bold"`
	}
	result := make([]GuildWithOwner, len(guilds))
	for i, g := range guilds {
		owner := userMap[g.OwnerID]
		nameColor, nameBold := userDisplayStyle(owner)
		ensureGuildBannerUpdatedAt(&g)
		ensureGuildAvatarUpdatedAt(&g)
		g.Banner = guildBannerURL(g)
		g.Avatar = guildAvatarURL(g)
		result[i] = GuildWithOwner{
			Guild:          g,
			OwnerName:      owner.Username,
			OwnerNameColor: nameColor,
			OwnerNameBold:  nameBold,
		}
	}

	c.JSON(http.StatusOK, gin.H{"guilds": result, "total": total})
}

// reviewGuild 审核公会
func (s *Server) reviewGuild(c *gin.Context) {
	userID := c.GetUint("userID")
	id, _ := strconv.ParseUint(c.Param("id"), 10, 32)

	var guild model.Guild
	if err := database.DB.First(&guild, id).Error; err != nil {
		c.JSON(http.StatusNotFound, gin.H{"error": "公会不存在"})
		return
	}

	var req ReviewRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": validator.TranslateError(err)})
		return
	}

	now := time.Now()
	guild.ReviewerID = &userID
	guild.ReviewComment = req.Comment
	guild.ReviewedAt = &now

	if req.Action == "approve" {
		guild.Status = "approved"
	} else if req.Action == "reject" {
		guild.Status = "rejected"
	} else {
		c.JSON(http.StatusBadRequest, gin.H{"error": "无效的审核操作"})
		return
	}

	database.DB.Save(&guild)

	// 记录日志
	logAdminAction(c, "review_guild", "guild", uint(id), guild.Name, map[string]interface{}{
		"action":  req.Action,
		"comment": req.Comment,
	})

	ensureGuildBannerUpdatedAt(&guild)
	ensureGuildAvatarUpdatedAt(&guild)
	guild.Banner = guildBannerURL(guild)
	guild.Avatar = guildAvatarURL(guild)
	c.JSON(http.StatusOK, gin.H{"message": "审核完成", "guild": guild})
}

// listAllGuilds 获取所有公会（管理用）
func (s *Server) listAllGuilds(c *gin.Context) {
	page, _ := strconv.Atoi(c.DefaultQuery("page", "1"))
	pageSize, _ := strconv.Atoi(c.DefaultQuery("page_size", "20"))
	status := c.Query("status")
	keyword := c.Query("keyword")

	query := database.DB.Model(&model.Guild{})

	if status != "" {
		query = query.Where("status = ?", status)
	}
	if keyword != "" {
		query = query.Where("name LIKE ?", "%"+keyword+"%")
	}

	var total int64
	query.Count(&total)

	offset := (page - 1) * pageSize
	var guilds []model.Guild
	query.Order("created_at DESC").Offset(offset).Limit(pageSize).Find(&guilds)

	// 获取创建者信息
	ownerIDs := make([]uint, len(guilds))
	for i, g := range guilds {
		ownerIDs[i] = g.OwnerID
	}

	var users []model.User
	if len(ownerIDs) > 0 {
		database.DB.Where("id IN ?", ownerIDs).Find(&users)
	}
	userMap := make(map[uint]model.User)
	for _, u := range users {
		userMap[u.ID] = u
	}

	type GuildWithOwner struct {
		model.Guild
		OwnerName      string `json:"owner_name"`
		OwnerNameColor string `json:"owner_name_color"`
		OwnerNameBold  bool   `json:"owner_name_bold"`
	}
	result := make([]GuildWithOwner, len(guilds))
	for i, g := range guilds {
		owner := userMap[g.OwnerID]
		nameColor, nameBold := userDisplayStyle(owner)
		ensureGuildBannerUpdatedAt(&g)
		ensureGuildAvatarUpdatedAt(&g)
		g.Banner = guildBannerURL(g)
		g.Avatar = guildAvatarURL(g)
		result[i] = GuildWithOwner{
			Guild:          g,
			OwnerName:      owner.Username,
			OwnerNameColor: nameColor,
			OwnerNameBold:  nameBold,
		}
	}

	c.JSON(http.StatusOK, gin.H{"guilds": result, "total": total})
}

// ChangeGuildOwnerRequest 更改公会会长请求
type ChangeGuildOwnerRequest struct {
	NewOwnerID   *uint  `json:"new_owner_id"`   // 可选：用户ID
	NewOwnerName string `json:"new_owner_name"` // 可选：用户名或邮箱
}

// changeGuildOwner 更改公会会长
func (s *Server) changeGuildOwner(c *gin.Context) {
	id, _ := strconv.ParseUint(c.Param("id"), 10, 32)

	var guild model.Guild
	if err := database.DB.First(&guild, id).Error; err != nil {
		c.JSON(http.StatusNotFound, gin.H{"error": "公会不存在"})
		return
	}

	var req ChangeGuildOwnerRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": validator.TranslateError(err)})
		return
	}

	// 查找新会长
	var newOwner model.User
	if req.NewOwnerID != nil && *req.NewOwnerID > 0 {
		// 通过ID查找
		if err := database.DB.First(&newOwner, *req.NewOwnerID).Error; err != nil {
			c.JSON(http.StatusNotFound, gin.H{"error": "用户不存在"})
			return
		}
	} else if req.NewOwnerName != "" {
		// 通过用户名或邮箱查找
		if err := findGuildOwnerCandidate(database.DB, req.NewOwnerName, &newOwner); err != nil {
			c.JSON(http.StatusNotFound, gin.H{"error": "未找到该用户，请检查用户名或邮箱"})
			return
		}
	} else {
		c.JSON(http.StatusBadRequest, gin.H{"error": "请提供新会长的ID或用户名/邮箱"})
		return
	}
	if newOwner.ID == guild.OwnerID {
		c.JSON(http.StatusBadRequest, gin.H{"error": "该用户已经是会长"})
		return
	}
	if !newOwner.EmailVerified {
		c.JSON(http.StatusBadRequest, gin.H{"error": "新会长必须完成邮箱验证"})
		return
	}

	oldOwnerID := guild.OwnerID
	updatedGuild, err := transferGuildOwnerTx(database.DB, uint(id), oldOwnerID, newOwner.ID)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "更换会长失败"})
		return
	}

	// 记录日志
	logAdminAction(c, "change_guild_owner", "guild", uint(id), updatedGuild.Name, map[string]interface{}{
		"old_owner_id":   oldOwnerID,
		"new_owner_id":   newOwner.ID,
		"new_owner_name": newOwner.Username,
	})

	ensureGuildBannerUpdatedAt(&updatedGuild)
	ensureGuildAvatarUpdatedAt(&updatedGuild)
	updatedGuild.Banner = guildBannerURL(updatedGuild)
	updatedGuild.Avatar = guildAvatarURL(updatedGuild)
	c.JSON(http.StatusOK, gin.H{
		"message": "会长已更换",
		"guild":   updatedGuild,
		"new_owner": gin.H{
			"id":       newOwner.ID,
			"username": newOwner.Username,
		},
	})
}

// deleteGuildByMod 版主删除公会
func (s *Server) deleteGuildByMod(c *gin.Context) {
	id, _ := strconv.ParseUint(c.Param("id"), 10, 32)

	var guild model.Guild
	if err := database.DB.First(&guild, id).Error; err != nil {
		c.JSON(http.StatusNotFound, gin.H{"error": "公会不存在"})
		return
	}

	guildName := guild.Name // 保存名称用于日志

	if err := database.DB.Transaction(func(tx *gorm.DB) error {
		return deleteGuildRecords(tx, []uint{uint(id)})
	}); err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "删除公会失败"})
		return
	}

	uploadKeys := make(map[string]struct{})
	collectUploadKeysFromValue(c, guild.Avatar, uploadKeys)
	collectUploadKeysFromValue(c, guild.Banner, uploadKeys)
	s.deleteUploadKeys(uploadKeys)
	s.bumpPostListCache(c.Request.Context())

	// 记录日志
	logAdminAction(c, "delete_guild", "guild", uint(id), guildName, nil)

	c.JSON(http.StatusOK, gin.H{"message": "公会已删除"})
}

// ========== 管理日志 ==========

// listActionLogs 获取管理操作日志
func (s *Server) listActionLogs(c *gin.Context) {
	page, _ := strconv.Atoi(c.DefaultQuery("page", "1"))
	pageSize, _ := strconv.Atoi(c.DefaultQuery("page_size", "50"))
	operatorID := c.Query("operator_id")
	actionType := c.Query("action_type")
	targetType := c.Query("target_type")
	startDate := c.Query("start_date")
	endDate := c.Query("end_date")

	query := database.DB.Model(&model.AdminActionLog{})

	if operatorID != "" {
		if id, err := strconv.ParseUint(operatorID, 10, 32); err == nil {
			query = query.Where("operator_id = ?", id)
		}
	}
	if actionType != "" {
		query = query.Where("action_type = ?", actionType)
	}
	if targetType != "" {
		query = query.Where("target_type = ?", targetType)
	}
	if startDate != "" {
		query = query.Where("DATE(created_at) >= ?", startDate)
	}
	if endDate != "" {
		query = query.Where("DATE(created_at) <= ?", endDate)
	}

	var total int64
	query.Count(&total)

	offset := (page - 1) * pageSize
	var logs []model.AdminActionLog
	query.Order("created_at DESC").Offset(offset).Limit(pageSize).Find(&logs)

	userIDs := make(map[uint]struct{})
	for _, log := range logs {
		if log.OperatorID != 0 {
			userIDs[log.OperatorID] = struct{}{}
		}
		if log.TargetType == "user" && log.TargetID != 0 {
			userIDs[log.TargetID] = struct{}{}
		}
	}

	ids := make([]uint, 0, len(userIDs))
	for id := range userIDs {
		ids = append(ids, id)
	}

	userMap := make(map[uint]model.User)
	if len(ids) > 0 {
		var users []model.User
		database.DB.Where("id IN ?", ids).Find(&users)
		for _, u := range users {
			userMap[u.ID] = u
		}
	}

	type LogWithStyle struct {
		model.AdminActionLog
		OperatorNameColor string `json:"operator_name_color"`
		OperatorNameBold  bool   `json:"operator_name_bold"`
		TargetNameColor   string `json:"target_name_color,omitempty"`
		TargetNameBold    bool   `json:"target_name_bold,omitempty"`
	}

	result := make([]LogWithStyle, len(logs))
	for i, log := range logs {
		operator := userMap[log.OperatorID]
		operatorColor, operatorBold := userDisplayStyle(operator)
		var targetColor string
		var targetBold bool
		if log.TargetType == "user" {
			if target, ok := userMap[log.TargetID]; ok {
				targetColor, targetBold = userDisplayStyle(target)
			}
		}
		result[i] = LogWithStyle{
			AdminActionLog:    log,
			OperatorNameColor: operatorColor,
			OperatorNameBold:  operatorBold,
			TargetNameColor:   targetColor,
			TargetNameBold:    targetBold,
		}
	}

	c.JSON(http.StatusOK, gin.H{"logs": result, "total": total})
}

// ========== Metrics 统计 ==========

// getMetricsHistory 获取历史统计数据
func (s *Server) getMetricsHistory(c *gin.Context) {
	days, _ := strconv.Atoi(c.DefaultQuery("days", "30"))
	if days > 365 {
		days = 365
	}
	if days < 1 {
		days = 30
	}

	endDate := time.Now()
	startDate := endDate.AddDate(0, 0, -days+1)

	type DailyData struct {
		Date        string `json:"date"`
		TotalUsers  int64  `json:"total_users"`
		TotalPosts  int64  `json:"total_posts"`
		TotalItems  int64  `json:"total_items"`
		TotalGuilds int64  `json:"total_guilds"`
		NewUsers    int64  `json:"new_users"`
		NewPosts    int64  `json:"new_posts"`
		NewItems    int64  `json:"new_items"`
		NewGuilds   int64  `json:"new_guilds"`
		NewSignIns  int64  `json:"new_sign_ins"`
	}

	var result []DailyData

	// 遍历每一天计算数据
	for d := startDate; !d.After(endDate); d = d.AddDate(0, 0, 1) {
		dateStr := d.Format("2006-01-02")
		dateEnd := d.Add(24 * time.Hour)

		var data DailyData
		data.Date = dateStr

		// 计算截止到当天的累计数量
		database.DB.Model(&model.User{}).Where("created_at < ?", dateEnd).Count(&data.TotalUsers)
		database.DB.Model(&model.Post{}).Where("created_at < ?", dateEnd).Count(&data.TotalPosts)
		database.DB.Model(&model.Item{}).Where("created_at < ?", dateEnd).Count(&data.TotalItems)
		database.DB.Model(&model.Guild{}).Where("status = ? AND created_at < ?", "approved", dateEnd).Count(&data.TotalGuilds)

		// 计算当天新增数量
		database.DB.Model(&model.User{}).Where("DATE(created_at) = ?", dateStr).Count(&data.NewUsers)
		database.DB.Model(&model.Post{}).Where("DATE(created_at) = ?", dateStr).Count(&data.NewPosts)
		database.DB.Model(&model.Item{}).Where("DATE(created_at) = ?", dateStr).Count(&data.NewItems)
		database.DB.Model(&model.Guild{}).Where("DATE(created_at) = ? AND status = ?", dateStr, "approved").Count(&data.NewGuilds)
		database.DB.Model(&model.UserDailyActivity{}).Where("activity_date = ? AND signed_in_at IS NOT NULL", dateStr).Count(&data.NewSignIns)

		result = append(result, data)
	}

	c.JSON(http.StatusOK, gin.H{"metrics": result, "days": days})
}

// getMetricsSummary 获取统计摘要（今日/周/月对比）
func (s *Server) getMetricsSummary(c *gin.Context) {
	today := time.Now().Format("2006-01-02")
	yesterday := time.Now().AddDate(0, 0, -1).Format("2006-01-02")
	weekAgo := time.Now().AddDate(0, 0, -7).Format("2006-01-02")
	monthAgo := time.Now().AddDate(0, -1, 0).Format("2006-01-02")

	type PeriodStats struct {
		Users   int64 `json:"users"`
		Posts   int64 `json:"posts"`
		Items   int64 `json:"items"`
		Guilds  int64 `json:"guilds"`
		SignIns int64 `json:"sign_ins"`
	}

	var todayStats, yesterdayStats, weekStats, monthStats PeriodStats

	// 今日新增
	database.DB.Model(&model.User{}).Where("DATE(created_at) = ?", today).Count(&todayStats.Users)
	database.DB.Model(&model.Post{}).Where("DATE(created_at) = ?", today).Count(&todayStats.Posts)
	database.DB.Model(&model.Item{}).Where("DATE(created_at) = ?", today).Count(&todayStats.Items)
	database.DB.Model(&model.Guild{}).Where("DATE(created_at) = ? AND status = ?", today, "approved").Count(&todayStats.Guilds)
	database.DB.Model(&model.UserDailyActivity{}).Where("activity_date = ? AND signed_in_at IS NOT NULL", today).Count(&todayStats.SignIns)

	// 昨日新增
	database.DB.Model(&model.User{}).Where("DATE(created_at) = ?", yesterday).Count(&yesterdayStats.Users)
	database.DB.Model(&model.Post{}).Where("DATE(created_at) = ?", yesterday).Count(&yesterdayStats.Posts)
	database.DB.Model(&model.Item{}).Where("DATE(created_at) = ?", yesterday).Count(&yesterdayStats.Items)
	database.DB.Model(&model.Guild{}).Where("DATE(created_at) = ? AND status = ?", yesterday, "approved").Count(&yesterdayStats.Guilds)
	database.DB.Model(&model.UserDailyActivity{}).Where("activity_date = ? AND signed_in_at IS NOT NULL", yesterday).Count(&yesterdayStats.SignIns)

	// 本周新增（过去7天）
	database.DB.Model(&model.User{}).Where("DATE(created_at) >= ?", weekAgo).Count(&weekStats.Users)
	database.DB.Model(&model.Post{}).Where("DATE(created_at) >= ?", weekAgo).Count(&weekStats.Posts)
	database.DB.Model(&model.Item{}).Where("DATE(created_at) >= ?", weekAgo).Count(&weekStats.Items)
	database.DB.Model(&model.Guild{}).Where("DATE(created_at) >= ? AND status = ?", weekAgo, "approved").Count(&weekStats.Guilds)
	database.DB.Model(&model.UserDailyActivity{}).Where("activity_date >= ? AND signed_in_at IS NOT NULL", weekAgo).Count(&weekStats.SignIns)

	// 本月新增（过去30天）
	database.DB.Model(&model.User{}).Where("DATE(created_at) >= ?", monthAgo).Count(&monthStats.Users)
	database.DB.Model(&model.Post{}).Where("DATE(created_at) >= ?", monthAgo).Count(&monthStats.Posts)
	database.DB.Model(&model.Item{}).Where("DATE(created_at) >= ?", monthAgo).Count(&monthStats.Items)
	database.DB.Model(&model.Guild{}).Where("DATE(created_at) >= ? AND status = ?", monthAgo, "approved").Count(&monthStats.Guilds)
	database.DB.Model(&model.UserDailyActivity{}).Where("activity_date >= ? AND signed_in_at IS NOT NULL", monthAgo).Count(&monthStats.SignIns)

	c.JSON(http.StatusOK, gin.H{
		"today":     todayStats,
		"yesterday": yesterdayStats,
		"week":      weekStats,
		"month":     monthStats,
	})
}

// getMetricsBasic 获取基础功能监控数据
func (s *Server) getMetricsBasic(c *gin.Context) {
	var storyArchives int64
	var storyEntries int64
	var profileBackups int64
	var customCharacterCards int64

	database.DB.Model(&model.Story{}).Count(&storyArchives)
	database.DB.Model(&model.StoryEntry{}).Count(&storyEntries)
	database.DB.Model(&model.AccountBackup{}).
		Select("COALESCE(SUM(profiles_count), 0)").
		Scan(&profileBackups)
	database.DB.Model(&model.CharacterCard{}).Count(&customCharacterCards)

	c.JSON(http.StatusOK, gin.H{
		"story_archives":         storyArchives,
		"story_entries":          storyEntries,
		"profile_backups":        profileBackups,
		"custom_character_cards": customCharacterCards,
	})
}

// getMetricsBasicHistory 获取基础监控历史趋势数据
func (s *Server) getMetricsBasicHistory(c *gin.Context) {
	days, _ := strconv.Atoi(c.DefaultQuery("days", "30"))
	if days > 365 {
		days = 365
	}
	if days < 1 {
		days = 30
	}

	endDate := time.Now()
	startDate := endDate.AddDate(0, 0, -days+1)

	type DailyData struct {
		Date              string `json:"date"`
		NewStoryArchives  int64  `json:"new_story_archives"`
		NewStoryEntries   int64  `json:"new_story_entries"`
		NewProfileBackups int64  `json:"new_profile_backups"`
	}

	var result []DailyData

	for d := startDate; !d.After(endDate); d = d.AddDate(0, 0, 1) {
		dateStr := d.Format("2006-01-02")

		var data DailyData
		data.Date = dateStr

		database.DB.Model(&model.Story{}).Where("DATE(created_at) = ?", dateStr).Count(&data.NewStoryArchives)
		database.DB.Model(&model.StoryEntry{}).Where("DATE(created_at) = ?", dateStr).Count(&data.NewStoryEntries)
		database.DB.Model(&model.AccountBackup{}).
			Select("COALESCE(SUM(profiles_count), 0)").
			Where("DATE(created_at) = ?", dateStr).
			Scan(&data.NewProfileBackups)

		result = append(result, data)
	}

	c.JSON(http.StatusOK, gin.H{"metrics": result, "days": days})
}
