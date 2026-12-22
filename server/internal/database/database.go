package database

import (
	"fmt"
	"log"

	"github.com/rpbox/server/internal/config"
	"github.com/rpbox/server/internal/model"
	"gorm.io/driver/postgres"
	"gorm.io/gorm"
)

var DB *gorm.DB

func migrateLegacyRPDBLikes(db *gorm.DB) error {
	const (
		canonicalTable = "rpdb_likes"
		legacyTable    = "rpdb_entry_likes_legacy"
	)

	tables, err := db.Migrator().GetTables()
	if err != nil {
		return fmt.Errorf("list tables before RPDB likes migration: %w", err)
	}

	existingTables := make(map[string]bool, len(tables))
	for _, table := range tables {
		existingTables[table] = true
	}
	if !existingTables[canonicalTable] {
		return nil
	}

	columnTypes, err := db.Migrator().ColumnTypes(canonicalTable)
	if err != nil {
		return fmt.Errorf("inspect legacy RPDB likes columns: %w", err)
	}
	hasLegacyEntryID := false
	for _, columnType := range columnTypes {
		if columnType.Name() == "entry_id" {
			hasLegacyEntryID = true
			break
		}
	}
	if !hasLegacyEntryID {
		return nil
	}

	targetTable := legacyTable
	for suffix := 2; existingTables[targetTable]; suffix++ {
		targetTable = fmt.Sprintf("%s_%d", legacyTable, suffix)
	}
	if err := db.Migrator().RenameTable(canonicalTable, targetTable); err != nil {
		return fmt.Errorf("rename legacy RPDB likes table to %s: %w", targetTable, err)
	}

	return nil
}

func migrateLegacyCommentLikeNotifications(db *gorm.DB) error {
	if !db.Migrator().HasTable(&model.Notification{}) {
		return nil
	}

	return db.Model(&model.Notification{}).
		Where("type = ? AND content = ?", "post_comment", "点赞了你的评论").
		Update("type", "post_comment_like").Error
}

func migrateAccountBackupUniqueIndex(db *gorm.DB) error {
	if !db.Migrator().HasTable(&model.AccountBackup{}) {
		return nil
	}

	statements := []string{
		"DROP INDEX IF EXISTS idx_account_backups_account_id",
		"DROP INDEX IF EXISTS idx_user_account",
		"CREATE UNIQUE INDEX IF NOT EXISTS idx_user_account ON account_backups(user_id, account_id, game_flavor)",
	}
	if db.Dialector.Name() == "postgres" {
		statements = append([]string{
			"ALTER TABLE account_backups DROP CONSTRAINT IF EXISTS idx_account_backups_account_id",
		}, statements...)
	}
	for _, stmt := range statements {
		if err := db.Exec(stmt).Error; err != nil {
			return fmt.Errorf("%s: %w", stmt, err)
		}
	}

	return nil
}

func backfillCharacterCardTRP3Color(db *gorm.DB) error {
	if !db.Migrator().HasTable(&model.CharacterCard{}) {
		return nil
	}
	if err := db.Exec("UPDATE character_cards SET class_color = name_color WHERE (class_color IS NULL OR class_color = '') AND name_color IS NOT NULL AND name_color <> ''").Error; err != nil {
		return fmt.Errorf("backfill character card class_color: %w", err)
	}
	if err := db.Exec("UPDATE character_cards SET name_color = class_color WHERE (name_color IS NULL OR name_color = '') AND class_color IS NOT NULL AND class_color <> ''").Error; err != nil {
		return fmt.Errorf("backfill character card name_color: %w", err)
	}
	return nil
}

