package database

import (
	"context"
	"fmt"
	"log/slog"
	"strings"
	"time"

	"github.com/glebarez/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
	"mars-rescue-bot/internal/config"
	"mars-rescue-bot/internal/models"
)

var DB *gorm.DB

type gormLogger struct {
	level logger.LogLevel
}

func (g *gormLogger) LogMode(level logger.LogLevel) logger.Interface {
	return &gormLogger{level: level}
}

func (g *gormLogger) Info(ctx context.Context, msg string, data ...interface{}) {
	slog.Info(fmt.Sprintf(msg, data...), "source", "gorm")
}

func (g *gormLogger) Warn(ctx context.Context, msg string, data ...interface{}) {
	slog.Warn(fmt.Sprintf(msg, data...), "source", "gorm")
}

func (g *gormLogger) Error(ctx context.Context, msg string, data ...interface{}) {
	slog.Error(fmt.Sprintf(msg, data...), "source", "gorm")
}

func (g *gormLogger) Trace(ctx context.Context, begin time.Time, fc func() (sql string, rowsAffected int64), err error) {
	if g.level <= logger.Silent {
		return
	}

	elapsed := time.Since(begin)
	sql, rows := fc()

	switch {
	case err != nil && err != gorm.ErrRecordNotFound && g.level >= logger.Error:
		slog.Error("SQL 执行失败",
			"source", "gorm",
			"elapsed_ms", elapsed.Milliseconds(),
			"rows", rows,
			"sql", sql,
			"error", err.Error(),
		)
	case elapsed > 200*time.Millisecond && g.level >= logger.Warn:
		slog.Warn("SQL 慢查询",
			"source", "gorm",
			"elapsed_ms", elapsed.Milliseconds(),
			"rows", rows,
			"sql", sql,
		)
	case g.level >= logger.Info:
		slog.Debug("SQL 执行",
			"source", "gorm",
			"elapsed_ms", elapsed.Milliseconds(),
			"rows", rows,
			"sql", sql,
		)
	}
}

// dsnWithPragmas 在数据库路径上附加驱动支持的 PRAGMA 参数。
// glebarez/sqlite（modernc.org/sqlite）通过重复的 _pragma 查询参数
// 在每条新连接上执行对应的 PRAGMA。
func dsnWithPragmas(path string) string {
	pragmas := "_pragma=journal_mode(WAL)&_pragma=busy_timeout(5000)&_pragma=foreign_keys(1)"
	if strings.Contains(path, "?") {
		return path + "&" + pragmas
	}
	return path + "?" + pragmas
}

func Init() error {
	var err error
	DB, err = gorm.Open(sqlite.Open(dsnWithPragmas(config.DBPath)), &gorm.Config{
		Logger: (&gormLogger{}).LogMode(logger.Info),
	})
	if err != nil {
		return fmt.Errorf("open database: %w", err)
	}

	sqlDB, err := DB.DB()
	if err != nil {
		return fmt.Errorf("get underlying sql.DB: %w", err)
	}
	// SQLite 写入串行化，避免 database is locked 以及单文件多连接带来的问题。
	sqlDB.SetMaxOpenConns(1)

	return autoMigrate()
}

func autoMigrate() error {
	// 去重必须在 AutoMigrate 创建 (record_id, target_msg_id) 唯一索引之前执行，
	// 否则包含历史重放脏数据的旧库会建索引失败。
	if err := dedupForwardLogs(DB); err != nil {
		return err
	}
	if err := DB.AutoMigrate(
		&models.ForwardRecord{},
		&models.ForwardLog{},
		&models.UserStats{},
		&models.ChatSettings{},
		&models.ChatIgnoredUser{},
	); err != nil {
		return err
	}
	if err := clearLegacyUserNames(DB); err != nil {
		return err
	}
	if err := purgeLegacyAnimations(DB); err != nil {
		return err
	}
	return dropRedundantIndexes(DB)
}

