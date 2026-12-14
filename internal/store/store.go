// Package store persists panel data in SQLite via GORM.
package store

import (
	"database/sql"
	"errors"
	"fmt"
	"time"

	"github.com/glebarez/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

// User is a panel login account.
type User struct {
	ID           uint   `gorm:"primaryKey" json:"id"`
	Username     string `gorm:"uniqueIndex;size:64" json:"username"`
	PasswordHash string `gorm:"size:128" json:"-"`
}

// Setting is a key-value configuration entry.
type Setting struct {
	Key   string `gorm:"primaryKey;size:64" json:"key"`
	Value string `gorm:"type:text" json:"value"`
}

// ExecRecord mirrors remote.ExecResult for persistence.
type ExecRecord struct {
	ID          uint   `gorm:"primaryKey" json:"-"`
	Command     string `gorm:"type:text" json:"command"`
	Stdout      string `gorm:"type:text" json:"stdout"`
	Stderr      string `gorm:"type:text" json:"stderr"`
	ExitCode    int    `json:"exit_code"`
	TimedOut    bool   `json:"timed_out"`
	DurationMs  int64  `json:"duration_ms"`
	Truncated   bool   `json:"truncated"`
	CreatedAtMs int64  `json:"created_at"`
}

// Audit is a panel operation log persisted in the database.
type Audit struct {
	ID     uint   `gorm:"primaryKey" json:"id"`
	Time   int64  `json:"time"`
	User   string `gorm:"size:64" json:"user"`
	Action string `gorm:"size:96" json:"action"`
	Detail string `gorm:"type:text" json:"detail"`
	IP     string `gorm:"size:64" json:"ip"`
}

// CronTask is a scheduled command.
type FWRuleMeta struct {
	ID      uint   `gorm:"primaryKey"`
	Key     string `gorm:"uniqueIndex"`
	Created int64
	Updated int64
}

type CronTask struct {
	ID         uint       `gorm:"primaryKey" json:"id"`
	Name       string     `gorm:"size:128" json:"name"`
	Command    string     `gorm:"type:text" json:"command"`
	Schedule   string     `gorm:"size:128" json:"schedule"` // 5-field cron
	Enabled    bool       `json:"enabled"`
	LastRun    *time.Time `json:"last_run"`
	LastStatus string     `gorm:"size:16" json:"last_status"` // ok | error
	LastOutput string     `gorm:"type:text" json:"last_output"`
	NextRun    *time.Time `json:"next_run"`
	CreatedAt  time.Time  `json:"created_at"`
	Desc       string     `gorm:"-" json:"desc"` // human-readable hint, filled by API
}

// CronRun 记录一次定时任务执行历史
type CronRun struct {
	ID        uint      `gorm:"primaryKey" json:"id"`
	TaskID    uint      `gorm:"index" json:"task_id"`
	Time      time.Time `json:"time"`
	Status    string    `gorm:"size:16" json:"status"` // ok | error
	Output    string    `gorm:"type:text" json:"output"`
	CreatedAt time.Time `json:"created_at"`
}

// Store wraps the GORM database handle.
type Store struct {
	db *gorm.DB
}

// Open opens (creating if needed) the SQLite database at path and migrates
// the schema. A single connection is used to avoid SQLITE_BUSY.
func Open(path string) (*Store, error) {
	db, err := gorm.Open(sqlite.Open(path), &gorm.Config{})
	if err != nil {
		return nil, err
	}
	sqlDB, err := db.DB()
	if err != nil {
		return nil, err
	}
	sqlDB.SetMaxOpenConns(1)
	if err := db.AutoMigrate(&User{}, &Setting{}, &ExecRecord{}, &CronTask{}, &FWRuleMeta{}, &Audit{}, &CronRun{}); err != nil {
		return nil, err
	}
	return &Store{db: db}, nil
}

// DB returns the underlying *sql.DB (for Close etc.).
func (s *Store) DB() (*sql.DB, error) {
	return s.db.DB()
}

// ---------- settings ----------

func (s *Store) GetSetting(key string) (string, error) {
	var st Setting
	err := s.db.Where("key = ?", key).First(&st).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return "", nil
	}
	if err != nil {
		return "", err
	}
	return st.Value, nil
}

// GetSettingOK returns the value and whether the key exists (empty value counts as set).
func (s *Store) GetSettingOK(key string) (string, bool, error) {
	var st Setting
	err := s.db.Where("key = ?", key).First(&st).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return "", false, nil
	}
	if err != nil {
		return "", false, err
	}
	return st.Value, true, nil
}

func (s *Store) SetSetting(key, value string) error {
	return s.db.Clauses(clause.OnConflict{
		Columns:   []clause.Column{{Name: "key"}},
		DoUpdates: clause.AssignmentColumns([]string{"value"}),
	}).Create(&Setting{Key: key, Value: value}).Error
}

// ---------- users ----------

