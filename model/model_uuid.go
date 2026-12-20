//go:build uuid && !cuid2 && !sonyflake_str

package model

import (
	"time"
	"uuid"

	"gorm.io/gorm"
)

// IDType is the type used for model primary keys (string when uuid build tag is set).
type IDType = string

type Model struct {
	ID        string          `gorm:"primaryKey;type:varchar(36)" json:"id"`
	CreatedAt time.Time       `json:"created_at"`
	UpdatedAt time.Time       `json:"updated_at"`
	DeletedAt *gorm.DeletedAt `gorm:"index" json:"deleted_at"`
}

func (m *Model) BeforeCreate(tx *gorm.DB) error {
	if m.ID == "" {
		m.ID = uuid.NewV7().String()
	}
	return nil
}
