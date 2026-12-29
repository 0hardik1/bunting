package main

import (
	"fmt"
	"sync"

	wruntime "github.com/wailsapp/wails/v2/pkg/runtime"
)

// notifier sends macOS notifications. macOS lets an app do this only from
// an app bundle and only after the user allowed it.
type notifier struct {
	once  sync.Once
	err   error
	count int
	mu    sync.Mutex
}

func (a *App) initNotifications() error {
	n := &a.notifier
	n.once.Do(func() {
		if a.ctx == nil || a.onEmit != nil {
			n.err = fmt.Errorf("notifications need the app window")
			return
		}
		if n.err = wruntime.InitializeNotifications(a.ctx); n.err != nil {
			return
		}
		wruntime.OnNotificationResponse(a.ctx, func(r wruntime.NotificationResult) {
			ctxName, _ := r.Response.UserInfo["context"].(string)
			if r.Error != nil || ctxName == "" {
				return
			}
			wruntime.WindowUnminimise(a.ctx)
			wruntime.WindowShow(a.ctx)
			a.emit("open-insights", ctxName)
		})
	})
	return n.err
}

// RequestNotifications asks macOS for the permission to show
// notifications. It returns false if the user said no.
func (a *App) RequestNotifications() (bool, error) {
	if err := a.initNotifications(); err != nil {
		return false, err
	}
	return wruntime.RequestNotificationAuthorization(a.ctx)
}

func (a *App) sendNotification(ctxName, title, body string) {
	if a.initNotifications() != nil {
		return
	}
	if ok, err := wruntime.CheckNotificationAuthorization(a.ctx); err != nil || !ok {
		return
	}
	a.notifier.mu.Lock()
	a.notifier.count++
	id := fmt.Sprintf("insights-%d", a.notifier.count)
	a.notifier.mu.Unlock()
	_ = wruntime.SendNotification(a.ctx, wruntime.NotificationOptions{
		ID: id, Title: title, Body: body, Data: map[string]any{"context": ctxName},
	})
}
