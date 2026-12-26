package api

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/rpbox/server/internal/database"
	"github.com/rpbox/server/internal/model"
	"github.com/rpbox/server/internal/service"
	"github.com/rpbox/server/internal/trp3"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

type itemUpdateOptions struct {
	Enabled bool   `json:"enabled"`
	Source  string `json:"source"`
}

func prepareItemSource(opts *itemUpdateOptions, itemType, playerCode string) (*model.ItemUpdateSource, error) {
	if opts == nil || !opts.Enabled {
		return nil, nil
	}
	if itemType != "item" && itemType != "game" {
		return nil, errors.New("仅 TRP3 Extended 道具可开启自动更新")
	}
	code := strings.TrimSpace(opts.Source)
	if code == "" {
		code = strings.TrimSpace(playerCode)
	}
	source, err := trp3.ParseSource(code)
	if err != nil {
		return nil, err
	}
	player, err := trp3.ParseExport(playerCode)
	if err != nil {
		return nil, errors.New("玩家分发字串不是完整可导入的道具代码")
	}
	if player.Root != source.Root || player.Creator != source.Creator {
		return nil, errors.New("完整代码与玩家字串的道具 ID 或创建者不同")
	}
	return &model.ItemUpdateSource{FullCode: code, Root: source.Root, Creator: source.Creator, Revision: source.Revision}, nil
}

// Replacing an enrollment also invalidates previews tied to its private source.
func saveItemSource(tx *gorm.DB, id uint, opts *itemUpdateOptions, source *model.ItemUpdateSource) error {
	if opts == nil {
		return nil
	}
	if source != nil {
		var same int64
		if err := tx.Model(&model.ItemUpdateSource{}).Where("item_id = ? AND full_code = ?", id, source.FullCode).Count(&same).Error; err != nil || same > 0 {
			return err
		}
	}
	if err := tx.Where("item_id = ?", id).Delete(&model.ItemUpdateSource{}).Error; err != nil {
		return err
	}
	if source == nil {
		return nil
	}
	source.ItemID = id
	return tx.Create(source).Error
}

type itemUpdateTarget struct {
	Build   int
	Release string
}

var buildAssignment = regexp.MustCompile(`(?m)^Globals\.extended_version\s*=\s*([0-9]+)\s*;`)
var stableRelease = regexp.MustCompile(`^[0-9]+(?:\.[0-9]+){1,3}$`)

// Extended's internal build is independent of its public version. For new
// releases read the literal from the corresponding upstream tag, never guess.
func (s *Server) itemUpdateTarget(ctx context.Context) (itemUpdateTarget, error) {
	latest, err := s.loadTRP3Latest(ctx)
	if err != nil {
		return itemUpdateTarget{}, err
	}
	var version, tag string
	for _, addon := range latest.Addons {
		if addon.ID == "total-rp-3-extended" && !addon.fallback {
			version = normalizeReleaseVersion(addon.LatestVersion)
			tag = version
			const prefix = "https://github.com/Total-RP/Total-RP-3-Extended/releases/tag/"
			if upstream, ok := strings.CutPrefix(addon.SourceURL, prefix); ok && (upstream == version || upstream == "v"+version) {
				tag = upstream
			}
			break
		}
	}
	if !stableRelease.MatchString(version) || len(version) > 32 {
		return itemUpdateTarget{}, errors.New("无法确认 TRP3 Extended 正式版本")
	}
	// Verified upstream tags also work with an RPBox-hosted release mirror.
	known := map[string]int{"2.3.5": 1061, "2.3.6": 1062, "2.3.7": 1063}
	if build := known[version]; build != 0 {
		return itemUpdateTarget{build, version}, nil
	}
	s.itemBuildMu.Lock()
	defer s.itemBuildMu.Unlock()
	if s.lastItemTarget.Release == version {
		return s.lastItemTarget, nil
	}
	apiBase := strings.TrimRight(s.cfg.TRP3Addons.GitHubAPIBaseURL, "/")
	if apiBase == "" {
		apiBase = "https://api.github.com"
	}
	path := apiBase + "/repos/Total-RP/Total-RP-3-Extended/contents/totalRP3_Extended/Main.lua?ref=" + url.QueryEscape(tag)
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, path, nil)
	if err != nil {
		return itemUpdateTarget{}, err
	}
	req.Header.Set("Accept", "application/vnd.github.raw+json")
	if token := s.cfg.TRP3Addons.GitHubToken; token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	client, err := s.trp3HTTPClient(15 * time.Second)
	if err != nil {
		return itemUpdateTarget{}, err
	}
	defer client.CloseIdleConnections()
	resp, err := client.Do(req)
	if err != nil {
		return itemUpdateTarget{}, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return itemUpdateTarget{}, fmt.Errorf("读取插件构建号失败 (HTTP %d)", resp.StatusCode)
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return itemUpdateTarget{}, err
	}
	match := buildAssignment.FindSubmatch(body)
	if len(match) != 2 {
		return itemUpdateTarget{}, errors.New("插件构建号不可用")
	}
	build, err := strconv.Atoi(string(match[1]))
	if err != nil || build <= 0 {
		return itemUpdateTarget{}, errors.New("插件构建号无效")
	}
	s.lastItemTarget = itemUpdateTarget{build, version}
	return s.lastItemTarget, nil
}

