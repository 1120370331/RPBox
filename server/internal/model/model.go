package model

import "time"

type User struct {
	ID            uint   `gorm:"primarykey" json:"id"`
	Username      string `gorm:"uniqueIndex;size:50" json:"username"`
	Email         string `gorm:"uniqueIndex;size:100" json:"-"`
	EmailVerified bool   `gorm:"default:false" json:"email_verified"` // 邮箱是否已验证
	// 注册协议同意记录
	TermsAcceptedAt             *time.Time `json:"-"`
	PrivacyAcceptedAt           *time.Time `json:"-"`
	AgreementVersion            string     `gorm:"size:32" json:"-"`
	Avatar                      string     `gorm:"type:text" json:"avatar"`                                // 头像(base64)
	AvatarReviewStatus          string     `gorm:"size:20;default:none;index" json:"avatar_review_status"` // none|pending|approved|rejected
	AvatarReviewerID            *uint      `gorm:"index" json:"avatar_reviewer_id"`
	AvatarReviewedAt            *time.Time `json:"avatar_reviewed_at"`
	AvatarReviewComment         string     `gorm:"size:512" json:"avatar_review_comment"`
	Role                        string     `gorm:"size:20;default:user" json:"role"`               // user|moderator|admin
	IsSponsor                   bool       `gorm:"default:false" json:"is_sponsor"`                // 当前赞助者权限
	SponsorLevel                int        `gorm:"default:0" json:"sponsor_level"`                 // 当前赞助等级: 0=无, 1=鸣谢, 2=昵称样式, 3=个性化
	SponsorAcknowledgementLevel int        `gorm:"default:0" json:"sponsor_acknowledgement_level"` // 感谢名单等级: 曾获得赞助后永久保留
	SponsorExpiresAt            *time.Time `gorm:"index" json:"sponsor_expires_at"`                // 当前赞助到期时间（空=永久）
	SponsorColor                string     `gorm:"size:6" json:"sponsor_color"`                    // 赞助者自定义颜色(HEX, 无#)
	SponsorBold                 bool       `gorm:"default:false" json:"sponsor_bold"`              // 赞助者名称加粗
	Password                    string     `gorm:"-" json:"-"`
	PassHash                    string     `json:"-"`
	// 个人资料字段
	Bio      string `gorm:"size:500" json:"bio"`      // 个人简介
	Location string `gorm:"size:100" json:"location"` // 地区
	Website  string `gorm:"size:256" json:"website"`  // 个人网站
	// 活跃度系统
	ActivityPoints      int    `gorm:"default:0" json:"activity_points"`                     // 社区积分
	ActivityExperience  int    `gorm:"default:0" json:"activity_experience"`                 // 社区经验
	AvatarChangeCount   int    `gorm:"default:0" json:"avatar_change_count"`                 // 头像上传次数
	UsernameChangeCount int    `gorm:"default:0" json:"username_change_count"`               // 用户名修改次数
	NameStylePreference string `gorm:"size:20;default:default" json:"name_style_preference"` // default|sponsor (legacy level is treated as default)
	// 统计数据
	PostCount    int `gorm:"default:0" json:"post_count"`    // 帖子数
	StoryCount   int `gorm:"default:0" json:"story_count"`   // 剧情数
	ProfileCount int `gorm:"default:0" json:"profile_count"` // 人物卡数
	// 封禁状态
	IsMuted          bool       `gorm:"default:false" json:"is_muted"`  // 禁言状态
	MutedUntil       *time.Time `json:"muted_until"`                    // 禁言截止时间（空=永久）
	MuteReason       string     `gorm:"size:512" json:"mute_reason"`    // 禁言原因
	IsBanned         bool       `gorm:"default:false" json:"is_banned"` // 禁止登录状态
	BannedUntil      *time.Time `json:"banned_until"`                   // 禁止登录截止时间（空=永久）
	BanReason        string     `gorm:"size:512" json:"ban_reason"`     // 禁止登录原因
	BannedBy         *uint      `json:"banned_by"`                      // 执行封禁的版主ID
	BannedAt         *time.Time `json:"banned_at"`                      // 封禁时间
	AccountDeletedAt *time.Time `json:"account_deleted_at"`             // 账号删除时间（保留脱敏壳记录）
	// 敏感词违规累计
	SensitiveViolationCount  int        `gorm:"default:0" json:"sensitive_violation_count"`
	SensitiveLastViolationAt *time.Time `json:"sensitive_last_violation_at"`
	CreatedAt                time.Time  `json:"created_at"`
	UpdatedAt                time.Time  `json:"updated_at"`
}

type Profile struct {
	ID          string    `gorm:"primarykey;size:64" json:"id"`
	UserID      uint      `gorm:"index;not null" json:"user_id"`
	AccountID   string    `gorm:"size:32;index" json:"account_id"`
	ProfileName string    `gorm:"size:128" json:"profile_name"`
	RawLua      string    `gorm:"type:text" json:"raw_lua,omitempty"`
	Checksum    string    `gorm:"size:32" json:"checksum"`
	Version     int       `gorm:"default:1" json:"version"`
	CreatedAt   time.Time `json:"created_at"`
	UpdatedAt   time.Time `json:"updated_at"`
}

type ProfileVersion struct {
	ID        uint      `gorm:"primarykey" json:"id"`
	ProfileID string    `gorm:"size:64;index" json:"profile_id"`
	Version   int       `json:"version"`
	RawLua    string    `gorm:"type:text" json:"raw_lua,omitempty"`
	Checksum  string    `gorm:"size:32" json:"checksum"`
	ChangeLog string    `gorm:"type:text" json:"change_log"`
	CreatedAt time.Time `json:"created_at"`
}

// AccountBackup 账号备份（以账号为单位）
type AccountBackup struct {
	ID            uint      `gorm:"primarykey" json:"id"`
	UserID        uint      `gorm:"index;not null;uniqueIndex:idx_user_account" json:"user_id"`
	AccountID     string    `gorm:"size:32;uniqueIndex:idx_user_account" json:"account_id"`
	GameFlavor    string    `gorm:"size:32;not null;default:'';uniqueIndex:idx_user_account" json:"game_flavor"`
	ProfilesData  string    `gorm:"type:text" json:"profiles_data,omitempty"` // JSON: 所有人物卡数据
	ProfilesCount int       `json:"profiles_count"`
	ToolsData     string    `gorm:"type:text" json:"tools_data,omitempty"` // JSON: TRP3 Extended 道具数据库
	ToolsCount    int       `json:"tools_count"`
	RuntimeData   string    `gorm:"type:text" json:"runtime_data,omitempty"` // JSON: TRP3 运行时数据
	RuntimeSizeKB int       `json:"runtime_size_kb"`
	ConfigData    string    `gorm:"type:text" json:"config_data,omitempty"` // JSON: TRP3 配置数据
	ExtraData     string    `gorm:"type:text" json:"extra_data,omitempty"`  // JSON: TRP3 额外数据(角色绑定、伙伴等)
	RawTrp3Lua    string    `gorm:"type:text" json:"raw_trp3_lua,omitempty"`
	RawTrp3Data   string    `gorm:"type:text" json:"raw_trp3_data_lua,omitempty"`
	RawTrp3Ext    string    `gorm:"type:text" json:"raw_trp3_extended_lua,omitempty"`
	Checksum      string    `gorm:"type:text" json:"checksum"`
	Version       int       `gorm:"default:1" json:"version"`
	CreatedAt     time.Time `json:"created_at"`
	UpdatedAt     time.Time `json:"updated_at"`
}

