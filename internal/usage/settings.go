package usage

import (
	"context"
	"strconv"
	"time"

	"home-hub-cloud/internal/store"
)

type Settings struct {
	GlobalProxyURL     string
	AutoRefreshEnabled bool
	AutoRefreshMinutes int64
}

func (c *Coordinator) Settings(ctx context.Context) (Settings, error) {
	values, err := c.store.Settings(ctx)
	if err != nil {
		return Settings{}, err
	}
	proxy, exists := values[store.GlobalProxy]
	if !exists {
		proxy = c.defaultProxy
	}
	enabled := true
	if value, err := strconv.ParseBool(values[store.AutoRefreshEnabled]); err == nil {
		enabled = value
	}
	minutes, ok := refreshMinutes(values[store.AutoRefreshMinutes])
	if !ok {
		minutes = max(1, int64(c.defaultInterval/time.Minute))
	}
	return Settings{GlobalProxyURL: proxy, AutoRefreshEnabled: enabled, AutoRefreshMinutes: minutes}, nil
}

func refreshMinutes(value string) (int64, bool) {
	minutes, err := strconv.ParseInt(value, 10, 64)
	return minutes, err == nil && minutes > 0 && minutes <= int64((1<<63-1)/time.Minute)
}

func (c *Coordinator) SettingsChanged() {
	select {
	case c.settingsChanged <- struct{}{}:
	default:
	}
}

func (c *Coordinator) automatic() {
	defer c.wg.Done()
	for c.ctx.Err() == nil {
		values, err := c.store.Settings(c.ctx)
		var trigger <-chan time.Time
		var timer *time.Timer
		enabled, valid := strconv.ParseBool(values[store.AutoRefreshEnabled])
		if err == nil && (enabled || valid != nil) {
			interval := c.defaultInterval
			if minutes, ok := refreshMinutes(values[store.AutoRefreshMinutes]); ok {
				interval = time.Duration(minutes) * time.Minute
			}
			timer = time.NewTimer(interval)
			trigger = timer.C
		} else if err != nil && c.ctx.Err() == nil {
			timer = time.NewTimer(time.Minute)
			trigger = timer.C
		}
		select {
		case <-c.ctx.Done():
		case <-c.settingsChanged:
		case <-trigger:
			if err == nil {
				latest, readErr := c.store.Settings(c.ctx)
				if readErr == nil && latest[store.AutoRefreshEnabled] == values[store.AutoRefreshEnabled] &&
					latest[store.AutoRefreshMinutes] == values[store.AutoRefreshMinutes] {
					_, _ = c.startRefresh(RefreshTarget{}, false)
				}
			}
		}
		if timer != nil {
			timer.Stop()
		}
	}
}