func codeHash(code string) string { return fmt.Sprintf("%x", sha256.Sum256([]byte(code))) }

func (s *Server) scanItemUpdates(ctx context.Context, itemID uint) error {
	db := database.DB.WithContext(ctx)
	var after uint
	var target itemUpdateTarget
	for {
		var sources []model.ItemUpdateSource
		query := db.Model(&model.ItemUpdateSource{}).Select("item_update_sources.id, item_id, root, creator, revision").
			Joins("JOIN items ON items.id = item_update_sources.item_id").
			Where("item_update_sources.id > ? AND items.status = ? AND items.review_status = ?", after, "published", "approved")
		if itemID != 0 {
			query = query.Where("item_id = ?", itemID)
		}
		err := query.Order("item_update_sources.id").Limit(50).Find(&sources).Error
		if err != nil || len(sources) == 0 {
			return err
		}
		if target.Release == "" {
			target, err = s.itemUpdateTarget(ctx)
			if err != nil {
				return err
			}
		}
		for _, source := range sources {
			after = source.ID
			if err := offerItemUpdate(db, source, target); err != nil {
				log.Printf("[ItemUpdate] item %d: %v", source.ItemID, err)
			}
			if ctx.Err() != nil {
				return ctx.Err()
			}
		}
	}
}

func offerItemUpdate(db *gorm.DB, source model.ItemUpdateSource, target itemUpdateTarget) error {
	var item model.Item
	if err := db.Select("id, author_id, name, import_code").Where("status = ? AND review_status = ?", "published", "approved").First(&item, source.ItemID).Error; err != nil {
		return err
	}
	proposal := model.ItemUpdateProposal{SourceID: source.ID, BaseHash: codeHash(item.ImportCode), Release: target.Release, Build: target.Build}
	var count int64
	if err := db.Model(&proposal).Where("source_id = ? AND base_hash = ? AND release = ?", source.ID, proposal.BaseHash, target.Release).Count(&count).Error; err != nil || count > 0 {
		return err
	}
	player, err := trp3.ParseExport(item.ImportCode)
	if err != nil {
		return err
	}
	proposal.Code, err = player.Upgrade(trp3.Identity{Root: source.Root, Creator: source.Creator, Revision: source.Revision}, target.Build, target.Release)
	if errors.Is(err, trp3.ErrCurrent) {
		return nil
	}
	if err != nil {
		return err
	}
	var note model.Notification
	err = db.Transaction(func(tx *gorm.DB) error {
		// The author may replace the item or turn off updates during compression.
		var current model.Item
		if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).Select("id, import_code, status, review_status").First(&current, item.ID).Error; err != nil {
			return err
		}
		if current.ImportCode != item.ImportCode || current.Status != "published" || current.ReviewStatus != "approved" {
			return nil
		}
		var active int64
		if err := tx.Model(&model.ItemUpdateSource{}).Where("id = ? AND item_id = ?", source.ID, item.ID).Count(&active).Error; err != nil || active == 0 {
			return err
		}
		r := tx.Clauses(clause.OnConflict{DoNothing: true}).Create(&proposal)
		if r.Error != nil || r.RowsAffected == 0 {
			return r.Error
		}
		note = model.Notification{UserID: item.AuthorID, Type: "system", TargetType: "item_update", TargetID: proposal.ID, Content: fmt.Sprintf("《%s》可更新至 TRP3 Extended %s。可先复制字串进游戏试测，确认后提交发布审核。", item.Name, target.Release)}
		return tx.Create(&note).Error
	})
	if err == nil && note.ID != 0 {
		service.PushNotification(&note)
	}
	return err
}

func (s *Server) runItemUpdates(ctx context.Context) {
	timer := time.NewTicker(10 * time.Minute)
	defer timer.Stop()
	var itemID uint
	for {
		if err := s.scanItemUpdates(ctx, itemID); err != nil && ctx.Err() == nil {
			log.Printf("[ItemUpdate] %v", err)
		}
		select {
		case <-ctx.Done():
			return
		case <-timer.C:
			itemID = 0
		case itemID = <-s.itemUpdateWake:
		}
	}
}