// AccountBackupVersion 账号备份版本历史
type AccountBackupVersion struct {
	ID            uint      `gorm:"primarykey" json:"id"`
	BackupID      uint      `gorm:"index" json:"backup_id"`
	Version       int       `json:"version"`
	Name          string    `gorm:"size:128" json:"name"`
	ContentHash   string    `gorm:"size:64;index" json:"content_hash"`
	ProfilesData  string    `gorm:"type:text" json:"profiles_data,omitempty"`
	ProfilesCount int       `json:"profiles_count"`
	ToolsData     string    `gorm:"type:text" json:"tools_data,omitempty"`
	ToolsCount    int       `json:"tools_count"`
	RuntimeData   string    `gorm:"type:text" json:"runtime_data,omitempty"`
	RuntimeSizeKB int       `json:"runtime_size_kb"`
	ConfigData    string    `gorm:"type:text" json:"config_data,omitempty"`
	ExtraData     string    `gorm:"type:text" json:"extra_data,omitempty"`
	RawTrp3Lua    string    `gorm:"type:text" json:"raw_trp3_lua,omitempty"`
	RawTrp3Data   string    `gorm:"type:text" json:"raw_trp3_data_lua,omitempty"`
	RawTrp3Ext    string    `gorm:"type:text" json:"raw_trp3_extended_lua,omitempty"`
	Checksum      string    `gorm:"type:text" json:"checksum"`
	ChangeLog     string    `gorm:"type:text" json:"change_log"`
	CreatedAt     time.Time `json:"created_at"`
}

// Story 剧情
type StoryTagInfo struct {
	Name  string `json:"name"`
	Color string `json:"color"`
}

type Story struct {
	ID              uint           `gorm:"primarykey" json:"id"`
	UserID          uint           `gorm:"index;not null" json:"user_id"`
	Title           string         `gorm:"size:256" json:"title"`
	Description     string         `gorm:"type:text" json:"description"`
	Region          string         `gorm:"size:128;index" json:"region"`
	Address         string         `gorm:"size:256" json:"address"`
	Participants    string         `gorm:"type:text" json:"participants"` // JSON数组
	Tags            string         `gorm:"size:512" json:"tags"`          // 逗号分隔
	StartTime       time.Time      `json:"start_time"`
	EndTime         time.Time      `json:"end_time"`
	Status          string         `gorm:"size:20;default:draft" json:"status"` // draft, published
	IsPublic        bool           `gorm:"default:false" json:"is_public"`      // 是否公开分享
	ShareCode       string         `gorm:"size:16;index" json:"share_code"`     // 分享码
	ViewCount       int            `gorm:"default:0" json:"view_count"`         // 浏览次数
	BackgroundColor string         `gorm:"size:7" json:"background_color"`      // 背景色，如 #FF5733
	EntryCount      int            `gorm:"-" json:"entry_count"`                // entry count for list views
	TagList         []StoryTagInfo `gorm:"-" json:"tag_list"`
	CreatedAt       time.Time      `json:"created_at"`
	UpdatedAt       time.Time      `json:"updated_at"`
}

// StoryEntry 剧情条目
type StoryEntry struct {
	ID              uint      `gorm:"primarykey" json:"id"`
	StoryID         uint      `gorm:"index;not null" json:"story_id"`
	SourceID        string    `gorm:"size:64" json:"source_id"`             // 来源聊天记录ID
	Type            string    `gorm:"size:20;default:dialogue" json:"type"` // dialogue, narration, image
	CharacterID     *uint     `gorm:"index" json:"character_id"`            // 关联角色ID（可空，旁白无角色）
	CharacterCardID *uint     `gorm:"index" json:"character_card_id"`       // 关联 RPBox 人物卡 ID（与 CharacterID 二选一）
	Speaker         string    `gorm:"size:128" json:"speaker"`              // 说话者名字快照
	Content         string    `gorm:"type:text" json:"content"`
	Channel         string    `gorm:"size:32" json:"channel"`
	Timestamp       time.Time `json:"timestamp"`
	SortOrder       int       `gorm:"default:0" json:"sort_order"`
	BackgroundColor string    `gorm:"size:7" json:"background_color"` // 背景色，如 #FF5733
	GroupName       string    `gorm:"size:64" json:"group_name"`      // 编组名称
	CreatedAt       time.Time `json:"created_at"`
}

// StoryMusicTrack stores a reusable user-owned audio asset for story BGM.
type StoryMusicTrack struct {
	ID         uint      `gorm:"primarykey" json:"id"`
	UserID     uint      `gorm:"index;not null" json:"userId"`
	Name       string    `gorm:"size:128;not null" json:"name"`
	FileName   string    `gorm:"size:255" json:"fileName"`
	MimeType   string    `gorm:"size:100" json:"mimeType"`
	Size       int64     `json:"size"`
	URL        string    `gorm:"type:text;not null" json:"url"`
	StorageKey string    `gorm:"size:512" json:"-"`
	Color      string    `gorm:"size:16;default:#B87333" json:"color"`
	Volume     float64   `gorm:"default:0.75" json:"volume"`
	Tags       string    `gorm:"type:text" json:"-"`
	TagsList   []string  `gorm:"-" json:"tags"`
	StoryIDs   []uint    `gorm:"-" json:"storyIds"`
	CreatedAt  time.Time `json:"createdAt"`
	UpdatedAt  time.Time `json:"updatedAt"`
}

