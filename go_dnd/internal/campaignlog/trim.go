package campaignlog

import (
	"context"
	"log/slog"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	db "github.com/humoroushorse/go_dnd/internal/repository/campaignlog"
	"github.com/humoroushorse/go_dnd/pkg/config"
)

// the advisory lock every pod's daily trim tries; one pod gets it
const trimJobLock int64 = 0x63616d70_6c6f6773 // "camplogs"

// RunDailyTrim trims every campaign's log at startup, then every 24 hours: private entries (whispers, rolls only some
// see) after cfg.PrivateKeepDays, any entry after cfg.KeepDays, and past each campaign's newest cfg.KeepEntries outside
// fights. Every pod runs it; the one that gets the lock does the work.
func RunDailyTrim(ctx context.Context, master *pgxpool.Pool, logger *slog.Logger, cfg config.CampaignLogConfig) {
	run := func() {
		removed, ran, err := trimOnce(ctx, master, cfg)
		switch {
		case err != nil:
			logger.Error("campaign log trim: failed (retried tomorrow, or at the next start)", "error", err)
		case !ran:
			logger.Debug("campaign log trim: another pod has the job")
		case removed > 0:
			logger.Info("campaign log trim", "entries", removed)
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

func trimOnce(ctx context.Context, master *pgxpool.Pool, cfg config.CampaignLogConfig) (removed int64, ran bool, err error) {
	tx, err := master.Begin(ctx)
	if err != nil {
		return 0, false, err
	}
	defer tx.Rollback(ctx) //nolint:errcheck // a no-op after Commit
	q := db.New(tx)
	if ran, err = q.TryLogJobLock(ctx, trimJobLock); err != nil || !ran {
		return 0, false, err
	}
	for _, trim := range []func() (int64, error){
		func() (int64, error) { return q.TrimPrivateLog(ctx, int32(cfg.PrivateKeepDays)) },
		func() (int64, error) { return q.TrimOldLog(ctx, int32(cfg.KeepDays)) },
		func() (int64, error) { return q.TrimLongLogs(ctx, int32(cfg.KeepEntries)) },
	} {
		n, err := trim()
		if err != nil {
			return removed, true, err
		}
		removed += n
	}
	return removed, true, tx.Commit(ctx)
}