// reconcileVisibleCommentMetrics repairs counters that were historically updated
// before a comment image finished moderation. It is safe to run on every startup.
func reconcileVisibleCommentMetrics(db *gorm.DB) {
	statements := []string{
		`WITH visible_counts AS (
			SELECT p.id AS post_id, COUNT(c.id) AS comment_count
			FROM posts p
			LEFT JOIN comments c ON c.post_id = p.id
				AND (COALESCE(BTRIM(c.image_url), '') = '' OR c.image_review_status = 'approved')
			GROUP BY p.id
		)
		UPDATE posts p
		SET comment_count = visible_counts.comment_count
		FROM visible_counts
		WHERE p.id = visible_counts.post_id
			AND p.comment_count IS DISTINCT FROM visible_counts.comment_count`,
		`WITH visible_ratings AS (
			SELECT i.id AS item_id,
				COUNT(ic.id) AS rating_count,
				COALESCE(AVG(ic.rating), 0)::double precision AS rating
			FROM items i
			LEFT JOIN item_comments ic ON ic.item_id = i.id
				AND ic.parent_id IS NULL
				AND ic.rating > 0
				AND (COALESCE(BTRIM(ic.image_url), '') = '' OR ic.image_review_status = 'approved')
			GROUP BY i.id
		)
		UPDATE items i
		SET rating_count = visible_ratings.rating_count,
			rating = visible_ratings.rating
		FROM visible_ratings
		WHERE i.id = visible_ratings.item_id
			AND (i.rating_count IS DISTINCT FROM visible_ratings.rating_count
				OR i.rating IS DISTINCT FROM visible_ratings.rating)`,
		`WITH visible_counts AS (
			SELECT w.id AS work_id, COUNT(c.id) AS comment_count
			FROM rpdb_works w
			LEFT JOIN rpdb_comments c ON c.work_id = w.id
				AND c.status = 'published'
				AND (COALESCE(BTRIM(c.image_url), '') = '' OR c.image_review_status = 'approved')
			GROUP BY w.id
		)
		UPDATE rpdb_works w
		SET comment_count = visible_counts.comment_count
		FROM visible_counts
		WHERE w.id = visible_counts.work_id
			AND w.comment_count IS DISTINCT FROM visible_counts.comment_count`,
	}

	for _, statement := range statements {
		if err := db.Exec(statement).Error; err != nil {
			log.Printf("[DB Migration] reconcile visible comment metrics - %v", err)
		}
	}
}