// StoryMusicPlaylist groups reusable BGM tracks for sharing and material discovery.
type StoryMusicPlaylist struct {
	ID          uint      `gorm:"primarykey" json:"id"`
	UserID      uint      `gorm:"index;not null" json:"userId"`
	Name        string    `gorm:"size:128;not null" json:"name"`
	Description string    `gorm:"size:512" json:"description"`
	Color       string    `gorm:"size:16;default:#B87333" json:"color"`
	IsPublic    bool      `gorm:"default:false;index" json:"isPublic"`
	ShareCode   string    `gorm:"size:16;index" json:"shareCode"`
	ViewCount   int       `gorm:"default:0" json:"viewCount"`
	TrackCount  int       `gorm:"-" json:"trackCount"`
	TrackIDs    []uint    `gorm:"-" json:"trackIds"`
	AuthorName  string    `gorm:"-" json:"authorName,omitempty"`
	CreatedAt   time.Time `json:"createdAt"`
	UpdatedAt   time.Time `json:"updatedAt"`
}

// StoryMusicPlaylistTrack attaches a reusable track to a playlist.
type StoryMusicPlaylistTrack struct {
	ID         uint      `gorm:"primarykey" json:"id"`
	PlaylistID uint      `gorm:"uniqueIndex:idx_story_music_playlist_track;not null" json:"playlistId"`
	TrackID    uint      `gorm:"uniqueIndex:idx_story_music_playlist_track;index;not null" json:"trackId"`
	SortOrder  int       `gorm:"default:0" json:"sortOrder"`
	CreatedAt  time.Time `json:"createdAt"`
}

// StoryMusicTrackStory attaches a reusable music track to a story.
type StoryMusicTrackStory struct {
	ID        uint      `gorm:"primarykey" json:"id"`
	StoryID   uint      `gorm:"uniqueIndex:idx_story_music_track_story;not null" json:"storyId"`
	TrackID   uint      `gorm:"uniqueIndex:idx_story_music_track_story;index;not null" json:"trackId"`
	CreatedAt time.Time `json:"createdAt"`
}

// StoryMusicSegment defines where a BGM track starts and optionally ends in a story.
type StoryMusicSegment struct {
	ID             uint      `gorm:"primarykey" json:"id"`
	StoryID        uint      `gorm:"index;not null" json:"storyId"`
	TrackID        uint      `gorm:"index;not null" json:"trackId"`
	StartEntryID   uint      `gorm:"index;not null" json:"startEntryId"`
	EndEntryID     *uint     `gorm:"index" json:"endEntryId"`
	Loop           bool      `gorm:"default:true" json:"loop"`
	AutoPlay       bool      `gorm:"default:true" json:"autoPlay"`
	FadeInSeconds  float64   `gorm:"default:1" json:"fadeInSeconds"`
	FadeOutSeconds float64   `gorm:"default:1" json:"fadeOutSeconds"`
	Volume         float64   `gorm:"default:0.75" json:"volume"`
	CreatedAt      time.Time `json:"createdAt"`
	UpdatedAt      time.Time `json:"updatedAt"`
}

// StoryBookmark 剧情书签
type StoryBookmark struct {
	ID         uint      `gorm:"primarykey" json:"id"`
	StoryID    uint      `gorm:"index;not null" json:"story_id"`
	UserID     uint      `gorm:"index;not null" json:"user_id"`
	EntryID    uint      `gorm:"index;not null" json:"entry_id"`   // 关联的条目ID
	Name       string    `gorm:"size:64;not null" json:"name"`     // 书签名称
	Color      string    `gorm:"size:16" json:"color"`             // 书签颜色
	IsFavorite bool      `gorm:"default:false" json:"is_favorite"` // 是否收藏
	IsAuto     bool      `gorm:"default:false" json:"is_auto"`     // 是否自动书签
	IsPublic   bool      `gorm:"default:false" json:"is_public"`   // 是否公共书签（作者/管理员创建，所有人可见）
	CreatedAt  time.Time `json:"created_at"`
	UpdatedAt  time.Time `json:"updated_at"`
}

// Character 全局人物卡模型 (与TRP3 characteristics 1:1对应)
type Character struct {
	ID        uint      `gorm:"primarykey" json:"id"`
	UserID    uint      `gorm:"index" json:"user_id"`          // 创建者用户ID
	RefID     string    `gorm:"size:64;index" json:"ref_id"`   // TRP3 ref ID
	GameID    string    `gorm:"size:128;index" json:"game_id"` // 游戏内ID (角色名-服务器)
	IsNPC     bool      `gorm:"default:false" json:"is_npc"`   // 是否是NPC
	CreatedAt time.Time `json:"created_at"`
	UpdatedAt time.Time `json:"updated_at"`

	// TRP3 characteristics 字段 (1:1对应)
	TRP3Version int    `gorm:"default:1" json:"trp3_version"` // v: 版本
	Race        string `gorm:"size:64" json:"race"`           // RA: 种族
	Class       string `gorm:"size:64" json:"class"`          // CL: 职业
	FirstName   string `gorm:"size:128" json:"first_name"`    // FN: 名字
	LastName    string `gorm:"size:128" json:"last_name"`     // LN: 姓氏
	FullTitle   string `gorm:"size:256" json:"full_title"`    // FT: 全称
	Title       string `gorm:"size:128" json:"title"`         // TI: 称号
	Icon        string `gorm:"size:128" json:"icon"`          // IC: 图标
	Color       string `gorm:"size:8" json:"color"`           // CH: 名字颜色(hex)
	EyeColor    string `gorm:"size:64" json:"eye_color"`      // EC: 眼睛颜色
	Age         string `gorm:"size:64" json:"age"`            // AG: 年龄
	Height      string `gorm:"size:64" json:"height"`         // HE: 身高
	Residence   string `gorm:"size:256" json:"residence"`     // RE: 住所
	Birthplace  string `gorm:"size:256" json:"birthplace"`    // BP: 出生地
	MiscInfo    string `gorm:"type:text" json:"misc_info"`    // MI: 其他信息 (JSON数组)
	Psycho      string `gorm:"type:text" json:"psycho"`       // PS: 性格特征 (JSON数组)

	// TRP3 about 字段
	AboutText string `gorm:"type:text" json:"about_text"` // 关于/描述 (JSON)

	// 用户自定义覆盖字段
	CustomAvatar string `gorm:"size:256" json:"custom_avatar"` // 自定义头像URL
	CustomName   string `gorm:"size:128" json:"custom_name"`   // 自定义显示名
	CustomColor  string `gorm:"size:8" json:"custom_color"`    // 自定义颜色

	// 原始TRP3数据备份
	RawTRP3Data string `gorm:"type:text" json:"raw_trp3_data"` // 完整原始JSON备份
}

