package store

import (
	"database/sql"
	"fmt"
)

const perfIndexesDDL = `
CREATE INDEX IF NOT EXISTS idx_relations_edge ON relations(edge, created_at DESC);
CREATE INDEX IF NOT EXISTS idx_records_turn_session ON records(kind, json_extract(props_json, '$.sessionId') COLLATE NOCASE, updated_at DESC) WHERE json_extract(props_json, '$.sessionId') IS NOT NULL;
CREATE INDEX IF NOT EXISTS idx_records_turn_hook_open ON records(kind, updated_at DESC) WHERE kind='turn' AND json_extract(props_json, '$.hookOpen') IN (1, 'true');
CREATE INDEX IF NOT EXISTS idx_records_turn_agent_task_unchecked ON records(kind, created_at DESC) WHERE kind='turn' AND json_extract(props_json, '$.agentTaskCheckedAt') IS NULL;
CREATE INDEX IF NOT EXISTS idx_records_worktree_branch ON records(kind, json_extract(props_json, '$.branch') COLLATE NOCASE, updated_at DESC) WHERE json_extract(props_json, '$.branch') IS NOT NULL;
CREATE INDEX IF NOT EXISTS idx_records_run_id ON records(kind, json_extract(props_json, '$.runId') COLLATE NOCASE, updated_at DESC) WHERE json_extract(props_json, '$.runId') IS NOT NULL;
`

func ensurePerfIndexes(db *sql.DB) error {
	if _, err := db.Exec(perfIndexesDDL); err != nil {
		return fmt.Errorf("ensure perf indexes: %w", err)
	}
	return nil
}