func Init(cfg *config.DatabaseConfig) error {
	sslmode := cfg.SSLMode
	if sslmode == "" {
		sslmode = "require"
	}

	dsn := fmt.Sprintf(
		"host=%s port=%s user=%s password=%s dbname=%s sslmode=%s",
		cfg.Host, cfg.Port, cfg.User, cfg.Password, cfg.DBName, sslmode,
	)
	if cfg.SSLRootCert != "" {
		dsn += fmt.Sprintf(" sslrootcert=%s", cfg.SSLRootCert)
	}

	db, err := gorm.Open(postgres.Open(dsn), &gorm.Config{})
	if err != nil {
		return fmt.Errorf("connect database with sslmode=%s: %w", sslmode, err)
	}

	if err := migrateLegacyRPDBLikes(db); err != nil {
		return fmt.Errorf("prepare RPDB likes schema migration: %w", err)
	}

	// 自动迁移
	if err := db.AutoMigrate(
		&model.User{},
		&model.Profile{},
		&model.ProfileVersion{},
		&model.AccountBackup{},
		&model.AccountBackupVersion{},
		&model.CharacterCardTarget{},
		&model.Story{},
		&model.StoryEntry{},
		&model.StoryMusicTrack{},
		&model.StoryMusicPlaylist{},
		&model.StoryMusicPlaylistTrack{},
		&model.StoryMusicTrackStory{},
		&model.StoryMusicSegment{},
		&model.Character{},
		&model.CharacterCard{},
		&model.CharacterCardPortrait{},
		&model.CharacterCardImpression{},
		&model.CharacterCardPublication{},
		&model.CharacterCardSubmission{},
		&model.Tag{},
		&model.StoryTag{},
		&model.Guild{},
		&model.GuildMember{},
		&model.GuildApplication{},
		&model.StoryGuild{},
		&model.Item{},
		&model.ItemTag{},
		&model.ItemRating{},
		&model.ItemComment{},
		&model.ItemLike{},
		&model.ItemFavorite{},
		&model.ItemFollow{},
		&model.ItemView{},
		&model.ItemDownload{},
		&model.ItemPendingEdit{},
		&model.ItemUpdateSource{},
		&model.ItemUpdateProposal{},
		&model.ItemImage{},
		&model.Post{},
		&model.PostEditRequest{},
		&model.PostTag{},
		&model.Comment{},
		&model.PostLike{},
		&model.PostFavorite{},
		&model.PostFollow{},
		&model.PostView{},
		&model.CommentLike{},
		&model.ContentModerationViolation{},
		&model.UserBlock{},
		&model.UserHiddenContent{},
		&model.ContentReport{},
		&model.AdminActionLog{},
		&model.SponsorRedeemCode{},
		&model.DailyMetrics{},
		&model.Notification{},
		&model.UserDailyActivity{},
		&model.UserActivityLog{},
		&model.Collection{},
		&model.CollectionPost{},
		&model.CollectionItem{},
		&model.CollectionFavorite{},
		&model.StoryBookmark{},
		&model.RPDBWork{},
		&model.RPDBDraft{},
		&model.RPDBReference{},
		&model.RPDBMedia{},
		&model.RPDBTransmogSlot{},
		&model.RPDBGuideStep{},
		&model.RPDBTag{},
		&model.RPDBLike{},
		&model.RPDBFavorite{},
		&model.RPDBView{},
		&model.RPDBViewEvent{},
		&model.RPDBComment{},
		&model.RPDBCommentLike{},
		&model.RPDBList{},
		&model.RPDBListEntry{},
		&model.RPDBRevision{},
		&model.RPDBVerification{},
		&model.RPDBSet{},
		&model.RPDBSetWork{},
	); err != nil {
		return err
	}

	if err := migrateGuildServer(db); err != nil {
		return fmt.Errorf("migrate guild server: %w", err)
	}

	if err := hardenRPDBDemoAccounts(db); err != nil {
		return fmt.Errorf("harden RPDB demo accounts: %w", err)
	}

	if err := migrateLegacyCommentLikeNotifications(db); err != nil {
		return fmt.Errorf("migrate legacy comment like notifications: %w", err)
	}
	if err := migrateAccountBackupUniqueIndex(db); err != nil {
		return fmt.Errorf("migrate account backup unique index: %w", err)
	}
	if err := backfillCharacterCardTRP3Color(db); err != nil {
		return err
	}

	// 手动迁移：修改 checksum 列类型为 text
	migrations := []string{
		"ALTER TABLE account_backups ALTER COLUMN checksum TYPE text",
		"ALTER TABLE account_backup_versions ALTER COLUMN checksum TYPE text",
		"UPDATE users SET avatar_review_status = 'approved' WHERE COALESCE(BTRIM(avatar), '') <> '' AND COALESCE(BTRIM(avatar_review_status), '') IN ('', 'none')",
		"UPDATE users SET avatar_review_status = 'none' WHERE COALESCE(BTRIM(avatar), '') = '' AND COALESCE(BTRIM(avatar_review_status), '') = ''",
		"UPDATE comments SET image_review_status = 'approved' WHERE COALESCE(BTRIM(image_url), '') <> '' AND COALESCE(BTRIM(image_review_status), '') IN ('', 'none')",
		"UPDATE comments SET image_review_status = 'none' WHERE COALESCE(BTRIM(image_url), '') = '' AND COALESCE(BTRIM(image_review_status), '') = ''",
		"UPDATE item_comments SET image_review_status = 'approved' WHERE COALESCE(BTRIM(image_url), '') <> '' AND COALESCE(BTRIM(image_review_status), '') IN ('', 'none')",
		"UPDATE item_comments SET image_review_status = 'none' WHERE COALESCE(BTRIM(image_url), '') = '' AND COALESCE(BTRIM(image_review_status), '') = ''",
		"UPDATE rpdb_comments SET image_review_status = 'approved' WHERE COALESCE(BTRIM(image_url), '') <> '' AND COALESCE(BTRIM(image_review_status), '') IN ('', 'none')",
		"UPDATE rpdb_comments SET image_review_status = 'none' WHERE COALESCE(BTRIM(image_url), '') = '' AND COALESCE(BTRIM(image_review_status), '') = ''",
		"UPDATE rpdb_works SET visibility = CASE WHEN is_public = true THEN 'public' ELSE 'private' END WHERE COALESCE(BTRIM(visibility), '') = ''",
	}
	for _, sql := range migrations {
		if err := db.Exec(sql).Error; err != nil {
			log.Printf("[DB Migration] %s - %v", sql, err)
		}
	}
	reconcileVisibleCommentMetrics(db)
	if err := db.Exec("UPDATE users SET sponsor_level = 2 WHERE is_sponsor = true AND (sponsor_level IS NULL OR sponsor_level = 0)").Error; err != nil {
		log.Printf("[DB Migration] update sponsor_level from is_sponsor - %v", err)
	}
	if err := db.Exec("UPDATE users SET sponsor_acknowledgement_level = GREATEST(COALESCE(sponsor_acknowledgement_level, 0), COALESCE(sponsor_level, 0), CASE WHEN is_sponsor = true THEN 1 ELSE 0 END) WHERE COALESCE(sponsor_level, 0) > 0 OR is_sponsor = true").Error; err != nil {
		log.Printf("[DB Migration] backfill sponsor acknowledgement level - %v", err)
	}
	if err := db.Exec("UPDATE users SET name_style_preference = 'sponsor' WHERE (sponsor_level >= 2 OR is_sponsor = true) AND COALESCE(NULLIF(BTRIM(name_style_preference), ''), '') = ''").Error; err != nil {
		log.Printf("[DB Migration] update sponsor name style preference - %v", err)
	}
	if err := db.Exec("UPDATE users SET name_style_preference = 'default' WHERE COALESCE(NULLIF(BTRIM(name_style_preference), ''), '') = ''").Error; err != nil {
		log.Printf("[DB Migration] default name style preference - %v", err)
	}
	if err := db.Exec("UPDATE users SET name_style_preference = 'default' WHERE LOWER(BTRIM(COALESCE(name_style_preference, ''))) = 'level'").Error; err != nil {
		log.Printf("[DB Migration] normalize legacy level name style preference - %v", err)
	}
	if err := db.Exec("UPDATE users SET avatar_change_count = 1 WHERE COALESCE(BTRIM(avatar), '') <> '' AND COALESCE(avatar_change_count, 0) = 0").Error; err != nil {
		log.Printf("[DB Migration] backfill avatar change count - %v", err)
	}

	// 添加性能优化索引
	indexMigrations := []string{
		// guild_members 表添加 user_id 单独索引，优化按用户查询公会成员
		"CREATE INDEX IF NOT EXISTS idx_guild_members_user_id ON guild_members(user_id)",
		// posts 表添加复合索引，优化活动列表查询
		"CREATE INDEX IF NOT EXISTS idx_posts_event_list ON posts(category, status, review_status, is_public) WHERE category = 'event'",
		// posts 表添加 status 索引
		"CREATE INDEX IF NOT EXISTS idx_posts_status ON posts(status)",
		// posts 表添加 is_public 索引
		"CREATE INDEX IF NOT EXISTS idx_posts_is_public ON posts(is_public)",
		// story_entries 按剧情和来源 ID 查询，支持归档重试的轻量幂等核对
		"CREATE INDEX IF NOT EXISTS idx_story_entries_story_source ON story_entries(story_id, source_id) WHERE source_id <> ''",
		// guilds 表限制同一 owner 只能存在一个待审核公会
		"CREATE UNIQUE INDEX IF NOT EXISTS idx_guilds_owner_pending_unique ON guilds(owner_id) WHERE status = 'pending'",
		"CREATE INDEX IF NOT EXISTS idx_rpdb_works_public_list ON rpdb_works(status, review_status, is_public, type, updated_at)",
		"CREATE INDEX IF NOT EXISTS idx_rpdb_works_visibility ON rpdb_works(visibility, guild_id, status, review_status, updated_at)",
		"CREATE INDEX IF NOT EXISTS idx_rpdb_works_discovery ON rpdb_works(type, verification_status, availability_status, expansion)",
		"CREATE INDEX IF NOT EXISTS idx_rpdb_media_work_review ON rpdb_media(work_id, review_status, sort_order)",
		"CREATE INDEX IF NOT EXISTS idx_rpdb_guide_steps_work_order ON rpdb_guide_steps(work_id, sort_order)",
		"CREATE INDEX IF NOT EXISTS idx_rpdb_list_entries_work ON rpdb_list_entries(work_id)",
		"CREATE INDEX IF NOT EXISTS idx_rpdb_verifications_work_result ON rpdb_verifications(work_id, result)",
	}
	for _, sql := range indexMigrations {
		if err := db.Exec(sql).Error; err != nil {
			// 索引可能已存在，忽略错误
			log.Printf("[DB Index] %s - %v", sql, err)
		}
	}

	securityMigrations := []string{
		// 只允许已验证邮箱的用户成为公会 owner。
		`CREATE OR REPLACE FUNCTION enforce_verified_guild_owner()
RETURNS trigger AS $$
BEGIN
  IF NOT EXISTS (
    SELECT 1
    FROM users
    WHERE id = NEW.owner_id AND email_verified = TRUE
  ) THEN
    RAISE EXCEPTION 'guild owner email must be verified';
  END IF;
  RETURN NEW;
END;
$$ LANGUAGE plpgsql;`,
		`DROP TRIGGER IF EXISTS guild_owner_email_verified ON guilds`,
		`CREATE TRIGGER guild_owner_email_verified
BEFORE INSERT OR UPDATE OF owner_id ON guilds
FOR EACH ROW
EXECUTE FUNCTION enforce_verified_guild_owner()`,
		`DO $$
BEGIN
  IF NOT EXISTS (
    SELECT 1
    FROM pg_constraint
    WHERE conname = 'guilds_faction_allowed'
      AND conrelid = 'guilds'::regclass
  ) THEN
    ALTER TABLE guilds
    ADD CONSTRAINT guilds_faction_allowed
    CHECK (faction IS NULL OR faction IN ('', 'alliance', 'horde', 'neutral'));
  END IF;
END $$;`,
	}
	for _, sql := range securityMigrations {
		if err := db.Exec(sql).Error; err != nil {
			log.Printf("[DB Security Migration] %v", err)
		}
	}

	// 修复旧预设标签的 category 字段
	fixPresetTagCategories(db)

	DB = db

	// 初始化预设标签
	initPresetTags()

	return nil
}