// Tag 标签
type Tag struct {
	ID         uint      `gorm:"primarykey" json:"id"`
	Name       string    `gorm:"size:64;not null" json:"name"`
	Color      string    `gorm:"size:8" json:"color"`
	Category   string    `gorm:"size:20;default:story" json:"category"` // story|item|post
	Type       string    `gorm:"size:20;default:custom" json:"type"`    // preset|custom|guild
	GuildID    *uint     `gorm:"index" json:"guild_id"`
	CreatorID  uint      `gorm:"index" json:"creator_id"`
	IsPublic   bool      `gorm:"default:false" json:"is_public"`
	UsageCount int       `gorm:"default:0" json:"usage_count"`
	CreatedAt  time.Time `json:"created_at"`
	UpdatedAt  time.Time `json:"updated_at"`
}

// StoryTag 剧情-标签关联
type StoryTag struct {
	ID        uint      `gorm:"primarykey" json:"id"`
	StoryID   uint      `gorm:"uniqueIndex:idx_story_tag;not null" json:"story_id"`
	TagID     uint      `gorm:"uniqueIndex:idx_story_tag;not null" json:"tag_id"`
	AddedBy   uint      `gorm:"index" json:"added_by"`
	CreatedAt time.Time `json:"created_at"`
}

// Guild 公会
type Guild struct {
	ID              uint       `gorm:"primarykey" json:"id"`
	Name            string     `gorm:"size:128;not null" json:"name"`
	Server          string     `gorm:"size:128;default:''" json:"server"`                            // 可选的服务器名称，旧记录为空
	GameFlavor      string     `gorm:"size:32;not null;default:'_retail_';index" json:"game_flavor"` // 正式服或无限服
	GameFlavors     []string   `gorm:"serializer:json;type:text" json:"game_flavors,omitempty"`      // 可同时属于多个客户端版本
	Description     string     `gorm:"type:text" json:"description"`
	Icon            string     `gorm:"size:128" json:"icon"`
	Color           string     `gorm:"size:8" json:"color"`
	Banner          string     `gorm:"type:text" json:"banner"` // 头图(base64)
	BannerUpdatedAt *time.Time `json:"banner_updated_at,omitempty"`
	Avatar          string     `gorm:"type:text" json:"avatar"` // 头像(URL)
	AvatarUpdatedAt *time.Time `json:"avatar_updated_at,omitempty"`
	Slogan          string     `gorm:"size:256" json:"slogan"`  // 公会标语
	Lore            string     `gorm:"type:text" json:"lore"`   // 公会设定(富文本HTML)
	Faction         string     `gorm:"size:20" json:"faction"`  // 阵营: alliance|horde|neutral
	Layout          int        `gorm:"default:3" json:"layout"` // 主页布局: 1-4, 默认3
	OwnerID         uint       `gorm:"index;not null" json:"owner_id"`
	MemberCount     int        `gorm:"default:1" json:"member_count"`
	StoryCount      int        `gorm:"default:0" json:"story_count"`
	IsPublic        bool       `gorm:"default:true" json:"is_public"`
	InviteCode      string     `gorm:"size:16;uniqueIndex" json:"invite_code"`
	// 审核相关字段
	Status        string     `gorm:"size:20;default:pending" json:"status"` // pending|approved|rejected
	ReviewerID    *uint      `gorm:"index" json:"reviewer_id"`              // 审核人ID
	ReviewComment string     `gorm:"size:512" json:"review_comment"`        // 审核意见
	ReviewedAt    *time.Time `json:"reviewed_at"`                           // 审核时间
	// 隐私设置（分别控制剧情和帖子的可见性）
	VisitorCanViewStories bool      `gorm:"default:false" json:"visitor_can_view_stories"` // 访客可查看剧情
	VisitorCanViewPosts   bool      `gorm:"default:false" json:"visitor_can_view_posts"`   // 访客可查看帖子
	MemberCanViewStories  bool      `gorm:"default:true" json:"member_can_view_stories"`   // 成员可查看剧情（owner/admin始终可见）
	MemberCanViewPosts    bool      `gorm:"default:true" json:"member_can_view_posts"`     // 成员可查看帖子（owner/admin始终可见）
	AutoApprove           bool      `gorm:"default:false" json:"auto_approve"`             // 自动审核（无需审核直接加入）
	CreatedAt             time.Time `json:"created_at"`
	UpdatedAt             time.Time `json:"updated_at"`
}

// GuildMember 公会成员
type GuildMember struct {
	ID        uint      `gorm:"primarykey" json:"id"`
	GuildID   uint      `gorm:"uniqueIndex:idx_guild_user;not null" json:"guild_id"`
	UserID    uint      `gorm:"uniqueIndex:idx_guild_user;not null" json:"user_id"`
	Role      string    `gorm:"size:20;default:member" json:"role"` // owner|admin|member
	JoinedAt  time.Time `json:"joined_at"`
	CreatedAt time.Time `json:"created_at"`
}

// GuildApplication 公会申请
type GuildApplication struct {
	ID            uint       `gorm:"primarykey" json:"id"`
	GuildID       uint       `gorm:"uniqueIndex:idx_guild_applicant;not null" json:"guild_id"`
	UserID        uint       `gorm:"uniqueIndex:idx_guild_applicant;not null" json:"user_id"`
	Message       string     `gorm:"size:512" json:"message"`
	Status        string     `gorm:"size:20;default:pending" json:"status"` // pending|approved|rejected
	ReviewerID    *uint      `gorm:"index" json:"reviewer_id"`
	ReviewComment string     `gorm:"size:512" json:"review_comment"`
	ReviewedAt    *time.Time `json:"reviewed_at"`
	CreatedAt     time.Time  `json:"created_at"`
	UpdatedAt     time.Time  `json:"updated_at"`
}

// StoryGuild 剧情-公会归档
type StoryGuild struct {
	ID        uint      `gorm:"primarykey" json:"id"`
	StoryID   uint      `gorm:"uniqueIndex:idx_story_guild;not null" json:"story_id"`
	GuildID   uint      `gorm:"uniqueIndex:idx_story_guild;not null" json:"guild_id"`
	AddedBy   uint      `gorm:"index" json:"added_by"`
	CreatedAt time.Time `json:"created_at"`
}

