package model

import "time"

// ItemUpdateSource is private author material and must never enter item/download responses.
type ItemUpdateSource struct {
	ID       uint   `gorm:"primarykey"`
	ItemID   uint   `gorm:"uniqueIndex;not null"`
	Item     *Item  `gorm:"constraint:OnDelete:CASCADE" json:"-"`
	FullCode string `gorm:"type:text;not null" json:"-"`
	Root     string
	Creator  string
	Revision int
}

// ItemUpdateProposal identifies the exact player string offered in one notification.
type ItemUpdateProposal struct {
	ID          uint              `gorm:"primarykey"`
	SourceID    uint              `gorm:"uniqueIndex:idx_item_update_candidate;not null"`
	Source      *ItemUpdateSource `gorm:"constraint:OnDelete:CASCADE" json:"-"`
	BaseHash    string            `gorm:"size:64;uniqueIndex:idx_item_update_candidate;not null"`
	Release     string            `gorm:"size:32;uniqueIndex:idx_item_update_candidate;not null"`
	Build       int
	Code        string `gorm:"type:text;not null" json:"-"`
	SubmittedAt *time.Time
}