// dedupForwardLogs 清理旧版本因重放投递写入的重复 (record_id, target_msg_id) 流水，
// 仅保留每组最早写入的那一条，并重算受影响记录的 forward_count 与 pending_pair。
func dedupForwardLogs(db *gorm.DB) error {
	if !db.Migrator().HasTable("forward_logs") || !db.Migrator().HasTable("forward_records") {
		return nil
	}

	return db.Transaction(func(tx *gorm.DB) error {
		var affectedIDs []uint64
		if err := tx.Raw(`
			SELECT DISTINCT record_id
			FROM forward_logs
			GROUP BY record_id, target_msg_id
			HAVING COUNT(*) > 1
		`).Scan(&affectedIDs).Error; err != nil {
			return fmt.Errorf("find duplicate forward logs: %w", err)
		}
		if len(affectedIDs) == 0 {
			return nil
		}

		delRes := tx.Exec(`
			DELETE FROM forward_logs
			WHERE id NOT IN (
				SELECT MIN(id)
				FROM forward_logs
				GROUP BY record_id, target_msg_id
			)
		`)
		if delRes.Error != nil {
			return fmt.Errorf("delete duplicate forward logs: %w", delRes.Error)
		}

		if err := tx.Exec(`
			UPDATE forward_records
			SET forward_count = MAX(1, (
				SELECT COUNT(*) FROM forward_logs WHERE forward_logs.record_id = forward_records.id
			))
			WHERE id IN ?
		`, affectedIDs).Error; err != nil {
			return fmt.Errorf("recompute deduplicated forward_count: %w", err)
		}

		if err := tx.Exec(`
			UPDATE forward_records
			SET pending_pair = 1
			WHERE id IN ? AND forward_count = 1
		`, affectedIDs).Error; err != nil {
			return fmt.Errorf("restore deduplicated pending_pair: %w", err)
		}

		slog.Info("deduplicated replayed forward logs",
			"logs_deleted", delRes.RowsAffected,
			"records_updated", len(affectedIDs),
		)
		return nil
	})
}

// purgeLegacyAnimations 删除豁免 GIF 动图前遗留的 media:animation:* 记录及其流水，
// 避免历史动图继续影响排行榜与个人统计。
func purgeLegacyAnimations(db *gorm.DB) error {
	return db.Transaction(func(tx *gorm.DB) error {
		logsRes := tx.Exec(`
			DELETE FROM forward_logs
			WHERE record_id IN (
				SELECT id FROM forward_records WHERE content_key LIKE 'media:animation:%'
			)
		`)
		if logsRes.Error != nil {
			return fmt.Errorf("delete legacy animation logs: %w", logsRes.Error)
		}

		recRes := tx.Exec(`
			DELETE FROM forward_records WHERE content_key LIKE 'media:animation:%'
		`)
		if recRes.Error != nil {
			return fmt.Errorf("delete legacy animation records: %w", recRes.Error)
		}

		if logsRes.RowsAffected > 0 || recRes.RowsAffected > 0 {
			slog.Info("purged legacy animation records",
				"records_deleted", recRes.RowsAffected,
				"logs_deleted", logsRes.RowsAffected,
			)
		}
		return nil
	})
}

// dropRedundantIndexes 移除已被复合索引最左前缀覆盖的旧单列索引。
func dropRedundantIndexes(db *gorm.DB) error {
	if err := db.Exec(`DROP INDEX IF EXISTS idx_forward_logs_record_id`).Error; err != nil {
		return fmt.Errorf("drop redundant index: %w", err)
	}
	return nil
}

// clearLegacyUserNames 清空旧版本写入 user_stats 的用户名和名字。
// 列本身保留，以兼容旧数据库；新数据不再写入这些列。
func clearLegacyUserNames(db *gorm.DB) error {
	if !db.Migrator().HasColumn(&models.UserStats{}, "Username") {
		return nil
	}
	result := db.Exec(`
		UPDATE user_stats
		SET username = '', first_name = ''
		WHERE COALESCE(username, '') <> '' OR COALESCE(first_name, '') <> ''
	`)
	if result.Error != nil {
		return fmt.Errorf("clear legacy user names: %w", result.Error)
	}
	if result.RowsAffected > 0 {
		slog.Info("cleared legacy user names", "rows", result.RowsAffected)
	}
	return nil
}