// Item TRP3道具
type Item struct {
	GuardReport           string     `gorm:"type:text" json:"-"`
	ID                    uint       `gorm:"primarykey" json:"id"`
	AuthorID              uint       `gorm:"index;not null" json:"author_id"`
	Name                  string     `gorm:"size:256;not null" json:"name"`
	Type                  string     `gorm:"size:20;index" json:"type"` // item|document|campaign|game|artwork
	Icon                  string     `gorm:"size:128" json:"icon"`
	PreviewImage          string     `gorm:"type:text" json:"preview_image"` // 预览图（URL或base64）
	PreviewImageUpdatedAt *time.Time `json:"preview_image_updated_at,omitempty"`
	Description           string     `gorm:"type:text" json:"description"`
	DetailContent         string     `gorm:"type:text" json:"detail_content"`          // 富文本详情
	ImportCode            string     `gorm:"type:text" json:"import_code"`             // TRP3导入代码（artwork类型可选）
	RawData               string     `gorm:"type:text" json:"raw_data"`                // 原始Lua数据
	RequiresPermission    bool       `gorm:"default:false" json:"requires_permission"` // 是否需要TRP3权限授权
	EnableWatermark       bool       `gorm:"default:true" json:"enable_watermark"`     // 画作是否启用水印
	Downloads             int        `gorm:"default:0" json:"downloads"`
	Rating                float64    `gorm:"default:0" json:"rating"`             // 平均评分
	RatingCount           int        `gorm:"default:0" json:"rating_count"`       // 评分人数
	LikeCount             int        `gorm:"default:0" json:"like_count"`         // 点赞数
	FavoriteCount         int        `gorm:"default:0" json:"favorite_count"`     // 收藏数
	Status                string     `gorm:"size:20;default:draft" json:"status"` // draft|pending|published|removed
	IsPublic              bool       `gorm:"default:true" json:"is_public"`       // 是否公开可见
	// 审核相关字段
	ReviewStatus  string     `gorm:"size:20;default:pending;index" json:"review_status"` // pending|approved|rejected
	ReviewerID    *uint      `gorm:"index" json:"reviewer_id"`                           // 审核人ID
	ReviewComment string     `gorm:"size:512" json:"review_comment"`                     // 审核意见
	ReviewedAt    *time.Time `json:"reviewed_at"`                                        // 审核时间
	CreatedAt     time.Time  `json:"created_at"`
	UpdatedAt     time.Time  `json:"updated_at"`
}

// ItemTag 道具-标签关联
type ItemTag struct {
	ID        uint      `gorm:"primarykey" json:"id"`
	ItemID    uint      `gorm:"uniqueIndex:idx_item_tag;not null" json:"item_id"`
	TagID     uint      `gorm:"uniqueIndex:idx_item_tag;not null" json:"tag_id"`
	AddedBy   uint      `gorm:"index" json:"added_by"`
	CreatedAt time.Time `json:"created_at"`
}

// ItemRating 道具评分
type ItemRating struct {
	ID        uint      `gorm:"primarykey" json:"id"`
	ItemID    uint      `gorm:"uniqueIndex:idx_item_user;not null" json:"item_id"`
	UserID    uint      `gorm:"uniqueIndex:idx_item_user;not null" json:"user_id"`
	Rating    int       `gorm:"not null" json:"rating"` // 1-5星
	CreatedAt time.Time `json:"created_at"`
	UpdatedAt time.Time `json:"updated_at"`
}

// ItemComment 道具评论（带评分）
type ItemComment struct {
	ID                 uint       `gorm:"primarykey" json:"id"`
	ItemID             uint       `gorm:"index;not null" json:"item_id"`
	UserID             uint       `gorm:"index;not null" json:"user_id"`
	Rating             int        `gorm:"not null" json:"rating"` // 1-5星评分
	Content            string     `gorm:"type:text;not null" json:"content"`
	ImageURL           string     `gorm:"type:text" json:"image_url"`
	ImageReviewStatus  string     `gorm:"size:20;default:none;index" json:"image_review_status"` // none|pending|approved|rejected
	ImageReviewerID    *uint      `gorm:"index" json:"image_reviewer_id"`
	ImageReviewedAt    *time.Time `json:"image_reviewed_at"`
	ImageReviewComment string     `gorm:"size:512" json:"image_review_comment"`
	ParentID           *uint      `gorm:"index" json:"parent_id"`
	CreatedAt          time.Time  `json:"created_at"`
	UpdatedAt          time.Time  `json:"updated_at"`
}

// ItemLike 道具点赞
type ItemLike struct {
	ID        uint      `gorm:"primarykey" json:"id"`
	ItemID    uint      `gorm:"uniqueIndex:idx_item_like_user;not null" json:"item_id"`
	UserID    uint      `gorm:"uniqueIndex:idx_item_like_user;not null" json:"user_id"`
	CreatedAt time.Time `json:"created_at"`
}

// ItemFavorite 道具收藏
type ItemFavorite struct {
	ID        uint      `gorm:"primarykey" json:"id"`
	ItemID    uint      `gorm:"uniqueIndex:idx_item_fav_user;not null" json:"item_id"`
	UserID    uint      `gorm:"uniqueIndex:idx_item_fav_user;not null" json:"user_id"`
	CreatedAt time.Time `json:"created_at"`
}

// ItemFollow subscribes a user to updates for a published item.
type ItemFollow struct {
	ID        uint      `gorm:"primarykey" json:"id"`
	ItemID    uint      `gorm:"uniqueIndex:idx_item_follow_user;index;not null" json:"item_id"`
	UserID    uint      `gorm:"uniqueIndex:idx_item_follow_user;index;not null" json:"user_id"`
	CreatedAt time.Time `json:"created_at"`
}

// ItemView 道具浏览记录
type ItemView struct {
	ID        uint      `gorm:"primarykey" json:"id"`
	ItemID    uint      `gorm:"uniqueIndex:idx_item_view_user;not null" json:"item_id"`
	UserID    uint      `gorm:"uniqueIndex:idx_item_view_user;not null" json:"user_id"`
	CreatedAt time.Time `json:"created_at"`
	UpdatedAt time.Time `json:"updated_at"`
}

// ItemDownload 道具下载记录（每用户每道具最多1次）
type ItemDownload struct {
	ID        uint      `gorm:"primarykey" json:"id"`
	ItemID    uint      `gorm:"uniqueIndex:idx_item_download_user;not null" json:"item_id"`
	UserID    uint      `gorm:"uniqueIndex:idx_item_download_user;not null" json:"user_id"`
	CreatedAt time.Time `json:"created_at"`
}

