package db

import (
	"context"
	"log"
	"time"
)

// MinUsageRetentionDays keeps the running month intact for monthly limits.
const MinUsageRetentionDays = 32

const (
	pruneBatch    = 1000
	prunePause    = 50 * time.Millisecond
	pruneInterval = 6 * time.Hour
)

// ValidUsageRetention accepts 0 (keep forever) or at least a full month.
func ValidUsageRetention(days int) bool {
	return days == 0 || days >= MinUsageRetentionDays
}

// PruneUsage deletes usage rows and request details older than before. It works
// in small batches with pauses so live requests are never blocked for long.
// Daily totals are kept.
func (r *Repo) PruneUsage(ctx context.Context, before time.Time) (int64, error) {
	cutoff := before.UTC().Format(time.RFC3339)
	var total int64
	for _, query := range []string{
		`DELETE FROM usageHistory WHERE id IN (SELECT id FROM usageHistory WHERE timestamp < ? ORDER BY timestamp LIMIT ?)`,
		// requestDetails has no timestamp index; rowid follows insertion order.
		`DELETE FROM requestDetails WHERE timestamp < ? AND rowid IN (SELECT rowid FROM requestDetails ORDER BY rowid LIMIT ?)`,
	} {
		for {
			res, err := r.db.ExecContext(ctx, query, cutoff, pruneBatch)
			if err != nil {
				return total, err
			}
			deleted, err := res.RowsAffected()
			if err != nil {
				return total, err
			}
			total += deleted
			if deleted < pruneBatch {
				break
			}
			select {
			case <-ctx.Done():
				return total, ctx.Err()
			case <-time.After(prunePause):
			}
		}
	}
	return total, nil
}

// RunUsageRetention applies the retention setting until ctx ends.
func (r *Repo) RunUsageRetention(ctx context.Context) {
	timer := time.NewTimer(time.Minute)
	defer timer.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-timer.C:
		}
		if settings, err := r.GetSettings(); err == nil && settings.UsageRetentionDays >= MinUsageRetentionDays {
			deleted, err := r.PruneUsage(ctx, time.Now().AddDate(0, 0, -settings.UsageRetentionDays))
			if err != nil {
				log.Printf("[db] usage retention failed: %v", err)
			} else if deleted > 0 {
				log.Printf("[db] usage retention removed %d rows older than %d days", deleted, settings.UsageRetentionDays)
			}
		}
		timer.Reset(pruneInterval)
	}
}
