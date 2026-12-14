package tabletop

import (
	"context"
	"log/slog"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	db "github.com/humoroushorse/go_dnd/internal/repository/tabletop"
	"github.com/humoroushorse/go_dnd/pkg/config"
)

// the advisory locks every pod's daily jobs try; one pod gets each
const (
	partitionJobLock int64 = 0x76747470_61727473 // "vttparts"
	purgeJobLock     int64 = 0x76747470_75726765 // "vttpurge"
)

// the trash purge deletes this many scenes per transaction, and at most purgeBatches batches a day: a
// batch's cascade (child scenes, their tokens and start layouts) stays short, and a backlog drains over
// a few days instead of in one long burst
const (
	purgeBatchSize = 500
	purgeBatches   = 100
)

// RunDailyJobs runs the table's daily jobs: at startup, then every 24 hours. Every pod runs them; the
// one that gets each job's advisory lock does the work.
//   - The event log's monthly partitions: cfg.LogKeepDays of history (TABLE_LOG_KEEP_DAYS, whole months
//     dropped) and cfg.LogMonthsAhead months made ahead.
//   - The scene trash: scenes trashed more than cfg.TrashKeepDays ago (TABLE_TRASH_KEEP_DAYS) are
//     deleted for good.
func RunDailyJobs(ctx context.Context, master *pgxpool.Pool, logger *slog.Logger, cfg config.TabletopConfig) {
	run := func() {
		created, dropped, defaultRows, ran, err := partitionsOnce(ctx, master, cfg.LogKeepDays, cfg.LogMonthsAhead)
		switch {
		case err != nil:
			logger.Error("event log partitions: failed (retried tomorrow, or at the next start)", "error", err)
		case !ran:
			logger.Debug("event log partitions: another pod has the job")
		default:
			logger.Info("event log partitions", "created", created, "dropped", dropped)
		}
		if defaultRows {
			logger.Error("dnd_vtt.event_default has rows: the partition job fell behind; create the missing months and move them")
		}
		purged, err := purgeTrash(ctx, master, cfg.TrashKeepDays)
		if err != nil {
			logger.Error("scene trash purge: failed (retried tomorrow, or at the next start)", "error", err, "purged", purged)
		} else if purged > 0 {
			logger.Info("scene trash purge", "scenes", purged)
		}
		if moves, err := db.New(master).PurgeTokenMoves(ctx); err != nil {
			logger.Error("token moves purge: failed (retried tomorrow, or at the next start)", "error", err)
		} else if moves > 0 {
			logger.Info("token moves purge", "moves", moves)
		}
	}
	run()
	ticker := time.NewTicker(24 * time.Hour)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			run()
		}
	}
}

func partitionsOnce(ctx context.Context, master *pgxpool.Pool, keepDays, monthsAhead int) (created, dropped []string, defaultRows, ran bool, err error) {
	tx, err := master.Begin(ctx)
	if err != nil {
		return nil, nil, false, false, err
	}
	defer tx.Rollback(ctx) //nolint:errcheck // a no-op after Commit
	q := db.New(tx)
	if ran, err = q.TryJobLock(ctx, partitionJobLock); err != nil || !ran {
		return nil, nil, false, false, err
	}
	if err = q.SetLockTimeout(ctx, "5s"); err != nil {
		return nil, nil, false, true, err
	}
	if created, err = q.CreateEventPartitions(ctx, int32(monthsAhead)); err != nil {
		return nil, nil, false, true, err
	}
	if dropped, err = q.DropEventPartitions(ctx, int32(keepDays)); err != nil {
		return nil, nil, false, true, err
	}
	if defaultRows, err = q.DefaultPartitionHasRows(ctx); err != nil {
		return nil, nil, false, true, err
	}
	return created, dropped, defaultRows, true, tx.Commit(ctx)
}

// purgeTrash deletes what has been in the trash longer than keepDays, a batch per transaction, and
// returns how many scenes it deleted (not counting the scenes under them, which go with them).
func purgeTrash(ctx context.Context, master *pgxpool.Pool, keepDays int) (int64, error) {
	var total int64
	for range purgeBatches {
		n, ran, err := purgeBatch(ctx, master, keepDays)
		total += n
		if err != nil || !ran || n < purgeBatchSize {
			return total, err
		}
	}
	return total, nil
}

func purgeBatch(ctx context.Context, master *pgxpool.Pool, keepDays int) (n int64, ran bool, err error) {
	tx, err := master.Begin(ctx)
	if err != nil {
		return 0, false, err
	}
	defer tx.Rollback(ctx) //nolint:errcheck // a no-op after Commit
	q := db.New(tx)
	if ran, err = q.TryJobLock(ctx, purgeJobLock); err != nil || !ran {
		return 0, false, err
	}
	// a scene a table is writing to waits for that write; one held longer skips this batch
	if err = q.SetLockTimeout(ctx, "5s"); err != nil {
		return 0, true, err
	}
	if n, err = q.PurgeTrashedScenes(ctx, db.PurgeTrashedScenesParams{KeepDays: int32(keepDays), MaxScenes: purgeBatchSize}); err != nil {
		return 0, true, err
	}
	// a link can't be half there: one whose other end's scene went too goes now
	if _, err = q.DeleteBrokenLinks(ctx); err != nil {
		return 0, true, err
	}
	return n, true, tx.Commit(ctx)
}