// ItemPendingEdit 道具待审核编辑
type ItemPendingEdit struct {
	GuardReport        string     `gorm:"type:text" json:"-"`
	AutoUpdateBaseHash string     `gorm:"size:64" json:"-"`
	ID                 uint       `gorm:"primarykey" json:"id"`
	ItemID             uint       `gorm:"uniqueIndex;not null" json:"item_id"` // 每个道具只能有一个待审核编辑
	AuthorID           uint       `gorm:"index;not null" json:"author_id"`
	Name               string     `gorm:"size:256" json:"name"`
	Icon               string     `gorm:"size:128" json:"icon"`
	PreviewImage       string     `gorm:"type:text" json:"preview_image"`
	Description        string     `gorm:"type:text" json:"description"`
	DetailContent      string     `gorm:"type:text" json:"detail_content"`
	ImportCode         string     `gorm:"type:text" json:"import_code"`
	RawData            string     `gorm:"type:text" json:"raw_data"`
	RequiresPermission bool       `gorm:"default:false" json:"requires_permission"`
	EnableWatermark    bool       `gorm:"default:true" json:"enable_watermark"`
	IsPublic           bool       `gorm:"default:true" json:"is_public"`
	ReviewStatus       string     `gorm:"size:20;default:pending" json:"review_status"` // pending|approved|rejected
	ReviewerID         *uint      `gorm:"index" json:"reviewer_id"`
	ReviewComment      string     `gorm:"size:512" json:"review_comment"`
	ReviewedAt         *time.Time `json:"reviewed_at"`
	CreatedAt          time.Time  `json:"created_at"`
	UpdatedAt          time.Time  `json:"updated_at"`
}

// ItemImage 画作图片（用于artwork类型的多图）
type ItemImage struct {
	ID        uint      `gorm:"primarykey" json:"id"`
	ItemID    uint      `gorm:"index;not null" json:"item_id"`
	ImageData string    `gorm:"type:text;not null" json:"-"` // 图片数据（URL或base64，不直接返回）
	SortOrder int       `gorm:"default:0" json:"sort_order"` // 排序顺序
	CreatedAt time.Time `json:"created_at"`
}

// ========== 社区系统 ==========

// Post 社区帖子
type Post struct {
	ID                  uint       `gorm:"primarykey" json:"id"`
	AuthorID            uint       `gorm:"index;not null" json:"author_id"`
	Title               string     `gorm:"size:256;not null" json:"title"`
	Content             string     `gorm:"type:text;not null" json:"content"`
	ContentType         string     `gorm:"size:20;default:markdown" json:"content_type"` // markdown|html
	CoverImage          string     `gorm:"type:text" json:"cover_image"`                 // 封面图（URL或base64）
	CoverImageUpdatedAt *time.Time `json:"cover_image_updated_at,omitempty"`
	Category            string     `gorm:"size:20;default:other;index" json:"category"` // 分区: profile|guild|report|novel|item|event|other
	Region              string     `gorm:"size:128;index" json:"region"`
	Address             string     `gorm:"size:256" json:"address"`
	GuildID             *uint      `gorm:"index" json:"guild_id"`               // 关联公会（可选）
	StoryID             *uint      `gorm:"index" json:"story_id"`               // 关联剧情（可选）
	Status              string     `gorm:"size:20;default:draft" json:"status"` // draft|pending|published
	IsPublic            bool       `gorm:"default:true" json:"is_public"`
	ViewCount           int        `gorm:"default:0" json:"view_count"`
	LikeCount           int        `gorm:"default:0" json:"like_count"`
	CommentCount        int        `gorm:"default:0" json:"comment_count"`
	FavoriteCount       int        `gorm:"default:0" json:"favorite_count"`
	// 版主管理字段
	IsPinned   bool `gorm:"default:false" json:"is_pinned"`   // 置顶
	IsFeatured bool `gorm:"default:false" json:"is_featured"` // 精华
	// 活动相关字段
	EventType      string     `gorm:"size:20" json:"event_type"` // server|guild (服务器活动/公会活动)
	EventStartTime *time.Time `json:"event_start_time"`          // 活动开始时间
	EventEndTime   *time.Time `json:"event_end_time"`            // 活动结束时间
	EventColor     string     `gorm:"size:7" json:"event_color"` // 活动标记颜色（十六进制，如 #FF5733）
	// 审核相关字段
	ReviewStatus  string     `gorm:"size:20;default:pending;index" json:"review_status"` // pending|approved|rejected
	ReviewerID    *uint      `gorm:"index" json:"reviewer_id"`                           // 审核人ID
	ReviewComment string     `gorm:"size:512" json:"review_comment"`                     // 审核意见
	ReviewedAt    *time.Time `json:"reviewed_at"`                                        // 审核时间
	CreatedAt     time.Time  `json:"created_at"`
	UpdatedAt     time.Time  `json:"updated_at"`
}

// PostEditRequest 帖子编辑请求（待审核）
type PostEditRequest struct {
	ID             uint       `gorm:"primarykey" json:"id"`
	PostID         uint       `gorm:"uniqueIndex;not null" json:"post_id"`
	AuthorID       uint       `gorm:"index;not null" json:"author_id"`
	Title          string     `gorm:"size:256" json:"title"`
	Content        string     `gorm:"type:text" json:"content"`
	ContentType    string     `gorm:"size:20" json:"content_type"`
	CoverImage     string     `gorm:"type:text" json:"cover_image"`
	Category       string     `gorm:"size:20" json:"category"`
	Region         string     `gorm:"size:128" json:"region"`
	Address        string     `gorm:"size:256" json:"address"`
	EventType      string     `gorm:"size:20" json:"event_type"`
	EventStartTime *time.Time `json:"event_start_time"`
	EventEndTime   *time.Time `json:"event_end_time"`
	EventColor     string     `gorm:"size:7" json:"event_color"`
	Status         string     `gorm:"size:20;default:pending" json:"status"`
	ReviewerID     *uint      `gorm:"index" json:"reviewer_id"`
	ReviewedAt     *time.Time `json:"reviewed_at"`
	CreatedAt      time.Time  `json:"created_at"`
	UpdatedAt      time.Time  `json:"updated_at"`
}

// PostTag 帖子-标签关联
type PostTag struct {
	ID        uint      `gorm:"primarykey" json:"id"`
	PostID    uint      `gorm:"uniqueIndex:idx_post_tag;not null" json:"post_id"`
	TagID     uint      `gorm:"uniqueIndex:idx_post_tag;not null" json:"tag_id"`
	AddedBy   uint      `gorm:"index" json:"added_by"`
	CreatedAt time.Time `json:"created_at"`
}

// Comment 评论
type Comment struct {
	ID                 uint       `gorm:"primarykey" json:"id"`
	PostID             uint       `gorm:"index;not null" json:"post_id"`
	AuthorID           uint       `gorm:"index;not null" json:"author_id"`
	Content            string     `gorm:"type:text;not null" json:"content"`
	ImageURL           string     `gorm:"type:text" json:"image_url"`
	ImageReviewStatus  string     `gorm:"size:20;default:none;index" json:"image_review_status"` // none|pending|approved|rejected
	ImageReviewerID    *uint      `gorm:"index" json:"image_reviewer_id"`
	ImageReviewedAt    *time.Time `json:"image_reviewed_at"`
	ImageReviewComment string     `gorm:"size:512" json:"image_review_comment"`
	ParentID           *uint      `gorm:"index" json:"parent_id"` // 父评论ID（支持回复）
	LikeCount          int        `gorm:"default:0" json:"like_count"`
	CreatedAt          time.Time  `json:"created_at"`
	UpdatedAt          time.Time  `json:"updated_at"`
}

