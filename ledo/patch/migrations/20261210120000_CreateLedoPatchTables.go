package migrations

import (
	"database/sql"
	"fmt"
)

func init() {
	Client.AddMigration("Create Ledo patch tables", Up_20261210120000, Down_20261210120000)
}

func Up_20261210120000(tx *sql.Tx) error {
	stmts := []string{
		// One row per action request: who asked, what, with which parameters.
		`CREATE TABLE IF NOT EXISTS ledo_patch_requests (
			id BIGINT UNSIGNED NOT NULL AUTO_INCREMENT,
			created_at DATETIME(6) NOT NULL DEFAULT CURRENT_TIMESTAMP(6),
			user_id INT UNSIGNED NULL,
			user_email VARCHAR(255) NOT NULL DEFAULT '',
			source VARCHAR(16) NOT NULL,
			action VARCHAR(32) NOT NULL,
			params JSON NOT NULL,
			PRIMARY KEY (id),
			KEY idx_ledo_patch_requests_created_at (created_at)
		) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_unicode_ci`,
		// One row per host the request was queued on, keyed by Fleet's execution ID.
		`CREATE TABLE IF NOT EXISTS ledo_patch_runs (
			id BIGINT UNSIGNED NOT NULL AUTO_INCREMENT,
			request_id BIGINT UNSIGNED NOT NULL,
			host_id INT UNSIGNED NOT NULL,
			action VARCHAR(32) NOT NULL,
			execution_id VARCHAR(255) NOT NULL,
			script_sha256 CHAR(64) NOT NULL,
			status VARCHAR(16) NOT NULL DEFAULT 'queued',
			exit_code INT NULL,
			result JSON NULL,
			created_at DATETIME(6) NOT NULL DEFAULT CURRENT_TIMESTAMP(6),
			updated_at DATETIME(6) NOT NULL DEFAULT CURRENT_TIMESTAMP(6) ON UPDATE CURRENT_TIMESTAMP(6),
			PRIMARY KEY (id),
			UNIQUE KEY idx_ledo_patch_runs_execution_id (execution_id),
			KEY idx_ledo_patch_runs_status (status),
			KEY idx_ledo_patch_runs_host_action (host_id, action, created_at),
			KEY idx_ledo_patch_runs_request_id (request_id)
		) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_unicode_ci`,
		// Latest reported state per host.
		`CREATE TABLE IF NOT EXISTS ledo_patch_host_state (
			host_id INT UNSIGNED NOT NULL,
			report JSON NULL,
			reported_at DATETIME(6) NULL,
			policy_hash VARCHAR(64) NOT NULL DEFAULT '',
			queued_hash VARCHAR(64) NOT NULL DEFAULT '',
			conflict TINYINT(1) NOT NULL DEFAULT 0,
			app_skips JSON NULL,
			updated_at DATETIME(6) NOT NULL DEFAULT CURRENT_TIMESTAMP(6) ON UPDATE CURRENT_TIMESTAMP(6),
			PRIMARY KEY (host_id)
		) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_unicode_ci`,
	}
	for _, s := range stmts {
		if _, err := tx.Exec(s); err != nil {
			return fmt.Errorf("create ledo patch tables: %w", err)
		}
	}
	return nil
}

func Down_20261210120000(tx *sql.Tx) error {
	return nil
}
