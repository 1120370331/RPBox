package service

import (
	"github.com/rpbox/server/internal/database"
	"github.com/rpbox/server/internal/model"
	ws "github.com/rpbox/server/internal/websocket"
)

// 全局 WebSocket Hub 引用
var notificationHub *ws.Hub

// SetNotificationHub 设置通知推送的 WebSocket Hub
func SetNotificationHub(hub *ws.Hub) {
	notificationHub = hub
}

// CreateNotification 创建新通知
func CreateNotification(notification *model.Notification) error {
	// 保存到数据库
	if err := database.DB.Create(notification).Error; err != nil {
		return err
	}
	PushNotification(notification)
	return nil
}

// PushNotification broadcasts a notification after its database transaction commits.
func PushNotification(notification *model.Notification) {
	if notificationHub != nil {
		payload := map[string]interface{}{
			"id":          notification.ID,
			"type":        notification.Type,
			"actor_id":    notification.ActorID,
			"target_type": notification.TargetType,
			"target_id":   notification.TargetID,
			"content":     notification.Content,
		}
		if notification.TargetType == "comment" {
			var comment model.Comment
			if err := database.DB.Select("post_id").First(&comment, notification.TargetID).Error; err == nil {
				payload["target_post_id"] = comment.PostID
			}
		}
		if notification.TargetType == "item_comment" {
			var comment model.ItemComment
			if err := database.DB.Select("item_id").First(&comment, notification.TargetID).Error; err == nil {
				payload["target_item_id"] = comment.ItemID
			}
		}

		// 推送新通知事件
		notificationHub.SendToUser(notification.UserID, ws.MessageTypeNewNotification, payload)

		// 推送未读数量更新
		count, _ := GetUnreadCount(notification.UserID)
		notificationHub.SendToUser(notification.UserID, ws.MessageTypeUnreadCountUpdate, map[string]interface{}{
			"count": count,
		})
	}

}

// GetNotifications 获取用户通知列表（支持分页和类型过滤）
func GetNotifications(userID uint, notifType string, page, pageSize int) ([]model.Notification, int64, error) {
	var notifications []model.Notification
	var total int64

	query := database.DB.Model(&model.Notification{}).Where("user_id = ?", userID)

	// 类型过滤
	if notifType != "" && notifType != "all" {
		switch notifType {
		case "like":
			query = query.Where("type IN ?", []string{
				"post_like",
				"post_comment_like",
				"item_like",
				"rpdb_like",
				"rpdb_comment_like",
			})
		case "comment":
			query = query.Where("type IN ?", []string{"post_comment", "item_comment"})
		case "guild":
			query = query.Where("type IN ?", []string{"guild_application", "guild_invite"})
		case "system":
			query = query.Where("type = ?", "system")
		case "mention":
			query = query.Where("type = ?", "mention")
		case "follow":
			query = query.Where("type = ?", "follow_update")
		}
	}

	// 获取总数
	if err := query.Count(&total).Error; err != nil {
		return nil, 0, err
	}

	// 分页查询
	offset := (page - 1) * pageSize
	err := query.
		Order("created_at DESC").
		Offset(offset).
		Limit(pageSize).
		Find(&notifications).Error

	return notifications, total, err
}

// MarkAsRead 标记通知为已读
func MarkAsRead(notificationID, userID uint) error {
	return database.DB.
		Model(&model.Notification{}).
		Where("id = ? AND user_id = ?", notificationID, userID).
		Update("is_read", true).Error
}

// MarkAllAsRead 标记所有通知为已读
func MarkAllAsRead(userID uint) error {
	return database.DB.
		Model(&model.Notification{}).
		Where("user_id = ? AND is_read = ?", userID, false).
		Update("is_read", true).Error
}

// GetUnreadCount 获取未读通知数量
func GetUnreadCount(userID uint) (int64, error) {
	var count int64
	err := database.DB.
		Model(&model.Notification{}).
		Where("user_id = ? AND is_read = ?", userID, false).
		Count(&count).Error
	return count, err
}

// DeleteNotification 删除单个通知
func DeleteNotification(notificationID, userID uint) error {
	return database.DB.
		Where("id = ? AND user_id = ?", notificationID, userID).
		Delete(&model.Notification{}).Error
}

// DeleteAllNotifications 删除所有通知
func DeleteAllNotifications(userID uint) error {
	return database.DB.
		Where("user_id = ?", userID).
		Delete(&model.Notification{}).Error
}