// PostLike 帖子点赞
type PostLike struct {
	ID        uint      `gorm:"primarykey" json:"id"`
	PostID    uint      `gorm:"uniqueIndex:idx_post_user;not null" json:"post_id"`
	UserID    uint      `gorm:"uniqueIndex:idx_post_user;not null" json:"user_id"`
	CreatedAt time.Time `json:"created_at"`
}

// PostFavorite 帖子收藏
type PostFavorite struct {
	ID        uint      `gorm:"primarykey" json:"id"`
	PostID    uint      `gorm:"uniqueIndex:idx_post_fav;not null" json:"post_id"`
	UserID    uint      `gorm:"uniqueIndex:idx_post_fav;not null" json:"user_id"`
	CreatedAt time.Time `json:"created_at"`
}

// PostFollow subscribes a user to updates for a published post.
type PostFollow struct {
	ID        uint      `gorm:"primarykey" json:"id"`
	PostID    uint      `gorm:"uniqueIndex:idx_post_follow_user;index;not null" json:"post_id"`
	UserID    uint      `gorm:"uniqueIndex:idx_post_follow_user;index;not null" json:"user_id"`
	CreatedAt time.Time `json:"created_at"`
}

// PostView 帖子浏览记录
type PostView struct {
	ID        uint      `gorm:"primarykey" json:"id"`
	PostID    uint      `gorm:"uniqueIndex:idx_post_view_user;not null" json:"post_id"`
	UserID    uint      `gorm:"uniqueIndex:idx_post_view_user;not null" json:"user_id"`
	CreatedAt time.Time `json:"created_at"`
	UpdatedAt time.Time `json:"updated_at"`
}

// CommentLike 评论点赞
type CommentLike struct {
	ID        uint      `gorm:"primarykey" json:"id"`
	CommentID uint      `gorm:"uniqueIndex:idx_comment_user;not null" json:"comment_id"`
	UserID    uint      `gorm:"uniqueIndex:idx_comment_user;not null" json:"user_id"`
	CreatedAt time.Time `json:"created_at"`
}

// ContentModerationViolation 敏感词违规记录
type ContentModerationViolation struct {
	ID             uint      `gorm:"primarykey" json:"id"`
	UserID         uint      `gorm:"index;not null" json:"user_id"`
	ContentType    string    `gorm:"size:32;index;not null" json:"content_type"` // post|comment|item_comment
	ContentID      *uint     `gorm:"index" json:"content_id"`
	HitKeywords    string    `gorm:"type:text;not null" json:"hit_keywords"` // 逗号分隔
	Action         string    `gorm:"size:32;not null" json:"action"`         // warning|severe_warning|permanent_ban
	ViolationCount int       `gorm:"not null" json:"violation_count"`
	CreatedAt      time.Time `json:"created_at"`
}

// UserBlock 用户拉黑关系
type UserBlock struct {
	ID            uint      `gorm:"primarykey" json:"id"`
	BlockerID     uint      `gorm:"uniqueIndex:idx_user_block_pair;not null" json:"blocker_id"`
	BlockedUserID uint      `gorm:"uniqueIndex:idx_user_block_pair;not null" json:"blocked_user_id"`
	Reason        string    `gorm:"size:512" json:"reason"`
	CreatedAt     time.Time `json:"created_at"`
	UpdatedAt     time.Time `json:"updated_at"`
}

// UserHiddenContent 用户主动隐藏的内容
type UserHiddenContent struct {
	ID         uint      `gorm:"primarykey" json:"id"`
	UserID     uint      `gorm:"uniqueIndex:idx_user_hidden_content;not null" json:"user_id"`
	TargetType string    `gorm:"size:32;uniqueIndex:idx_user_hidden_content;not null" json:"target_type"` // post|item|comment|item_comment|rpdb_work|rpdb_comment
	TargetID   uint      `gorm:"uniqueIndex:idx_user_hidden_content;not null" json:"target_id"`
	Reason     string    `gorm:"size:512" json:"reason"`
	CreatedAt  time.Time `json:"created_at"`
	UpdatedAt  time.Time `json:"updated_at"`
}

// ContentReport 用户举报记录
type ContentReport struct {
	ID            uint       `gorm:"primarykey" json:"id"`
	ReporterID    uint       `gorm:"index;not null" json:"reporter_id"`
	TargetType    string     `gorm:"size:32;index:idx_content_report_target;not null" json:"target_type"` // post|item|user|comment|item_comment|rpdb_comment|story|rpdb_work
	TargetID      uint       `gorm:"index:idx_content_report_target;not null" json:"target_id"`
	TargetUserID  uint       `gorm:"index" json:"target_user_id"`
	Reason        string     `gorm:"size:64;not null" json:"reason"`
	Detail        string     `gorm:"type:text" json:"detail"`
	Status        string     `gorm:"size:20;default:pending;index" json:"status"` // pending|resolved|rejected|archived
	ReviewerID    *uint      `gorm:"index" json:"reviewer_id"`
	ReviewComment string     `gorm:"size:512" json:"review_comment"`
	ReviewedAt    *time.Time `json:"reviewed_at"`
	CreatedAt     time.Time  `json:"created_at"`
	UpdatedAt     time.Time  `json:"updated_at"`
}

// ========== 管理系统 ==========

// AdminActionLog 管理操作日志
type AdminActionLog struct {
	ID           uint      `gorm:"primarykey" json:"id"`
	OperatorID   uint      `gorm:"index;not null" json:"operator_id"`         // 操作者ID
	OperatorName string    `gorm:"size:50" json:"operator_name"`              // 操作者用户名（快照）
	OperatorRole string    `gorm:"size:20" json:"operator_role"`              // 操作者角色（快照）
	ActionType   string    `gorm:"size:50;index;not null" json:"action_type"` // 操作类型
	TargetType   string    `gorm:"size:20;index" json:"target_type"`          // 目标类型: post|item|guild|user
	TargetID     uint      `gorm:"index" json:"target_id"`                    // 目标ID
	TargetName   string    `gorm:"size:256" json:"target_name"`               // 目标名称（快照）
	Details      string    `gorm:"type:text" json:"details"`                  // 详情（JSON）
	IPAddress    string    `gorm:"size:45" json:"ip_address"`                 // IP地址
	CreatedAt    time.Time `json:"created_at"`
}

