package app

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/unifers/feather/internal/config"
	"github.com/unifers/feather/internal/notify"
)

// MetaStorageAlertPercent is how full a disk feather writes to may get before
// the storage alert is sent, from 1 to 100.
const MetaStorageAlertPercent = "storage_alert_percent"

// defaultStorageAlertPercent applies until a limit is saved.
const defaultStorageAlertPercent = 80

// metaStorageAlertDay is the last calendar day a storage alert was delivered.
// Stored rather than held in memory, so a restart does not repeat the alert.
const metaStorageAlertDay = "storage_alert_day"

// storageAlertInterval is how often the disks are looked at. Hourly, although
// at most one alert a day is sent: a disk that fills up in the morning is
// reported that morning, and an alert Discord refused is tried again.
const storageAlertInterval = time.Hour

// DiskUsage is how full one filesystem is.
type DiskUsage struct {
	Path string
	// Device identifies the filesystem, so directories sharing one are
	// reported once.
	Device string
	Used   int64
	// Free is what feather can still write, which leaves out the blocks the
	// filesystem reserves for root.
	Free int64
}

// Total is the space feather could use on an empty disk.
func (d DiskUsage) Total() int64 { return d.Used + d.Free }

// Percent is how full the disk is, worked out the way df does it.
func (d DiskUsage) Percent() float64 {
	if d.Total() == 0 {
		return 0
	}
	return float64(d.Used) / float64(d.Total()) * 100
}

// AtLimit reports whether the disk is at least limit percent full.
func (d DiskUsage) AtLimit(limit int) bool { return d.Percent() >= float64(limit) }

// StorageAlertPercent is the limit set in the control panel, or the default.
func (a *App) StorageAlertPercent(ctx context.Context) (int, error) {
	return a.Store.MetaInt(ctx, MetaStorageAlertPercent, defaultStorageAlertPercent)
}

// Disks measures every disk feather writes to. The ones that could be measured
// are returned even alongside an error.
func (a *App) Disks(ctx context.Context) ([]DiskUsage, error) {
	return a.measureDisks(ctx, readDiskUsage)
}

func (a *App) measureDisks(ctx context.Context, measure func(string) (DiskUsage, error)) ([]DiskUsage, error) {
	paths := []string{filepath.Dir(a.Store.Path()), a.Env.SpoolDir}
	backups, err := a.SelfBackupConfig(ctx)
	if err != nil {
		return nil, err
	}
	if backups.Enabled() {
		paths = append(paths, backups.Dir)
	}

	var errs []error
	var disks []DiskUsage
	seen := map[string]bool{}
	for _, path := range paths {
		disk, err := measure(existingDir(path))
		if err != nil {
			errs = append(errs, err)
			continue
		}
		if seen[disk.Device] {
			continue
		}
		seen[disk.Device] = true
		disk.Path = path
		disks = append(disks, disk)
	}
	return disks, errors.Join(errs...)
}

// CheckStorageSoon has the alert loop look at the disks now, so that a new
// limit does not wait for the next tick.
func (a *App) CheckStorageSoon() {
	select {
	case a.storageCheck <- struct{}{}:
	default:
	}
}

// StartStorageAlert runs the storage check until ctx is done: once now, then on
// every tick. Without a Discord webhook it does nothing.
func (a *App) StartStorageAlert(ctx context.Context) {
	discord := notify.NewDiscord(a.Env.DiscordWebhookURL)
	if discord == nil {
		return
	}
	a.Log.Info("storage alert is on")

	a.inFlight.Add(1)
	go func() {
		defer a.inFlight.Done()

		check := func() {
			if err := a.checkStorage(ctx, discord, readDiskUsage, time.Now()); err != nil && ctx.Err() == nil {
				a.Log.Warn("storage alert check failed", "error", err)
			}
		}
		check()

		ticker := time.NewTicker(storageAlertInterval)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				check()
			case <-a.storageCheck:
				check()
			}
		}
	}()
}

// checkStorage sends one alert if any disk feather writes to is at or over the
// limit and none has been delivered today.
//
// A disk that cannot be measured is reported as an error, but does not stop the
// others from being checked.
func (a *App) checkStorage(ctx context.Context, discord *notify.Discord, measure func(string) (DiskUsage, error), now time.Time) error {
	today := now.Format(time.DateOnly)
	last, err := a.Store.Meta(ctx, metaStorageAlertDay, "")
	if err != nil {
		return err
	}
	if last == today {
		return nil
	}

	limit, err := a.StorageAlertPercent(ctx)
	if err != nil {
		return err
	}

	disks, measureErr := a.measureDisks(ctx, measure)
	var full []DiskUsage
	for _, disk := range disks {
		if disk.AtLimit(limit) {
			full = append(full, disk)
		}
	}
	if len(full) == 0 {
		return measureErr
	}

	instance, err := a.Store.Meta(ctx, MetaInstanceName, "")
	if err != nil {
		return err
	}
	if err := discord.Send(ctx, a.storageAlertMessage(instance, limit, full)); err != nil {
		return errors.Join(measureErr, err)
	}
	a.Log.Warn("storage is over the limit, alert sent",
		"path", full[0].Path, "used_percent", int(full[0].Percent()), "limit_percent", limit)
	return errors.Join(measureErr, a.Store.SetMeta(ctx, metaStorageAlertDay, today))
}

func (a *App) storageAlertMessage(instance string, limit int, full []DiskUsage) string {
	where := a.Host
	if instance != "" {
		where = instance + " (" + a.Host + ")"
	}
	var b strings.Builder
	fmt.Fprintf(&b, "⚠️ **Feather storage alert** — %s\nStorage has reached the %d%% limit:", where, limit)
	for _, disk := range full {
		fmt.Fprintf(&b, "\n• `%s` is %.1f%% full: %s used, %s free",
			disk.Path, disk.Percent(), config.HumanBytes(disk.Used), config.HumanBytes(disk.Free))
	}
	return b.String()
}

// existingDir is path or its nearest parent that exists. The spool and backup
// directories are created on first use, and until then the disk they will land
// on is their parent's.
func existingDir(path string) string {
	for {
		if _, err := os.Stat(path); !errors.Is(err, os.ErrNotExist) {
			return path
		}
		parent := filepath.Dir(path)
		if parent == path {
			return path
		}
		path = parent
	}
}