func (s *Store) UserByName(username string) (*User, error) {
	var u User
	if err := s.db.Where("username = ?", username).First(&u).Error; err != nil {
		return nil, err
	}
	return &u, nil
}

func (s *Store) UserCount() (int64, error) {
	var n int64
	err := s.db.Model(&User{}).Count(&n).Error
	return n, err
}

// UpsertUserPassword creates the user or updates its password hash.
func (s *Store) UpsertUserPassword(username, hash string) error {
	var u User
	err := s.db.Where("username = ?", username).First(&u).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return s.db.Create(&User{Username: username, PasswordHash: hash}).Error
	}
	if err != nil {
		return err
	}
	return s.db.Model(&u).Update("password_hash", hash).Error
}

// RenameUser renames an account; returns error if new name already taken.
func (s *Store) RenameUser(oldName, newName string) error {
	var n int64
	if err := s.db.Model(&User{}).Where("username = ?", newName).Count(&n).Error; err != nil {
		return err
	}
	if n > 0 {
		return fmt.Errorf("username %q already exists", newName)
	}
	return s.db.Model(&User{}).Where("username = ?", oldName).
		Update("username", newName).Error
}

func (s *Store) ListUsernames() ([]string, error) {
	var users []User
	if err := s.db.Select("username").Find(&users).Error; err != nil {
		return nil, err
	}
	names := make([]string, len(users))
	for i, u := range users {
		names[i] = u.Username
	}
	return names, nil
}

// ---------- audit ----------

func (s *Store) AddAudit(a Audit) error {
	return s.db.Create(&a).Error
}

func (s *Store) AuditList(limit int) ([]Audit, error) {
	if limit <= 0 {
		limit = 5000
	}
	var out []Audit
	err := s.db.Order("id desc").Limit(limit).Find(&out).Error
	return out, err
}

// ---------- exec history ----------

func (s *Store) AddExecRecord(r ExecRecord) error {
	return s.db.Create(&r).Error
}

func (s *Store) ExecHistory(limit int) ([]ExecRecord, error) {
	if limit <= 0 {
		limit = 50
	}
	var recs []ExecRecord
	err := s.db.Order("id desc").Limit(limit).Find(&recs).Error
	return recs, err
}

// ---------- cron tasks ----------

func (s *Store) CronList() ([]CronTask, error) {
	var tasks []CronTask
	err := s.db.Order("id").Find(&tasks).Error
	return tasks, err
}

func (s *Store) CronGet(id uint) (*CronTask, error) {
	var t CronTask
	if err := s.db.First(&t, id).Error; err != nil {
		return nil, err
	}
	return &t, nil
}

func (s *Store) CronCreate(t *CronTask) error {
	return s.db.Create(t).Error
}

func (s *Store) CronUpdate(t *CronTask) error {
	return s.db.Save(t).Error
}

func (s *Store) CronDelete(id uint) error {
	return s.db.Delete(&CronTask{}, id).Error
}

// CronDue returns enabled tasks whose NextRun is at or before now.
func (s *Store) CronDue(now time.Time) ([]CronTask, error) {
	var tasks []CronTask
	err := s.db.Where("enabled = ? AND next_run IS NOT NULL AND next_run <= ?", true, now).Find(&tasks).Error
	return tasks, err
}

// CronMarkRun records the outcome of a run and schedules the next one.
func (s *Store) CronMarkRun(id uint, status, output string, next *time.Time) error {
	now := time.Now()
	_ = s.db.Create(&CronRun{TaskID: id, Time: now, Status: status, Output: output}).Error
	return s.db.Model(&CronTask{}).Where("id = ?", id).Updates(map[string]interface{}{
		"last_run": now, "last_status": status, "last_output": output, "next_run": next,
	}).Error
}

// CronRuns 返回某任务最近 n 条执行历史（新的在前）
func (s *Store) CronRuns(taskID uint, n int) ([]CronRun, error) {
	var runs []CronRun
	err := s.db.Where("task_id = ?", taskID).Order("id DESC").Limit(n).Find(&runs).Error
	return runs, err
}

// FWRuleTimes 返回 防火墙规则key -> [created, updated] unix 秒
func (s *Store) FWRuleTimes() map[string][2]int64 {
	m := map[string][2]int64{}
	var rows []FWRuleMeta
	if err := s.db.Find(&rows).Error; err != nil {
		return m
	}
	for _, r := range rows {
		m[r.Key] = [2]int64{r.Created, r.Updated}
	}
	return m
}

// TouchFWRule 记录规则添加/更新时间（保留首次创建时间）
func (s *Store) TouchFWRule(key string) {
	if key == "" {
		return
	}
	now := time.Now().Unix()
	var row FWRuleMeta
	if err := s.db.Where("key = ?", key).First(&row).Error; err != nil {
		s.db.Create(&FWRuleMeta{Key: key, Created: now, Updated: now})
		return
	}
	s.db.Model(&row).Update("updated", now)
}