// SponsorRedeemCode 赞助兑换码
type SponsorRedeemCode struct {
	ID             uint       `gorm:"primarykey" json:"id"`
	Code           string     `gorm:"size:32;uniqueIndex;not null" json:"code"`
	SponsorLevel   int        `gorm:"not null;index" json:"sponsor_level"` // 1=鸣谢, 2=昵称样式, 3=个性化
	DurationMonths int        `gorm:"default:0" json:"duration_months"`    // 0=永久
	ExpiresAt      *time.Time `gorm:"index" json:"expires_at"`             // 空=兑换码永久有效
	UsedBy         *uint      `gorm:"index" json:"used_by"`
	UsedAt         *time.Time `gorm:"index" json:"used_at"`
	CreatedBy      uint       `gorm:"index;not null" json:"created_by"`
	CreatedAt      time.Time  `json:"created_at"`
	UpdatedAt      time.Time  `json:"updated_at"`
}

// DailyMetrics 每日统计快照（用于历史趋势）
type DailyMetrics struct {
	ID          uint      `gorm:"primarykey" json:"id"`
	Date        time.Time `gorm:"uniqueIndex;not null" json:"date"` // 日期（无时间）
	TotalUsers  int64     `json:"total_users"`                      // 累计用户数
	TotalPosts  int64     `json:"total_posts"`                      // 累计帖子数
	TotalItems  int64     `json:"total_items"`                      // 累计道具数
	TotalGuilds int64     `json:"total_guilds"`                     // 累计公会数
	NewUsers    int64     `json:"new_users"`                        // 当日新增用户
	NewPosts    int64     `json:"new_posts"`                        // 当日新增帖子
	NewItems    int64     `json:"new_items"`                        // 当日新增道具
	NewGuilds   int64     `json:"new_guilds"`                       // 当日新增公会
	CreatedAt   time.Time `json:"created_at"`
}

// ========== 通知系统 ==========

// Notification 通知
type Notification struct {
	ID         uint      `gorm:"primarykey" json:"id"`
	UserID     uint      `gorm:"index;not null" json:"user_id"`      // 接收通知的用户ID
	Type       string    `gorm:"size:20;index;not null" json:"type"` // 通知类型包括点赞、评论、关注更新、提及、公会与系统通知
	ActorID    *uint     `gorm:"index" json:"actor_id"`              // 触发通知的用户ID（可空，系统通知无actor）
	TargetType string    `gorm:"size:20;index" json:"target_type"`   // 目标类型: post|item|comment|item_comment|rpdb_work|rpdb_comment|guild
	TargetID   uint      `gorm:"index" json:"target_id"`             // 目标ID
	Content    string    `gorm:"size:512" json:"content"`            // 通知内容
	IsRead     bool      `gorm:"default:false;index" json:"is_read"` // 是否已读
	CreatedAt  time.Time `json:"created_at"`
}

// UserDailyActivity 用户每日活跃度状态
type UserDailyActivity struct {
	ID                     uint       `gorm:"primarykey" json:"id"`
	UserID                 uint       `gorm:"uniqueIndex:idx_user_daily_activity;not null" json:"user_id"`
	ActivityDate           time.Time  `gorm:"type:date;uniqueIndex:idx_user_daily_activity;not null" json:"activity_date"`
	SignedInAt             *time.Time `json:"signed_in_at"`
	LikeBonusAwardedAt     *time.Time `json:"like_bonus_awarded_at"`
	StoryArchiveEntries    int        `gorm:"default:0" json:"story_archive_entries"`
	StoryArchiveExpAwarded int        `gorm:"default:0" json:"story_archive_exp_awarded"`
	CreatedAt              time.Time  `json:"created_at"`
	UpdatedAt              time.Time  `json:"updated_at"`
}

// UserActivityLog 用户活跃度奖励流水
type UserActivityLog struct {
	ID              uint      `gorm:"primarykey" json:"id"`
	UserID          uint      `gorm:"uniqueIndex:idx_user_activity_unique;index;not null" json:"user_id"`
	Action          string    `gorm:"size:64;uniqueIndex:idx_user_activity_unique;index;not null" json:"action"`
	ReferenceKey    string    `gorm:"size:128;uniqueIndex:idx_user_activity_unique;not null" json:"reference_key"`
	PointsDelta     int       `json:"points_delta"`
	ExperienceDelta int       `json:"experience_delta"`
	CreatedAt       time.Time `json:"created_at"`
}

// ========== 合集系统 ==========

// Collection 合集
type Collection struct {
	ID          uint      `gorm:"primarykey" json:"id"`
	AuthorID    uint      `gorm:"index;not null" json:"author_id"`
	Name        string    `gorm:"size:128;not null" json:"name"`
	Description string    `gorm:"type:text" json:"description"`
	CoverImage  string    `gorm:"type:text" json:"cover_image"`
	ContentType string    `gorm:"size:20;default:mixed" json:"content_type"` // post|item|mixed
	ItemCount   int       `gorm:"default:0" json:"item_count"`
	IsPublic    bool      `gorm:"default:true" json:"is_public"`
	CreatedAt   time.Time `json:"created_at"`
	UpdatedAt   time.Time `json:"updated_at"`
}

// CollectionPost 合集-帖子关联
type CollectionPost struct {
	ID           uint      `gorm:"primarykey" json:"id"`
	CollectionID uint      `gorm:"uniqueIndex:idx_collection_post;not null" json:"collection_id"`
	PostID       uint      `gorm:"uniqueIndex:idx_collection_post;not null" json:"post_id"`
	SortOrder    int       `gorm:"default:0" json:"sort_order"`
	CreatedAt    time.Time `json:"created_at"`
}

// CollectionItem 合集-作品关联
type CollectionItem struct {
	ID           uint      `gorm:"primarykey" json:"id"`
	CollectionID uint      `gorm:"uniqueIndex:idx_collection_item;not null" json:"collection_id"`
	ItemID       uint      `gorm:"uniqueIndex:idx_collection_item;not null" json:"item_id"`
	SortOrder    int       `gorm:"default:0" json:"sort_order"`
	CreatedAt    time.Time `json:"created_at"`
}

// CollectionFavorite 合集收藏
type CollectionFavorite struct {
	ID           uint      `gorm:"primarykey" json:"id"`
	UserID       uint      `gorm:"uniqueIndex:idx_collection_favorite;not null" json:"user_id"`
	CollectionID uint      `gorm:"uniqueIndex:idx_collection_favorite;not null" json:"collection_id"`
	CreatedAt    time.Time `json:"created_at"`
}