// fixPresetTagCategories 修复旧预设标签的 category 字段
func fixPresetTagCategories(db *gorm.DB) {
	// 道具标签名称列表
	itemTagNames := []string{"普通道具", "可使用道具", "消耗品", "书籍", "多道具", "画作"}

	// 将道具标签的 category 设置为 item
	db.Model(&model.Tag{}).
		Where("name IN ? AND type = ? AND (category = '' OR category IS NULL OR category = 'story')", itemTagNames, "preset").
		Update("category", "item")

	// 将剧情标签的 category 设置为 story（如果为空）
	storyTagNames := []string{"主线剧情", "日常互动", "战斗场景", "社交活动"}
	db.Model(&model.Tag{}).
		Where("name IN ? AND type = ? AND (category = '' OR category IS NULL)", storyTagNames, "preset").
		Update("category", "story")
}

// initPresetTags 初始化预设标签
func initPresetTags() {
	// 剧情标签
	storyTags := []model.Tag{
		{Name: "主线剧情", Color: "B87333", Type: "preset", Category: "story", IsPublic: true},
		{Name: "日常互动", Color: "4682B4", Type: "preset", Category: "story", IsPublic: true},
		{Name: "战斗场景", Color: "DC143C", Type: "preset", Category: "story", IsPublic: true},
		{Name: "社交活动", Color: "9370DB", Type: "preset", Category: "story", IsPublic: true},
	}

	// 道具细分标签
	itemTags := []model.Tag{
		{Name: "普通道具", Color: "A08060", Type: "preset", Category: "item", IsPublic: true},
		{Name: "可使用道具", Color: "6B9B6B", Type: "preset", Category: "item", IsPublic: true},
		{Name: "消耗品", Color: "C98B7B", Type: "preset", Category: "item", IsPublic: true},
		{Name: "书籍", Color: "7B9BC7", Type: "preset", Category: "item", IsPublic: true},
		{Name: "多道具", Color: "A88BC7", Type: "preset", Category: "item", IsPublic: true},
		{Name: "画作", Color: "C9B370", Type: "preset", Category: "item", IsPublic: true},
	}

	rpdbTags := []model.Tag{
		{Name: "联盟风格", Color: "2F66C8", Type: "preset", Category: "rpdb", IsPublic: true},
		{Name: "部落风格", Color: "B83030", Type: "preset", Category: "rpdb", IsPublic: true},
		{Name: "库尔提拉斯风格", Color: "356A8A", Type: "preset", Category: "rpdb", IsPublic: true},
		{Name: "洛丹伦风格", Color: "6E6A85", Type: "preset", Category: "rpdb", IsPublic: true},
		{Name: "暴风城风格", Color: "356AB8", Type: "preset", Category: "rpdb", IsPublic: true},
		{Name: "银月城风格", Color: "C08A2C", Type: "preset", Category: "rpdb", IsPublic: true},
		{Name: "暗夜精灵风格", Color: "6D5DB8", Type: "preset", Category: "rpdb", IsPublic: true},
		{Name: "矮人风格", Color: "8A6448", Type: "preset", Category: "rpdb", IsPublic: true},
		{Name: "侏儒工程风格", Color: "C46B3A", Type: "preset", Category: "rpdb", IsPublic: true},
		{Name: "地精工程风格", Color: "5D8F3A", Type: "preset", Category: "rpdb", IsPublic: true},
		{Name: "被遗忘者风格", Color: "5E6E5A", Type: "preset", Category: "rpdb", IsPublic: true},
		{Name: "熊猫人风格", Color: "4F8C62", Type: "preset", Category: "rpdb", IsPublic: true},
		{Name: "德鲁斯瓦风格", Color: "5A5B68", Type: "preset", Category: "rpdb", IsPublic: true},
		{Name: "达拉然风格", Color: "8A6DCC", Type: "preset", Category: "rpdb", IsPublic: true},
		{Name: "海盗风格", Color: "9A5B38", Type: "preset", Category: "rpdb", IsPublic: true},
		{Name: "泰坦遗迹风格", Color: "C2A15A", Type: "preset", Category: "rpdb", IsPublic: true},
		{Name: "龙族风格", Color: "B35C42", Type: "preset", Category: "rpdb", IsPublic: true},
		{Name: "荒野游侠风格", Color: "557A45", Type: "preset", Category: "rpdb", IsPublic: true},
		{Name: "圣光教会风格", Color: "C7A95B", Type: "preset", Category: "rpdb", IsPublic: true},
		{Name: "暗影诅咒风格", Color: "57456F", Type: "preset", Category: "rpdb", IsPublic: true},
		{Name: "贵族沙龙风格", Color: "8B6F96", Type: "preset", Category: "rpdb", IsPublic: true},
		{Name: "海港酒馆风格", Color: "4B7991", Type: "preset", Category: "rpdb", IsPublic: true},
		{Name: "炼金工坊风格", Color: "6F8F46", Type: "preset", Category: "rpdb", IsPublic: true},
		{Name: "军旅哨站风格", Color: "727A54", Type: "preset", Category: "rpdb", IsPublic: true},
	}

	allTags := append(append(storyTags, itemTags...), rpdbTags...)

	for _, tag := range allTags {
		var existing model.Tag
		if err := DB.Where("name = ? AND type = ? AND category = ?", tag.Name, "preset", tag.Category).First(&existing).Error; err != nil {
			DB.Create(&tag)
		}
	}
}