func (s *Server) wakeItemUpdates(itemID uint) {
	select {
	case s.itemUpdateWake <- itemID:
	default:
	}
}

var errUnavailable = errors.New("这条更新已失效，请查看最新消息")
var errPending = errors.New("作品已有更新正在审核，请在审核结束后重试")

// Both actions bind the author, current enrollment, published player payload,
// and target release. The client never supplies replacement code on submit.
func (s *Server) itemUpdateAction(c *gin.Context, submit bool) {
	id, err := strconv.ParseUint(c.Param("id"), 10, 32)
	if err != nil || id == 0 {
		c.JSON(404, gin.H{"error": "找不到更新"})
		return
	}
	if submit {
		var req struct {
			Confirmed bool `json:"confirmed"`
		}
		if c.ShouldBindJSON(&req) != nil || !req.Confirmed {
			c.JSON(400, gin.H{"error": "请先确认发布更新"})
			return
		}
	}
	db := database.DB.WithContext(c.Request.Context())
	user := c.GetUint("user_id")
	var link struct {
		ItemID      uint
		SourceID    uint
		SubmittedAt *time.Time
	}
	err = db.Table("item_update_proposals AS p").Select("src.item_id, src.id AS source_id, p.submitted_at").
		Joins("JOIN item_update_sources AS src ON src.id = p.source_id JOIN items ON items.id = src.item_id").
		Where("p.id = ? AND items.author_id = ?", id, user).Take(&link).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		c.JSON(404, gin.H{"error": "找不到此更新，可能已关闭自动更新"})
		return
	}
	if err != nil {
		c.JSON(500, gin.H{"error": "读取更新失败"})
		return
	}
	if link.SubmittedAt != nil {
		c.JSON(200, gin.H{"submitted": true})
		return
	}
	target, err := s.itemUpdateTarget(c.Request.Context())
	if err != nil {
		c.JSON(503, gin.H{"error": "暂时无法验证最新插件版本，请稍后重试"})
		return
	}
	var proposal model.ItemUpdateProposal
	err = db.Transaction(func(tx *gorm.DB) error {
		var item model.Item
		if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).Where("author_id = ?", user).First(&item, link.ItemID).Error; err != nil {
			return err
		}
		if err := tx.Joins("JOIN item_update_sources src ON src.id = item_update_proposals.source_id").
			Where("src.id = ? AND src.item_id = ?", link.SourceID, item.ID).First(&proposal, uint(id)).Error; err != nil {
			return err
		}
		if proposal.SubmittedAt != nil {
			return nil
		}
		if target.Release != proposal.Release || target.Build != proposal.Build || item.Status != "published" || item.ReviewStatus != "approved" || codeHash(item.ImportCode) != proposal.BaseHash {
			return errUnavailable
		}
		if !submit {
			return nil
		}
		var existing model.ItemPendingEdit
		err := tx.Where("item_id = ?", item.ID).Take(&existing).Error
		if err == nil && existing.ReviewStatus == "pending" {
			return errPending
		}
		if err != nil && !errors.Is(err, gorm.ErrRecordNotFound) {
			return err
		}
		edit := pendingFromItem(item)
		edit.ImportCode = proposal.Code
		edit.AutoUpdateBaseHash = proposal.BaseHash
		if existing.ID != 0 {
			if err := tx.Delete(&existing).Error; err != nil {
				return err
			}
		}
		if err := s.persistItemEdit(tx, &edit, item.Type); err != nil {
			return err
		}
		now := time.Now()
		proposal.SubmittedAt = &now
		return tx.Model(&proposal).Update("submitted_at", now).Error
	})
	switch {
	case errors.Is(err, errPending), errors.Is(err, errUnavailable), errors.Is(err, gorm.ErrRecordNotFound):
		if errors.Is(err, gorm.ErrRecordNotFound) {
			err = errUnavailable
		}
		c.JSON(409, gin.H{"error": err.Error()})
	case err != nil:
		c.JSON(500, gin.H{"error": "处理更新失败，请重试"})
	case proposal.SubmittedAt != nil:
		c.JSON(200, gin.H{"submitted": true})
	default:
		c.Header("Cache-Control", "no-store")
		c.JSON(200, gin.H{"release": proposal.Release, "import_code": proposal.Code, "submitted": false})
	}
}

func (s *Server) previewItemUpdate(c *gin.Context) { s.itemUpdateAction(c, false) }
func (s *Server) submitItemUpdate(c *gin.Context)  { s.itemUpdateAction(c, true) }
