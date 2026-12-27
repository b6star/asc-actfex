package db

import "database/sql"

// TaskWorkerLimit returns zero when the task uses the global worker pool size.
func (d *DB) TaskWorkerLimit(taskID int64) (int, error) {
	var limit int
	err := d.QueryRow(`SELECT worker_limit FROM task_worker_limits WHERE task_id=$1`, taskID).Scan(&limit)
	if err == sql.ErrNoRows {
		return 0, nil
	}
	return limit, err
}

func (d *DB) SetTaskWorkerLimit(taskID int64, limit int) error {
	_, err := d.Exec(`INSERT INTO task_worker_limits(task_id, worker_limit) VALUES ($1,$2)
		ON CONFLICT (task_id) DO UPDATE SET worker_limit=EXCLUDED.worker_limit`, taskID, limit)
	return err
}
